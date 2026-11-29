//go:build integration && unix

package dbmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	scaleAppSlots     = 72
	scaleAppPeriod    = 15 * time.Millisecond
	scaleReaderSlots  = 12
	scaleReaderPeriod = 90 * time.Millisecond
)

type scaleQuery struct {
	tool string
	args document
	want int
}

func (f *scaleFixture) query(shape string) scaleQuery {
	field, value, want := "id", 17, 1
	if shape == "broad" {
		field, value, want = "bucket", 7, scaleRows/16
	}
	a := document{"target": f.target.Name, "database": f.target.Database}
	if f.mongo != nil {
		a["collection"], a["filter"] = "scale_readings", document{field: value}
		return scaleQuery{"mongo_count", a, want}
	}
	a["sql"] = fmt.Sprintf("SELECT COUNT(*) FROM scale_readings WHERE %s=%d", field, value)
	return scaleQuery{"run_sql", a, want}
}

func (f *scaleFixture) checkCount(t *testing.T, ctx context.Context, client *stdioClient, q scaleQuery) {
	t.Helper()
	r, err := client.session.CallTool(ctx, &mcp.CallToolParams{Name: q.tool, Arguments: q.args})
	body := client.checkResult(t, f.target.Name, q.tool, "ok", r, err)
	if f.mongo != nil {
		checkJSON(t, body["count"], strconv.Itoa(q.want))
	} else {
		checkJSON(t, body["rows"], fmt.Sprintf("[[%d]]", q.want))
	}
}

type scaleAppSample struct {
	Slot    int   `json:"slot"`
	StartUS int64 `json:"start_us"`
	WriteUS int64 `json:"write_us"`
	ReadUS  int64 `json:"read_us"`
}

type scaleReadSample struct {
	Slot      int   `json:"slot"`
	StartUS   int64 `json:"start_us"`
	ElapsedUS int64 `json:"elapsed_us"`
}

// Each client has its own clock. A slot expires at the next nominal arrival.
// Report an expired slot instead of silently moving or queuing the offered load.
func scaleArrival(ctx context.Context, at time.Time, period time.Duration) (bool, error) {
	if delay := time.Until(at); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-timer.C:
		}
	}
	return time.Since(at) < period, ctx.Err()
}

func scaleKey(i int) int { return 1 + (997+i*8191)%scaleRows }

func (f *scaleFixture) application(ctx context.Context, begin time.Time, block int) ([]scaleAppSample, error) {
	rows := make([]scaleAppSample, 0, scaleAppSlots)
	for i := range scaleAppSlots {
		ok, err := scaleArrival(ctx, begin.Add(time.Duration(i)*scaleAppPeriod), scaleAppPeriod)
		if err != nil {
			return rows, err
		}
		if !ok {
			continue
		}
		id, tick := scaleKey(i), (block+1)*1000+i+1
		start := time.Now()
		if err := f.writeTick(ctx, id, tick); err != nil {
			return rows, err
		}
		written := time.Now()
		got, err := f.readTick(ctx, id)
		end := time.Now()
		if err != nil || got != tick {
			return rows, fmt.Errorf("application readback on key %d: got %d want %d (%v)", id, got, tick, err)
		}
		rows = append(rows, scaleAppSample{i, start.Sub(begin).Microseconds(), written.Sub(start).Microseconds(), end.Sub(written).Microseconds()})
	}
	return rows, nil
}

type scaleLockSamples struct {
	Observations int `json:"observations"`
	Waiting      int `json:"waiting"`
}

func (f *scaleFixture) samplePGLocks(ctx context.Context, pid int, result *scaleLockSamples) error {
	clock := time.NewTicker(25 * time.Millisecond)
	defer clock.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-clock.C:
			var waiting bool
			err := f.sql.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pid=$1 AND wait_event_type='Lock')", pid).Scan(&waiting)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			result.Observations++
			if waiting {
				result.Waiting++
			}
		}
	}
}

func (f *scaleFixture) block(t *testing.T, client *stdioClient, i, pid int, shape string) document {
	t.Helper()
	before := f.counters(t)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	sampling, stopSampling := context.WithCancel(ctx)
	locksDone := make(chan error, 1)
	var locks scaleLockSamples
	if f.target.Engine == "postgres" {
		go func() { locksDone <- f.samplePGLocks(sampling, pid, &locks) }()
	} else {
		locksDone <- nil
	}
	joinLocks := sync.OnceValue(func() error {
		stopSampling()
		return <-locksDone
	})
	defer func() {
		if err := joinLocks(); err != nil {
			t.Error(err)
		}
	}()
	begin := time.Now().Add(10 * time.Millisecond)
	var app []scaleAppSample
	var appErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		app, appErr = f.application(ctx, begin, i)
	}()
	defer func() { cancel(); <-done }()
	var reads []scaleReadSample
	offeredReads := 0
	if shape != "alone" {
		offeredReads = scaleReaderSlots
		q := f.query(shape)
		for slot := range offeredReads {
			ok, err := scaleArrival(ctx, begin.Add(time.Duration(slot)*scaleReaderPeriod), scaleReaderPeriod)
			if err != nil {
				t.Fatal(err)
			}
			if ok {
				start := time.Now()
				f.checkCount(t, ctx, client, q)
				reads = append(reads, scaleReadSample{slot, start.Sub(begin).Microseconds(), time.Since(start).Microseconds()})
			}
		}
	}
	<-done
	if appErr != nil || len(app) == 0 || (offeredReads > 0 && len(reads) == 0) {
		t.Fatal("application or reader did not complete its work", appErr)
	}
	if _, err := scaleArrival(ctx, begin.Add(scaleAppSlots*scaleAppPeriod), scaleAppPeriod); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(begin).Microseconds()
	if err := joinLocks(); err != nil {
		t.Fatal(err)
	}
	delta := f.counters(t)
	for k, start := range before {
		delta[k] -= start
		if delta[k] < 0 {
			t.Fatalf("counter %s moved backwards", k)
		}
	}
	m := document{"block": i + 1, "condition": shape, "block_us": elapsed, "app_offered": scaleAppSlots, "app_missed": scaleAppSlots - len(app), "app": app, "mcp_offered": offeredReads, "mcp_missed": offeredReads - len(reads), "mcp": reads, "counter_delta": delta}
	if f.target.Engine == "postgres" {
		m["application_lock_samples"] = locks
	}
	return m
}

func scaleReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func TestLocalScaleComparison(t *testing.T) {
	work := os.Getenv("DB_MCP_SCALE_WORK")
	if work == "" {
		t.Skip("run the disposable local scale comparison with services/db-mcp/scale/run.sh")
	}
	observations := os.Getenv("DB_MCP_SCALE_OBSERVATIONS")
	if observations == "" {
		observations = filepath.Join(work, "observations.jsonl")
	}
	file, err := os.OpenFile(observations, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, target := range demoCatalog(t).Targets {
		ok := t.Run(target.Engine, func(t *testing.T) {
			emit := func(kind string, data any) {
				t.Helper()
				if err := json.NewEncoder(file).Encode(document{"engine": target.Engine, "kind": kind, "data": data}); err != nil {
					t.Fatal(err)
				}
			}
			service := map[string]string{"postgres": "postgres", "mysql": "mysql", "mongodb": "mongo"}[target.Engine]
			target.Port, err = strconv.Atoi(scaleReadFile(t, filepath.Join(work, service+".port")))
			if err != nil {
				t.Fatal(err)
			}
			target.PasswordFile = filepath.Join(work, filepath.Base(target.PasswordFile))
			target.Objects = map[string][]string{"scale_readings": {"id", "bucket"}}
			owner := newBaselineObserver(t, t.Context(), target)
			f := scaleFixture{boundaryFixture: boundaryFixture{target: target, sql: owner.db}, app: newBaselineObserver(t, t.Context(), target), container: scaleReadFile(t, filepath.Join(work, service+".container"))}
			if target.Engine == "mongodb" {
				f.mongo = owner.mongo.Database(target.Database)
			}
			beforeFree := f.diskFree(t)
			f.seed(t)
			info := f.describe(t)
			info["free_before_seed_bytes"], info["free_after_seed_bytes"] = beforeFree, f.diskFree(t)
			emit("fixture", info)
			catalog := writeFixtureCatalog(t, []*Target{target})
			c := connectTestClient(t, exec.Command(filepath.Join(work, "mlp-db-mcp"), "--catalog", catalog))
			for _, shape := range []string{"indexed", "broad"} {
				f.checkCount(t, t.Context(), c, f.query(shape))
			}
			for i := range scaleAppSlots {
				if val, err := f.readTick(t.Context(), scaleKey(i)); err != nil || val != 0 {
					t.Fatal("failed application warmup", val, err)
				}
			}
			var pid int
			if target.Engine == "postgres" {
				if err := f.app.db.QueryRowContext(t.Context(), "SELECT pg_backend_pid()").Scan(&pid); err != nil {
					t.Fatal(err)
				}
			}
			for i, shape := range []string{"alone", "indexed", "broad", "broad", "indexed", "alone"} {
				emit("block", f.block(t, c, i, pid, shape))
			}
			ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
			defer stop()
			start := time.Now()
			for {
				n, err := f.active(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if n == 0 {
					break
				}
				if _, err := scaleArrival(ctx, time.Now().Add(20*time.Millisecond), time.Second); err != nil {
					t.Fatal(err)
				}
			}
			drained := time.Since(start)
			id, tick := scaleKey(0), 10001
			if err := f.writeTick(ctx, id, tick); err != nil {
				t.Fatal(err)
			}
			if got, err := f.readTick(ctx, id); err != nil || got != tick {
				t.Fatal("failed recovery readback", got, err)
			}
			appRecovered := time.Since(start)
			f.checkCount(t, ctx, c, f.query("indexed"))
			emit("recovery", document{"observed_zero_active_us": drained.Microseconds(), "verified_application_by_us": appRecovered.Microseconds(), "verified_both_by_us": time.Since(start).Microseconds(), "mcp_audit_receipts": len(c.checkAudit(t))})
			for _, shape := range []string{"indexed", "broad"} {
				emit("plan_"+shape, f.plan(t, f.query(shape)))
			}
		})
		if !ok {
			t.FailNow()
		}
	}
}
