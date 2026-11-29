//go:build awspilot

package pilot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Both the CLI and the MCP binary must resolve the selected shared profile.
func liveProfileEnv(profile string) []string {
	return []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "AWS_PROFILE=" + profile,
		"AWS_REGION=us-east-1", "AWS_DEFAULT_REGION=us-east-1", "AWS_EC2_METADATA_DISABLED=true", "AWS_PAGER=", "MLP_USE_REAL_AWS=1"}
}

// Check the operator's narrow configuration projection and exact ZIP before any signed reads.
func matchDeployedProfile(data, zip []byte, engine Engine, dataset, revision string) bool {
	var observed []string
	digest := sha256.Sum256(zip)
	return json.Unmarshal(data, &observed) == nil && slices.Equal(observed,
		[]string{string(engine), dataset, revision, base64.StdEncoding.EncodeToString(digest[:])})
}

func TestDeployedPilotProfile(t *testing.T) {
	zip := []byte("fixture Lambda")
	hash := sha256.Sum256(zip)
	fields := []string{"postgres", "expanded", strings.Repeat("a", 64), base64.StdEncoding.EncodeToString(hash[:])}
	for index := -1; index < len(fields); index++ {
		got := slices.Clone(fields)
		if index >= 0 {
			got[index] = "different"
		}
		data, err := json.Marshal(got)
		if err != nil || matchDeployedProfile(data, zip, Postgres, fields[1], fields[2]) != (index < 0) {
			t.Fatal("incorrect deployed profile disposition", index, err)
		}
	}
}

// This opt-in test uses a deployed candidate. It does not provision resources.
func TestLivePilot(t *testing.T) {
	engine, err := explicitEngine(os.Getenv("PILOT_ENGINE"))
	if err != nil {
		t.Fatal(err)
	}
	dataset := os.Getenv("PILOT_DATASET")
	samples, err := datasetSamples(dataset)
	if err != nil {
		t.Fatal(err)
	}
	tool, args, _ := fixtureRead(engine)
	phase := os.Getenv("PILOT_PHASE")
	endpoint := os.Getenv("PILOT_URL")
	operator := os.Getenv("PILOT_OPERATOR_PROFILE")
	if os.Getenv("MLP_USE_REAL_AWS") != "1" || (phase != "identity" && phase != "hourly") ||
		!functionURL.MatchString(endpoint) || operator == "" {
		t.Fatal("set the explicit live opt-in, signed URL, phase and audit operator profile")
	}
	revision := os.Getenv("PILOT_SEED_REVISION")
	candidate := os.Getenv("PILOT_CANDIDATE")
	digest, err := hex.DecodeString(revision)
	if err != nil || len(digest) != sha256.Size || candidate == "" {
		t.Fatal("supply the approved seed revision and exact PILOT_CANDIDATE directory")
	}
	functions := []string{"router"}
	if phase == "hourly" {
		functions = append(functions, "executor")
	}
	for _, function := range functions {
		zip, err := os.ReadFile(filepath.Join(candidate, function+".zip"))
		if err != nil {
			t.Fatal("cannot read qualified Lambda ZIP", function)
		}
		cmd := exec.CommandContext(t.Context(), "aws", "lambda", "get-function-configuration", "--function-name", "mlp-db-mcp-"+function,
			"--query", "[Environment.Variables.PILOT_ENGINE,Environment.Variables.PILOT_DATASET,Environment.Variables.PILOT_SEED_REVISION,CodeSha256]", "--output", "json")
		cmd.Env = liveProfileEnv(operator)
		data, err := cmd.Output()
		if err != nil || !matchDeployedProfile(data, zip, engine, dataset, revision) {
			t.Fatalf("deployed %s differs from the approved pilot candidate or could not be read", function)
		}
		t.Logf("matched deployed %s ZIP and profile engine=%s dataset=%s seed=%s", function, engine, dataset, revision)
	}
	binary, err := filepath.Abs("../../../../bin/mlp-db-mcp")
	if err != nil {
		t.Fatal(err)
	}
	// In the expanded profile, repeat the same station and point reads once.
	if dataset == "expanded" {
		samples = append(samples, samples[len(samples)-2:]...)
	}
	expectedReads := 0
	if phase == "hourly" {
		expectedReads = 1 + len(samples)
	}
	var expected []auditEvent
	for _, role := range []string{"reader", "observer"} {
		t.Run(role, func(t *testing.T) {
			profile := os.Getenv("PILOT_" + strings.ToUpper(role) + "_PROFILE")
			if profile == "" {
				t.Fatal("supply an AWS CLI profile for this pilot role")
			}
			env := liveProfileEnv(profile)
			cli := func(args ...string) ([]byte, error) {
				cmd := exec.CommandContext(t.Context(), "aws", args...)
				cmd.Env = env
				return cmd.CombinedOutput()
			}
			b, err := cli("sts", "get-caller-identity", "--query", "Arn", "--output", "text")
			arn := strings.TrimSpace(string(b))
			if err != nil || !strings.Contains(arn, ":assumed-role/mlp-db-mcp-"+role+"/") {
				t.Fatal("AWS profile did not assume the expected pilot role")
			}
			cmd := exec.CommandContext(t.Context(), binary, "--aws-url", endpoint)
			cmd.Env = env
			client := mcp.NewClient(&mcp.Implementation{Name: "personal-pilot-check", Version: "1"}, nil)
			session, err := client.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
			if err != nil {
				t.Fatal("could not start the signed MCP bridge")
			}
			t.Cleanup(func() { _ = session.Close() })
			identity := toolCall(t, session, "whoami", "{}", "ok")
			if identity["user"] != arn || identity["transport"] != "aws-iam" {
				t.Fatal("router identity differs from STS")
			}
			discovery := toolCall(t, session, "list_targets", "{}", "ok")
			targets, ok := discovery["targets"].([]any)
			if !ok || role == "reader" && len(targets) != 1 || role == "observer" && len(targets) != 0 {
				t.Fatal("incorrect discovery entitlement")
			}
			if role == "reader" {
				target, ok := targets[0].(map[string]any)
				if !ok || target["target"] != engine.Target() || target["engine"] != string(engine) {
					t.Fatal("reader discovered the wrong target")
				}
				t.Logf("signed reader discovery: engine=%s target=%s", target["engine"], target["target"])
			}
			readOutcome := "ok"
			switch {
			case role == "observer":
				readOutcome = "denied"
			case phase == "identity":
				readOutcome = "unavailable"
			}
			read := toolCall(t, session, tool, args, readOutcome)
			if role == "reader" && phase == "identity" && read["message"] != "The private database executor is unavailable." {
				t.Fatal("identity-stage reader did not report its unconfigured executor")
			}
			if readOutcome == "ok" && !hasKnownCount(engine, read) {
				t.Fatal("private reader failed the known count")
			}
			expected = append(expected,
				auditEvent{RequestID: identity["request_id"].(string), Caller: arn, Operation: "whoami", Outcome: "ok"},
				auditEvent{RequestID: discovery["request_id"].(string), Caller: arn, Operation: "list_targets", Outcome: "ok"},
				auditEvent{RequestID: read["request_id"].(string), Caller: arn, Operation: tool, Outcome: readOutcome})
			t.Logf("audit request IDs: whoami=%s list_targets=%s %s=%s", identity["request_id"], discovery["request_id"], tool, read["request_id"])
			if readOutcome == "ok" {
				t.Logf("engine=%s dataset=%s signed ready=32 request_id=%s", engine, dataset, read["request_id"])
				for _, sample := range samples {
					id := sample.read(t, engine, session, tool)
					expected = append(expected, auditEvent{RequestID: id, Caller: arn, Operation: tool, Outcome: "ok"})
				}
			}
			names := []string{"mlp-db-mcp-router"}
			if phase == "hourly" {
				names = append(names, "mlp-db-mcp-executor")
			}
			for _, name := range names {
				out, err := cli("lambda", "invoke", "--function-name", name, "--invocation-type", "DryRun", filepath.Join(t.TempDir(), "result"))
				if err == nil || !bytes.Contains(out, []byte("AccessDeniedException")) {
					t.Fatalf("expected AWS to deny direct invocation of %s", name)
				}
			}
		})
	}
	if t.Failed() {
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	timed := make(map[string]bool)
	readLogs := func(ctx context.Context, group, pattern string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "aws", "logs", "filter-log-events", "--log-group-name", group,
			"--filter-pattern", pattern, "--query", "events[].message", "--output", "json")
		cmd.Env = liveProfileEnv(operator)
		data, err := cmd.Output()
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(group, "-executor") {
			// Report the executor's measured millisecond value once for each signed read.
			var messages []string
			if err := json.Unmarshal(data, &messages); err != nil {
				return nil, err
			}
			for _, message := range messages {
				var record struct {
					ID      string `json:"request_id"`
					Elapsed *int64 `json:"elapsed_ms"`
				}
				if err := json.Unmarshal([]byte(message), &record); err != nil {
					return nil, err
				}
				if record.Elapsed == nil || *record.Elapsed < 0 {
					return nil, errors.New("executor receipt lacks elapsed_ms")
				}
				if !timed[record.ID] {
					t.Logf("executor request_id=%s elapsed_ms=%d", record.ID, *record.Elapsed)
					timed[record.ID] = true
				}
			}
		}
		return data, nil
	}
	if err := waitForPilotAudit(ctx, expected, expectedReads, readLogs, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s CloudWatch audit receipts verified for both callers on %s", phase, engine.Target())
}
