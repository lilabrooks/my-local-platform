//go:build integration && unix

package dbmcp

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// Use a separate fixture account so the readiness probe retains its credential.
func fixtureMySQLPassword(t *testing.T, db *sql.DB, create bool) string {
	t.Helper()
	var buf [24]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatal(err)
	}
	pass := hex.EncodeToString(buf[:])
	verb := "ALTER"
	if create {
		verb = "CREATE"
	}
	if _, err := db.ExecContext(t.Context(), verb+" USER 'meter_pool_fixture'@'%' IDENTIFIED BY '"+pass+"' WITH MAX_USER_CONNECTIONS 1"); err != nil {
		t.Fatal("fixture account configuration failed")
	}
	return pass
}

func TestDemoMySQLPoolRotation(t *testing.T) {
	target := *demoCatalog(t).byName["demo-mysql"]
	db := mysqlOwner(t, &target)
	pass := fixtureMySQLPassword(t, db, true)
	defer func() {
		ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, err := db.ExecContext(ctx, "DROP USER 'meter_pool_fixture'@'%'"); err != nil {
			t.Error("remove fixture account", err)
		}
	}()
	if _, err := db.ExecContext(t.Context(), "GRANT SELECT ON meter_demo.readings TO 'meter_pool_fixture'@'%'"); err != nil {
		t.Fatal(err)
	}
	target.Username = "meter_pool_fixture"
	target.PasswordFile = filepath.Join(t.TempDir(), "password")
	write := func(password string) {
		t.Helper()
		if err := os.WriteFile(target.PasswordFile+".new", []byte(password), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(target.PasswordFile+".new", target.PasswordFile); err != nil {
			t.Fatal(err)
		}
	}
	write(pass)
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(root, "bin", "mlp-db-mcp"), "--catalog", writeFixtureCatalog(t, []*Target{&target}))
	cmd.Env = append(os.Environ(), "DB_MCP_MAX_IN_FLIGHT=2", "DB_MCP_POOL_SIZE=2")
	c := &baselineClient{connectTestClient(t, cmd), cmd}
	seen := map[string]observed{}
	observe := func(checkQuota bool) uint64 {
		t.Helper()
		unlock := holdFixtureTable(t, db)
		read := startCount(t.Context(), c, &target)
		native := waitMySQLReads(t, db, target.Username, 1, 3*time.Second)
		if checkQuota {
			control, err := openSQL(&target, "quota-check")
			if err != nil {
				t.Fatal(err)
			}
			err = control.PingContext(t.Context())
			_ = control.Close()
			var my *mysql.MySQLError
			if !errors.As(err, &my) || (my.Number != 1203 && my.Number != 1226) {
				t.Fatal("missing native per-user limit")
			}
			r := fixtureCount(t.Context(), c, &target)
			if r.err != nil || r.code != "busy" || !r.isError {
				t.Fatal("native quota reply", r.err, r.code)
			}
			seen[r.id] = observed{Operation: "run_sql", Target: target.Name, Outcome: r.code, Bytes: r.bytes}
			t.Logf("MySQL native per-user code %d, MCP busy with request ID", my.Number)
		}
		unlock()
		r := <-read
		if r.err != nil || r.code != "ok" || native[r.id] == 0 {
			t.Fatal("native statement did not match stdio read", r.err, r.code)
		}
		seen[r.id] = observed{Operation: "run_sql", Target: target.Name, Outcome: r.code, Bytes: r.bytes}
		return native[r.id]
	}
	first := observe(false)
	if second := observe(true); second != first {
		t.Fatal("successive request IDs did not share one native session")
	}
	newPass := fixtureMySQLPassword(t, db, false)
	write("unused-fixture-password")
	refused := fixtureCount(t.Context(), c, &target)
	if refused.err != nil || refused.code != "unavailable" || !refused.isError {
		t.Fatal("stale authenticated connection released data")
	}
	seen[refused.id] = observed{Operation: "run_sql", Target: target.Name, Outcome: refused.code, Bytes: refused.bytes}
	var old int
	if err := db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM information_schema.processlist WHERE id=?", first).Scan(&old); err != nil || old != 0 {
		t.Fatal("old reader session still present", err)
	}
	write(newPass)
	if fresh := observe(false); fresh == first {
		t.Fatal("new credential used retired session")
	}
	c.calls = seen
	for _, a := range c.checkAudit(t) {
		if a.DBAdmitted == nil || !*a.DBAdmitted {
			t.Fatal("expected driver admission for native attempt")
		}
	}
	t.Log("two request IDs shared a native MySQL session, invalid rotation retired it, replacement credential returned 32")
}

// Use the disposable server's existing owner session for restoration. A
// single reader login exercises native 1040 without a connection storm.
func TestDemoMySQLServerQuota(t *testing.T) {
	target := demoCatalog(t).byName["demo-mysql"]
	db := mysqlOwner(t, target)
	owner, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	var before int
	if err := owner.QueryRowContext(t.Context(), "SELECT @@GLOBAL.max_connections").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if before <= 1 {
		t.Fatal("fixture already has a global quota")
	}
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(root, "bin", "mlp-db-mcp"), "--catalog", filepath.Join(root, "services/db-mcp/demo.toml"))
	c := &baselineClient{connectTestClient(t, cmd), cmd}
	if _, err := owner.ExecContext(t.Context(), "SET GLOBAL max_connections=1"); err != nil {
		t.Fatal(err)
	}
	restore := sync.OnceFunc(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := owner.ExecContext(ctx, "SET GLOBAL max_connections="+strconv.Itoa(before)); err != nil {
			t.Error("restore fixture connection limit", err)
		}
	})
	defer restore()
	control, err := openSQL(target, "one-native-attempt")
	if err != nil {
		t.Fatal(err)
	}
	err = control.PingContext(t.Context())
	_ = control.Close()
	var my *mysql.MySQLError
	if !errors.As(err, &my) || my.Number != 1040 {
		t.Fatal("expected native global connection quota", err)
	}
	r := fixtureCount(t.Context(), c, target)
	if r.err != nil || r.code != "busy" || !r.isError {
		t.Fatal("unexpected global quota receipt", r.code, r.err)
	}
	restore()
	recovered := fixtureCount(t.Context(), c, target)
	if recovered.err != nil || recovered.code != "ok" {
		t.Fatal("ordinary read after quota release", recovered.err, recovered.code)
	}
	for _, reply := range []baselineReply{r, recovered} {
		c.calls[reply.id] = observed{Operation: "run_sql", Target: target.Name, Outcome: reply.code, Bytes: reply.bytes}
	}
	if a := c.checkAudit(t)[r.id]; a.DBAdmitted == nil || !*a.DBAdmitted {
		t.Fatal("missing admission before native 1040")
	}
	t.Log("native MySQL 1040 returned audited busy, restored server accepted the count of 32")
}

func TestDemoPostgresPoolAttribution(t *testing.T) {
	p := newReadPools(1, 1)
	defer p.close()
	target := demoCatalog(t).byName["demo-postgres"]
	query := statement{text: "SELECT pg_backend_pid(), current_setting('application_name'), current_setting('transaction_read_only'), current_setting('statement_timeout')"}
	var first any
	for _, id := range []string{"reuse-one", "reuse-two"} {
		result, err := p.readSQL(t.Context(), target, &auditRecord{ID: id}, query, false)
		if err != nil {
			t.Fatal(err)
		}
		row := result["rows"].([]any)[0].([]any)
		if row[1] != "meter-mcp/"+id || row[2] != "on" || row[3] != "15s" || (first != nil && first != row[0]) {
			t.Fatal("request attribution or transaction settings changed across reuse", row)
		}
		first = row[0]
	}
	t.Log("two PostgreSQL requests reused one backend PID with distinct transaction-local names, read-only mode and a 15 s statement timeout")
}
