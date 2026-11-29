package dbmcp

import (
	"errors"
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
