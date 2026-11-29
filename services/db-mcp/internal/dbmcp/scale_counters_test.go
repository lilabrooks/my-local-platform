//go:build integration && unix

package dbmcp

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

type scaleMongoStatus struct {
	Version    string
	WiredTiger struct {
		Cache struct {
			Maximum int64 `bson:"maximum bytes configured"`
			Read    int64 `bson:"pages read into cache"`
		}
	}
	Locks struct {
		Collection struct {
			AcquireWaitCount    map[string]int64
			TimeAcquiringMicros map[string]int64
		}
	}
}

func (f *scaleFixture) mongoStatus(t *testing.T) scaleMongoStatus {
	t.Helper()
	var s scaleMongoStatus
	if err := f.mongo.Client().Database("admin").RunCommand(t.Context(), stage("serverStatus", 1)).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// These per-container and database/server counters bracket every block. Their
// deltas include health checks and background work. Native units differ by engine.
func (f *scaleFixture) counters(t *testing.T) map[string]int64 {
	t.Helper()
	c := map[string]int64{"container_block_read_bytes": 0, "container_block_write_bytes": 0}
	data, err := exec.CommandContext(t.Context(), "docker", "exec", f.container, "cat", "/sys/fs/cgroup/cpu.stat", "/sys/fs/cgroup/io.stat").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		for _, token := range strings.Fields(line) {
			k, v, ok := strings.Cut(token, "=")
			if !ok || (k != "rbytes" && k != "wbytes") {
				continue
			}
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			if k == "rbytes" {
				c["container_block_read_bytes"] += n
			} else {
				c["container_block_write_bytes"] += n
			}
		}
		if value, ok := strings.CutPrefix(line, "usage_usec "); ok {
			cpu, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			c["container_cpu_us"] = cpu
		}
	}
	if _, ok := c["container_cpu_us"]; !ok {
		t.Fatal("need cgroup v2 CPU counters")
	}
	ctx := t.Context()
	switch f.target.Engine {
	case "postgres":
		var read, hit, temp, deadlocks int64
		if err := f.sql.QueryRowContext(ctx, "SELECT blks_read,blks_hit,temp_bytes,deadlocks FROM pg_stat_database WHERE datname=current_database()").Scan(&read, &hit, &temp, &deadlocks); err != nil {
			t.Fatal(err)
		}
		c["database_blocks_read"], c["database_buffer_hits"], c["database_temp_bytes"], c["database_deadlocks"] = read, hit, temp, deadlocks
	case "mysql":
		rows, err := f.sql.QueryContext(ctx, "SHOW GLOBAL STATUS WHERE Variable_name IN ('Innodb_buffer_pool_reads','Innodb_row_lock_waits','Created_tmp_disk_tables')")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		found := 0
		for rows.Next() {
			var k string
			var n int64
			if err := rows.Scan(&k, &n); err != nil {
				t.Fatal(err)
			}
			c[strings.ToLower(k)] = n
			found++
		}
		if err := rows.Err(); err != nil || found != 3 {
			t.Fatal("incomplete MySQL counters", err)
		}
	case "mongodb":
		s := f.mongoStatus(t)
		c["wt_pages_read_into_cache"] = s.WiredTiger.Cache.Read
		c["collection_lock_waits"], c["collection_lock_wait_us"] = 0, 0
		for _, n := range s.Locks.Collection.AcquireWaitCount {
			c["collection_lock_waits"] += n
		}
		for _, n := range s.Locks.Collection.TimeAcquiringMicros {
			c["collection_lock_wait_us"] += n
		}
	}
	return c
}
