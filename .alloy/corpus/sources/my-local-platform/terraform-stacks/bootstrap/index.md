---
title: "Bootstrap"
category: terraform-stack
tags: [terraform-stack, bootstrap, terraform, aws, s3, remote-state, tfstate]
related: []
last_verified: "2026-09-10"
complexity: basic
source: "my-local-platform:terraform-stack/bootstrap"
source_ref: "cb9db316b7d7537e7795041cafd4727d88b9428a"
source_hash: "ea54d5f2aa32055933e35486d2843c9f4482bfa62967a61e300c36db38617b41"
source_contract: "8ecb45136757311303af103ac38d9d5af02e2702e1e8058d460aa7c246aae0a4"
---

# bootstrap

## Purpose

`bootstrap` is a one-time Terraform root module that provisions the remote-state
backend every other Terraform stack in this repo depends on: an S3 bucket to
hold their `.tfstate` files. Per the module's own header comment, it is meant
to be run once and never again:

```
cd infra/terraform/bootstrap
AWS_PROFILE=aws-public-change-feed terraform init && terraform apply
```

This stack cannot store its own state in the bucket it is creating, so it
deliberately keeps its state as a local file, `bootstrap.tfstate`, which is
committed to `.gitignore` rather than pushed to any backend.

## Resources

| Resource | Type | Notes |
|---|---|---|
| `aws_s3_bucket.state` | `aws_s3_bucket` | Bucket name is `mlp-tfstate-${data.aws_caller_identity.current.account_id}`, scoping the globally-unique bucket name to the AWS account. Carries `lifecycle { prevent_destroy = true }`. |
| `aws_s3_bucket_versioning.state` | `aws_s3_bucket_versioning` | Versioning `status = "Enabled"` on the state bucket. |
| `aws_s3_bucket_server_side_encryption_configuration.state` | `aws_s3_bucket_server_side_encryption_configuration` | Default SSE-S3 (`AES256`) encryption. |
| `aws_s3_bucket_public_access_block.state` | `aws_s3_bucket_public_access_block` | All four public-access-block flags (`block_public_acls`, `block_public_policy`, `ignore_public_acls`, `restrict_public_buckets`) set `true`. |
| `data.aws_caller_identity.current` | data source | Supplies the account ID used in the bucket name. |

**Provider requirements** (`main.tf`): Terraform `>= 1.10`; `hashicorp/aws` `~> 6.0`. The `aws` provider is configured with `region = var.region` and `default_tags` of `Project = "my-local-platform"`, `ManagedBy = "terraform"`, `Stack = "bootstrap"`.

### Variables

| Variable | Type | Default | Description |
|---|---|---|---|
| `region` | `string` | `"us-east-1"` | AWS region for the state backend. |

### Outputs

| Output | Description | Value |
|---|---|---|
| `state_bucket` | "Put this in the backend block of every other stack." | `aws_s3_bucket.state.id` |

## Guardrails

Every resource in this stack is created unconditionally — there is no
variable or flag that disables part of it by default, unlike the "opt-in,
disabled by default" pattern the terraform-stack category otherwise expects
for billable resources. The stack's own comments justify this: an empty S3
bucket "bills under $0.01/month", so there is no meaningfully billable
resource here to gate behind an opt-in.

The safety guardrails that do exist are structural, in `main.tf` itself:

- `aws_s3_bucket.state` carries `lifecycle { prevent_destroy = true }` — the
  comment above it calls state files "the crown jewels: losing one orphans
  real infrastructure."
- `aws_s3_bucket_public_access_block.state` blocks all four public-access
  vectors on the bucket.
- `aws_s3_bucket_server_side_encryption_configuration.state` enforces default
  SSE-S3 (AES256) encryption on every object.
- A `trivy:ignore:AWS-0132` directive is placed on the encryption-configuration
  resource (not the bucket) to accept SSE-S3 over a customer-managed KMS key,
  with an explicit cost rationale (a CMK adds "$1/month plus request charges"
  for "one person's dev state files").

> ⚠️ GAP: The rule pack also asks which resources are disabled by default and
> what `*.tftest.hcl` assertions gate a real apply. No `*.tfvars.example` file
> and no `tests/*.tftest.hcl` file exist under `infra/terraform/bootstrap` (the
> bundle's Included Files list only surfaced `main.tf`, `outputs.tf`, and
> `variables.tf`) — this stack has neither an example tfvars file nor a test
> suite to verify against, and this cannot be confirmed from the available
> source.

## Related

> ⚠️ GAP: No existing corpus documents were available for cross-referencing —
> the bundle's Cross-Reference Context reported none. The sibling
> `terraform-stack` units `dev` and `guardrails` (declared in
> `.alloy/alloy.config.yaml` under `infra/terraform/envs/{name}` and
> `infra/terraform/guardrails`) are the natural neighbors of this stack once
> documented, but no corpus doc exists yet to link to.
