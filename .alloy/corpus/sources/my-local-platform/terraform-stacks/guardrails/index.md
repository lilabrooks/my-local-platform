---
title: guardrails
category: terraform-stack
tags: [terraform, guardrails, budget, cost-control, aws]
related: []
last_verified: "2026-09-10"
complexity: basic
source: "my-local-platform:terraform-stack/guardrails"
source_ref: "0cf0ab7a66675b327e2aa0b687661bf7b31a1ea3"
source_hash: "d2ae5d4fadaada0afdb73839d38f0b3c234e3f386d377ea0caa7d94cf18ece44"
source_contract: "8ecb45136757311303af103ac38d9d5af02e2702e1e8058d460aa7c246aae0a4"
---

# guardrails

## Purpose

`guardrails` is a self-contained Terraform root module (own `main.tf`,
`variables.tf`, `outputs.tf`, S3 backend) that provisions a persistent AWS
Budget as an account-level cost guardrail. Per the comment at the top of
`main.tf`, it is deliberately kept as its own stack, separate from
`envs/dev`, specifically so that the dev environment's live-run cleanup
cannot tear down or "forget" this alert:

> Persistent account guardrails. This stack is separate from envs/dev so the
> live-run cleanup cannot remove its forgotten-resource alert.

## Resources

- **`aws_budgets_budget.live_aws`** — an AWS Budgets budget named
  `mlp-live-aws-monthly`:
  - `budget_type = "COST"`, `limit_amount = "5"`, `limit_unit = "USD"`,
    `time_unit = "MONTHLY"` — a hard $5/month cost cap.
  - Three `notification` blocks, all delivered by email to
    `var.budget_alert_email`:
    - `ACTUAL` spend `GREATER_THAN` `80` `PERCENTAGE`
    - `ACTUAL` spend `GREATER_THAN` `100` `PERCENTAGE`
    - `FORECASTED` spend `GREATER_THAN` `100` `PERCENTAGE`
  - `lifecycle { prevent_destroy = true }` — Terraform refuses to destroy
    this resource, so a plan/apply that would remove the budget fails
    instead of silently dropping the guardrail.
- **Provider/backend:** `aws` provider pinned to `~> 6.0` (Terraform
  `>= 1.10`), region `var.region`, with `default_tags` of
  `Project = "my-local-platform"`, `ManagedBy = "terraform"`,
  `Stack = "guardrails"`. State is stored via an S3 `backend "s3" {}` block
  (backend config is supplied externally — no bucket/key/region literals
  appear in this stack's own files).

**Variables** (`variables.tf`):

| Variable | Type | Default | Validation |
|---|---|---|---|
| `region` | `string` | `"us-east-1"` | must equal `"us-east-1"` (error: "The live AWS contract uses us-east-1.") |
| `budget_alert_email` | `string` | *(none — required)* | must match `^[^@[:space:]]+@[^@[:space:]]+$` (a syntactically valid email) |

**Outputs** (`outputs.tf`):

| Output | Value | Description |
|---|---|---|
| `budget_name` | `aws_budgets_budget.live_aws.name` | "Persistent budget required by every hourly plan and apply." |

## Guardrails

- **Nothing in this stack is opt-in or disabled by default.** Unlike
  hourly-billable stacks, the single resource here (the monthly budget) is
  unconditionally provisioned — there is no toggle variable gating it. The
  guardrail is meant to always exist once applied.
- **`terraform.tfvars.example`** documents the one operator input that must
  be supplied before `apply`: copy it to `terraform.tfvars` (gitignored) and
  set `budget_alert_email` to an address you actively monitor; the example
  also pins `region = "us-east-1"`.
- **`tests/budget.tftest.hcl`** runs a mocked (`mock_provider "aws" {}`),
  `plan`-only test named `persistent_budget_matches_the_live_aws_contract`
  that must pass before a real apply is trusted. It asserts three contracts:
  1. The budget's name is exactly `"mlp-live-aws-monthly"` (error: "The
     guardrail budget name changed.").
  2. The budget stays a $5/month USD budget — `limit_amount == "5"`,
     `limit_unit == "USD"`, `time_unit == "MONTHLY"` (error: "The guardrail
     budget must remain a $5 monthly USD budget.").
  3. The set of notifications is exactly `{ACTUAL:GREATER_THAN:80:PERCENTAGE,
     ACTUAL:GREATER_THAN:100:PERCENTAGE, FORECASTED:GREATER_THAN:100:PERCENTAGE}`
     (error: "The guardrail budget notifications changed.").
- **`lifecycle.prevent_destroy = true`** on `aws_budgets_budget.live_aws` is
  itself a guardrail: it blocks any plan/apply that would destroy the
  budget, independent of the test suite.

## Related

No other corpus documents were available to cross-reference at authoring
time (the bundle's Cross-Reference Context reported none).

> ⚠️ GAP: the S3 backend's bucket/key/region are not visible in this unit's
> source files (the `backend "s3" {}` block is empty here); provenance for
> the actual backend configuration was not verifiable from this bundle.
