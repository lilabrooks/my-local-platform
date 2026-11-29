//go:build integration && unix

package dbmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lilabrooks/my-local-platform/db-mcp/internal/fixture"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var errImpactRow = errors.New("expected exactly one independent application row")

func impactLog(t *testing.T, engine, kind string, data any) {
	t.Helper()
	line, err := json.Marshal(document{"engine": engine, "kind": kind, "data": data})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("IMPACT %s", line)
}

type impactReply struct {
	start, end time.Time
	result     *mcp.CallToolResult
	err        error
}

func (f *impactFixture) startRead(ctx context.Context, q impactQuery) <-chan impactReply {
	ch := make(chan impactReply, 1)
	go func() {
		start := time.Now()
		v, err := f.client.session.CallTool(ctx, &mcp.CallToolParams{Name: q.tool, Arguments: q.args})
		ch <- impactReply{start, time.Now(), v, err}
	}()
	return ch
}

type impactContainer struct {
	CPU   int64 `json:"cpu_us"`
	Read  int64 `json:"read_bytes"`
	Write int64 `json:"write_bytes"`
}

func containerCounters(t *testing.T, name string) impactContainer {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "docker", "exec", name, "cat", "/sys/fs/cgroup/cpu.stat", "/sys/fs/cgroup/io.stat").Output()
	if err != nil {
		t.Fatal(err)
	}
	var counts impactContainer
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if f[0] == "usage_usec" {
			counts.CPU, err = strconv.ParseInt(f[1], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
		}
		for _, field := range f[1:] {
			k, v, _ := strings.Cut(field, "=")
			if k != "rbytes" && k != "wbytes" {
				continue
			}
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			if k == "rbytes" {
				counts.Read += n
			} else {
				counts.Write += n
			}
		}
	}
	if counts.CPU <= 0 {
		t.Fatal("missing cgroup v2 CPU accounting")
	}
	return counts
}

type impactWaits struct {
	Samples int `json:"samples"`
	Blocked int `json:"blocked_samples"`
}

// Sample just the independent SQL application's connection. Each returned
// number is an observation of a pending lock, not a cumulative wait time.
func (f *impactFixture) watchSQL(ctx context.Context, appID int) func() (impactWaits, error) {
	stop := make(chan struct{})
	done := make(chan struct{})
	var waits impactWaits
	var err error
	go func() {
		defer close(done)
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				err = ctx.Err()
				return
			case <-tick.C:
				var pending bool
				pending, err = f.appLockPending(ctx, appID)
				if err != nil {
					return
				}
				waits.Samples++
				if pending {
					waits.Blocked++
				}
			}
		}
	}()
	return func() (impactWaits, error) { close(stop); <-done; return waits, err }
}

func (f *impactFixture) appLockPending(ctx context.Context, appID int) (bool, error) {
	var pending bool
	query := "SELECT EXISTS(SELECT FROM pg_locks WHERE pid=$1 AND NOT granted)"
	args := []any{appID}
	if f.target.Engine == "mysql" {
		query = `SELECT EXISTS(SELECT 1 FROM performance_schema.metadata_locks WHERE owner_thread_id=? AND lock_status='PENDING')
			OR EXISTS(SELECT 1 FROM performance_schema.data_lock_waits WHERE requesting_thread_id=?)`
		args = append(args, appID)
	}
	err := f.sql.QueryRowContext(ctx, query, args...).Scan(&pending)
	return pending, err
}

type mongoWaits struct{ Count, Micros int64 }

func (f *impactFixture) mongoWaits(ctx context.Context) (mongoWaits, error) {
	var status struct {
		Locks map[string]struct {
			AcquireWaitCount    map[string]int64 `bson:"acquireWaitCount"`
			TimeAcquiringMicros map[string]int64 `bson:"timeAcquiringMicros"`
		}
	}
	err := f.mongo.Client().Database("admin").RunCommand(ctx, stage("serverStatus", 1)).Decode(&status)
	if err != nil {
		return mongoWaits{}, err
	}
	c, ok := status.Locks["Collection"]
	if !ok {
		return mongoWaits{}, errors.New("missing MongoDB collection lock accounting")
	}
	var w mongoWaits
	for _, n := range c.AcquireWaitCount {
		w.Count += n
	}
	for _, n := range c.TimeAcquiringMicros {
		w.Micros += n
	}
	return w, nil
}

type impactBlock struct {
	Block     int              `json:"block"`
	WithMCP   bool             `json:"with_mcp"`
	ReadUS    []int64          `json:"app_read_us"`
	WriteUS   []int64          `json:"app_write_us"`
	MCPUS     []int64          `json:"mcp_us,omitempty"`
	Overlap   int              `json:"client_intervals_overlapped"`
	ElapsedUS int64            `json:"workload_us"`
	LateSlots int              `json:"overdue_at_previous_round_end"`
	MaxLagUS  int64            `json:"max_round_start_lag_us"`
	Temp      map[string]int64 `json:"database_temp_delta,omitempty"`
	SQL       *impactWaits     `json:"sql_app_locks,omitempty"`
	Mongo     *mongoWaits      `json:"mongo_collection_wait_delta,omitempty"`
	Container *impactContainer `json:"container_delta,omitempty"`
}

func (f *impactFixture) cohort(t *testing.T, block, appID int, container string) {
	t.Helper()
	ctx, cancel := impactContext(t)
	defer cancel()
	if err := f.writeTick(ctx, true); err != nil {
		t.Fatal(err)
	}
	withMCP := block == 2 || block == 3
	m := impactBlock{Block: block, WithMCP: withMCP}
	var before impactContainer
	if container != "" {
		before = containerCounters(t, container)
	}
	var startWait mongoWaits
	var tempBefore map[string]int64
	if f.sql != nil {
		tempBefore = f.tempCounters(t, ctx)
	}
	if f.mongo != nil {
		var err error
		startWait, err = f.mongoWaits(ctx)
		if err != nil {
			t.Fatal(err)
		}
	}
	// Always join the observer before its connection is reused, including
	// when a failed application assertion terminates the subtest early.
	var joinSQL func() (impactWaits, error)
	if f.sql != nil {
		joinSQL = sync.OnceValues(f.watchSQL(ctx, appID))
		defer func() { _, _ = joinSQL() }()
	}
	queries := f.queries()
	begin := time.Now()
	for i := 0; i < 20; i++ {
		due := begin.Add(time.Duration(i) * 15 * time.Millisecond)
		if i > 0 && time.Now().After(due) {
			m.LateSlots++
		}
		time.Sleep(time.Until(due))
		m.MaxLagUS = max(m.MaxLagUS, time.Since(due).Microseconds())
		q := queries[i%len(queries)]
		var pending <-chan impactReply
		if withMCP {
			pending = f.startRead(ctx, q)
		}
		start := time.Now()
		if err := f.writeTick(ctx, false); err != nil {
			t.Fatal(err)
		}
		written := time.Now()
		n, err := f.readTick(ctx)
		read := time.Now()
		if err != nil || n != i+1 {
			t.Fatalf("application readback %d: got %d (%v)", i+1, n, err)
		}
		m.WriteUS = append(m.WriteUS, written.Sub(start).Microseconds())
		m.ReadUS = append(m.ReadUS, read.Sub(written).Microseconds())
		if pending != nil {
			r := <-pending
			result := f.client.checkResult(t, f.target.Name, q.tool, "ok", r.result, r.err)
			checkJSON(t, result[q.field], q.want)
			m.MCPUS = append(m.MCPUS, r.end.Sub(r.start).Microseconds())
			if start.Before(r.end) && r.start.Before(read) {
				m.Overlap++
			}
		}
	}
	m.ElapsedUS = time.Since(begin).Microseconds()
	if withMCP && m.Overlap == 0 {
		t.Fatal("no overlapping client operations")
	}
	if joinSQL != nil {
		w, err := joinSQL()
		if err != nil || w.Samples == 0 {
			t.Fatal("SQL lock sampling", w, err)
		}
		m.SQL = &w
		m.Temp = f.tempCounters(t, ctx)
		for k, initial := range tempBefore {
			m.Temp[k] -= initial
		}
	}
	if f.mongo != nil {
		last, err := f.mongoWaits(ctx)
		if err != nil {
			t.Fatal(err)
		}
		m.Mongo = &mongoWaits{last.Count - startWait.Count, last.Micros - startWait.Micros}
	}
	if container != "" {
		after := containerCounters(t, container)
		m.Container = &impactContainer{after.CPU - before.CPU, after.Read - before.Read, after.Write - before.Write}
	}
	impactLog(t, f.target.Engine, "cohort", m)
}

func TestDemoApplicationImpact(t *testing.T) {
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	project, err := fixture.Project(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range demoCatalog(t).Targets {
		t.Run(target.Engine, func(t *testing.T) {
			f := newImpactFixture(t, target, root)
			for _, q := range f.queries() {
				f.checkedRead(t, q)
			}
			if err := f.writeTick(t.Context(), true); err != nil {
				t.Fatal(err)
			}
			if n, err := f.readTick(t.Context()); err != nil || n != 0 {
				t.Fatal("application warmup", n, err)
			}
			appID := 0
			if f.sql != nil {
				appID = f.sqlSessionID(t, t.Context(), f.app.db)
			}
			container := ""
			if os.Getenv("MLP_IMPACT_CGROUP") == "1" {
				engine := target.Engine
				if engine == "mongodb" {
					engine = "mongo"
				}
				container = fmt.Sprintf("%s-%s-1", project, engine)
			}
			for block := 1; block <= 4; block++ {
				f.cohort(t, block, appID, container)
			}
			if f.sql != nil {
				f.sqlEvidence(t, appID)
			} else {
				f.mongoEvidence(t)
			}
			f.checkedRead(t, f.queries()[0])
			f.client.checkAudit(t)
		})
	}
}
