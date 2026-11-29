# Which answers change across the three local databases?

On November 29, 2026, the reader returned three rows for `label = 'cafe'` on
MySQL and one each on PostgreSQL and MongoDB. Native queries from the same
reader accounts returned the same IDs. Two different instants also rendered
as the same MySQL timestamp when the reader's session used New York time.
These are results from the three standalone Docker fixtures. [Tested revision][rev]

## Fixture and reader

Each engine held six synthetic rows in `semantics_samples`. IDs 1–4 held
`'cafe'`, `'Cafe'`, `'café'` and `'cafe '` (one trailing ASCII space). On SQL, IDs 5
and 6 both held NULL. On MongoDB, ID 5 contained an explicit BSON null and
ID 6 omitted the field. Only IDs 1 and 2 had timestamps.

The fixture owner created the data and exposed the named fields through
`semantics_rows`. A separate native client used the same view-only account
as the compiled MCP over stdio. All three native readers received permission
denials for a base-table/collection read and a base update targeting an
absent ID. The tests removed the view, its grant or role, and the base
data. [SQL fixture and controls][sql] · [MongoDB fixture and controls][mongo]

| Local server | Label and comparison settings | Time fields |
|---|---|---|
| PostgreSQL 19.0 | `VARCHAR(32)` with the database default, `en_US.utf8` in the pinned Alpine image | `timestamp with time zone`; `timestamp without time zone` |
| MySQL 26.10.0 | `VARCHAR(32)`, `utf8mb4_0900_ai_ci` (NO PAD) | `TIMESTAMP`; `DATETIME` |
| MongoDB 9.0.8 | BSON string, null or absent; the collection and view had simple binary collation | BSON Date in epoch milliseconds; a separate BSON string for local wall time |

## Equality, groups and ordering

| Query or operation | PostgreSQL | MySQL | MongoDB |
|---|---|---|---|
| IDs equal to `'cafe'` | 1 | 1, 2, 3 | 1 |
| IDs equal to `'cafe '` | 4 | 4 | 4 |
| Group by label, group sizes from smallest to largest | 1, 1, 1, 1, 2 | 1, 2, 3 | 1, 1, 1, 1, 2 |
| IDs ordered by ascending label, nulls first, then ascending ID | 5, 6, 2, 1, 4, 3 | 5, 6, 1, 2, 3, 4 | 5, 6, 2, 1, 4, 3 |

On the pinned PostgreSQL Alpine image, the default musl `en_US.utf8`
collation and explicit `COLLATE "C"` gave the PostgreSQL order above.
A native control using deterministic ICU `en-US` on the same server ordered
the IDs as 5, 6, 1, 2, 3, 4. All three collations matched only ID 1 for
`label = 'cafe'`.

SQL used `GROUP BY label` and `ORDER BY label ASC NULLS FIRST, id ASC`.
The native MySQL control used its ascending null order. MongoDB used
`$group` with `$sum: 1` and the ordered sort document `{"label":1,"id":1}`
for the ID sequence. The unique ID resolves ties between equivalent labels.
The MySQL collation groups the case and accent variants together and
distinguishes the trailing space. Keep the approved view's collation in
the target contract when callers depend on exact matches or group counts.

Native SQL `IS NULL` selected 5 and 6. The MCP projected both as JSON
`null` when asked for those IDs and refused the `IS NULL` predicate, which
its SQL grammar does not accept. On MongoDB, `{"label":null}` selected
5 and 6, and `{"label":{"$ne":null}}` selected 1–4. Projection preserved
the distinction between `{"id":5,"label":null}` and `{"id":6}`. The native
reader separately counted one BSON null and one missing field.

## Two instants in the repeated hour

The seed used Unix seconds `1730611800` and `1730615400`, one hour apart.
Both map to 01:30 on November 3, 2024 in `America/New_York`. The independent
UTC SQL readers recovered both epochs, the server-side New York conversion
returned 01:30 twice, and the native MongoDB reader recovered the two exact
BSON millisecond values.

Every value in the next table starts with `2024-11-03T`. The MCP child
process ran with `TZ=UTC`. PostgreSQL used pgx v5.13.0 with the database
session in UTC. MySQL used go-sql-driver/mysql v1.11.0 with
`ParseTime=true`, the driver's default UTC location, and the server session
zone shown below. MongoDB used mongo-driver v2.10.1 and primary read
preference on a standalone server. [Driver pins][drivers]

| Reader | Rendered `instant_at` for IDs 1, 2 | Rendered `wall_time` for both |
|---|---|---|
| PostgreSQL, UTC | `05:30:00+00:00`, `06:30:00+00:00` | `01:30:00` |
| MySQL, original `SYSTEM` with system UTC | `05:30:00`, `06:30:00` | `01:30:00` |
| MySQL, `America/New_York` | `01:30:00`, `01:30:00` | `01:30:00` |
| MySQL, explicit `+00:00` | `05:30:00`, `06:30:00` | `01:30:00` |
| MongoDB, BSON Date rendered in UTC | `05:30:00`, `06:30:00` | `01:30:00` (stored text) |

The original PostgreSQL and MySQL projections each used one database
session for both calls (IDs 2050 and 305 in the race-enabled run).
The MySQL fixture owner then changed the new-session default in two
controlled phases. A fresh native reader and a fresh MCP opened in each
phase. Repeated MCP calls used connection 307 in New York time and 309 in
explicit UTC. Even native `UNIX_TIMESTAMP(instant_at)` on this *view*
returned `1730611800` for both IDs in New York time. The UTC session
returned the two seed epochs. Cleanup restored and read back the original
global setting. MongoDB repeated the read through one stdio client;
the test did not identify a physical MongoDB socket.

If a MySQL target promises distinguishable instants, qualify new reader
sessions in UTC and repeat the check on a reused connection. The driver
location alone did not preserve that distinction. Returning a reviewed
epoch field is another option to qualify on the target view.

In a separate native control on the pinned MySQL image, ordinary, `MERGE`
and `TEMPTABLE` views projecting the timestamp all returned the earlier
epoch twice when the New York session applied `UNIX_TIMESTAMP` to it.
A view that computed `UNIX_TIMESTAMP(instant_at) AS epoch` directly from
the base table returned both original epoch values in that same session.

## Type mismatches and precision

The first run used PostgreSQL 18, MySQL 8.4 and MongoDB 8.0 image pins.
The 64-row `readings` fixture reproduced both comparisons on the versions
listed above. PostgreSQL and MySQL rejected both tested mismatches. MongoDB
returned a successful zero for each. [Original results][original] · [Original image pins][old-pins]

| Predicate | PostgreSQL | MySQL | MongoDB |
|---|---|---|---|
| `station = 0` (stored text) | `invalid_query` | `refused` | 0 |
| `watts > 'abc'` (stored number) | `invalid_query` | `refused` | 0 |
| `watts > 10.5` | 63 | 63 | 63 |

The same issue affects dates. The exact offset-free timestamp text returned
for MongoDB ID 1 matched zero BSON Date values through the MCP and through
a native string predicate. The native typed date matched one. The MCP
refused an Extended JSON `$date` argument. Where callers must filter by
instant, qualify an approved view field with an agreed scalar type, such
as integer epoch milliseconds, against a known matching row.

The existing checks also retained the 18-place SQL decimal
`1.234567890123456789` as a string. MongoDB accepted a representable
double comparison and refused a filter value that would change at double
precision. [Precision and scalar checks][demo]

## Reproduce and remove the fixtures

The host used Go 1.27.4 on macOS arm64. The runtime came from
[`52f2bf7`][runtime] and the test harness from [`d648ae1`][rev]. The
[Compose file][compose] pins all three images by digest. Run these commands
from the repository root.

```bash
make db-mcp-build db-mcp-up
go -C services/db-mcp test -tags=integration -race -count=1 -v \
  -run '^TestDemo(CrossEngineSemantics|Stdio|NativeGrants|MongoDoubleFilter|SQLScalarTypes)$' \
  ./internal/dbmcp
make db-mcp-demo
make db-mcp-down
go -C services/db-mcp run ./cmd/db-mcp-fixtures -root ../.. verify-down
```

The focused test matched 8 PostgreSQL, 12 MySQL and 11 MongoDB requests to
individual metadata-only audit records in the six-row cases. The ordinary
stdio demo matched 74 more. The full local demo passed. Teardown removed
the Compose containers, volumes, network and generated logins, and
`verify-down` found none remaining.

### Reproduce the two native controls

Run each block as the fixture owner on the corresponding disposable database.
PostgreSQL rolls back its temporary objects. Its three order columns should
read `{5,6,2,1,4,3}`, `{5,6,2,1,4,3}` and `{5,6,1,2,3,4}`. Each equality
count should be one.

```sql
BEGIN;
CREATE TEMP TABLE mcp_labels (id integer, label text);
INSERT INTO mcp_labels VALUES
  (1,'cafe'), (2,'Cafe'), (3,'café'), (4,'cafe '), (5,NULL), (6,NULL);
CREATE COLLATION pg_temp.mcp_en_us (provider=icu, locale='en-US', deterministic=true);
SELECT array_agg(id ORDER BY label NULLS FIRST, id) AS default_order,
       array_agg(id ORDER BY label COLLATE "C" NULLS FIRST, id) AS c_order,
       array_agg(id ORDER BY label COLLATE pg_temp.mcp_en_us NULLS FIRST, id) AS icu_order,
       count(*) FILTER (WHERE label='cafe') AS default_equal,
       count(*) FILTER (WHERE label COLLATE "C"='cafe') AS c_equal,
       count(*) FILTER (WHERE label COLLATE pg_temp.mcp_en_us='cafe') AS icu_equal
FROM mcp_labels;
ROLLBACK;
```

Use one fresh MySQL owner session with the fixture's named time zones loaded.
The block creates and removes its own database. The ordinary, `MERGE` and
`TEMPTABLE` views each return `1730611800` twice. The last view returns
`1730611800` and `1730615400`.

```sql
CREATE DATABASE mcp_epoch_control;
USE mcp_epoch_control;
SET SESSION time_zone='+00:00';
CREATE TABLE samples (id INT PRIMARY KEY, instant_at TIMESTAMP);
INSERT INTO samples VALUES
  (1,FROM_UNIXTIME(1730611800)), (2,FROM_UNIXTIME(1730615400));
CREATE VIEW ordinary_clock AS SELECT id, instant_at FROM samples;
CREATE ALGORITHM=MERGE VIEW merged_clock AS SELECT id, instant_at FROM samples;
CREATE ALGORITHM=TEMPTABLE VIEW materialized_clock AS SELECT id, instant_at FROM samples;
CREATE VIEW epoch_clock AS SELECT id, UNIX_TIMESTAMP(instant_at) AS epoch FROM samples;
SET SESSION time_zone='America/New_York';
SELECT UNIX_TIMESTAMP(instant_at) FROM ordinary_clock ORDER BY id;
SELECT UNIX_TIMESTAMP(instant_at) FROM merged_clock ORDER BY id;
SELECT UNIX_TIMESTAMP(instant_at) FROM materialized_clock ORDER BY id;
SELECT epoch FROM epoch_clock ORDER BY id;
DROP DATABASE mcp_epoch_control;
```

## Replica evidence still needed

Schedule the remaining part of [#195][issue] when a target first enables
SQL replica reads or MongoDB replica-set read preference, or before
promising a freshness bound. Bring up the corresponding local replicated
topology, commit a unique marker on the writer and establish which member
served each probe. Record elapsed time until the MCP sees the marker, the
result during a controlled interruption, and the first ordinary read that
recovers. The current standalone fixtures cannot measure these outcomes.
AWS-hosted deployment behavior, Aurora and DocumentDB each need their
own target evidence. [Hosting qualification][hosting]

[compose]: ../../../local/docker-compose.db-mcp.yml
[demo]: ../internal/dbmcp/demo_test.go
[drivers]: ../go.mod
[hosting]: https://github.com/lilabrooks/my-local-platform/issues/196
[issue]: https://github.com/lilabrooks/my-local-platform/issues/195
[mongo]: ../internal/dbmcp/answer_semantics_mongo_test.go
[old-pins]: https://github.com/lilabrooks/my-local-platform/blob/fd97443/local/docker-compose.db-mcp.yml
[original]: https://github.com/lilabrooks/my-local-platform/issues/195#issuecomment-7241738648
[rev]: https://github.com/lilabrooks/my-local-platform/commit/d648ae17ef94246df7449e099b93cd8ef8c854fe
[runtime]: https://github.com/lilabrooks/my-local-platform/commit/52f2bf7312fc4be621f672ca7565efc903a2961a
[sql]: ../internal/dbmcp/answer_semantics_sql_test.go
