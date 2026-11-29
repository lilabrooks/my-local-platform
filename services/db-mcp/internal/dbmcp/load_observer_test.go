//go:build integration

package dbmcp

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type baselineObserver struct {
	engine string
	reader string
	db     *sql.DB
	mongo  *mongo.Client
}

func baselineUser(t *testing.T) string {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	return u.Username
}

func newBaselineObserver(t *testing.T, ctx context.Context, target *Target) *baselineObserver {
	t.Helper()
	o := &baselineObserver{engine: target.Engine, reader: target.Username}
	owner := *target
	if owner.Engine == "mongodb" {
		owner.Username, owner.AuthDatabase = "fixture_admin", "admin"
		owner.PasswordFile = filepath.Join(filepath.Dir(owner.PasswordFile), "mg-owner")
		opts, err := mongoOptions(&owner)
		if err != nil {
			t.Fatal(err)
		}
		o.mongo, err = mongo.Connect(opts.SetMaxPoolSize(1))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = o.mongo.Disconnect(context.Background()) })
	} else {
		owner.Username = "postgres"
		file := "pg-owner"
		if owner.Engine == "mysql" {
			owner.Username, file = "root", "my-owner"
		}
		owner.PasswordFile = filepath.Join(filepath.Dir(owner.PasswordFile), file)
		var err error
		o.db, err = openSQL(&owner, "baseline-observer")
		if err != nil {
			t.Fatal(err)
		}
		o.db.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = o.db.Close() })
	}
	if _, err := o.count(ctx, false); err != nil {
		t.Fatal(err)
	}
	return o
}

func (o *baselineObserver) count(ctx context.Context, active bool) (int, error) {
	if o.engine == "mongodb" {
		admin := o.mongo.Database("admin")
		if !active {
			var s struct{ Connections struct{ Current int } }
			err := admin.RunCommand(ctx, bson.D{{Key: "serverStatus", Value: 1}, {Key: "metrics", Value: 0}}).Decode(&s)
			return s.Connections.Current, err
		}
		cursor, err := admin.Aggregate(ctx, mongo.Pipeline{
			{{Key: "$currentOp", Value: bson.D{{Key: "allUsers", Value: true}}}},
			{{Key: "$match", Value: bson.D{{Key: "active", Value: true}, {Key: "command.$db", Value: "meter_demo"}, {Key: "command.aggregate", Value: "readings"}}}},
			{{Key: "$count", Value: "total"}},
		})
		if err != nil {
			return 0, err
		}
		defer func() { _ = cursor.Close(ctx) }()
		var docs []struct{ Total int }
		if err := cursor.All(ctx, &docs); err != nil {
			return 0, err
		}
		if len(docs) == 0 {
			return 0, nil
		}
		return docs[0].Total, nil
	}
	query := "SELECT count(*) FROM pg_stat_activity WHERE usename=$1"
	if o.engine == "mysql" {
		query = "SELECT count(*) FROM information_schema.processlist WHERE user=?"
		if active {
			query += " AND command='Query'"
		}
	} else if active {
		query += " AND state='active'"
	}
	var n int
	err := o.db.QueryRowContext(ctx, query, o.reader).Scan(&n)
	return n, err
}

type nativeSamples struct {
	Start   int   `json:"start"`
	Peak    *int  `json:"in_workload_sampled_peak"`
	Samples int   `json:"in_workload_samples"`
	Opened  int64 `json:"native_connection_counter_delta"`
}

func (o *baselineObserver) opened(ctx context.Context) (int64, error) {
	var count int64
	switch o.engine {
	case "postgres":
		err := o.db.QueryRowContext(ctx, "SELECT sessions FROM pg_stat_database WHERE datname='meter_demo'").Scan(&count)
		return count, err
	case "mysql":
		var name string
		err := o.db.QueryRowContext(ctx, "SHOW GLOBAL STATUS LIKE 'Connections'").Scan(&name, &count)
		return count, err
	default:
		var reply struct {
			Connections struct {
				TotalCreated int64 `bson:"totalCreated"`
			}
		}
		err := o.mongo.Database("admin").RunCommand(ctx, bson.D{{Key: "serverStatus", Value: 1}, {Key: "metrics", Value: 0}}).Decode(&reply)
		return reply.Connections.TotalCreated, err
	}
}

func (o *baselineObserver) sample(ctx context.Context, begin <-chan struct{}) func(time.Time) (nativeSamples, error) {
	var s nativeSamples
	initial, err := o.opened(ctx)
	if err == nil {
		s.Start, err = o.count(ctx, false)
	}
	type sample struct {
		at          time.Time
		connections int
	}
	var samples []sample
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		<-begin
		timer := time.NewTimer(2 * time.Millisecond)
		defer timer.Stop()
		for err == nil {
			select {
			case <-ctx.Done():
				err = ctx.Err()
				return
			case <-stop:
				return
			case <-timer.C:
				var n int
				n, err = o.count(ctx, false)
				samples = append(samples, sample{time.Now(), n})
				interval := 20 * time.Millisecond
				if len(samples) == 1 {
					interval = 5 * time.Millisecond
				}
				timer.Reset(interval)
			}
		}
	}()
	return func(finished time.Time) (nativeSamples, error) {
		close(stop)
		<-done
		if err != nil {
			return s, err
		}
		peak := 0
		for _, v := range samples {
			if v.at.After(finished) {
				break
			}
			peak = max(peak, v.connections)
			s.Samples++
		}
		if s.Samples > 0 {
			s.Peak = &peak
		}
		last, err := o.opened(ctx)
		s.Opened = last - initial
		return s, err
	}
}

// Use a native per-role quota on the disposable PostgreSQL fixture only.
// One idle synthetic login holds its single slot. All other cohorts use the default.
func (o *baselineObserver) holdQuota(t *testing.T, ctx context.Context, target *Target) func() {
	t.Helper()
	if target.Username != "meter_quota_reader" {
		t.Fatal("expected the dedicated disposable quota reader")
	}
	var original int
	if err := o.db.QueryRowContext(ctx, "SELECT rolconnlimit FROM pg_roles WHERE rolname='meter_quota_reader'").Scan(&original); err != nil || original != -1 {
		t.Fatalf("expected default fixture quota, got %d (%v)", original, err)
	}
	if _, err := o.db.ExecContext(ctx, "ALTER ROLE meter_quota_reader CONNECTION LIMIT 1"); err != nil {
		t.Fatal(err)
	}
	var reader *sql.DB
	var conn *sql.Conn
	restore := sync.OnceFunc(func() {
		if conn != nil {
			_ = conn.Close()
		}
		if reader != nil {
			_ = reader.Close()
		}
		c, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, err := o.db.ExecContext(c, "ALTER ROLE meter_quota_reader CONNECTION LIMIT -1"); err != nil {
			t.Errorf("restore fixture role: %v", err)
		}
	})
	t.Cleanup(restore)
	var err error
	reader, err = openSQL(target, "quota-holder")
	if err != nil {
		t.Fatal(err)
	}
	conn, err = reader.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	another, err := reader.Conn(ctx)
	if another != nil {
		_ = another.Close()
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "53300" {
		t.Fatal("fixture did not confirm the native connection limit")
	}
	return restore
}

type cancelObservation struct {
	Client     string    `json:"client_outcome"`
	ReturnMS   float64   `json:"call_elapsed_ms"`
	TimerFired bool      `json:"cancel_timer_fired"`
	Active     []int     `json:"sampled_active_after_client_return"`
	SampleMS   []float64 `json:"actual_sample_ms_after_client_return"`
	Audit      string    `json:"audit_outcome,omitempty"`
	MatchedID  bool      `json:"returned_id_matched"`
}

func measureCancellation(t *testing.T, ctx context.Context, binary, catalog string, target *Target, o *baselineObserver) cancelObservation {
	t.Helper()
	cmd := exec.CommandContext(ctx, binary, "--catalog", catalog)
	c := &baselineClient{connectTestClient(t, cmd), cmd}
	call, cancel := context.WithCancel(ctx)
	timer := time.AfterFunc(5*time.Millisecond, cancel)
	r := fixtureCount(call, c, target)
	returned := time.Now()
	fired := !timer.Stop()
	cancel()
	out := cancelObservation{Client: r.code, ReturnMS: milliseconds(r.latency), TimerFired: fired}
	if errors.Is(r.err, context.Canceled) {
		out.Client = "sdk_canceled"
	} else if r.err != nil {
		t.Fatal(r.err)
	}
	for _, delay := range []time.Duration{0, 100 * time.Millisecond, time.Second} {
		time.Sleep(time.Until(returned.Add(delay)))
		n, err := o.count(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		out.Active = append(out.Active, n)
		out.SampleMS = append(out.SampleMS, milliseconds(time.Since(returned)))
	}
	if err := c.session.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(c.logs.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var a auditRecord
		if err := json.Unmarshal(lines.Bytes(), &a); err != nil {
			t.Fatal(err)
		}
		if out.Audit != "" || a.Target != target.Name || a.Caller != baselineUser(t) || a.ID == "" {
			t.Fatal("unexpected isolated cancellation audit")
		}
		out.Audit = a.Outcome
		out.MatchedID = r.id != "" && a.ID == r.id
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	if r.id != "" && (!out.MatchedID || out.Audit != r.code) {
		t.Fatal("unmatched cancellation reply")
	}
	return out
}
