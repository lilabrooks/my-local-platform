---
title: m4-live-run
category: tool
tags: [m4, live-aws, controller, terraform, aws-cli, session, go]
related:
  - ../m4-bootstrap/index.md
  - ../smoke/index.md
  - ../../terraform-stacks/dev/index.md
last_verified: "2026-09-10"
complexity: advanced
source: "my-local-platform:tool/m4-live-run"
source_ref: "16189a06e1e84f39f6162468ed9f63d651d0c132"
source_hash: "7907d562a8c1e20b957e169fb37d1306e548522bd10266b3b3ee46f154d93bd6"
source_contract: "934736f6902a99230e5e55da0bae8092e0874ca781a70e0880ed245e8cc76118"
---

# m4-live-run

## Purpose

`m4-live-run` is the M4 live-AWS session controller. It owns the entire
lifecycle of a single billable AWS run — starting Terraform apply, holding
the resulting infrastructure "live" for the operator's capture window,
and unconditionally tearing it down again — and is the process that writes
the `controller-state.json` / `00-session.json` files that
[`m4-bootstrap`](../m4-bootstrap/index.md) reads to confirm a live controller
is actively supervising a run before it will touch the cluster.

It exposes three subcommands (`run`, `status`, `stop`) rather than being
split into separate binaries, because `status` and `stop` need to talk to an
already-running `run` process (by reading/writing the same run's evidence
files, or signaling its PID) rather than being independent operations.

> ⚠️ GAP: the upstream preflight/capture-plan/go-no-go pipeline that produces
> `00-preflight.json`, `capture-plan.json`, and `06-go-no-go.json` (referenced
> here only as required inputs) is implemented elsewhere (likely
> `scripts/m4-preflight.py`, `scripts/m4-stage.py`, `scripts/m4-evidence.py` —
> none were part of this bundle) and isn't documented by this unit.

## Usage

```
m4-live-run run   -run-id <ID> -commit <SHA> -operator <NAME> -profile <AWS_PROFILE> [-region us-east-1]
m4-live-run status -run-id <ID>
m4-live-run stop   -run-id <ID> [-reason <TEXT>]
```

Every flag falls back to an environment variable of the same shape if unset:
`-run-id` ← `AWS_RUN_ID`, `-commit` ← `AWS_APPROVED_COMMIT`, `-operator` ←
`M4_OPERATOR`, `-profile` ← `AWS_PROFILE_NAME`, `-region` ←
`AWS_REAL_REGION` (defaulting further to `us-east-1`). The repository root is
never a flag — it's always resolved via `git -C <cwd> rev-parse --show-toplevel`.

### `run`

1. **Preconditions** (`requirePreparedRun`): `-run-id` must match
   `^[0-9]{8}T[0-9]{6}Z$` and `-commit` a full lowercase 40-hex SHA. Under
   `.evidence/m4/<run-id>/`, `00-preflight.json` must show
   `result: "passed"` for this run/commit; `capture-plan.json` must declare
   the fixed paid window (150-minute evidence deadline, 180-minute hard
   deadline); `06-go-no-go.json` must show `decision: "go"`,
   `gate.passed: true`, and `abort_command: "make aws-down"`; and
   `00-session.json` must **not** already exist (a run can only be started
   once).
2. **Source verification** (`verifySource`): local `HEAD` must equal
   `-commit`, and `git status --porcelain --untracked-files=all` must be
   empty.
3. **Exclusive lock:** creates `.controller.lock` with `O_EXCL` inside the
   run's evidence directory — a second `run` invocation for the same run-id
   fails immediately ("another controller already owns this run") rather
   than racing.
4. **Session creation:** shells out to
   `python3 scripts/m4-evidence.py start-session --run-id ... --started-at ...
   --operator ... --region ...`, then reads back and validates the
   `00-session.json` it wrote (schema, run/commit/region binding, and that
   `destroy_deadline`/`hard_deadline` are exactly 150/180 minutes after
   `billable_started_at`).
5. **Apply phase:** runs `make aws-up AWS_RUN_ID=... AWS_APPROVED_COMMIT=...
   AWS_PROFILE_NAME=... AWS_REAL_REGION=...` as a child process group,
   writing `controller-state.json` (phase `applying`) once a second as a
   heartbeat. If the destroy deadline is reached, or a `SIGINT`/`SIGTERM` is
   received, or a stop request arrives, the controller escalates signals to
   the child: `SIGINT` → (30s) → `SIGTERM` → (10s) → `SIGKILL` → (5s) → gives
   up and proceeds to cleanup anyway (exit 124 recorded as the apply status).
6. **Live phase** (only entered if apply exits 0): prints the destroy
   deadline, sets phase `live`, and polls once a second for either a
   `stop-request.json` file or an OS signal, until the destroy deadline
   arrives.
7. **Cleanup phase** (`cleanup`, always runs, whatever happened above):
     - Re-verifies the current AWS identity against `01-identity.txt`,
       retrying up to 3 times (30s apart) with a heartbeat kept alive during
       the lookup; on failure it writes an explicit manual-recovery command
       (`make aws-down AWS_PROFILE_NAME=... AWS_REAL_REGION=...`) to the
       destroy transcript and stderr, and stops — it will **not** attempt
       `aws-down` under an unverified identity.
     - Runs `make aws-down AWS_DESTROY_ARGS=-auto-approve`, up to 3 attempts
       (30s apart, only while before the hard deadline), transcript appended
       to `.evidence/m4/<run-id>/20-destroy.txt`.
     - Deletes any CloudWatch log groups matching `/aws/eks/mlp-` or
       `/aws/msk/mlp-`.
     - Runs `make aws-state-empty` (Terraform state must be empty) and, up to
       3 attempts, `make aws-inventory-empty
       AWS_INVENTORY_FILE=.../21-inventory-after.json` (live AWS inventory
       must be empty).
     - Runs `make aws-cost`, output appended to
       `.../22-cost-immediate.txt`.
     - Sets `controller-state.json`'s final `result` to one of `passed`,
       `apply_failed_cleanup_complete`, `cleanup_overdue` (finished after the
       hard deadline), `cleanup_complete_with_errors` (state/inventory empty,
       but some other step — destroy exit, logs, transcript, cost, or a
       missed heartbeat — failed), or `cleanup_failed` (state or inventory
       check itself failed) — and the process exit code is 0 only for
       `passed`.

### `status`

Reads `controller-state.json` and `00-session.json` for `-run-id` and prints
one JSON object to stdout: `run_id`, `phase`, `result`,
`controller_running` (true only if phase is one of
applying/live/destroying/verifying, the last heartbeat is within 5 seconds —
allowing 30s of future clock skew — and the recorded PID is still alive),
`controller_updated_at`, `destroy_deadline`, `hard_deadline`,
`seconds_until_destroy` (floored at 0), and `cleanup_verified`.

### `stop`

Validates the run is in phase `applying` or `live` and has a live heartbeat
(`controller_running`-equivalent check), refuses if a `stop-request.json`
already exists, then atomically writes one with the given `-reason`
(default `evidence_complete`). If the run is currently `applying`, it also
sends `SIGTERM` directly to the recorded controller PID — during `apply` the
controller is blocked waiting on the child process, not polling for a stop
file, so it needs the signal to notice immediately; during `live` it polls
`stop-request.json` once a second, so no signal is needed there.

**Exit conditions:** `run` exits 0 only when cleanup fully verifies success
(`result: "passed"`); every other outcome — apply failure, an unmet
identity/destroy/inventory check, hitting the hard deadline, or any
precondition failure — exits 1 (flag-parse errors exit 2). `status` exits 0
with the JSON status object, or 1 if the run/state can't be read. `stop`
exits 0 having written the stop request, or 1 if one already exists or the
run has no live controller to stop.

## Dependencies

This is a single-file `main` package (`main.go`); there is no `internal/`
package for this tool.

**External processes invoked** (all via `os/exec`, through the `executor`
interface so they're mockable in tests):

- `python3 scripts/m4-evidence.py start-session` — creates the session
  receipt.
- `make aws-up` / `make aws-down` / `make aws-state-empty` /
  `make aws-inventory-empty` / `make aws-cost` — the actual Terraform
  apply/destroy and state/inventory/cost verification, always invoked with
  `AWS_RUN_ID`, `AWS_APPROVED_COMMIT`, `AWS_PROFILE_NAME`, `AWS_REAL_REGION`
  pinned from the controller's own validated values. `aws-up`/`aws-down`
  operate against [terraform-stack/dev](../../terraform-stacks/dev/index.md)
  (the only stack meant for live-AWS runs of this kind).
- `aws sts get-caller-identity`, `aws logs describe-log-groups` /
  `delete-log-group` — direct AWS CLI calls (not via `make`) for identity
  verification and log-group cleanup, run through a restricted environment
  (`restrictedAWSEnvironment`: only `HOME`/`PATH`/`TMPDIR` passed through,
  plus a pinned single `AWS_PROFILE`/`AWS_REGION`, `AWS_MAX_ATTEMPTS=1`, no
  pager) with a 45-second timeout per call.
- `git rev-parse HEAD`, `git status --porcelain --untracked-files=all`,
  `git -C <cwd> rev-parse --show-toplevel` — source/worktree verification
  and repository-root discovery.

**Evidence files read/written** under `.evidence/m4/<run-id>/`:
`00-preflight.json`, `capture-plan.json`, `06-go-no-go.json` (read-only
preconditions), `00-session.json` (written once, by `m4-evidence.py`),
`controller-state.json` (the heartbeat/state file
[`m4-bootstrap`](../m4-bootstrap/index.md) polls as its "live controller"
check), `stop-request.json` (written by `stop`, read by `run`),
`.controller.lock` (exclusive run lock), `20-destroy.txt` /
`21-inventory-after.json` / `22-cost-immediate.txt` (cleanup evidence).

## Related

- [tool/m4-bootstrap](../m4-bootstrap/index.md) — reads exactly the
  `controller-state.json` and `00-session.json` this tool writes to decide
  whether it's safe to bootstrap the relay runtime into the live cluster.
- [terraform-stack/dev](../../terraform-stacks/dev/index.md) — the stack
  this tool's `make aws-up`/`aws-down` targets apply and destroy.
- [tool/smoke](../smoke/index.md) — a sibling M4 tool operating on the same
  live-AWS validation run, not directly invoked by this one.
