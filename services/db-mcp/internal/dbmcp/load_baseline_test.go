//go:build integration

package dbmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Only the comparison script supplies a fresh loopback fixture and two compiled binaries.
type baselineClient struct {
	*stdioClient
	command *exec.Cmd
}

type baselineReply struct {
	started  time.Time
	client   int
	quiet    bool
	id, code string
	bytes    int
	latency  time.Duration
	err      error
}

func fixtureCount(ctx context.Context, client *baselineClient, target *Target) baselineReply {
	tool := "run_sql"
	args := document{"target": target.Name, "database": "meter_demo"}
	if target.Engine == "mongodb" {
		tool = "mongo_count"
		args["collection"], args["filter"] = "readings", document{"state": "ready"}
	} else {
		args["sql"], args["params"] = "SELECT COUNT(*) AS total FROM readings WHERE state = ?", []string{"ready"}
	}
	start := time.Now()
	response, err := client.session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	r := baselineReply{started: start, latency: time.Since(start), err: err}
	if err != nil {
		return r
	}
	if len(response.Content) != 1 {
		r.err = errors.New("expected one content item")
		return r
	}
	body, ok := response.Content[0].(*mcp.TextContent)
	if !ok {
		r.err = errors.New("expected text content")
		return r
	}
	var p struct {
		OK    *bool
		ID    string `json:"request_id"`
		Code  string
		Rows  [][]int
		Count *int
	}
	if err := json.Unmarshal([]byte(body.Text), &p); err != nil {
		r.err = err
		return r
	}
	if p.OK == nil || len(p.ID) != 32 {
		r.err = errors.New("missing outcome or request ID")
		return r
	}
	r.id, r.code, r.bytes = p.ID, p.Code, len(body.Text)
	if *p.OK {
		good := len(p.Rows) == 1 && len(p.Rows[0]) == 1 && p.Rows[0][0] == 32
		if target.Engine == "mongodb" {
			good = p.Count != nil && *p.Count == 32
		}
		if !good || response.IsError || p.Code != "" {
			r.err = errors.New("unexpected count or success envelope")
			return r
		}
		r.code = "ok"
	} else if p.Code == "" {
		r.err = errors.New("missing public error code")
	}
	// The old server used isError=false for public errors. Both revisions expose the code.
	return r
}

type baselineArrival struct {
	client int
	delay  time.Duration
	quiet  bool
}

func arrivals(name string) []baselineArrival {
	var jobs []baselineArrival
	switch name {
	case "burst":
		for range 8 {
			jobs = append(jobs, baselineArrival{})
		}
	case "sustained":
		for i := range 12 {
			jobs = append(jobs, baselineArrival{delay: time.Duration(i) * 100 * time.Millisecond})
		}
	case "shared":
		for i := range 12 {
			jobs = append(jobs, baselineArrival{client: i % 3})
		}
	case "retry", "native_quota":
		for range 4 {
			jobs = append(jobs, baselineArrival{})
		}
	}
	jobs = append(jobs, baselineArrival{client: 3, quiet: true})
	if name == "sustained" {
		for _, d := range []time.Duration{500 * time.Millisecond, time.Second} {
			jobs = append(jobs, baselineArrival{client: 3, quiet: true, delay: d})
		}
	}
	return jobs
}

type cohortResult struct {
	QuietOverlap int            `json:"quiet_calls_overlapping_another_client_attempt"`
	Name         string         `json:"cohort"`
	Logical      int            `json:"logical"`
	Offered      int            `json:"offered"`
	Replies      int            `json:"completed_replies"`
	Reads        int            `json:"confirmed_db_reads"`
	Refused      int            `json:"public_refused_or_busy"`
	Outcomes     map[string]int `json:"outcomes"`
	P50          *float64       `json:"success_p50_ms"`
	P95          *float64       `json:"success_p95_ms"`
	ErrorMaxMS   *float64       `json:"error_max_ms"`
	Quiet        map[string]int `json:"quiet_outcomes"`
	QuietP95     *float64       `json:"quiet_success_p95_ms"`
	RecoveryMS   float64        `json:"recovery_ms"`
	RecoveryCode string         `json:"recovery_outcome"`
	Connections  nativeSamples  `json:"connections"`
	AuditBytes   int64          `json:"audit_bytes"`
}

func milliseconds(d time.Duration) float64 { return math.Round(float64(d)/1000) / 1000 }

func percentile(d []time.Duration, p float64) *float64 {
	if len(d) == 0 {
		return nil
	}
	slices.Sort(d)
	value := milliseconds(d[int(math.Ceil(float64(len(d))*p))-1])
	return &value
}

func trackReply(t *testing.T, clients []*baselineClient, target *Target, r baselineReply) {
	t.Helper()
	if r.err != nil {
		t.Fatalf("%s tool call: %v", target.Name, r.err)
	}
	c := clients[r.client]
	if _, exists := c.calls[r.id]; exists {
		t.Fatal("duplicate request ID")
	}
	tool := "run_sql"
	if target.Engine == "mongodb" {
		tool = "mongo_count"
	}
	c.calls[r.id] = observed{Operation: tool, Target: target.Name, Outcome: r.code, Bytes: r.bytes}
}

func auditSize(t *testing.T, clients []*baselineClient) int64 {
	t.Helper()
	var bytes int64
	for _, c := range clients {
		s, err := c.logs.Stat()
		if err != nil {
			t.Fatal(err)
		}
		bytes += s.Size()
	}
	return bytes
}

func runCohort(t *testing.T, ctx context.Context, clients []*baselineClient, target *Target, observer *baselineObserver, name string) cohortResult {
	t.Helper()
	release := func() {}
	if name == "native_quota" {
		release = observer.holdQuota(t, ctx, target)
	}
	defer release()
	jobs := arrivals(name)
	result := cohortResult{Name: name, Logical: len(jobs), Outcomes: map[string]int{}, Quiet: map[string]int{}}
	bytes := auditSize(t, clients)
	begin := make(chan struct{})
	stopSample := observer.sample(ctx, begin)
	var start time.Time
	responses := make(chan baselineReply, 2*len(jobs))
	var group sync.WaitGroup
	for _, job := range jobs {
		group.Go(func() {
			<-begin
			time.Sleep(time.Until(start.Add(job.delay)))
			for attempt := 0; attempt < 2; attempt++ {
				call, stop := context.WithTimeout(ctx, 5*time.Second)
				r := fixtureCount(call, clients[job.client], target)
				stop()
				r.client, r.quiet = job.client, job.quiet
				responses <- r
				if attempt > 0 || job.quiet || (name != "retry" && name != "native_quota") || (r.code != "busy" && r.code != "unavailable" && r.code != "timeout") {
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
	start = time.Now()
	close(begin)
	group.Wait()
	finished := time.Now()
	close(responses)
	sample, err := stopSample(finished)
	if err != nil {
		t.Fatal(err)
	}
	result.Connections = sample
	release()
	var latencies, quiet, failures []time.Duration
	var replies []baselineReply
	for r := range responses {
		replies = append(replies, r)
	}
	for _, r := range replies {
		if r.quiet && slices.ContainsFunc(replies, func(other baselineReply) bool {
			return !other.quiet && r.started.Before(other.started.Add(other.latency)) && other.started.Before(r.started.Add(r.latency))
		}) {
			result.QuietOverlap++
		}
		trackReply(t, clients, target, r)
		result.Offered++
		result.Replies++
		result.Outcomes[r.code]++
		if r.code != "ok" {
			failures = append(failures, r.latency)
		}
		if r.quiet {
			result.Quiet[r.code]++
		}
		switch r.code {
		case "ok":
			result.Reads++
			latencies = append(latencies, r.latency)
			if r.quiet {
				quiet = append(quiet, r.latency)
			}
		case "refused", "busy":
			result.Refused++
		}
	}
	result.P50, result.P95, result.QuietP95 = percentile(latencies, .50), percentile(latencies, .95), percentile(quiet, .95)
	result.ErrorMaxMS = percentile(failures, 1)
	call, stop := context.WithTimeout(ctx, 5*time.Second)
	recovery := fixtureCount(call, clients[3], target)
	stop()
	recovery.client = 3
	trackReply(t, clients, target, recovery)
	result.RecoveryMS, result.RecoveryCode = milliseconds(recovery.latency), recovery.code
	result.AuditBytes = auditSize(t, clients) - bytes
	return result
}

type engineResult struct {
	Engine       string            `json:"engine"`
	Cohorts      []cohortResult    `json:"cohorts"`
	Cancellation cancelObservation `json:"ordinary_cancellation"`
	Matched      int               `json:"correlated_replies"`
	CPUms        int64             `json:"child_cpu_ms"`
	PeakRSSKiB   int64             `json:"largest_child_peak_rss_kib"`
}

func measureEngine(t *testing.T, binary, catalog string, target *Target) engineResult {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), 50*time.Second)
	defer stop()
	observer := newBaselineObserver(t, ctx, target)
	var clients []*baselineClient
	for range 4 {
		cmd := exec.CommandContext(ctx, binary, "--catalog", catalog)
		clients = append(clients, &baselineClient{connectTestClient(t, cmd), cmd})
	}
	result := engineResult{Engine: target.Engine}
	for i, c := range clients {
		r := fixtureCount(ctx, c, target)
		r.client = i
		trackReply(t, clients, target, r)
		if r.code != "ok" {
			t.Fatalf("warm-up returned %s", r.code)
		}
	}
	names := []string{"burst", "sustained", "shared", "retry"}
	if target.Engine == "postgres" {
		names = append(names, "native_quota")
	}
	for _, name := range names {
		result.Cohorts = append(result.Cohorts, runCohort(t, ctx, clients, target, observer, name))
	}
	for _, c := range clients {
		for _, a := range c.checkAudit(t) {
			// All four processes run as the same OS user even though requests and sessions differ.
			if a.Caller != baselineUser(t) {
				t.Fatal("unexpected local audit caller")
			}
			result.Matched++
		}
		state := c.command.ProcessState
		if state == nil || !state.Success() {
			t.Fatal("stdio process did not exit cleanly")
		}
		result.CPUms += (state.UserTime() + state.SystemTime()).Milliseconds()
		rss := state.SysUsage().(*syscall.Rusage).Maxrss
		if runtime.GOOS == "darwin" {
			rss /= 1024
		}
		result.PeakRSSKiB = max(result.PeakRSSKiB, rss)
	}
	result.Cancellation = measureCancellation(t, ctx, binary, catalog, target, observer)
	return result
}

func TestLocalLoadBaseline(t *testing.T) {
	binary := os.Getenv("DB_MCP_BASELINE_BINARY")
	root := os.Getenv("DB_MCP_BASELINE_ROOT")
	output := os.Getenv("DB_MCP_BASELINE_OUTPUT")
	revision := os.Getenv("DB_MCP_BASELINE_REVISION")
	if binary == "" && root == "" && output == "" && revision == "" {
		t.Skip("run the local comparison script to supply both binaries and fixtures")
	}
	if binary == "" || root == "" || output == "" || len(revision) != 40 {
		t.Fatal("use services/db-mcp/baseline/compare.sh")
	}
	path := filepath.Join(root, "services", "db-mcp", "demo.toml")
	catalog, err := LoadCatalog(path)
	if err != nil {
		t.Fatal(err)
	}
	report := struct {
		Revision string         `json:"revision"`
		Started  string         `json:"started_utc"`
		Go       string         `json:"go"`
		Host     string         `json:"host"`
		Engines  []engineResult `json:"engines"`
	}{Revision: revision, Started: time.Now().UTC().Format(time.RFC3339), Go: runtime.Version(), Host: runtime.GOOS + "/" + runtime.GOARCH}
	for _, fixture := range []struct {
		name, engine string
		port         int
	}{{"demo-postgres", "postgres", 58432}, {"demo-mysql", "mysql", 58306}, {"demo-mongo", "mongodb", 58017}} {
		target := catalog.byName[fixture.name]
		if target == nil || target.Engine != fixture.engine || target.Host != "127.0.0.1" || target.Port != fixture.port || target.Database != "meter_demo" || target.Username != "meter_reader" || target.Environment != "local" || target.TLS != "local" {
			t.Fatal("expected the private synthetic fixture")
		}
		report.Engines = append(report.Engines, measureEngine(t, binary, path, target))
	}
	body, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(output, append(body, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("measured %s on %d local engines\n", revision, len(report.Engines))
}
