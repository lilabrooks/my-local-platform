# Personal AWS database MCP pilot

**Status, November 29, 2026.** All three signed rehearsals passed locally.
On November 28, the personal AWS identity test passed at `6e4552b`, and the
private MySQL reader counted 32 at `2ce4806`. The router denied the observer
and cleanup was verified. That result is the historical MySQL baseline.
[Private MySQL run](#private-mysql-result-november-28-2026)

## Three-engine live pilot

Test **MySQL, PostgreSQL and self-hosted MongoDB** in the personal AWS
account on the same reviewed commit. Run one private deployment at a time,
starting with a fresh MySQL run. Use the staging and hourly approvals below
for each engine. Confirm teardown before staging the next one.

| Engine | Reader target | Private port | Required signed result | Live receipt for this candidate |
|---|---|---:|---|---|
| MySQL | `pilot-mysql` | 3306 | `run_sql` returns `[[32]]` | Pending |
| PostgreSQL | `pilot-postgres` | 5432 | `run_sql` returns `[[32]]` | Pending |
| Self-hosted MongoDB | `pilot-mongodb` | 27017 | `mongo_count` returns `32` | Pending |

Complete each row with a dated receipt that names the commit and artifact
hashes. Verify the reader discovers only the listed target and gets the
expected count. The observer must discover zero targets and receive
`denied` when it names the same target. Match both calls to the router
audit and only the reader's call to the executor audit. Reconcile empty
Terraform state with the service-native AWS inventory. The live pilot is
complete when all three rows have those receipts.

## Rehearse one engine locally

From the repository root, select one synthetic database with `PILOT_ENGINE`.
The default is MySQL. Use Go, Docker with Linux amd64 support, Make, Bash,
OpenSSL, jq, `shasum`, tar, zip and unzip. Rehearse the three fixtures in turn.

```sh
PILOT_ENGINE=mysql make db-mcp-pilot-test
PILOT_ENGINE=postgres make db-mcp-pilot-test
PILOT_ENGINE=mongodb make db-mcp-pilot-test
```

The command packages two Linux arm64 Lambda binaries and the selected
Linux amd64 image. It imports that image, verifies the executor ZIP's CA
against the fixture and uses a random loopback port. A race-enabled Go test
exercises the signed handlers. The compiled stdio client then runs inside
the disposable container against a loopback HTTPS endpoint. The endpoint
verifies the two fixture signatures and supplies the corresponding IAM event.
Both paths check the count, the observer denial, the reader's denial on
another target and the failed read with an unrelated CA. Teardown checks
the container, its volumes and the temporary files.
[Local results and AWS evidence limits](../validation/2026-11-29-signed-pilot-engines.md)

To exercise the signed client with a larger dataset, run the following from
the source checkout or extracted starter on a local Docker socket.

```sh
(
  set -e
  for engine in mysql postgres mongodb; do
    PILOT_ENGINE="$engine" PILOT_LOCAL_SCALE=1 bash services/db-mcp/pilot/rehearse.sh
  done
)
```

After the signed client verifies 32 ready readings out of 64, the local fixture
owner appends 131,072 records behind the same reader view. A fresh native
reader and the compiled signed client check 131,136 total, 32 ready, 131,072
in the added cohort, 8,192 at station `scale-07` and one with sequence 81.
The observer and the database reader keep their existing grants. The larger
cohort lives in that run's temporary volume. The AWS package contains the
64-record bootstrap. [Larger signed rehearsal results](../validation/2026-11-29-signed-local-scale.md)

Both the router and the executor reserve audit capacity before sending work
downstream. An entitled caller receives `unavailable` if either component
cannot record its outcome. An executor `ok` record can precede a router
failure that withholds the rows from the caller. Correlate both components
by request ID. The pilot verifier requires a healthy audit record for each
expected outcome. An unverified identity still receives HTTP 403. If the
router recovers from a failed audit of that denial, it records
`audit_state: "response_denied"` with `denied` in both `attempted_outcome`
and `outcome`. [Audit failures and recovery](../README.md#when-the-audit-destination-stops-reading)

`make db-mcp-test` covers role/session handling, target-scoped tools and the
audit verifier with delayed, missing and unexpected log records. Terraform
mock plans check identity only, package staging, hourly dispatch, private
dependencies and the selected Availability Zone. Run `make terraform-check`
for those and the existing platform stacks.

## What the two roles can do

The stdio bridge signs a POST to a public HTTPS Lambda function URL. AWS_IAM
authenticates it. The router reads the account, assumed-role session ARN and
immutable role ID from the AWS event. The reader sees the selected target. The
observer sees an empty target list. Each tool that names a target goes
through the same grant check. Session names appear in audit and can be chosen
by the caller. The two roles establish role-level access.
[Function URL authentication](https://docs.aws.amazon.com/lambda/latest/dg/urls-auth.html)
and [role session identifiers](https://docs.aws.amazon.com/IAM/latest/UserGuide/reference_policies_variables.html#principaltable)

Only the router's role can invoke the executor within the pilot's roles.
Both caller roles explicitly deny direct Lambda invocation. An existing
administrator or principal with independent direct-invoke permission is
trusted with the event it can submit. Inspect effective permissions on both
functions, qualifiers and role trust before staging. Choose one trusted
operator from this account. Federated employee identity and cross-account
access require a separate qualification.

## Prepare the candidate

Use a clean checkout of the reviewed commit. Save artifacts outside git in
a new private directory. The hourly package includes the synthetic server's
TLS private key. Each packaging run creates a new seven-day certificate.
Set the same engine for packaging, rehearsal, the saved Terraform plan and
the signed verifier. Start with `mysql`. Repeat with `postgres` and then
`mongodb` in their respective runs, using the same source commit.

```sh
export PILOT_ENGINE=mysql
export TF_VAR_pilot_engine="$PILOT_ENGINE"
candidate_dir="$HOME/db-mcp-pilot-candidate-$PILOT_ENGINE"
bash services/db-mcp/pilot/package.sh hourly "$candidate_dir"
bash services/db-mcp/pilot/rehearse.sh "$candidate_dir"
make db-mcp-build
```

Keep the three printed SHA-256 values with the commit and budget decision.
The rehearsal checks the archive's portable image tag, architecture, the CA
in the executor ZIP, and at least two remaining hours on the CA and leaf.
Repeat it against those exact files immediately before hourly approval.
Use `package.sh identity` when preparing only the router.

| Supplied by | Delivery and first usable observation | Cleanup owner |
|---|---|---|
| Build checkout | The Go module pins pgx v5.13.0, MySQL driver v1.11.0, MongoDB driver v2.10.1 and Lambda Go v1.55.1. Terraform locks the AWS provider. The ZIPs contain an executable named `bootstrap` for `provided.al2023`. | Operator retires private local artifacts. |
| IAM and Lambda | Two roles trust the specified operator. The router gets immutable role IDs and no DB credentials. Both profiles must return their own STS ARN through signed `whoami`. | Pilot Terraform state owns the roles, policies, functions, URL and log groups. |
| Optional package stage | Private versioned S3 object holds the selected pinned amd64 image, seed and TLS leaf. Bucket policy restricts reads to the operator and fixture role. EC2 fetches the exact version through an S3 gateway endpoint and verifies its SHA-256 before loading the image. | Pilot bucket is dedicated to this run. Teardown includes versions and delete markers. |
| Hourly compute | Resolve the regional recommended x86_64 ECS-optimized AL2023 AMI and record its image ID, name, owner and Docker version. Check the selected image supplies Docker, AWS CLI, OpenSSL, tar and sha256sum. Its systemd seed job runs after Docker and cloud-init. First useful signal is the fixture-ready line on the EC2 console. | Pilot state owns one `t3.small`, its encrypted 30 GiB gp3 root volume and instance profile. |
| Private database and reader | Fixture generates both passwords on the host. After TLS, count and grant checks it writes the reader password to Secrets Manager. Only the executor role can get the current value within the runtime roles. Its ZIP carries the selected engine's CA. One interface endpoint serves Secrets Manager. Security groups allow the executor to reach that engine's single port in one VPC and AZ. | Pilot state owns the VPC, two private subnets, security groups, endpoints and secret. Track Lambda-managed network interfaces until deletion. |

The local demo and the hourly fixture use the digest pinned in the
[fixture Compose file](../../../local/docker-compose.db-mcp.yml).
Resolve the AMI before signing off. Keep the same image ID in the saved
plan. A version change requires a fresh comparison.
[AMI metadata](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/retrieve-ecs-optimized_AMI.html)
and [ECS service startup ordering](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/ecs-agent-install.html)

## Stage and check identity

1. Obtain approval for staging mutations. Check the personal AWS identity in
   `us-east-1`, current shared budget notifications, exact remaining allowance
   and M4 state/inventory. Export `PILOT_OPERATOR_PROFILE` for the approved
   operator profile. From the repository root initialize the pilot backend
   with `make db-mcp-pilot-init AWS_PROFILE_NAME="$PILOT_OPERATOR_PROFILE"`.
   It verifies the account's existing state bucket, the fixed
   `envs/db-mcp-pilot/terraform.tfstate` key and the default workspace. The
   backend enables encryption and locking.
   Use this entry point before reviewing a plan or starting teardown. Capture
   the empty pilot inventory before creating anything.
2. In `infra/terraform/envs/db-mcp-pilot` of the reviewed upstream checkout,
   supply the operator's account-local **IAM role or user ARN** and
   `router_zip`. Record the resolved region, state key and package hash in
   the saved plan. The identity stage contains the router, caller roles and
   logging. Supplying `fixture_bundle = { path = ..., sha256 = ... }` adds
   the private package bucket and object. Leave `hourly` null at this stage.
   Apply only the reviewed plan under the staging approval.
   [Pilot Terraform root](https://github.com/lilabrooks/my-local-platform/tree/4617c73a581bd7587fee9a638d7b8b63965b822a/infra/terraform/envs/db-mcp-pilot)
3. Use the two returned role ARNs in separate named AWS profiles with the
   approved source profile. Set a distinct, fixed `role_session_name` in
   each so the CLI and Go SDK report the same session ARN. Export
   `PILOT_READER_PROFILE`, `PILOT_OBSERVER_PROFILE` and `PILOT_URL` from
   this deployment. The operator needs `logs:FilterLogEvents` on the router
   log group and, in the hourly phase, the executor log group. The two caller
   profiles keep their existing permissions. Run the bounded check below.
   The live verifier requires
   actual AWS access denial on direct invocation, both signed identities,
   the reader's granted target, empty observer discovery and denial on a
   known target. In the cheap stage the entitled query reports `unavailable`.

```sh
MLP_USE_REAL_AWS=1 PILOT_PHASE=identity go -C services/db-mcp test \
  -tags=awspilot -count=1 -timeout=3m -v -run '^TestLivePilot$' ./internal/pilot
```

The verifier queries CloudWatch with the operator profile and the six
returned request IDs. Allow up to 75 seconds for delivery. Each router
record must match its caller, operation and outcome. Keep the IDs, phase
and verdict with the run. Missing delivery, an unreadable group or a
different assumed-role identity leaves the proof incomplete. If a check
fails, collect available metadata by ID within the cleanup deadline.
Avoid saving raw AWS events, signed headers, result rows or credentials.

**End identity staging here by default.** After the evidence check, destroy
from the pilot backend and reconcile the router, URL, caller/runtime roles
and policies, log group and any staged bucket, object versions and delete
markers with empty pilot state. Retain the stage only if the owner has
scheduled an hourly session and recorded a cleanup owner and expiry.
Destroy if the slot slips past that expiry. Complete cleanup before any
Relay M4 session. Its inventory counts `/aws/lambda/mlp-db-mcp-router` even
when no hourly infrastructure exists.

### Identity result, November 28, 2026

At commit `6e4552b`, the `TestLivePilot` command above matched both signed
`whoami` responses to STS. The reader discovered `pilot-mysql` and received
`unavailable` on `run_sql` because the executor was absent. The observer saw
an empty target list and received `denied` on the same query. AWS denied
direct Lambda invocation for both roles. CloudWatch matched all six request
IDs to the expected caller, operation and outcome.

Teardown began 55 seconds after provisioning started. At 22:07:17 UTC, 84
seconds after the start, all nine resources were gone. The pilot state had
zero addresses and no lock. AWS confirmed removal of the function, URL,
three roles, three inline policies and log group. The shared M4 runtime
inventory was empty. The private run receipt is stored at
`.evidence/db-mcp/20261128T220553Z/identity.json`.

## Hourly run and cost

The candidate targets `us-east-1`. For one hour, the observed list rate for
a Linux `t3.small` is about $0.021. The single interface endpoint adds
about $0.01, 30 GiB of gp3 about $0.0033 and one secret about $0.00056.
The S3 gateway endpoint has no hourly fee. The November 28 MySQL archive
measured about 284 MiB. Allow for S3 requests/storage, endpoint data, Lambda, logs,
and partial endpoint hours. With up to 100 short calls and prompt teardown,
**$0.06 is the estimate for the in-region work** before tax and credits.
Include outbound data transfer for the operator's S3 readback when pricing a run.
Before each run, price the selected engine's measured archive size,
check its startup deadline on the selected AMI and assign a fresh ceiling
and cleanup window. Tear down one pilot before staging the next engine.
[EC2](https://aws.amazon.com/ec2/instance-types/t3/),
[EBS](https://aws.amazon.com/ebs/pricing/),
[PrivateLink](https://aws.amazon.com/privatelink/pricing/),
[Secrets Manager](https://aws.amazon.com/secrets-manager/pricing/),
[Lambda](https://aws.amazon.com/lambda/pricing/),
[S3 pricing](https://aws.amazon.com/s3/pricing/) and
[S3 gateway endpoints](https://docs.aws.amazon.com/vpc/latest/privatelink/vpc-endpoints-s3.html)

Before selecting the hourly subnets, record the AZ IDs that list a
`t3.small` offering and advertise the Secrets Manager interface endpoint.
Use the same operator profile and region for both read-only lookups.

```sh
aws ec2 describe-instance-type-offerings --profile "$PILOT_OPERATOR_PROFILE" \
  --region us-east-1 --location-type availability-zone-id \
  --filters Name=instance-type,Values=t3.small --query 'InstanceTypeOfferings[].Location'
aws ec2 describe-vpc-endpoint-services --profile "$PILOT_OPERATOR_PROFILE" \
  --region us-east-1 --service-names com.amazonaws.us-east-1.secretsmanager \
  --query 'ServiceDetails[0].{ids:AvailabilityZoneIds,names:AvailabilityZones}'
```

If the endpoint lookup returns zone names only, map them in the same account
with `aws ec2 describe-availability-zones` and its `ZoneName` and `ZoneId`
fields. Select a common ID excluding Lambda's limited-capacity `use1-az3`.
Record the time and selected ID. A missing common zone ends the hourly
preflight. [Lambda AZ guidance](https://docs.aws.amazon.com/lambda/latest/dg/configuration-vpc-endpoints.html)

Review a saved hourly plan using the same stage inputs and
`hourly = { ami_id = ..., availability_zone_id = ..., executor_zip = ... }`.
Both the EC2 database subnet and the Lambda/Secrets Manager endpoint subnet
must show the chosen AZ ID in the plan. Confirm the AMI, SG references,
exact artifact version, CA hash, role permissions,
resource tags and cleanup coverage. Download that S3 object version as the
operator and compare its SHA-256 to the qualified archive. The November 28
MySQL run used a $0.25 ceiling across its two attempts, a 25-minute destroy
deadline and a further 35 minutes for cleanup. For each new run, record its
approved cap, proof cutoff, destroy deadline and cleanup owner against the
shared $5 monthly allowance. Verify the AWS
balance before approval. AWS budget notifications are delayed.

Poll status about once a minute. Check instance status and Lambda state as
soon as each exists. Check the EC2 console for the fixture-ready or failed
line. This job has an eight-minute startup deadline. Begin cleanup if proof
cannot start by the approved cutoff (minute 20 in the November 28 run).
Run the same command with `PILOT_PHASE=hourly`.
Require the signed count of 32 and direct denial on *both* functions for
*both* roles. The verifier also queries the executor group with all six IDs.
It requires the reader's query and checks again five seconds after both
groups show complete delivery. An executor record for the observer or a
discovery call fails the check. Record this bounded observation before
destroying the one-day log groups. Stop on a confirmed missing prerequisite, wrong identity,
wrong result, unexpected grant, or a missed deadline.

Interrupt an active Terraform apply with SIGINT and allow it to exit before
starting cleanup. Destroy from the pilot's own state. Capture IDs during
the run, including EBS volumes and service-owned ENIs. Reconcile an empty
state with native inventory for Lambda functions and URL, CloudWatch log
groups, caller/runtime roles and policies, instance profile, instance,
volumes, ENIs, endpoints, subnets, security groups, VPC, secret and
dedicated bucket and all object versions. Check by name, tags and captured
IDs for partial creates. A missing permission leaves that check outstanding.
Continue cleanup beyond the reserve when necessary. Lambda can take up to
20 minutes to release an unused network interface. Verify the existing
M4 inventory before ending the session and check delayed billing separately.
[Lambda ENI lifecycle](https://docs.aws.amazon.com/lambda/latest/dg/configuration-vpc.html)
and [shared application validation](https://github.com/lilabrooks/my-local-platform/blob/4617c73a581bd7587fee9a638d7b8b63965b822a/docs/application-validation.md)

### Private MySQL result, November 28, 2026

At `6e4552b`, EC2 rejected the Secrets Manager endpoint policy with
`InvalidPolicyDocument` before the database instance launched. IAM Access
Analyzer had reported no errors. AWS gave no field-level reason. Teardown began
after 4 minutes 39 seconds. At 22:45:19 UTC, both Terraform states and the
pilot's AWS inventory were empty. The receipt for this attempt is
`.evidence/db-mcp/20261128T221937Z/mysql.json`.

The retry at `2ce4806` used two endpoint policy statements. Each requires
an exact `aws:PrincipalArn` match on the same reader secret. The fixture role
can publish a version and the executor role can read it. The regression test
failed on the original policy. All six Terraform pilot tests and the Docker
TLS rehearsal passed with the fix. AWS accepted the policy in `use1-az1`.
The operator and the EC2 fixture both verified the staged archive's SHA-256.
The fixture on the private `t3.small` verified TLS, counted 32 ready readings
and confirmed MySQL denied a base-table read and a zero-row update.

The hourly command used the compiled MCP bridge and two assumed roles.

```sh
MLP_USE_REAL_AWS=1 PILOT_PHASE=hourly go -C services/db-mcp test \
  -tags=awspilot -count=1 -timeout=3m -v -run '^TestLivePilot$' ./internal/pilot
```

The reader discovered only `pilot-mysql` and got `[[32]]` from `run_sql`.
The observer discovered zero targets and got `denied` when it named the
same target and submitted the same query. AWS denied all four direct Lambda
invocation permission checks. CloudWatch matched all six requests at the
router. Of those six request IDs, only the reader's `run_sql` appeared at the
executor through the final five-second recheck. CloudTrail recorded successful `PutSecretValue` by the
fixture and `GetSecretValue` by the executor. Both events carried a VPC
endpoint ID.

Teardown started at 22:58:00 UTC, 11 minutes 36 seconds after provisioning
began. Terraform removed all 39 managed resources. At 23:18:11 UTC, 20 minutes
11 seconds into the 35-minute cleanup window, AWS showed the instance
terminated and all three captured network interfaces gone. The pilot's
remaining compute, IAM, network, secret, log and S3 inventory was empty,
including object versions and multipart uploads. The pilot and M4 states
each had zero managed resources and no lock. Both temporary caller profiles
and the local fixture archive were removed. The private retry receipt is
`.evidence/db-mcp/20261128T224624Z/mysql.json`.

The owner approved US$0.25 for both attempts combined. The estimate reserved
US$0.07 for the first attempt and US$0.12 for the retry, including outbound
S3 transfers and a full hour of compute and endpoint charges for the retry.
The shared project budget showed US$0.00 posted at cleanup. Final charges
were still pending. [AWS Budgets updates](https://docs.aws.amazon.com/cost-management/latest/userguide/budgets-managing-costs.html)
