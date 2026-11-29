package pilot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/lilabrooks/my-local-platform/db-mcp/internal/dbmcp"
)

type countedSigner struct{ calls int }

func (s *countedSigner) SignHTTP(ctx context.Context, key aws.Credentials, r *http.Request, hash, service, region string, when time.Time, opts ...func(*v4.SignerOptions)) error {
	s.calls++
	return v4.NewSigner().SignHTTP(ctx, key, r, hash, service, region, when, opts...)
}

type localRoundTrip func(*http.Request) (*http.Response, error)

func (f localRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBridgeArgumentLimit(t *testing.T) {
	retrieved, dispatched, argBytes := 0, 0, 0
	signer := new(countedSigner)
	client := signedClient{
		endpoint: "https://fixture.invalid", region: "us-east-1", signer: signer,
		credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			retrieved++
			return aws.Credentials{AccessKeyID: "fixture", SecretAccessKey: "fixture"}, nil
		}),
		http: &http.Client{Transport: localRoundTrip(func(r *http.Request) (*http.Response, error) {
			dispatched++
			body, err := io.ReadAll(r.Body)
			if err != nil || r.Header.Get("Authorization") == "" || r.Header.Get("X-Amz-Content-Sha256") == "" || len(body) != argBytes {
				t.Fatal("expected one signed request with the original argument bytes")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"request_id":"fixture-router"}`))}, nil
		})},
	}
	for _, size := range []int{dbmcp.ArgumentLimit, dbmcp.ArgumentLimit + 1, 2} {
		before := retrieved
		argBytes = size
		raw := json.RawMessage("{" + strings.Repeat(" ", size-2) + "}")
		payload, err := client.call(t.Context(), "whoami", raw)
		if err != nil {
			t.Fatal(err)
		}
		var response map[string]any
		if err := json.Unmarshal(payload, &response); err != nil {
			t.Fatal(err)
		}
		want := 1
		if size > dbmcp.ArgumentLimit {
			want = 0
			if response["ok"] != false || response["code"] != "refused" || response["message"] != dbmcp.OversizedArguments.Error() || response["request_id"] != nil {
				t.Fatalf("unexpected bridge-local receipt %s", payload)
			}
		} else if response["ok"] != true || response["request_id"] != "fixture-router" {
			t.Fatal("expected local HTTP double's reply")
		}
		if retrieved != before+want || signer.calls != retrieved || dispatched != retrieved {
			t.Fatalf("size %d: retrievals %d, signatures %d, dispatches %d", size, retrieved, signer.calls, dispatched)
		}
		t.Logf("%d argument bytes: credential retrievals, signatures and HTTP dispatches each increased by %d", size, want)
	}
}
