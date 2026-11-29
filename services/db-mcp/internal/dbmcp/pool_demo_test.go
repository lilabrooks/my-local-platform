//go:build integration && unix

package dbmcp

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"
)

func mysqlOwner(t *testing.T, target *Target) *sql.DB {
	t.Helper()
	owner := *target
	owner.Username, owner.PasswordFile = "root", filepath.Join(filepath.Dir(target.PasswordFile), "my-owner")
	db, err := openSQL(&owner, "fixture-owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// Hold the synthetic base table on a separate owner connection. The measured
// request is an ordinary permitted COUNT through the unchanged reader view.
func holdFixtureTable(t *testing.T, owner *sql.DB) func() {
	t.Helper()
	lock, err := owner.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = lock.ExecContext(t.Context(), "LOCK TABLES meter_events WRITE"); err != nil {
		_ = lock.Close()
		t.Fatal(err)
	}
	unlock := func() {
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if _, err := lock.ExecContext(ctx, "UNLOCK TABLES"); err != nil {
			t.Error(err)
		}
		_ = lock.Close()
	}
	release := sync.OnceFunc(unlock)
	t.Cleanup(release)
	return release
}

var observedMySQLTag = regexp.MustCompile(`^/\*meter-mcp/([A-Za-z0-9_-]+)\*/ `)

func waitMySQLReads(t *testing.T, db *sql.DB, user string, want int, limit time.Duration) map[string]uint64 {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), limit)
	defer stop()
	for {
		rows, err := db.QueryContext(ctx, "SELECT id,info FROM information_schema.processlist WHERE user=? AND info LIKE '/*meter-mcp/%'", user)
		if err != nil {
			t.Fatal("observe tagged fixture statements", err)
		}
		seen := make(map[string]uint64)
		for rows.Next() {
			var id uint64
			var query string
			if err = rows.Scan(&id, &query); err != nil {
				t.Fatal(err)
			}
			tag := observedMySQLTag.FindStringSubmatch(query)
			if len(tag) != 2 {
				t.Fatal("missing internal request tag")
			}
			seen[tag[1]] = id
		}
		if err = rows.Err(); err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()
		if len(seen) == want {
			return seen
		}
		select {
		case <-ctx.Done():
			t.Fatalf("wanted %d active reads, last saw %d", want, len(seen))
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func startCount(ctx context.Context, client *baselineClient, target *Target) <-chan baselineReply {
	done := make(chan baselineReply, 1)
	go func() { done <- fixtureCount(ctx, client, target) }()
	return done
}

func TestDemoMySQLStdioCancellation(t *testing.T) {
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	target := demoCatalog(t).byName["demo-mysql"]
	owner := mysqlOwner(t, target)
	cmd := exec.Command(filepath.Join(root, "bin", "mlp-db-mcp"), "--catalog", filepath.Join(root, "services/db-mcp/demo.toml"))
	cmd.Env = append(os.Environ(), "DB_MCP_MAX_IN_FLIGHT=3", "DB_MCP_POOL_SIZE=3")
	client := &baselineClient{connectTestClient(t, cmd), cmd}
	unlock := holdFixtureTable(t, owner)
	canceled, stop := context.WithCancel(t.Context())
	defer stop()
	first := startCount(canceled, client, target)
	second := startCount(canceled, client, target)
	canceledIDs := waitMySQLReads(t, owner, target.Username, 2, 3*time.Second)
	peer := startCount(t.Context(), client, target)
	all := waitMySQLReads(t, owner, target.Username, 3, 3*time.Second)
	overflow := fixtureCount(t.Context(), client, target)
	if overflow.err != nil || overflow.code != "busy" || !overflow.isError || overflow.latency > time.Second {
		t.Fatal("overflow", overflow)
	}
	start := time.Now()
	stop()
	for _, done := range []<-chan baselineReply{first, second} {
		select {
		case reply := <-done:
			if !errors.Is(reply.err, context.Canceled) {
				t.Fatal("expected SDK cancellation", reply.err)
			}
		case <-time.After(time.Second):
			t.Fatal("canceled SDK request remained pending")
		}
	}
	returned := time.Now()
	remaining := waitMySQLReads(t, owner, target.Username, 1, time.Second)
	postReturn := time.Since(returned)
	for id, conn := range remaining {
		if canceledIDs[id] != 0 || all[id] != conn {
			t.Fatal("cancellation reached the wrong request")
		}
	}
	unlock()
	result := <-peer
	if result.err != nil || result.code != "ok" || remaining[result.id] == 0 {
		t.Fatal("peer did not return the expected count", result.err, result.code)
	}
	t.Logf("two observed active stdio reads canceled: client return %s, both gone by %s after return (10 ms polling); peer returned 32", returned.Sub(start).Round(time.Microsecond), postReturn.Round(time.Microsecond))

	// A distinct client deadline must send the same cancellation notification.
	unlock = holdFixtureTable(t, owner)
	deadline, stopDeadline := context.WithTimeout(t.Context(), time.Second)
	defer stopDeadline()
	expiring := startCount(deadline, client, target)
	deadlineIDs := waitMySQLReads(t, owner, target.Username, 1, 750*time.Millisecond)
	r := <-expiring
	if !errors.Is(r.err, context.DeadlineExceeded) {
		t.Fatal("expected SDK deadline", r.err)
	}
	returned = time.Now()
	waitMySQLReads(t, owner, target.Username, 0, time.Second)
	t.Logf("deadline on an observed read: server gone by %s after SDK return", time.Since(returned).Round(time.Microsecond))
	unlock()
	recovery := fixtureCount(t.Context(), client, target)
	if recovery.code != "ok" || recovery.err != nil {
		t.Fatal("recovery", recovery.err, recovery.code)
	}
	if err := client.session.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(client.logs.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	events := map[string]auditRecord{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var a auditRecord
		if err := json.Unmarshal(scanner.Bytes(), &a); err != nil {
			t.Fatal(err)
		}
		if _, exists := events[a.ID]; exists {
			t.Fatal("duplicate audit ID")
		}
		events[a.ID] = a
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(events) != 6 {
		t.Fatal("unexpected audit receipt count", len(events))
	}
	for id := range canceledIDs {
		if events[id].Outcome != "canceled" {
			t.Fatal("unmatched canceled statement", events[id].Outcome)
		}
	}
	for id := range deadlineIDs {
		if !slices.Contains([]string{"timeout", "canceled"}, events[id].Outcome) {
			t.Fatal("unmatched deadline", events[id].Outcome)
		}
	}
	if events[result.id].Outcome != "ok" || events[recovery.id].Outcome != "ok" || events[overflow.id].Outcome != "busy" || events[overflow.id].DBAdmitted == nil || *events[overflow.id].DBAdmitted {
		t.Fatal("unexpected normal or overflow receipts")
	}
}

func TestDemoMySQLCancellationSlot(t *testing.T) {
	t.Run("normal_interrupt", func(t *testing.T) { checkMySQLCancellationSlot(t, false) })
	t.Run("occupied_control", func(t *testing.T) { checkMySQLCancellationSlot(t, true) })
}

func checkMySQLCancellationSlot(t *testing.T, occupyControl bool) {
	t.Helper()
	target := demoCatalog(t).byName["demo-mysql"]
	owner := mysqlOwner(t, target)
	p := newReadPools(1, 1)
	t.Cleanup(p.close)
	if occupyControl {
		h, release, err := p.acquire(target, &auditRecord{})
		if err != nil {
			t.Fatal(err)
		}
		blocked, err := h.control.Conn(t.Context())
		release()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = blocked.Close() }()
	}
	unlock := holdFixtureTable(t, owner)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	stmt := statement{text: "SELECT COUNT(*) FROM readings WHERE state=?", args: []any{"ready"}}
	id := fixtureRequestID(t.Name())
	go func() {
		_, err := p.readSQL(ctx, target, &auditRecord{ID: id}, stmt, false)
		ended <- err
	}()
	active := waitMySQLReads(t, owner, target.Username, 1, 3*time.Second)
	if active[id] == 0 {
		t.Fatal("expected the tagged read on the fixture server")
	}
	peer := &auditRecord{ID: fixtureRequestID("overlap")}
	if _, err := p.readSQL(t.Context(), target, peer, stmt, false); !errors.Is(err, errBusy) {
		t.Fatal("active read did not hold the only slot", err)
	}
	begin := time.Now()
	stop()
	limit := time.Second
	if occupyControl {
		time.Sleep(time.Second)
		waitMySQLReads(t, owner, target.Username, 1, 500*time.Millisecond)
		if _, err := p.readSQL(t.Context(), target, peer, stmt, false); !errors.Is(err, errBusy) {
			t.Fatal("residual server work lost its slot", err)
		}
		limit = queryTimeout + 2*time.Second
	}
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(limit):
		t.Fatal("canceled read remained admitted past its deadline")
	}
	waitMySQLReads(t, owner, target.Username, 0, time.Second)
	t.Logf("one-slot read finished after cancellation in %s", time.Since(begin).Round(time.Millisecond))
	unlock()
	recovery, finish := context.WithTimeout(t.Context(), time.Second)
	defer finish()
	out, err := p.readSQL(recovery, target, &auditRecord{ID: fixtureRequestID("ordinary-recovery")}, stmt, false)
	if err != nil {
		t.Fatal(err)
	}
	checkJSON(t, out["rows"], "[[32]]")
}
