# my-local-platform

[![CodeQL](https://github.com/lilabrooks/my-local-platform/actions/workflows/codeql.yml/badge.svg?branch=main)](https://github.com/lilabrooks/my-local-platform/actions/workflows/codeql.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![PR checks: view runs](https://img.shields.io/badge/PR_checks-view_runs-blue?logo=github)](https://github.com/lilabrooks/my-local-platform/actions/workflows/ci.yml?query=event%3Apull_request)

A local-first platform built primarily for day-to-day development and fast
testing on a laptop. Docker Compose provides Kafka, RabbitMQ, Postgres, an
AWS-compatible API, and an OpenTelemetry stack. A dedicated minikube profile
adds the GitOps path.

Live AWS is reserved for brief validation runs when local evidence cannot
answer an AWS-specific question. A guarded, short-lived Terraform workflow
handles that path. Every hourly resource is disabled by default and needs an
explicit owner decision before creation. `relay`, a webhook delivery service,
is the reference application across Compose, minikube, and live AWS.
The [database MCP](#database-mcp) gives Model Context Protocol clients
read-only access to approved database views.

## Table of contents

- [Quick start](#quick-start)
- [Starting and stopping](#starting-and-stopping)
- [What runs here](#what-runs-here)
- [System diagram](#system-diagram)
- [Database MCP](#database-mcp)
- [Relay](#relay)
- [Kubernetes and GitOps](#kubernetes-and-gitops)
- [Real AWS](#real-aws)
- [Project documentation](#project-documentation)
- [Design and evidence](#design-and-evidence)
- [Development](#development)
- [License](#license)

## Quick start

The Compose path needs Docker with the Compose plugin, Go 1.27 or newer,
Python 3, and GNU Make. Start Docker first, then run:

```bash
make up
make smoke
```

`make up` builds the local applications, starts every Compose profile, and
seeds the local AWS-compatible resources, Kafka topics, and relay database.
`make smoke` writes and reads back through S3, SNS to SQS, SES, Kafka,
RabbitMQ, Postgres, and relay. These commands need no AWS account or
credentials. A passing run ends with:

```text
all components healthy
```

The defaults load from `.env.example`. Copy it to the ignored `.env` file only
when you need local overrides:

```bash
cp .env.example .env
```

Run `make urls` to print service addresses. See
[Starting and stopping](#starting-and-stopping) for pausing, resuming, and
tearing down.

> **Host capacity:** Kubernetes is the resource-bound path. On 2026-09-08, the
> current development host was a MacBook Air (`Mac16,12`, Apple M4, 10 cores,
> 16 GB, arm64) running macOS 26.6.2, with Docker assigned 10 CPUs and about
> 8 GB. A minimum host has not been measured. The historical estimate for the
> four Compose infrastructure profiles is about 1.6 GB under sustained load;
> the complete stack, with the application containers, has no recorded
> measurement. The Kubernetes test used a 4 CPU, 6 GiB minikube node; the same
> workload failed with 3 GiB. See the
> [memory breakdown and evidence limits](docs/runbook-local.md#profiles).

## Starting and stopping

Compose and Kubernetes stop and start independently. Pausing keeps the
containers and their volumes. Tearing down removes the containers;
`make clean` also deletes the Compose data volumes.

| Goal | Command |
|---|---|
| Start the Compose stack | `make up`, or a subset — see [Profiles](docs/runbook-local.md#profiles) |
| Pause it, keeping containers and data | `docker compose ... stop` — full command below |
| Resume it | `docker compose ... start` with the profiles you want running |
| Remove the containers, keep the volumes | `make down` |
| Remove the containers and **delete the Compose data volumes** | `make clean` |
| Pause the local cluster, keeping its state | `make k8s-down` |
| Resume an existing v1.35.1 cluster at that version | `make k8s-up MINIKUBE_K8S_VERSION=v1.35.1` |

`make k8s-up` defaults to v1.36.5 and upgrades an older profile in place.
For a resume without a version change, set `MINIKUBE_K8S_VERSION` to that
profile's installed version. See the
[local version guidance](docs/runbook-local.md#local-kubernetes-version)
before upgrading or creating a separate profile.

Choose shutdown profiles to cover every service you want stopped. On resume,
choose only the profiles you want running; the selections can differ. `start`
starts every existing container in its selection, even ones you previously
stopped on purpose.

The example below stops `core`, `messaging` and `obs`; include `tools` or `apps`
if you also want those services stopped. `.env` is optional and gitignored, so
the env file is resolved the way the `Makefile` resolves it:

```bash
env_file=$([ -f .env ] && echo .env || echo .env.example)
docker compose --env-file "$env_file" -f local/docker-compose.yml \
  --profile core --profile messaging --profile obs stop
```

Pause is the cheap path: `stop` leaves the containers in place, so resuming
needs no rebuild or re-seed, and Kafka offsets, Postgres rows, Prometheus
storage and Grafana storage survive on their volumes. `make down` is heavier —
it removes the containers, so the next `make up` rebuilds from source and
re-seeds.

Three things to know before you pause:

- **Process memory does not survive.** The sink holds its retained deliveries,
  counters and its latency and fail-rate controls in memory only, so a pause
  discards them. The cluster's Grafana and ArgoCD port-forwards
  (`make monitoring-ui` and `make argocd-ui`) have to be started again too.
- **Order matters across the two stacks.** The cluster's relay workloads and
  the KEDA scaler both reach Kafka in Compose, so delivery and lag collection
  stop without it: `make k8s-down` → `stop`, then `start` → `make k8s-up`.
- **`make up` is not always the right way back.** It starts every profile
  including `apps`, whose `relay-deliver` joins the same Kafka consumer group as
  the cluster's delivery consumers. If you were running the cluster workloads,
  resume with `start` and a selection that leaves `apps` out. See
  [do not run the compose apps and the cluster apps together](docs/runbook-k8s.md#do-not-run-the-compose-apps-and-the-cluster-apps-together).

Full detail, including which profile costs what, is in the local runbook under
[Pausing](docs/runbook-local.md#pausing) and
[Resetting](docs/runbook-local.md#resetting).

## What runs here

| Area | Local path | AWS path |
|---|---|---|
| AWS APIs | floci for S3, SNS, SQS, SES, and related APIs | S3, SNS, SQS, ECR, optional SES, RDS, and EKS |
| Streaming | Apache Kafka in KRaft mode | MSK Serverless with IAM for the live relay proof |
| Messaging | RabbitMQ | Amazon MQ is outside the current Terraform scope |
| Platform database | Postgres 19 | RDS for PostgreSQL, opt-in |
| Database MCP | Dedicated PostgreSQL, MySQL and MongoDB fixtures | [Signed reads on three private EC2 databases](services/db-mcp/validation/2026-11-29-expanded-aws-pilot.md) |
| Kubernetes | dedicated `mlp` minikube profile | EKS, opt-in |
| Deployment | ArgoCD app-of-apps | the same project boundaries with ECR image digests |
| Telemetry | OpenTelemetry Collector, Prometheus, Tempo, Grafana, and optional Datadog export | OpenTelemetry Collector, Prometheus, Tempo, and Grafana |

Compose and minikube run without an AWS account. Real credentials and costs
begin under `infra/terraform/`.

<!-- markdownlint-disable MD033 -->
<details>
<summary>Compose profiles and their commands</summary>

| Command | Starts |
|---|---|
| `make up-core` | floci and Postgres |
| `make up-messaging` | Kafka and RabbitMQ |
| `make up-tools` | Kafka UI plus the messaging profile |
| `make up-obs` | OpenTelemetry Collector, Prometheus, Tempo, and Grafana |
| `make up-apps` | relay and its test sink, plus core and messaging |
| `make up` | every profile |

The [local runbook](docs/runbook-local.md) has ports, credentials, tracing,
profile measurements, and troubleshooting.

</details>
<!-- markdownlint-enable MD033 -->

## System diagram

<!-- markdownlint-disable MD033 -->
<a href="docs/diagrams/local-platform.svg">
  <picture>
    <source media="(max-width: 600px)" srcset="docs/diagrams/local-platform-mobile.svg">
    <img src="docs/diagrams/local-platform.svg" alt="Relay records events in PostgreSQL and publishes them to Kafka for signed webhook delivery. Minikube shares Compose services. Argo CD deploys workloads and KEDA scales delivery workers.">
  </picture>
</a>
<!-- markdownlint-enable MD033 -->

Open the image for the full system diagram and labeled connections.
The full diagram uses color to distinguish applications, data services,
telemetry, and deployment controls.
Minikube shares Compose's Kafka, Postgres, and OpenTelemetry Collector through
`host.minikube.internal`, and runs its own Prometheus and Grafana.

The [editable draw.io source](docs/diagrams/local-platform.drawio) records the
configured local topology from [Compose](local/docker-compose.yml), the
[Kubernetes manifests](k8s/manifests/), and the
[monitoring values](k8s/monitoring-values.yaml). Open it in draw.io to edit;
export as SVG with a light background and update the image alongside it.

## Database MCP

**Planned local HTTP support.** The [Database MCP milestone](https://github.com/lilabrooks/my-local-platform/milestone/8)
ends when Claude Code connects to a local Streamable HTTP `/mcp` URL,
discovers `run_sql` and counts 32 readings with state `ready` in the
PostgreSQL fixture.

Team adoption is opt-in. An engineer or shell-capable assistant can keep
using an approved CLI to read a staging view. If a support assistant can
call MCP tools but cannot launch that CLI, a small adapter can expose an
existing reporting service to it. Consider this repository's reader when a
team needs to publish bounded reads across engines or keep a database
credential inside a private executor. The guide shows what each option
requires and how a team can tell whether it solves its problem.
[Choose an access path](services/db-mcp/adoption.md#choose-an-access-path)

For demos and private trials, the MCP client starts a local Go executable
and communicates with it over standard input and output. In the demo,
PostgreSQL, MySQL and self-hosted MongoDB each expose a `readings` view in
a separate container bound to loopback. The server uses a reader login for
each engine. The demo operator seeds the synthetic charging-station data
with separate owner credentials.

With Go 1.27 and Docker Compose, run `make db-mcp-demo` from the repository
root. It verifies that each reader counts 32 ready readings out of 64 and
that each database denies writes and reads of the underlying records.
Run `make db-mcp-down` to remove the fixture containers, volumes and
generated logins. For the prompts, tool calls and replies from a local
session, see the [Claude Code examples](services/db-mcp/claude-code-examples.md).

In the personal AWS pilot, the signed reader counted 131,136 synthetic
readings on each engine. An observer could discover no targets and was
denied when it queried a known one. Each database had its own deployment
and verified teardown. [AWS results](services/db-mcp/validation/2026-11-29-expanded-aws-pilot.md)

To try the MCP on its own, verify and extract the standalone starter,
then run `make demo` from its root. [Starter download](services/db-mcp/README.md#download-the-standalone-starter)
· [Team adoption guide (draft)](services/db-mcp/adoption.md)
· [Client setup](services/db-mcp/README.md#connect-an-mcp-client)
· [MCP architecture](services/db-mcp/architecture.md)

## Relay

`relay` accepts tenant events, records their history in Postgres, writes them
to Kafka, and delivers signed webhooks through a consumer group. It supports
idempotent ingest, ordered delivery per tenant, bounded retries, dead letters,
replay, metrics, and KEDA scaling from broker lag.

Run the application path without the observability profile:

```bash
make up-apps
make seed
make smoke
```

M0 through M3 and the locally testable M4 implementation are complete,
including the one-shot runtime bootstrap packaged in
[issue #136](https://github.com/lilabrooks/my-local-platform/issues/136). The
live EKS, RDS, and MSK proof remains unverified and separately authorized.
Cheap-tier staging completed on 2026-09-20 in
[issue #96](https://github.com/lilabrooks/my-local-platform/issues/96), closed
by [PR #148](https://github.com/lilabrooks/my-local-platform/pull/148).
[Issue #97](https://github.com/lilabrooks/my-local-platform/issues/97) remains
open. Its approved 2026-09-22 attempt failed before workload deployment because
the EKS network add-on was missing. The
[attempt record](docs/reviews/m4-97-live-attempt-20260922.md) tracks cleanup,
the local repair and the qualification required before another paid run. See the
[staging record](docs/reviews/m4-96-staging-20260920.md) for the completed
qualification and staged runtime source `474dca7`.

The [relay goal](docs/goal-relay.md) states the behavior and limits. The
[relay roadmap](docs/roadmap-relay.md) records the milestone sequence and its
evidence.

## Kubernetes and GitOps

Local Kubernetes uses the minikube profile `mlp`, which keeps it separate from
other contexts. ArgoCD's root application can create child applications in
`argocd`; workload applications can deploy only into the `mlp` namespace. The
built-in `default` project has no deployment permissions.

<!-- markdownlint-disable MD033 -->
<details>
<summary>Start the local GitOps path</summary>

This path also needs minikube, kubectl, and Helm:

```bash
make k8s-up
make echo-image
make argocd-install
make k8s-status
```

ArgoCD reads committed manifests from a git remote. A fork must supply its own
URL with `REPO_URL`; a private fork also needs the read-only deploy-key setup.
The [Kubernetes runbook](docs/runbook-k8s.md) covers both cases, image loading,
KEDA, monitoring, and the relay demo.

</details>
<!-- markdownlint-enable MD033 -->

## Real AWS

Use live AWS for brief, focused validation after the local checks pass. The M4
controller starts destroy at 2 hours 30 minutes and treats cleanup beyond 3
hours as a failed deadline. It keeps destroying if AWS cleanup runs long.
`make aws-live-run` owns that clock, stays in the foreground, and enters
cleanup after success, failure, interruption, or the destroy deadline. If
Terraform is still applying at that deadline, the controller interrupts it
before cleanup. If it cannot confirm that the apply processes have exited, it
records blocked cleanup and starts no destroy; resources may keep charging
until the owner completes the runbook's
[manual recovery](docs/runbook-aws-relay.md#controller-stopped-unexpectedly).

The AWS path needs Terraform 1.10 or newer, AWS CLI v2, `jq`, Go 1.27 or
newer, Python 3, and an AWS SSO session. The default Terraform tier contains
usage-priced resources with near-zero idle cost. `enable_rds`, `enable_eks`,
and `enable_msk`
default to `false` because they create hourly charges.

Read the [cost and teardown guide](docs/costs.md) first. The
[AWS relay runbook](docs/runbook-aws-relay.md) owns the identity checks, guarded
plan, separate authorization gates, evidence capture, abort path, and final
resource audit. No real-AWS command is part of the local quick start.

The live controller uses macOS `caffeinate` when available. Mac model, CPU, and
memory do not control the AWS duration; host availability does. Keep the Mac
powered, awake, open, and online until `make aws-live-status` reports verified
cleanup. A local controller cannot act through a power, network, or credential
failure.

<!-- markdownlint-disable MD033 -->
<details>
<summary>Terraform scope and safety boundary</summary>

- The cheap tier contains S3, SNS, SQS, 2 ECR repositories, and optional SES.
- A separate persistent stack owns the $5 monthly AWS Budget filtered to
  `Project=my-local-platform`, excluding tax. Dev cleanup cannot delete the alert.
- The live relay proof adds EKS, RDS, and MSK Serverless only when their flags
  are enabled.
- `make aws-plan` saves an exact plan and a redaction-safe summary.
- An hourly `make aws-up` refuses to run outside `make aws-live-run`.
- `make aws-runtime-bootstrap` requires that live controller, verifies the EKS
  context, and runs the idempotent MSK and RDS setup before workloads start.
- `make aws-down` destroys the dev stack. The versioned remote-state bucket is
  a separate bootstrap resource; the state bucket and cost alert survive by
  design.

</details>
<!-- markdownlint-enable MD033 -->

## Project documentation

| Need | Document |
|---|---|
| Validate an application or a shared-stack change | [Application validation](docs/application-validation.md) |
| Run or troubleshoot Compose | [Local runbook](docs/runbook-local.md) |
| Run minikube and ArgoCD | [Kubernetes runbook](docs/runbook-k8s.md) |
| Prepare the M4 AWS session | [AWS relay runbook](docs/runbook-aws-relay.md) |
| Understand AWS costs and teardown | [Cost guide](docs/costs.md) |
| Read the relay contract and sequence | [Goal](docs/goal-relay.md) and [roadmap](docs/roadmap-relay.md) |
| Inspect local and CI checks | [Repository file checks](docs/repository-file-checks.md) |
| Follow repository rules | [AGENTS.md](AGENTS.md) |

GitHub Issues and milestones hold the active backlog. The
[open issues](https://github.com/lilabrooks/my-local-platform/issues) are the
current work queue.

## Design and evidence

Each architecture decision records its verification evidence.

<!-- markdownlint-disable MD033 -->
<details>
<summary>Architecture decision index</summary>

| Decision | Status |
|---|---|
| [Local-first with ephemeral AWS](docs/adr/0001-local-first-with-ephemeral-aws.md) | Accepted |
| [floci over LocalStack](docs/adr/0002-floci-over-localstack.md) | Accepted |
| [OpenTelemetry-first observability](docs/adr/0003-otel-first-observability.md) | Accepted |
| [Real Kafka for local development](docs/adr/0004-real-kafka-not-emulated.md) | Accepted |
| [ArgoCD for GitOps](docs/adr/0005-argocd-gitops.md) | Accepted |
| [Kafka for relay delivery](docs/adr/0006-kafka-over-sqs-for-delivery.md) | Accepted |
| [KEDA scaling from consumer lag](docs/adr/0007-keda-lag-autoscaling.md) | Accepted |
| [In-cluster observability for the demo](docs/adr/0008-in-cluster-observability-for-the-demo.md) | Accepted |
| [Separate ArgoCD control and workload permissions](docs/adr/0009-separate-argocd-control-and-workload-projects.md) | Accepted |
| [Live AWS relay validation contract](docs/adr/0010-live-aws-relay-contract.md) | Accepted |

</details>
<!-- markdownlint-enable MD033 -->

## Development

Run the checks that cover your change:

```bash
make test          # race-enabled tests across the Go modules, then platform Python tests
make lint          # source, docs, infrastructure, security, and secret checks
make k8s-validate  # manifest tests and schema validation; no cluster or AWS
```

`make k8s-validate` needs Docker, Helm, and kubectl. Its first run downloads
pinned validation inputs. `make smoke` is the local round-trip gate and needs
the Compose stack running. CI runs the same core checks for pull requests; its
full job inventory is in [Repository file checks](docs/repository-file-checks.md).

| Path | Contents |
|---|---|
| `local/` | Compose stack, profiles, configuration, and seed scripts |
| `services/` | database MCP, smoke checks, echo, relay, and the test sink |
| `k8s/` | ArgoCD projects, application registrations, overlays, and validation |
| `infra/terraform/` | account bootstrap, persistent guardrails, and the guarded dev stack |
| `docs/` | runbooks, goal and roadmap documents, ADRs, and evidence |

<!-- markdownlint-disable MD033 -->
<details>
<summary>Add another application</summary>

1. Put its code in `services/<name>/`.
2. Add its local runtime and dependencies to `local/docker-compose.yml`.
3. Add repeatable setup under `local/bootstrap/`.
4. Put Kubernetes resources in `k8s/manifests/<name>/` and register an ArgoCD
   `Application` in `k8s/apps/`.
5. Add a smoke check that writes data, reads it back, and asserts the result.
6. Add Terraform only for behavior that needs a live AWS check.

Each new application needs a bounded local rehearsal of its own behavior.
Use the [application validation guide](docs/application-validation.md) to
choose the checks, reuse existing platform evidence, and decide whether an
AWS cheap-tier check or a staged hourly session is needed. An existing automated
end-to-end check can satisfy the local rehearsal when it covers the agreed path
and its dated result is recorded.

</details>
<!-- markdownlint-enable MD033 -->

## License

Licensed under the [Apache License 2.0](LICENSE).
