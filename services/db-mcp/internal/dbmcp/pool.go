package dbmcp

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

const (
	poolLifetime = 5 * time.Minute
	poolIdleTime = time.Minute
)

var errBusy = errors.New("database capacity is in use")

// One owner per stdio server or warm executor. Admission counts work until the
// driver finishes, including a MySQL read whose caller has already canceled.
type readPools struct {
	mu        sync.Mutex
	targets   map[string]*targetPool
	inFlight  chan struct{}
	perTarget int
	macKey    []byte
	closed    bool
	work      sync.WaitGroup
}

type targetPool struct {
	mu        sync.Mutex
	users     int
	current   *pooledTarget
	retiring  bool
	expiry    *time.Timer
	expiresAt time.Time
}

type pooledTarget struct {
	key           connectionKey
	data, control *sql.DB
	client        *mongo.Client
	preference    *readpref.ReadPref
}

// Catalog authorization is checked for every tool call. These fields determine
// where an authenticated physical connection may be reused.
type connectionKey struct {
	engine, host, database, user, tlsMode, authDB, replica, preference string
	port                                                               int
	credentialMAC, ca                                                  [sha256.Size]byte
}

func configuredPools() (*readPools, error) {
	limit, err := poolLimit("DB_MCP_MAX_IN_FLIGHT", 8)
	if err != nil {
		return nil, err
	}
	size, err := poolLimit("DB_MCP_POOL_SIZE", min(limit, 4))
	if err != nil {
		return nil, err
	}
	if size > limit {
		return nil, errors.New("DB_MCP_POOL_SIZE exceeds DB_MCP_MAX_IN_FLIGHT")
	}
	return newReadPools(limit, size), nil
}

func poolLimit(name string, fallback int) (int, error) {
	s, ok := os.LookupEnv(name)
	if !ok {
		return fallback, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 32 {
		return 0, fmt.Errorf("%s must be between 1 and 32", name)
	}
	return n, nil
}

func newReadPools(limit, size int) *readPools {
	return &readPools{
		targets:   make(map[string]*targetPool),
		inFlight:  make(chan struct{}, limit),
		perTarget: size,
		macKey:    []byte(rand.Text()),
	}
}

// Capture the exact credential and trust material used to create the drivers.
// An unreadable file cannot authorize use of a previously authenticated pool.
func poolSettings(t *Target, macKey []byte) (Target, connectionKey, error) {
	cfg := *t
	password, err := t.password()
	if err != nil || password == "" {
		return cfg, connectionKey{}, errors.New("reader credential unavailable")
	}
	cfg.passwordValue = password
	if t.CAFile != "" && t.TLS != "local" {
		cfg.caPEM, err = os.ReadFile(t.CAFile)
		if err != nil {
			return cfg, connectionKey{}, err
		}
	}
	// Rotation needs equality only within this pool owner. Its random key keeps
	// the fingerprint from serving as a portable verifier for the password.
	mac := hmac.New(sha256.New, macKey)
	_, _ = mac.Write([]byte(password))
	key := connectionKey{engine: t.Engine, host: t.Host, database: t.Database, user: t.Username, tlsMode: t.TLS,
		authDB: t.AuthDatabase, replica: t.ReplicaSet, preference: t.ReadPreference, port: t.Port,
		credentialMAC: [sha256.Size]byte(mac.Sum(nil)), ca: sha256.Sum256(cfg.caPEM)}
	return cfg, key, nil
}

func openTarget(t *Target, key connectionKey, size int) (*pooledTarget, error) {
	h := &pooledTarget{key: key}
	if t.Engine == "mongodb" {
		opts, err := mongoOptions(t)
		if err != nil {
			return nil, err
		}
		h.preference = opts.ReadPreference
		h.client, err = mongo.Connect(opts.SetAppName("meter-mcp").SetMaxPoolSize(uint64(size)).SetMaxConnIdleTime(poolIdleTime))
		return h, err
	}
	var err error
	h.data, err = openSQL(t, "data")
	if err != nil {
		return nil, err
	}
	h.data.SetMaxOpenConns(size)
	h.data.SetMaxIdleConns(size)
	h.data.SetConnMaxIdleTime(poolIdleTime)
	h.data.SetConnMaxLifetime(poolLifetime)
	if t.Engine == "mysql" {
		h.control, err = openSQL(t, "cancel")
		if err != nil {
			h.close()
			return nil, err
		}
		h.control.SetMaxOpenConns(1)
		h.control.SetMaxIdleConns(0)
	}
	return h, nil
}

func (h *pooledTarget) close() {
	if h.data != nil {
		_ = h.data.Close()
	}
	if h.control != nil {
		_ = h.control.Close()
	}
	if h.client != nil {
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = h.client.Disconnect(ctx)
	}
}

func (p *targetPool) retireLocked() {
	p.retiring = true
	if p.users == 0 && p.current != nil {
		p.expiry.Stop()
		p.current.close()
		p.current = nil
	}
}

func (p *targetPool) take(t *Target, size int, macKey []byte) (*pooledTarget, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.users >= size {
		return nil, errBusy
	}
	cfg, key, err := poolSettings(t, macKey)
	if err != nil {
		p.retireLocked()
		return nil, err
	}
	if p.current != nil && (p.retiring || p.current.key != key || !time.Now().Before(p.expiresAt)) {
		p.retireLocked()
		if p.current != nil {
			return nil, errBusy
		}
	}
	if p.current == nil {
		h, err := openTarget(&cfg, key, size)
		if err != nil {
			return nil, err
		}
		p.current, p.retiring = h, false
		p.expiresAt = time.Now().Add(poolLifetime)
		p.expiry = time.AfterFunc(poolLifetime, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.current == h {
				p.retireLocked()
			}
		})
	}
	p.users++
	return p.current, nil
}

func (p *readPools) acquire(t *Target, record *auditRecord) (*pooledTarget, func(), error) {
	record.DBAdmitted = new(bool)
	select {
	case p.inFlight <- struct{}{}:
	default:
		return nil, nil, errBusy
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		<-p.inFlight
		return nil, nil, errors.New("database service stopped")
	}
	p.work.Add(1)
	slot := p.targets[t.Name]
	if slot == nil {
		slot = &targetPool{}
		p.targets[t.Name] = slot
	}
	p.mu.Unlock()
	release := func() { <-p.inFlight; p.work.Done() }
	h, err := slot.take(t, p.perTarget, p.macKey)
	if err != nil {
		release()
		return nil, nil, err
	}
	*record.DBAdmitted = true
	return h, func() {
		slot.mu.Lock()
		slot.users--
		if slot.retiring {
			slot.retireLocked()
		}
		slot.mu.Unlock()
		release()
	}, nil
}

func (p *readPools) close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.work.Wait()
	for _, slot := range p.targets {
		slot.mu.Lock()
		slot.retireLocked()
		slot.mu.Unlock()
	}
}
