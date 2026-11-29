terraform {
  required_version = ">= 1.10, < 2.0"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
  backend "s3" {
    key          = "envs/db-mcp-pilot/terraform.tfstate"
    region       = "us-east-1"
    encrypt      = true
    use_lockfile = true
  }
}

variable "operator_arn" {
  description = "Existing IAM user or role allowed to assume the two synthetic pilot roles."
  type        = string
  validation {
    condition     = can(regex("^arn:aws:iam::[0-9]{12}:(role|user)/[A-Za-z0-9+=,.@_/-]+$", var.operator_arn))
    error_message = "Supply one explicit commercial-partition IAM principal ARN."
  }
}
variable "pilot_engine" {
  description = "One private synthetic engine per deployment. Use the same selection for packaging and verification."
  type        = string
  default     = "mysql"
  validation {
    condition     = contains(["mysql", "postgres", "mongodb"], var.pilot_engine)
    error_message = "Select mysql, postgres or mongodb."
  }
}
variable "pilot_dataset" {
  type    = string
  default = "canonical"
  validation {
    condition     = contains(["canonical", "expanded"], var.pilot_dataset)
    error_message = "Select canonical or expanded."
  }
}
variable "pilot_seed_revision" {
  description = "Reviewed SHA-256 of the seed manifest for the approved engine and dataset."
  type        = string
  validation {
    condition     = can(regex("^[a-f0-9]{64}$", var.pilot_seed_revision))
    error_message = "Supply the qualified seed manifest SHA-256."
  }
}
variable "router_zip" {
  description = "Path to the locally qualified Linux arm64 Lambda ZIP."
  type        = string
}
variable "fixture_bundle" {
  description = "Optional immutable Linux amd64 fixture tar and its expected SHA-256 for separately approved package staging."
  type        = object({ path = string, sha256 = string })
  default     = null
  validation {
    condition     = var.fixture_bundle == null ? true : can(regex("^[a-f0-9]{64}$", var.fixture_bundle.sha256))
    error_message = "Supply the SHA-256 from the qualified fixture bundle."
  }
}
variable "hourly" {
  description = "Separately approved private database session. Null runs only the signed identity stage."
  type        = object({ ami_id = string, availability_zone_id = string, executor_zip = string, startup_minutes = optional(number, 8), volume_gib = optional(number, 30) })
  default     = null
  validation {
    condition     = var.hourly == null ? true : alltrue([for n in [var.hourly.startup_minutes, var.hourly.volume_gib] : n > 0 && n == floor(n)])
    error_message = "Use positive whole GiB and minutes for the approved fixture."
  }
  validation {
    condition     = var.hourly == null ? true : can(regex("^ami-[a-f0-9]{17}$", var.hourly.ami_id))
    error_message = "Pin a regional ECS-optimized AL2023 x86_64 AMI."
  }
  validation {
    condition = var.hourly == null ? true : (
      can(regex("^use1-az[1-9][0-9]*$", var.hourly.availability_zone_id)) &&
      var.hourly.availability_zone_id != "use1-az3"
    )
    error_message = "Select a verified us-east-1 Availability Zone ID other than the limited-capacity use1-az3."
  }
  validation {
    condition     = var.hourly == null || var.fixture_bundle != null
    error_message = "Stage the qualified fixture bundle before selecting an hourly session."
  }
}
provider "aws" {
  region              = "us-east-1"
  allowed_account_ids = [split(":", var.operator_arn)[4]]
  default_tags {
    tags = { Project = "my-local-platform", Environment = "dev", ManagedBy = "terraform", Ephemeral = "true", Application = "db-mcp" }
  }
}
locals {
  account = split(":", var.operator_arn)[4]
  name    = "mlp-db-mcp"
  lambda_trust = jsonencode({ Version = "2012-10-17", Statement = [{
    Effect = "Allow", Action = "sts:AssumeRole", Principal = { Service = "lambda.amazonaws.com" }
  }] })
  executor_arn = "arn:aws:lambda:us-east-1:${local.account}:function:${local.name}-executor"
}

resource "aws_iam_role" "caller" {
  for_each = toset(["reader", "observer"])
  name     = "${local.name}-${each.key}"
  assume_role_policy = jsonencode({ Version = "2012-10-17", Statement = [{
    Effect = "Allow", Action = "sts:AssumeRole", Principal = { AWS = var.operator_arn }
  }] })
}
resource "aws_iam_role_policy" "caller" {
  for_each = aws_iam_role.caller
  name     = "signed-url-only"
  role     = each.value.id
  policy = jsonencode({ Version = "2012-10-17", Statement = [
    { Effect = "Allow", Action = "lambda:InvokeFunctionUrl", Resource = aws_lambda_function.router.arn,
    Condition = { StringEquals = { "lambda:FunctionUrlAuthType" = "AWS_IAM" } } },
    { Effect = "Allow", Action = "lambda:InvokeFunction", Resource = aws_lambda_function.router.arn,
    Condition = { Bool = { "lambda:InvokedViaFunctionUrl" = "true" } } },
    { Effect = "Deny", Action = "lambda:InvokeFunction", Resource = [aws_lambda_function.router.arn, "${aws_lambda_function.router.arn}:*", local.executor_arn, "${local.executor_arn}:*"],
    Condition = { BoolIfExists = { "lambda:InvokedViaFunctionUrl" = "false" } } }
  ] })
}
resource "aws_iam_role" "router" {
  name               = "${local.name}-router"
  assume_role_policy = local.lambda_trust
}
resource "aws_cloudwatch_log_group" "router" {
  name              = "/aws/lambda/${local.name}-router"
  retention_in_days = 1
}
resource "aws_iam_role_policy" "router" {
  name = "router"
  role = aws_iam_role.router.id
  policy = jsonencode({ Version = "2012-10-17", Statement = concat([
    { Effect = "Allow", Action = ["logs:CreateLogStream", "logs:PutLogEvents"], Resource = "${aws_cloudwatch_log_group.router.arn}:*" }
    ], var.hourly == null ? [] : [
    { Effect = "Allow", Action = ["lambda:InvokeFunction"], Resource = local.executor_arn }
  ]) })
}
locals {
  router_environment = {
    PILOT_ACCOUNT       = local.account
    PILOT_ENGINE        = var.pilot_engine
    PILOT_DATASET       = var.pilot_dataset
    PILOT_SEED_REVISION = var.pilot_seed_revision
    READER_ROLE_ID      = aws_iam_role.caller["reader"].unique_id
    OBSERVER_ROLE_ID    = aws_iam_role.caller["observer"].unique_id
    EXECUTOR_ARN        = var.hourly == null ? "" : local.executor_arn
  }
}

resource "aws_lambda_function" "router" {
  function_name    = "${local.name}-router"
  role             = aws_iam_role.router.arn
  filename         = var.router_zip
  source_code_hash = filebase64sha256(var.router_zip)
  runtime          = "provided.al2023"
  architectures    = ["arm64"]
  handler          = "bootstrap"
  timeout          = 25
  memory_size      = 128
  environment { variables = local.router_environment }
  depends_on = [aws_iam_role_policy.router]
}
resource "aws_lambda_function_url" "router" {
  function_name      = aws_lambda_function.router.function_name
  authorization_type = "AWS_IAM"
}
output "signed_url" {
  value       = aws_lambda_function_url.router.function_url
  description = "Use --aws-url with the reader and observer profiles."
}
output "caller_roles" {
  value = { for name, role in aws_iam_role.caller : name => role.arn }
}
output "pilot_engines" {
  description = "Planned Lambda engine selections, available even while generated role IDs or the secret ARN are unknown."
  value       = { router = local.router_environment.PILOT_ENGINE, executor = one(module.hourly[*].pilot_engine) }
}

output "pilot_profiles" {
  value = {
    router   = [local.router_environment.PILOT_DATASET, local.router_environment.PILOT_SEED_REVISION]
    executor = one(module.hourly[*].pilot_profile)
  }
}
