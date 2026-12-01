//go:build unix

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lilabrooks/my-local-platform/db-mcp/internal/dbmcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	fixtureFrameLimit = 96 * 1024
	frameSeparator    = "\n"
)

// The compiled child enters the same flag, AWS configuration and SDK stdio
// paths as main. Its HTTP transport services requests entirely in memory.
type fixtureHTTP struct{ requests int }

func (f *fixtureHTTP) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != "fixture.lambda-url.us-east-1.on.aws" || req.URL.Path != "/tools/whoami" || req.Header.Get("Authorization") == "" {
		return nil, fmt.Errorf("unexpected offline fixture dispatch")
	}
	f.requests++
	body := fmt.Sprintf(`{"ok":true,"transport":"fixture","request_id":"fixture-%d"}`, f.requests)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestResourceProcess(t *testing.T) {
	mode := os.Getenv("MLP_RESOURCE_MODE")
	if mode == "" {
		t.Skip("compiled subprocess entry")
	}
	limit, err := strconv.Atoi(os.Getenv("MLP_RESOURCE_FRAME"))
	if err != nil {
		t.Fatal(err)
	}
	httpFixture := new(fixtureHTTP)
	http.DefaultTransport = httpFixture
	flag.CommandLine = flag.NewFlagSet("mlp-db-mcp", flag.ExitOnError)
	if mode == "signed" {
		os.Args = []string{"mlp-db-mcp", "--aws-url", "https://fixture.lambda-url.us-east-1.on.aws"}
	} else {
		os.Args = []string{"mlp-db-mcp", "--catalog", os.Getenv("MLP_RESOURCE_CATALOG")}
	}
	err = run(limit)
	if writeErr := os.WriteFile(os.Getenv("MLP_RESOURCE_DISPATCHES"), []byte(strconv.Itoa(httpFixture.requests)), 0600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

type frameProcess struct {
	cmd        *exec.Cmd
	in         io.WriteCloser
	out        *bufio.Reader
	stderr     bytes.Buffer
	dispatches string
	outcomes   map[string]string
}

func startFrameProcess(t *testing.T, mode string, limit int) *frameProcess {
	t.Helper()
	dir := t.TempDir()
	catalog := filepath.Join(dir, "catalog.toml")
	if err := os.WriteFile(catalog, []byte("targets = []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	p := &frameProcess{cmd: exec.CommandContext(ctx, exe, "-test.run=^TestResourceProcess$"), dispatches: filepath.Join(dir, "dispatches"), outcomes: make(map[string]string)}
	p.cmd.Env = []string{"HOME=" + dir, "GORACE=atexit_sleep_ms=0", "AWS_EC2_METADATA_DISABLED=true", "AWS_CONFIG_FILE=/dev/null", "AWS_SHARED_CREDENTIALS_FILE=/dev/null",
		"AWS_ACCESS_KEY_ID=fixture", "AWS_SECRET_ACCESS_KEY=fixture", "MLP_USE_REAL_AWS=1", "MLP_RESOURCE_MODE=" + mode,
		"MLP_RESOURCE_FRAME=" + strconv.Itoa(limit), "MLP_RESOURCE_CATALOG=" + catalog, "MLP_RESOURCE_DISPATCHES=" + p.dispatches}
	p.cmd.Stderr = &p.stderr
	p.in, err = p.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p.out = bufio.NewReader(out)
	if err = p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = p.in.Close()
		if p.cmd.ProcessState == nil {
			_ = p.cmd.Process.Kill()
			_ = p.cmd.Wait()
		}
	})
	p.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"resource-fixture","version":"1"}}}`)
	var init struct {
		ID     int
		Result json.RawMessage
	}
	if err = json.Unmarshal(p.reply(t), &init); err != nil || init.ID != 1 || len(init.Result) == 0 {
		t.Fatal("initialize failed", err)
	}
	p.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return p
}

func (p *frameProcess) send(t *testing.T, frame string) {
	t.Helper()
	if _, err := io.WriteString(p.in, frame+frameSeparator); err != nil {
		t.Fatal(err)
	}
}

func (p *frameProcess) reply(t *testing.T) []byte {
	t.Helper()
	line, err := p.out.ReadBytes('\n')
	if err != nil {
		t.Fatal("missing MCP reply", err)
	}
	return line
}

func callFrame(id, argBytes, frameBytes int) string {
	args := "{" + strings.Repeat(" ", argBytes-2) + "}"
	start := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"whoami","arguments":%s,"_meta":{"fixture/session":"resource-check","fixture/context":"`, id, args)
	const end = `"}}}`
	// Each tool call follows another message. The SDK counts the preceding
	// separator toward this call's frame limit.
	unpaddedBytes := len(frameSeparator) + len(start) + len(end)
	return start + strings.Repeat("m", max(0, frameBytes-unpaddedBytes)) + end
}

func (p *frameProcess) tool(t *testing.T, mode string, id, argBytes, frameBytes int) {
	t.Helper()
	frame := callFrame(id, argBytes, frameBytes)
	p.send(t, frame)
	var rpc struct {
		ID     int
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(p.reply(t), &rpc); err != nil || rpc.ID != id || len(rpc.Result.Content) != 1 {
		t.Fatal("bad MCP reply", err)
	}
	var reply struct {
		OK            bool
		Code, Message string
		ID            string `json:"request_id"`
	}
	body := rpc.Result.Content[0].Text
	if err := json.Unmarshal([]byte(body), &reply); err != nil {
		t.Fatal(err)
	}
	accepted := argBytes <= dbmcp.ArgumentLimit
	if reply.OK != accepted || rpc.Result.IsError == accepted || (!accepted && (reply.Code != "refused" || reply.Message != dbmcp.OversizedArguments.Error())) {
		t.Fatalf("argument size %d: unexpected tool outcome %s", argBytes, body)
	}
	if (reply.ID != "") != (mode == "catalog" || accepted) {
		t.Fatal("unexpected receipt identity")
	}
	if mode == "catalog" {
		outcome := reply.Code
		if accepted {
			outcome = "ok"
		}
		if _, exists := p.outcomes[reply.ID]; exists {
			t.Fatal("repeated audit ID")
		}
		p.outcomes[reply.ID] = outcome
	}
	t.Logf("mode=%s argument_bytes=%d frame_bytes=%d tool_bytes=%d isError=%t", mode, argBytes, len(frameSeparator)+len(frame), len(body), rpc.Result.IsError)
}

func (p *frameProcess) finish(t *testing.T, expectedDispatches int, wantDiagnostic string) {
	t.Helper()
	_ = p.in.Close()
	extra, err := io.ReadAll(p.out)
	if err != nil || len(extra) != 0 {
		t.Fatalf("unexpected extra output (%d bytes): %v", len(extra), err)
	}
	err = p.cmd.Wait()
	if p.cmd.ProcessState == nil || p.cmd.ProcessState.ExitCode() < 0 {
		t.Fatal("child timed out", err)
	}
	diag := ""
	matched := 0
	for _, line := range strings.Split(strings.TrimSpace(p.stderr.String()), "\n") {
		if line == "" {
			continue
		}
		var a struct {
			ID      string `json:"request_id"`
			Outcome string
		}
		if json.Unmarshal([]byte(line), &a) == nil && a.ID != "" {
			if want, ok := p.outcomes[a.ID]; !ok || want != a.Outcome {
				t.Fatal("uncorrelated application audit record")
			}
			delete(p.outcomes, a.ID)
			matched++
		} else {
			diag = line
		}
	}
	n, readErr := os.ReadFile(p.dispatches)
	if readErr != nil || string(n) != strconv.Itoa(expectedDispatches) || len(p.outcomes) != 0 {
		t.Fatalf("dispatches=%s receipts=%d err=%v", n, matched, readErr)
	}
	if diag != wantDiagnostic || (wantDiagnostic == "") != p.cmd.ProcessState.Success() {
		t.Fatal("unexpected child status or diagnostic", err, diag)
	}
	t.Logf("exit=%d diagnostic=%q http_dispatches=%s audit_receipts=%d", p.cmd.ProcessState.ExitCode(), diag, n, matched)
	if os.Getenv("MLP_RESOURCE_RSS") == "1" {
		rss := p.cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss
		if runtime.GOOS != "darwin" {
			rss *= 1024
		}
		t.Logf("child peak RSS %d bytes", rss)
		if rss <= 0 || rss > 192<<20 {
			t.Fatalf("child exceeded 192 MiB fixture budget: %d", rss)
		}
	}
}

func TestCompiledFrameLimits(t *testing.T) {
	for _, mode := range []string{"catalog", "signed"} {
		t.Run(mode, func(t *testing.T) {
			signed := mode == "signed"
			for _, failure := range []string{"over", "incomplete"} {
				p := startFrameProcess(t, mode, fixtureFrameLimit)
				p.tool(t, mode, 2, 2, fixtureFrameLimit)
				diag := "unexpected EOF"
				if failure == "over" {
					p.send(t, callFrame(3, 2, fixtureFrameLimit+1))
					diag = "inbound JSON-RPC frame exceeded the configured maximum line length"
				} else {
					p.send(t, `{"jsonrpc":"2.0","id":3`)
				}
				dispatches := 0
				if signed {
					dispatches = 1
				}
				p.finish(t, dispatches, diag)
			}
			// A fresh ordinary session uses the production SDK limit; recover in
			// this same session after the 64 KiB application refusal.
			p := startFrameProcess(t, mode, mcp.DefaultMaxLineLength)
			p.tool(t, mode, 2, dbmcp.ArgumentLimit, 0)
			p.tool(t, mode, 3, dbmcp.ArgumentLimit+1, 0)
			p.tool(t, mode, 4, 2, 0)
			dispatches := 0
			if signed {
				dispatches = 2
			}
			p.finish(t, dispatches, "")
		})
	}
}
