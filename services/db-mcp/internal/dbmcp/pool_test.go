package dbmcp

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestReadPoolsAdmissionRotationAndShutdown(t *testing.T) {
	p := newReadPools(2, 2)
	target := *demoCatalog(t).byName["demo-postgres"]
	target.passwordValue = "fixture-initial"
	first, one, err := p.acquire(&target, &auditRecord{})
	if err != nil {
		t.Fatal(err)
	}
	other := target
	other.Name = "second-target"
	_, two, err := p.acquire(&other, &auditRecord{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.acquire(&target, &auditRecord{}); !errors.Is(err, errBusy) {
		t.Fatal("two targets exceeded global limit")
	}
	two()
	target.passwordValue = "fixture-replacement"
	if _, _, err := p.acquire(&target, &auditRecord{}); !errors.Is(err, errBusy) {
		t.Fatal("rotation opened an overlapping pool")
	}
	one()
	fresh, finish, err := p.acquire(&target, &auditRecord{})
	if err != nil || first == fresh {
		t.Fatal("pool failed to rotate", err)
	}
	closed := make(chan struct{})
	go func() { p.close(); close(closed) }()
	// Wait for admission to close while keeping one existing lease.
	deadline := time.Now().Add(time.Second)
	for {
		p.mu.Lock()
		stopped := p.closed
		p.mu.Unlock()
		if stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("shutdown did not start")
		}
		time.Sleep(time.Millisecond)
	}
	if _, _, err := p.acquire(&other, &auditRecord{}); err == nil {
		t.Fatal("shutdown admitted work")
	}
	select {
	case <-closed:
		t.Fatal("shutdown returned with live work")
	default:
	}
	finish()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not drain")
	}
}

func TestReadPoolExpiryDrainsBeforeReplacement(t *testing.T) {
	p := newReadPools(2, 2)
	defer p.close()
	target := *demoCatalog(t).byName["demo-postgres"]
	target.passwordValue = "fixture-initial"
	first, release, err := p.acquire(&target, &auditRecord{})
	if err != nil {
		t.Fatal(err)
	}
	finish := sync.OnceFunc(release)
	defer finish()
	slot := p.targets[target.Name]
	slot.mu.Lock()
	slot.expiresAt = time.Now().Add(-time.Second)
	slot.mu.Unlock()

	peer := &auditRecord{}
	_, releasePeer, err := p.acquire(&target, peer)
	if err == nil {
		releasePeer()
		t.Fatal("opened a second generation while the expired pool was active")
	}
	if !errors.Is(err, errBusy) || peer.DBAdmitted == nil || *peer.DBAdmitted {
		t.Fatalf("expiry should refuse admission with busy, got %v", err)
	}
	finish()
	record := &auditRecord{}
	fresh, releaseFresh, err := p.acquire(&target, record)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFresh()
	if fresh == first || record.DBAdmitted == nil || !*record.DBAdmitted {
		t.Fatal("expected admission to a new pool after the last reader finished")
	}
}

func TestMySQLStatementTag(t *testing.T) {
	const id = "000000000000000ffe0123456789abcd"
	tag, err := mysqlStatementTag(id)
	if err != nil || tag != "/*meter-mcp/"+id+"*/ " {
		t.Fatal("request ID did not round-trip", tag, err)
	}
	for _, s := range []string{"", id[:31], id + "0", "g" + id[1:], id[:31] + "-"} {
		if _, err := mysqlStatementTag(s); err == nil {
			t.Fatal("accepted a malformed request ID", s)
		}
	}
}

func TestPoolCredentialFingerprintScope(t *testing.T) {
	target := *demoCatalog(t).byName["demo-postgres"]
	target.passwordValue = "fixture-initial"
	first, other := newReadPools(1, 1), newReadPools(1, 1)
	defer first.close()
	defer other.close()
	fingerprint := func(owner *readPools) connectionKey {
		_, key, err := poolSettings(&target, owner.macKey)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	initial := fingerprint(first)
	if initial != fingerprint(first) || initial.credentialMAC == fingerprint(other).credentialMAC {
		t.Fatal("credential fingerprint escaped its pool owner or was unstable")
	}
	target.passwordValue = "fixture-replacement"
	if initial.credentialMAC == fingerprint(first).credentialMAC {
		t.Fatal("credential replacement did not change the fingerprint")
	}
}

func TestReadPoolConfiguration(t *testing.T) {
	t.Setenv("DB_MCP_MAX_IN_FLIGHT", "2")
	t.Setenv("DB_MCP_POOL_SIZE", "1")
	p, err := configuredPools()
	if err != nil || cap(p.inFlight) != 2 || p.perTarget != 1 {
		t.Fatal("unexpected configured limits", err)
	}
	p.close()
	for _, s := range []string{"0", "3", "33", "bad"} {
		t.Setenv("DB_MCP_POOL_SIZE", s)
		if _, err := configuredPools(); err == nil {
			t.Fatal("accepted invalid pool size", s)
		}
	}
}
