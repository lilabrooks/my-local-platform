# Request and result limits on the local fixtures

On November 29, 2026 UTC, both compiled CLI modes returned a tool-level
refusal at 65,537 encoded argument bytes and accepted the next ordinary
request. PostgreSQL, MySQL and MongoDB each returned a visibly truncated
result for a 49,152-byte first field. On all three, selecting only
`sequence_no` returned the two expected rows.
[Implementation examined](https://github.com/lilabrooks/my-local-platform/commit/01554748791ac7d280ebe4621b7243d0a6c045cc)

## Inputs and budgets

The host ran Go 1.27.4 on darwin/arm64. The disposable engines used
the image digests in [Compose](../../../local/docker-compose.db-mcp.yml).
Docker confirmed two CPUs and 1 GiB per engine. The seed tree was
`a4f386a48bb3fd7f8aaf8bf442d4257d2c891df1`. Each test view selected
the first two sequence numbers from the regular seed, with 49,152 ASCII
bytes in the first projected field and five in the second. The test created
and removed its own view and reader grant.

The predeclared ceiling was 192 MiB peak RSS per non-race child. Each
pair of ordinary and wide reads shared a five-second deadline. A compiled
frame-check session had 15 seconds to exit, and the test stopped on excess
RSS, unexpected results, extra dispatch or failed recovery. Parser checks
used the committed SQL seeds and ordered MongoDB filter and projection cases.

## Request intake

The compiled test child entered the CLI's actual `--catalog` or `--aws-url`
path. The signed child loaded configuration at startup using a temporary
home, empty AWS configuration files, synthetic credentials and an in-memory
HTTP transport. Calls carried client metadata and used valid `whoami`
arguments, padded with spaces inside the JSON object.

| Single child session | Catalog peak RSS, bytes | Signed peak RSS, bytes | Observed result |
|---|---:|---:|---|
| 98,304-byte frame, then 98,305 bytes | 25,821,184 | 25,903,104 | First tool succeeded. Second frame ended the session with exit 1 and the SDK frame-limit diagnostic. |
| 98,304-byte frame, then an incomplete frame at EOF | 26,509,312 | 26,050,560 | First tool succeeded. The incomplete frame ended the session with exit 1 and `unexpected EOF`. |
| Fresh session, argument limit, one byte over, ordinary control | 26,296,320 | 26,705,920 | Tool success, `refused` with `isError: true`, tool success. Both sessions exited 0. |

The first two rows used a 96 KiB test ceiling to exercise the SDK reader.
Each signed child dispatched one accepted call. Each catalog child recorded
one matching audit receipt. The failing frames produced zero additional HTTP
requests, tool results or application receipts.

At the production SDK setting, the 65,536- and 65,537-byte argument objects
occupied 65,688- and 65,689-byte frames. The catalog refusal occupied 119
bytes and its ID matched the local audit. The signed refusal occupied 71 bytes
and had no router ID. A separate counted signing test observed one credential
retrieval, one signature and one HTTP dispatch on the accepted call, zero of
each above the limit, and one each on the ordinary follow-up. An executor
test submitted a valid padded query directly and recorded zero calls to
its reader-secret callback above the limit.

The production SDK limit remains 16 MiB. This fixed sample verified the
application boundary with one metadata envelope. It supplies no maximum
envelope size for other clients. Revisit the frame setting when a selected
client and process budget can be measured together.

## Native decoding and response encoding

The database CLI was built from the implementation above with `CGO_ENABLED=0`.
A wide read and the narrow projection were offered together to the same
process. Each engine returned zero rows with `truncated: true` for the wide
read and both sequence numbers for the narrow projection. A subsequent
empty match had `truncated: false`, and the final narrow read succeeded.
All 12 replies matched metadata-only audit receipts.

| Engine | Wide / narrow compact response, bytes | Peak child RSS, bytes | Native dispatch allocated, bytes | Final encoding allocated, bytes |
|---|---:|---:|---:|---:|
| PostgreSQL 19 | 173 / 186 | 26,279,936 | 330,616 | 4,248 |
| MySQL 26.10 | 173 / 186 | 25,362,432 | 242,264 | 1,432 |
| MongoDB 9.0 | 152 / 188 | 26,656,768 | 270,632 | 512 |

The operating system reported each child's lifetime maximum RSS, bounding
memory during its decode. The allocation columns came from separate
process-wide Go `TotalAlloc` intervals around the same wide dispatch and
its final encoding. Dispatch includes driver setup, native reading and value
conversion. The encoding interval used the shorter ID `fixture-measure`, so
its final bodies were 156, 156 and 135 bytes respectively. The SDK, native
drivers and database servers can buffer a complete frame, row or cursor batch.
The 32 KiB limit governs the delivered logical tool response.

Native PostgreSQL preserved SQL null, a literal `[non-scalar]`, the integer
9007199254740993 and the date `0001-01-01`. Its floating-point NaN and
binary field returned separate typed markers. The existing native SQL
scalar tests retained all 18 fractional digits of their decimal and masked
a PostgreSQL composite and MySQL geometry. MySQL's session enabled
`NO_ZERO_DATE`, so its zero-date case remains conditional on a fixture
that permits that value.

Converter tests distinguished invalid text from a genuine Unicode replacement
character and BSON infinity from null. BSON binary and Decimal128 still
receive the non-scalar mask. A local stdio catalog with 600 distinct names
of 63 bytes refused oversized metadata and returned the ordinary single-field
description in the same session.

## Rebased implementation with pooled readers

On November 29, 2026, from 04:20:50 to 04:22:22 UTC, the commands below
ran on macOS arm64 with Go 1.27.4. The implementation incorporated the
pooled readers, cancellation and error classification. Docker confirmed
two CPUs and 1 GiB for each pinned engine before and after the demo.
The seed tree and the 192 MiB per-child ceiling were the same as in the
original run. [Measured revision](https://github.com/lilabrooks/my-local-platform/commit/e43cc593278373fbe448f7e2a8abf40ea71d3261)

| Engine | Wide / narrow response, bytes | Peak child RSS, bytes | Dispatch allocated, bytes | Final encoding allocated, bytes |
|---|---:|---:|---:|---:|
| PostgreSQL 19 | 173 / 186 | 26,574,848 | 331,816 | 640 |
| MySQL 26.10 | 173 / 186 | 25,346,048 | 287,264 | 1,464 |
| MongoDB 9.0 | 152 / 188 | 26,394,624 | 255,288 | 448 |

The wide query returned an empty, truncated result on all three engines.
The narrow projection returned both sequence numbers, the empty control
reported no truncation and the next narrow query succeeded. Each engine
matched four replies to four audit receipts. The allocation helper passed
the same 32-hex request ID through dispatch and final encoding. Its wide
bodies measured 173 bytes on SQL and 152 on MongoDB. The original helper
used a shorter ID and measured 156 and 135 bytes, respectively.

| Compiled child session | Catalog peak RSS, bytes | Signed peak RSS, bytes |
|---|---:|---:|
| Frame limit plus one byte | 25,837,568 | 26,230,784 |
| Incomplete frame at EOF | 26,181,632 | 25,788,416 |
| Fresh session and argument refusal | 25,772,032 | 26,279,936 |

The frame tests used the original 96 KiB test setting for the first two
sessions. The fresh session used the 16 MiB SDK setting, accepted 65,536
argument bytes, refused 65,537 and accepted the ordinary follow-up.
The wide and narrow database calls were offered together. Their execution
overlap, an eight-read burst and a full 16 MiB frame remain unmeasured.

The race suite and signed TLS MySQL rehearsal passed. The signed reader
counted 32 and the observer received a denial. The transaction-reader
regression returned `ambiguous_date` for a MySQL driver zero time and
`0001-01-01` for PostgreSQL. The native MySQL fixture retained
`NO_ZERO_DATE`. Teardown left zero project containers, networks or volumes
and removed all six generated logins. All checks ran locally.

## Reproduce

Run in a fresh checkout with the three fixture ports free. Set the same
container limits before capturing memory.

```bash
make db-mcp-test
MLP_RESOURCE_RSS=1 go -C services/db-mcp test -count=1 -v \
  -run '^TestCompiledFrameLimits$' ./cmd/mlp-db-mcp
make db-mcp-up
project="mlp-db-mcp-$(pwd -P | tr -d '\n' | shasum -a 256 | cut -c1-10)"
docker update --cpus 2 --memory 1g --memory-swap 1g \
  "$project-postgres-1" "$project-mysql-1" "$project-mongo-1"
MLP_RESOURCE_RSS=1 make db-mcp-demo
make db-mcp-down
```

The race suite and three-engine demo passed. After teardown, Docker returned
zero containers, volumes and networks for this checkout's project, and the
six generated login files were absent. This run used local synthetic data.
AWS deployments and shared-executor capacity have their own qualification
criteria. [#196](https://github.com/lilabrooks/my-local-platform/issues/196)
and [#198](https://github.com/lilabrooks/my-local-platform/issues/198)
