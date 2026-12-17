---
title: m4-bootstrap
category: tool
tags: [m4, live-aws, bootstrap, terraform, eks, msk, secrets-manager, kubectl, go]
related:
  - ../../services/relay/index.md
  - ../../services/sink/index.md
  - ../../terraform-stacks/dev/index.md
  - ../smoke/index.md
last_verified: "2026-09-10"
complexity: advanced
source: "my-local-platform:tool/m4-bootstrap"
source_ref: "bc25c18e7c26bc3bcc09221a670ae31f547cc9f9"
source_hash: "c3d4e0433e609e80ed6edb17b72cda52cbe2c7a94edd516625f500d285429f45"
source_contract: "934736f6902a99230e5e55da0bae8092e0874ca781a70e0880ed245e8cc76118"
---

# m4-bootstrap

## Purpose

`m4-bootstrap` is the operator tool that bootstraps `relay`'s live-AWS runtime
during a milestone-4 (M4) live validation run. It runs after a run has already
been approved (a "go/no-go packet" with `decision: "go"` and a passed gate)
and an M4 live controller is actively supervising that run. Given that
approval, it reads the Terraform `envs/dev` stack's outputs, verifies the
current `kubectl` context actually points at that stack's EKS cluster,
resolves or generates the sink signing secret and reads the RDS master
secret from AWS Secrets Manager, applies the namespace/service
account/runtime ConfigMap/Secret, and creates and waits on a Kubernetes `Job`
that performs the actual bootstrap inside the cluster.

Every step re-checks that the live controller for this run/commit/region is
still active (`activeController`) before taking any action against AWS or the
cluster — if the controller has stopped (its deadline expired, or its
recorded PID is no longer running), bootstrap aborts immediately rather than
continuing an unsupervised live-AWS operation.

> ⚠️ GAP: the overall M1–M4 milestone plan and the "go/no-go packet"'s
> producer are not part of this bundle; this doc describes only what
> `m4-bootstrap` itself reads and asserts about that packet.

## Usage

Invoked as a standalone binary (no subcommands):

```
m4-bootstrap -run-id <RUN_ID> -commit <COMMIT> [-region us-east-1] [-root ../..]
```

Flags:

- `-run-id` (required): the approved run identifier. Must match
  `^[0-9]{8}T[0-9]{6}Z$` (UTC `YYYYMMDDTHHMMSSZ`) — used to locate
  `<root>/.evidence/m4/<run-id>/`.
- `-commit` (required): the approved source commit. Must be a full
  40-character lowercase hex git SHA, and must equal the local worktree's
  `git rev-parse HEAD` at run time.
- `-region` (default `us-east-1`): fixed for M4; any other value is rejected.
- `-root` (default `../..`): the repository root, resolved to an absolute
  path before use (also the base for the `.evidence/m4/<run-id>` path).

Before doing anything else, `validateRun` enforces every one of these
preconditions and returns an error (causing `main` to print it to stderr and
exit 1) if any fails:

- `MLP_USE_REAL_AWS=1` must be set, and `AWS_ENDPOINT_URL` must be unset
  (refuses to run against a local/emulated AWS endpoint).
- The evidence directory's `06-go-no-go.json` packet must have
  `schema_version: 1`, match the given run/commit, carry
  `decision: "go"` and `gate.passed: true`, and its `image_references.relay`
  value must match
  `^[0-9]{12}\.dkr\.ecr\.us-east-1\.amazonaws\.com/mlp-dev/relay@sha256:[0-9a-f]{64}$`.
- The evidence directory's `01-identity.txt` account receipt's AWS account ID
  must match both the 12-digit account prefix embedded in that image
  reference AND the caller's actual current AWS identity (via
  `aws sts get-caller-identity`).
- A live controller must be active for this run/commit/region (see
  `activeController` below), and its session receipt
  (`00-session.json`) must still be before its `destroy_deadline`.
- The worktree's `HEAD` must equal the approved `-commit`, and
  `git status --porcelain` must be empty (a dirty worktree refuses to run).

On success, the whole operation runs under a context deadline set to the
active session's `destroy_deadline` (bootstrap will not outlive the
session's own live-AWS budget), further bounded by a fixed 5-minute
`operatorTimeout` from process start. `SIGINT`/`SIGTERM` cancel the run
context for a clean shutdown.

**Exit conditions:** exit 0 with `live runtime bootstrap complete: <job-name>`
printed to stdout on success (any `kubectl logs` output for the Job is also
streamed to stdout, with the signing secret, the database URL, and the RDS
password/URL-encoded password redacted first via `redacted`). Any validation
failure, AWS/kubectl command failure, or Job failure/timeout prints the error
to stderr and exits 1 — there is no partial-success exit code.

## Dependencies

This is a single-file `main` package (`main.go`); there is no `internal/`
package for this tool.

**External systems and commands invoked** (all via `os/exec`, through the
`commandRunner` interface so they're mockable in tests):

- `aws sts get-caller-identity`, `aws secretsmanager get-secret-value` /
  `put-secret-value`, `aws eks describe-cluster` — AWS identity, the RDS
  master secret and sink signing secret, and EKS cluster endpoint lookup.
- `terraform -chdir=infra/terraform/envs/dev output -json` — reads the `dev`
  terraform-stack's outputs: `eks_cluster_name`, `msk_bootstrap_brokers`,
  `rds_endpoint`, `rds_master_secret_arn`, `sink_signing_secret_arn`. See
  [terraform-stacks/dev](../../terraform-stacks/dev/index.md).
- `kubectl config view`, `kubectl apply` (both file-based and
  `--server-side` stdin manifests), `kubectl create -f - -o name`,
  `kubectl -n mlp get <job>`, `kubectl -n mlp logs <job>` — verifies cluster
  identity, applies `k8s/manifests/namespace.yaml` and
  `k8s/aws/relay/serviceaccounts.yaml`, applies the generated runtime
  ConfigMap and `relay-secrets` Secret, then creates and polls (every 2s, up
  to a 4-minute timeout) the `relay-bootstrap-*` Job it creates.
- `git rev-parse HEAD`, `git status --porcelain` — worktree identity/cleanliness
  checks (see Usage).

**Secrets and config it produces:** the signing secret is a 256-bit
base64url value, either read from Secrets Manager if already present (and
validated to be exactly 32 decoded bytes) or freshly generated with
`crypto/rand` and stored; the RDS master secret's username/password are
combined with the Terraform `rds_endpoint` output into a `postgres://`
`DATABASE_URL` that requires the endpoint to end in `.rds.amazonaws.com` on
port 5432 and forces `sslmode=verify-full` against
`/etc/ssl/certs/rds-us-east-1-bundle.pem`. Both land in a generated
`relay-secrets` Kubernetes Secret alongside the rendered relay runtime
ConfigMap read from `.evidence/m4/<run-id>/rendered/relay-runtime.json` (which
`runtimeBootstrapValue` requires to already declare
`KAFKA_AUTH_MODE=aws_msk_iam` and `AWS_REGION=us-east-1`, and which this tool
cross-checks matches the Terraform `msk_bootstrap_brokers` output). The `Job`
it creates runs image `image_references.relay` from the go/no-go packet as
`/relay-bootstrap` (see [service/relay](../../services/relay/index.md)),
non-root (`runAsUser: 65532`), read-only root filesystem, all capabilities
dropped, under the `relay-bootstrap` service account.

## Related

- [service/relay](../../services/relay/index.md) — the image this tool
  deploys via the Job it creates (`relay-bootstrap` binary).
- [service/sink](../../services/sink/index.md) — owns the
  `RELAY_SIGNING_SECRET` this tool provisions into `relay-secrets`.
- [terraform-stack/dev](../../terraform-stacks/dev/index.md) — the stack
  whose outputs (`eks_cluster_name`, `msk_bootstrap_brokers`, `rds_endpoint`,
  the two secret ARNs) this tool consumes directly.
- [tool/smoke](../smoke/index.md) — a sibling M4 tool; not directly called by
  `m4-bootstrap`, but both operate on the same live-AWS validation run.

> ⚠️ GAP: `tools/m4-live-run` (the M4 session/apply/destroy controller
> referenced throughout as "the live controller") is a sibling tool whose own
> source wasn't part of this bundle — its state-file contract is inferred
> here only from what `m4-bootstrap` itself reads and validates
> (`controller-state.json`, `00-session.json`).
