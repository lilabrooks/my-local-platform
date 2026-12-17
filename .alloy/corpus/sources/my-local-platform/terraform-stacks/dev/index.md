---
title: dev
category: terraform-stack
tags: [terraform, aws, dev, infrastructure, cost-guardrails, ecr, sns, sqs, eks, msk, rds]
related: []
last_verified: "2026-09-10"
complexity: advanced
source: "my-local-platform:terraform-stack/dev"
source_ref: "ffe3badd226e18dfe489cbb1591786da3d910b6b"
source_hash: "191e190ea23451d3293426ac05630cc2ce52d517cc7146407206fe178bca3760"
source_contract: "8ecb45136757311303af103ac38d9d5af02e2702e1e8058d460aa7c246aae0a4"
---

# dev

## Purpose

`infra/terraform/envs/dev` is a self-contained Terraform root module (its own
`main.tf`, `variables.tf`, `outputs.tf`) that provisions real AWS resources for
guarded, short-lived live-AWS validation runs of the platform. It uses the S3
backend populated by `make aws-init` (state config comes from
`infra/terraform/bootstrap`; the source comment on `main.tf` warns that
keeping the backend active prevents a real apply from silently falling back to
ignored local state, and that older local state should migrate via
`make aws-init AWS_INIT_ARGS=-migrate-state`).

The stack is deliberately split by cost into two tiers:

- **Cheap tier** — serverless, pay-per-request, roughly $0/month when idle.
  Always created.
- **Flag-gated tier** — billed per hour whether or not it is used, and
  `false` by default. Opting in costs real money continuously until torn
  down.

A comment in `main.tf` instructs operators to run `terraform destroy` (or
`make aws-down`, per `terraform.tfvars.example`) at the end of a session.

> ⚠️ GAP: `main.tf`'s header comment references `docs/costs.md` for cost
> detail; that file is not part of this bundle's Source Files and its content
> is unverified here.

## Resources

### Always created (cheap tier)

From `main.tf`:

- **`aws_s3_bucket.artifacts`** — build-artifacts bucket named
  `mlp-${var.environment}-artifacts-${account_id}`, with `force_destroy =
  true` so dev data can actually be torn down.
  - `aws_s3_bucket_public_access_block.artifacts` blocks all four public-access
    vectors (ACLs, policy, and both "ignore"/"restrict" toggles).
  - `aws_s3_bucket_lifecycle_configuration.artifacts` expires objects after 30
    days and aborts incomplete multipart uploads after 7 days.
  - Two Trivy findings are explicitly accepted in-source rather than fixed:
    `AWS-0132` (no customer-managed KMS key — SSE-S3/AES256 is judged
    sufficient for artifacts that expire in 30 days) and `AWS-0090` (no
    versioning — deliberate, since this bucket holds disposable build output;
    the comment notes the Terraform *state* bucket in `bootstrap/` is
    versioned instead, "which is where it actually matters").
- **`aws_sns_topic.events`** — encrypted with the AWS-managed KMS key
  (`alias/aws/sns`); `AWS-0136` (customer-managed key) is accepted for the
  same $1/month-per-key reasoning as the S3 bucket.
- **`aws_sqs_queue.events_dlq`** — dead-letter queue, 14-day (maximum)
  message retention, SSE-SQS (no KMS key, no request charges).
- **`aws_sqs_queue.events`** — SSE-SQS, redrive policy to the DLQ above with
  `maxReceiveCount = 5`.
- **`aws_sns_topic_subscription.events_to_sqs`** — subscribes the queue to
  the topic with `raw_message_delivery = true`.
- **`aws_sqs_queue_policy.events`** — grants the SNS service principal
  `sqs:SendMessage` on the queue, scoped by an `ArnEquals` condition to this
  topic's ARN specifically. The source comment notes that without this policy
  the subscription exists but every delivery silently fails.
- **`aws_ecr_repository.image`** (`for_each` over `["relay", "sink"]`) — one
  immutable-tag repository per service (`image_tag_mutability = "IMMUTABLE"`),
  `force_delete = true`, `scan_on_push = true`. The comment notes
  `make echo-image` already stamps a unique short git SHA per push, so
  immutability costs nothing in practice but rejects an accidental
  double-push of a fixed tag like `latest`.
  - `aws_ecr_lifecycle_policy.image` (`for_each` over the repositories above)
    keeps only the last 10 images per repository.
- **`aws_ses_email_identity.sender`** — created only when
  `var.ses_sender_email != ""` (`count = ... ? 0 : 1`). Verifying an email
  identity (vs. a domain) needs only a click on AWS's confirmation email.

### Flag-gated (opt-in, hourly-billed)

`main.tf`'s header comment documents three flags, each `false` by default:

| Flag | Approx. cost | What it turns on |
|---|---|---|
| `enable_rds` | ~$15/month | `db.t4g.micro`, single-AZ |
| `enable_eks` | ~$115/month | $73 control plane + 2× `t3.medium` + NAT gateway |
| `enable_msk` | ~$0.77/hour | MSK Serverless + 13 topic partitions |

> ⚠️ GAP: the actual resource definitions for the RDS instance, the EKS
> module, the VPC module, the MSK Serverless cluster, the IAM Pod Identity
> roles/associations, the sink-signing secret, and the `runtime_contract`
> validation resource are not in this bundle's Source Files — the rule pack's
> file patterns pull only the literal `main.tf`, so these flag-gated
> resources evidently live in other `.tf` files in the same directory (not
> matched by that pattern). Everything below about them is inferred only from
> what `outputs.tf` and `tests/runtime.tftest.hcl` reference and assert, not
> from reading their implementations.

From `outputs.tf`, the stack exposes (conditioned on the matching flag where
noted):

- `bucket` — the artifacts bucket ID.
- `topic_arn` — the SNS events topic ARN.
- `queue_url` — the SQS events queue URL.
- `ecr_repository_urls` — map of `relay`/`sink` → repository URL.
- `rds_endpoint` — RDS endpoint (`enable_rds`), else `null`.
- `rds_master_secret_arn` — ARN of the AWS-managed RDS master secret
  (`enable_rds`); explicitly documented as the ARN only, not the secret value.
- `sink_signing_secret_arn` — ARN of an empty Secrets Manager container
  (`enable_eks`); the value itself is staged outside Terraform.
- `eks_cluster_name` — EKS cluster name (`enable_eks`).
- `kubeconfig_command` — the literal `aws eks update-kubeconfig --name
  <cluster> --region <region>` command to point `kubectl` at the cluster
  (`enable_eks`).
- `msk_bootstrap_brokers` — MSK Serverless IAM bootstrap brokers
  (`enable_msk`).
- `pod_identity_role_names` — map of service-account name → IAM role name.
- `runtime_budget_name` — the budget name checked by "the guarded plan and
  apply" (see Guardrails).
- `runtime_shape` — a non-secret summary object used by "the reviewed-plan
  resource and cost gate": `region`, `hourly_enabled`, the three `enable_*`
  flags, `expected_hourly_usd`, a fixed `maximum_hourly_usd = 1.25`, an `eks`
  sub-object (`kubernetes_version`, `node_capacity_type`, `node_desired`,
  `node_maximum`), and a `kafka` sub-object (`delivery_topic`,
  `delivery_partitions`, `dead_letter_topic`, `dead_letter_partitions`,
  `total_partitions`).

### Input variables

From `variables.tf`:

| Variable | Default | Notes |
|---|---|---|
| `region` | `"us-east-1"` | AWS region. |
| `environment` | `"dev"` | Resource name prefix. |
| `ses_sender_email` | `""` | Empty disables SES; verifying requires clicking AWS's confirmation link. |
| `budget_alert_email` | `""` | Deprecated no-op, kept only so an older `terraform.tfvars` can migrate without an undeclared-variable error; the comment says to configure the guardrails stack instead. |
| `enable_rds` | `false` | ~$15/month; local Postgres in docker-compose is the free alternative. |
| `enable_eks` | `false` | ~$115/month; minikube is the free alternative. |
| `enable_msk` | `false` | ~$0.77/hour before throughput charges; local Kafka is the free alternative. |
| `eks_kubernetes_version` | `"1.35"` | The guarded plan/apply require `STANDARD_SUPPORT` for this version. |
| `eks_operator_cidr` | `""` | Required (single IPv4 `/32`) when `enable_eks` is true; validated in-source to be empty or a valid `/32` CIDR. |

## Guardrails

`terraform.tfvars.example` (copy to `terraform.tfvars`, which is gitignored)
documents the same defaults above and repeats the operational guardrail in
comments: all three `enable_*` flags "cost real money by the hour" and should
be left `false` "unless you are actively working on them", with
`make aws-down` run when finished. It also warns not to commit a real
operator address for `eks_operator_cidr` — discover it "at staging time".

`tests/runtime.tftest.hcl` mocks the AWS provider (caller identity, partition,
region, IAM session context, IAM policy documents, plus fixed-ARN mocks for
the MSK cluster, SNS topic, and SQS queue) and defines these guardrail runs,
all against `command = plan` unless noted:

1. **`default_plan_has_no_hourly_resources`** — asserts the default plan
   contains no VPC, EKS, RDS, or MSK resources; that exactly the `relay` and
   `sink` ECR repositories exist; and that `runtime_shape.hourly_enabled ==
   false`.
2. **`legacy_budget_email_is_a_no_op`** — setting the deprecated
   `budget_alert_email` to a legacy address must not change
   `runtime_budget_name` (asserted to stay `"mlp-live-aws-monthly"`) or enable
   hourly resources.
3. **`live_runtime_matches_the_accepted_shape`** — with
   `eks_operator_cidr` set and `enable_eks`/`enable_msk`/`enable_rds` all
   `true` (subnet, node-security-group and MSK-security-group IDs are
   overridden to fixed values for the plan): asserts exactly one VPC, EKS
   cluster, RDS instance, and MSK cluster; exactly four Pod Identity
   roles/associations (`relay-bootstrap`, `relay-ingest`, `relay-deliver` in
   namespace `mlp`, and `keda-operator` in namespace `keda`); an MSK ingress
   rule admitting only port 9098 from the EKS node security group, over the
   private subnets; the `runtime_contract` resource's cluster/topic/group ARN
   inputs matching exactly; `eks.kubernetes_version == "1.35"`,
   `node_capacity_type == "SPOT"`, `node_desired == 2`, `node_maximum == 3`
   (asserted in-source as matching "ADR 0010's fixed node shape");
   `kafka.delivery_partitions == 12`, `dead_letter_partitions == 1`,
   `total_partitions == 13` (asserted as "ADR 0010's 13-partition shape");
   and `expected_hourly_usd <= maximum_hourly_usd` (the fixed $1.25/hour cap
   from `outputs.tf`).
4. **`eks_and_msk_without_rds_has_the_workload_boundary`** — EKS+MSK without
   RDS must still retain the sink-signing secret, all four Pod Identity
   associations, and the MSK-from-EKS ingress boundary.
5. **`eks_requires_an_operator_cidr`** — `enable_eks = true` with no
   `eks_operator_cidr` is expected to fail specifically on the
   `terraform_data.runtime_contract[0]` resource.
6. **`partial_msk_apply_does_not_create_eks_or_rds`** (`command = apply`) —
   `enable_msk = true` alone must create exactly the VPC and the MSK cluster,
   never EKS, RDS, or any Pod Identity role.
7. **`partial_msk_state_returns_to_the_cheap_tier`** (`command = apply`) —
   after the prior apply, disabling the MSK flag must remove the VPC, the MSK
   cluster, and the `runtime_contract`, returning to the cheap tier only.

> ⚠️ GAP: "ADR 0010" is cited by name inside the test assertions' error
> messages as the source of the fixed EKS node shape and the 13-partition
> Kafka shape; the ADR document itself is not part of this bundle and its
> content is unverified here.

## Related

> ⚠️ GAP: this is the first corpus document authored for the
> `my-local-platform` source's `terraform-stack` category — the bundle's
> Cross-Reference Context reported no existing corpus documents to link, and
> `Derived builds_on` was underivable (no pinned central corpus reachable
> locally). No `related` entries could be verified against real corpus files;
> update this section once sibling terraform-stack docs (`bootstrap`,
> `guardrails`) or the `relay`/`sink` service docs exist.
