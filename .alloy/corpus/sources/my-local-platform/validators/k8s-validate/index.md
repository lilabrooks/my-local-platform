---
title: "k8s-validate"
category: validator
tags: [k8s-validate, validator, kubernetes, argocd, keda, aws, kustomize, kafka, grafana, go-test]
related: []
last_verified: "2026-09-10"
complexity: advanced
source: "my-local-platform:validator/k8s-validate"
source_ref: "bfe5625dd6c31ca6da1697e30c924b7f44f6898a"
source_hash: "2f80485d281f48c5bfbd8c73a93c23d79657f802d07a4212c2a62b1f8192a1de"
source_contract: "73615594ade50a5984637c110f2e95434913b5a3848ab0291df214ab1a6720af"
---

# k8s-validate

## Purpose

`k8s-validate` (`k8s/validate`) is a Go test-only module: every file is a
`_test.go`, there is no `main` package, and it is run with `go test`
(`make k8s-validate` and CI both run it with `-count=1`, since the tests read
YAML through `kubectl kustomize` and Go's test cache keys on Go sources, not on
the manifests it renders). It asserts properties of Kubernetes manifests,
ArgoCD project/application objects, and a Grafana dashboard that are committed
elsewhere in the repo, rather than implementing application logic itself.

Its checks fall into six files, each covering a different surface:

- `argocd_projects_test.go` — ArgoCD `AppProject`/`Application` manifests and
  the install scripts that apply them.
- `aws_test.go` — the AWS-only Kustomize components under `k8s/aws`, the
  Python renderer that generates the AWS ArgoCD root/runtime/replay objects,
  and the Terraform/Dockerfile pieces those objects depend on.
- `dashboard_test.go` — the Grafana dashboard ConfigMap rendered from
  `k8s/manifests/monitoring`.
- `graceperiod_test.go` — the SIGTERM/drain timing contract between relay's
  own shutdown-sequence config and each Deployment's
  `terminationGracePeriodSeconds`.
- `manifests_test.go` — the shared render/discovery harness plus
  general-purpose Kustomize invariants that apply to every manifest directory.
- `scaledobject_test.go` — KEDA `ScaledObject` `maxReplicaCount` versus the
  Kafka partition counts each scaler's trigger is bound to.

## What it validates

### ArgoCD projects and applications (`argocd_projects_test.go`)

Reads the ArgoCD manifests under `../argocd` (`k8s/argocd`) as YAML and
asserts:

- `default-project.yaml` defines an `AppProject` named `default` that grants
  no source repos, source namespaces, or destinations, has explicitly empty
  cluster- and namespace-resource whitelists, and a namespace-resource
  blacklist of exactly `{group: "*", kind: "*"}` — i.e. the default project
  can deploy nothing (`TestDefaultProjectHasNoPermissions`).
- `root-project.yaml` defines `AppProject` `mlp-root`, scoped to source
  `__REPO_URL__`, destination `https://kubernetes.default.svc`/`argocd`, no
  cluster-resource whitelist, and a namespace-resource whitelist of exactly
  `{group: argoproj.io, kind: Application}` — the root project can only create
  ArgoCD `Application` objects in the `argocd` namespace
  (`TestRootProjectCanOnlyCreateApplicationsInArgoCD`).
- `project.yaml` defines `AppProject` `mlp`, scoped to destination namespace
  `mlp`, a cluster-resource whitelist limited to the `mlp` `Namespace` object,
  and a namespace-resource whitelist of `{group: "*", kind: "*"}` — workload
  applications stay inside the `mlp` namespace
  (`TestWorkloadProjectStaysInsideMLPNamespace`).
- `root-app.yaml` defines `Application` `root`, using project `mlp-root`,
  source path `k8s/apps`, and destination `argocd`
  (`TestRootApplicationUsesRootProject`).
- Every `../apps/*.yaml` child `Application` uses project `mlp`, the same
  repo URL as `install.sh`'s `REPO_URL` default, and destination
  `https://kubernetes.default.svc`/`mlp`
  (`TestChildApplicationsUseWorkloadProject`).
- `install.sh` pins `ARGOCD_VERSION="v3.5.1"` with no override permitted
  (no `${ARGOCD_VERSION:-...}` pattern), and the repo-root `Makefile`'s
  default `REPO_URL` matches the same value `install.sh` defaults to
  (`TestArgoCDInstallUsesConsistentRepoAndRequiredVersion`).
- `install.sh` and `repo-creds.sh` apply `root-project.yaml`, the root
  Application, `project.yaml`, and `default-project.yaml` in that fixed order
  (`TestArgoCDScriptsPreserveProjectMigrationOrder`).

A failure here means an ArgoCD project could grant more access than intended,
or the bootstrap scripts could apply manifests out of the order the
migration depends on.

### AWS-only manifests and generated ArgoCD objects (`aws_test.go`)

Renders each `../aws/<component>` Kustomize directory (every subdirectory of
`k8s/aws` with its own `kustomization.yaml`) and asserts:

- No component renders an `Ingress`; every `Service` is `ClusterIP` — AWS
  workloads stay private (`TestAWSWorkloadsKeepIdentityAndExposureBoundaries`,
  first half).
- `relay-ingest`, `relay-deliver`, and `sink` Deployments use the
  matching `serviceAccountName` (`relay-ingest`, `relay-deliver`, `sink`).
- In `relay`: a `ServiceAccount` named `relay-bootstrap` exists;
  `relay-ingest` has `replicas: 2`; `relay-deliver` declares no `replicas`
  field at all (KEDA must be the only replica authority); both `relay-ingest`
  and `relay-deliver` containers use the fixture image
  `example.invalid/mlp-dev/relay@sha256:<64 zeros>` and get exactly two
  `envFrom` entries, `relay-runtime` (ConfigMap) then `relay-secrets`
  (Secret); the `relay` render itself defines no `ConfigMap` or `Secret` (the
  AWS overlay owns those elsewhere) (same test, second half).
- `sink`'s container uses fixture image
  `example.invalid/mlp-dev/sink@sha256:<64 zeros>`.
- The `relay-msk` `TriggerAuthentication` uses AWS Pod Identity
  (`provider: aws`, `identityOwner: keda`) with exactly those two fields — no
  static or role credentials — and the `relay-deliver` `ScaledObject` scales
  `1..12` with its Kafka trigger metadata set to
  `bootstrapServers: __MSK_BOOTSTRAP_BROKERS__`,
  `consumerGroup: relay-deliver`, `topic: mlp.relay.deliveries`,
  `awsRegion: us-east-1`, `sasl: aws_msk_iam`, `tls: enable`, an
  `authenticationRef` of `relay-msk`, and a `consumerGroup` matching
  `RELAY_CONSUMER_GROUP` in `../aws/runtime-configmap.example.yaml`
  (`TestAWSKEDAUsesOperatorPodIdentityAndRelayGroup`).
- `scripts/render-aws-k8s.py application --commit ... --relay-image ...
  --sink-image ... --msk-bootstrap ...` generates an ArgoCD `Application`
  under project `mlp-root`, `targetRevision` set to the given commit, source
  path `k8s/apps/aws`, runtime-object annotations
  `mlp.dev/runtime-config-map: relay-runtime` and
  `mlp.dev/runtime-secret: relay-secrets`, and a Kustomize `images`/`patches`
  override that (as JSON) contains the commit, relay image, sink image, and
  MSK bootstrap value. Rendering that generated root through `kubectl
  kustomize` down through `k8s/apps/aws` → `k8s/aws/relay` / `k8s/aws/sink`
  confirms the pinned commit, relay/sink images, and MSK bootstrap value all
  propagate to the final Deployments and the `relay-deliver` `ScaledObject`
  (`TestGeneratedAWSRootPinsRevisionImagesAndMSK`).
- `scripts/render-aws-k8s.py runtime --msk-bootstrap ...` generates a
  `relay-runtime` `ConfigMap` whose `data` equals the tracked
  `../aws/runtime-configmap.example.yaml` contract with `KAFKA_BOOTSTRAP`
  overridden to the given value
  (`TestGeneratedAWSRuntimeMatchesTheTrackedContract`).
- `../apps/aws` (the AWS app-of-apps) renders exactly 4 child `Application`
  objects — `relay` (path `k8s/aws/relay`), `sink` (`k8s/aws/sink`),
  `monitoring` (`k8s/manifests/monitoring`), `telemetry` (`k8s/aws/telemetry`)
  — each under project `mlp`, `targetRevision: __GIT_COMMIT__`, and
  destination `https://kubernetes.default.svc`/`mlp`
  (`TestAWSChildApplicationsStayInsideWorkloadProject`).
- `scripts/render-aws-k8s.py replay --commit ... --relay-image ... --since
  earliest` generates a `Job` in namespace `mlp` running as
  `relay-deliver`, using the relay image with command `/relay-replay`, and
  an `envFrom` that includes `relay-runtime` but no `secretRef`
  (`TestGeneratedAWSReplayUsesDeliverIdentityAndNoSecret`).
- No file tracked under `../aws` contains a 12-digit AWS account id or an ECR
  (`.dkr.ecr.`) / MSK (`.kafka-serverless.`) endpoint — the tracked AWS
  manifests stay account-agnostic
  (`TestAWSTrackedFilesContainNoAccountSpecificEndpoint`).
- `../aws/runtime-configmap.example.yaml` carries the full relay runtime
  contract (`KAFKA_AUTH_MODE: aws_msk_iam`, `AWS_REGION: us-east-1`,
  `DEPLOYMENT_ENVIRONMENT: aws`, `RELAY_TOPIC: mlp.relay.deliveries`,
  `RELAY_DLQ_TOPIC: mlp.relay.deliveries.dlq`,
  `RELAY_CONSUMER_GROUP: relay-deliver`,
  `OTEL_EXPORTER_OTLP_ENDPOINT: http://otel-collector:4317`), and
  `../aws/runtime-secret.example.yaml` declares both `DATABASE_URL` and
  `RELAY_SIGNING_SECRET` keys (`TestAWSRuntimeObjectsCarryTheRelayContract`).
- `../../infra/terraform/envs/dev/identities.tf` maps Pod Identity for
  `relay-bootstrap`, `relay-ingest`, `relay-deliver` (all namespace `mlp`),
  and `keda-operator` (namespace `keda`) to matching service accounts;
  includes `kafka-cluster:CreateTopic` / `kafka-cluster:DescribeTopic`
  permissions plus references to `local.delivery_topic_arn` and
  `local.dead_letter_topic_arn`; and gives `sink` no Pod Identity role
  (`TestAWSPodIdentityNamesMatchTerraform`).
- Relay's own shared topic file (`../../services/relay/internal/bootstrap/topics.txt`)
  declares exactly 2 topics, and their names/partition counts match
  `delivery_topic`/`dead_letter_topic` and
  `delivery_partitions`/`dead_letter_partitions` in
  `../../infra/terraform/envs/dev/runtime_contract.tf`
  (`TestAWSRelayTopicContractMatchesSharedBootstrap`).
- `../../services/relay/Dockerfile` downloads the RDS trust bundle with a
  checksum (`ADD --checksum=sha256:` from
  `https://truststore.pki.rds.amazonaws.com/us-east-1/us-east-1-bundle.pem`)
  and copies it into the final image at
  `/etc/ssl/certs/rds-us-east-1-bundle.pem`; `../../tools/m4-bootstrap/main.go`
  references that same path as `rdsRootCertificatePath`; and the bootstrap
  Job's `jobActiveDeadline` (seconds, in `m4-bootstrap/main.go`) is strictly
  greater than the bootstrap binary's own `bootstrapTimeout` (minutes, in
  `../../services/relay/cmd/relay-bootstrap/main.go`) converted to seconds —
  the Job must not be killed before the binary's own timeout elapses
  (`TestRelayImageCarriesTheRDSBundleAndOutlivesTheBootstrapBinary`).
- Relay's runtime ConfigMap points `OTEL_EXPORTER_OTLP_ENDPOINT` at the
  in-cluster collector; the `otel-collector` `ConfigMap` rendered from
  `../aws/telemetry` forwards to `endpoint: tempo:4317`; `../monitoring-values-aws.yaml`
  configures exactly one Grafana `additionalDataSources` entry pointing at
  `http://tempo.mlp.svc.cluster.local:3200`, with no `auth.anonymous` key set;
  and `grafana`, `prometheus`, and `alertmanager` all stay `ClusterIP` with
  ingress disabled (`TestAWSTelemetryFeedsTempoAndGrafana`).

A failure here means an AWS-specific manifest or one of the objects the
`render-aws-k8s.py` renderer generates has drifted from the identity,
exposure, autoscaling, or observability contract the AWS deployment path
depends on.

### Grafana dashboard ConfigMap (`dashboard_test.go`)

The dashboard exists once, as JSON, at
`../../local/config/grafana/provisioning/dashboards/relay.json`; Compose's
Grafana reads that file directly, while the in-cluster Grafana can only read
it via a sidecar-collected ConfigMap, so a second copy is generated into
`k8s/manifests/monitoring`. These tests keep the two copies from drifting and
check the dashboard's contract with things that link to it:

- The `grafana-dashboard-relay` ConfigMap rendered from
  `k8s/manifests/monitoring` has a `data["relay.json"]` value that is
  byte-for-byte identical to the source file — catches an edit to
  `relay.json` that wasn't followed by
  `scripts/gen-dashboard-configmap.sh` / `make monitoring-dashboard`
  (`TestDashboardConfigMapMatchesTheSourceFile`).
- The ConfigMap payload parses as JSON, has `uid: relay-delivery` (the demo
  and runbook link to `/d/relay-delivery`), has at least one panel, and at
  least one panel query references each of `relay_group_members`,
  `relay_group_unassigned_members`, and `relay_topic_partitions_unassigned`
  (`TestDashboardPayloadKeepsItsContractWithTheDemo`).
- The panel titled "Age of the broker measurement" has exactly one query
  target, whose expression includes `or vector(999999999)` (a value for when
  no ingest scrape exists), and a value mapping that renders `999999999` as
  red text "NO INGEST SCRAPED"
  (`TestDashboardFreshnessPanelMakesAnAbsentIngestScrapeVisible`).
- The ConfigMap carries the label `grafana_dashboard: "1"` — without it the
  in-cluster Grafana's sidecar never collects the ConfigMap and the panels
  are silently absent (`TestDashboardConfigMapCarriesTheSidecarLabel`).

A failure here means the two Grafana instances (Compose and in-cluster) would
show different panels, or the in-cluster dashboard would be invisible or miss
the alerting signal the demo depends on.

### Delivery shutdown timing versus the grace period (`graceperiod_test.go`)

Both tests render every manifest directory (`manifestDirs`, shared with
`manifests_test.go`) and read relay's own shutdown-sequence config from
`github.com/lilabrooks/my-local-platform/relay/config`, rather than a copied
constant table, so a change to what a relay deployment's timing "means"
cannot leave these assertions passing against stale numbers.

- `TestDeliveryScheduleFitsInsideRecordDeadlineAndGracePeriod`: for every
  container whose `RELAY_MODE` env var (inline or via a ConfigMap
  `envFrom`) is `deliver`, resolves the effective `RELAY_RETRY_DELAYS` and
  `RELAY_DELIVERY_TIMEOUT` (default `2s`), parses the retry schedule with
  `config.ParseRetrySchedule`, checks it via
  `schedule.ValidateStallBudget` against the record-drain deadline read from
  `config.ShutdownStepTimeout(config.DeliverShutdownSequence(),
  config.ShutdownDeliverRecordDrain)`, then asserts the schedule's
  `WorstCase` duration is strictly less than the Deployment's
  `terminationGracePeriodSeconds` (defaulting to Kubernetes' own 30s when the
  field is absent). Fails the whole test if no `RELAY_MODE=deliver` container
  is found in any manifest directory, so a broken discovery can't pass
  vacuously.
- `TestStallBudgetFitsInsideTheGracePeriod`: for both `deliver` and `ingest`
  modes, sums relay's own ordered shutdown steps
  (`config.DeliverShutdownSequence()` / `config.IngestShutdownSequence()`)
  via `config.ShutdownDrainBudget`, and asserts that total is strictly less
  than each matching Deployment's grace period. Fails if either mode has no
  matching container across all manifest directories.

A failure in either test means a KEDA scale-down (or any pod termination)
could `SIGKILL` a delivery consumer mid-record, leaving its Kafka offset
uncommitted and the record redelivered — the tests' own comments point to
`docs/adr/0006-kafka-over-sqs-for-delivery.md` for the at-least-once
rationale this timing exists to protect. What this does **not** prove is that
relay actually exits inside its budget — only that the deadlines relay
*configures* sum to less than the grace period; unbounded work is out of
scope for this arithmetic check.

### Shared harness and general Kustomize invariants (`manifests_test.go`)

Provides `manifestDirs` (every subdirectory of `k8s/manifests` with its own
`kustomization.yaml`, discovered rather than hardcoded — the file's own
package comment notes an earlier hardcoded list would have left new modules
with silently zero coverage), `render` (shells out to `kubectl kustomize` and
splits/parses the YAML documents — deliberately not a reimplementation of
Kustomize), `kindsOf`, `name`, and `nested`, which `aws_test.go`,
`graceperiod_test.go`, and `scaledobject_test.go` all reuse. It also asserts,
over every discovered manifest directory:

- `TestDeploymentSelectorExcludesManagedBy` — a Deployment's immutable
  `spec.selector.matchLabels` never carries
  `app.kubernetes.io/managed-by` (which would make every manifest apply
  fail after the first one with "field is immutable"), and does match on
  `app.kubernetes.io/name`.
- `TestPodTemplateCarriesManagedBy` — the pod template's own labels do carry
  `app.kubernetes.io/managed-by: argocd`.
- `TestContainerHasProbes` — every container declares both a
  `readinessProbe` and a `livenessProbe`.
- `TestLocalImagesAreNotPulledFromARegistry` — any container image tagged
  `:dev` (no registry host, no digest) has `imagePullPolicy: IfNotPresent`.
- `TestServiceSelectorsMatchSomePod` — every Service's selector matches at
  least one Deployment's pod template labels in the same directory (else the
  Service has no endpoints).

A directory that has a `kustomization.yaml` but renders no `Deployment` must
be listed in `nonWorkloadDirs` (currently only `monitoring`, whose Deployments
belong to `kube-prometheus-stack` rather than being synced from this repo —
see `docs/adr/0008-in-cluster-observability-for-the-demo.md`) or the suite
fails; this is deliberately a fixed exception list rather than a blanket skip,
so a genuinely new no-workload directory still fails until someone adds it.

A failure here means a manifest could break on a second `kubectl apply`, ship
without health probes, load an image the cluster can never pull, or expose a
Service with no working endpoints.

### KEDA ScaledObject scale ceilings versus partition counts (`scaledobject_test.go`)

Parses topic-to-partition-count maps from two sources — `topic <name>
<partitions>` lines in `../../local/bootstrap/kafka-topics.sh`, and
`<name> <partitions>` lines in the shared
`../../services/relay/internal/bootstrap/topics.txt` — failing if a topic name
appears in both. Then, across every `ScaledObject` rendered from
`manifestDirs()` plus every `../aws/<component>` directory,
`TestScaledObjectMaxReplicasMatchesPartitionCount` asserts that for each
`apache-kafka` trigger, `spec.maxReplicaCount` exactly equals the partition
count of the topic named in that trigger's metadata (failing if the trigger
names a topic neither source declares). Per the tests' own reference to
`docs/adr/0007-keda-lag-autoscaling.md`, this is deliberate: a consumer group
cannot usefully exceed its topic's partition count (extra pods sit idle), and
a ceiling set below it silently limits throughput in a way nothing else in
the manifest would reveal.

A failure here means a `ScaledObject`'s scale ceiling and its topic's actual
partition count have drifted apart — either KEDA will scale pods that can
never be assigned work, or the ceiling is quietly capping throughput below
what the topic could support.

## Related

> ⚠️ GAP: No other corpus documents exist yet to cross-reference (this is the
> first unit documented in this corpus). The tests reference
> `docs/adr/0006-kafka-over-sqs-for-delivery.md`,
> `docs/adr/0007-keda-lag-autoscaling.md`, and
> `docs/adr/0008-in-cluster-observability-for-the-demo.md`, but those ADRs
> were not part of this unit's context bundle and their content is
> unverified here.
