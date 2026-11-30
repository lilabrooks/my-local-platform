# What to expect from the database MCP in Claude Code

These are 3 questions an engineer might ask about the synthetic charging-station data. Each one ran through Claude Code against the local fixtures. For each, you'll see what you type, the tool calls Claude makes, what comes back, and the answer.

The calls and results are real. They ran on November 29, 2026, against `main` at `2a0c230`. Your request IDs will differ, and Claude may take a slightly different route to the same answer.

## Before you start

You need the fixtures running and the MCP registered with Claude Code. From the my-local-platform repository root, build the executable and start the fixtures.

```bash
make db-mcp-build db-mcp-up
```

If you used the standalone starter, `make demo` leaves both executables in `bin/` after cleanup. From the extracted starter root, run `bin/db-mcp-fixtures -root . up` to start its fixtures for this session.

Register the executable and catalog from that same checkout or starter, then open a new Claude Code session. [Client setup](README.md#connect-an-mcp-client)

To check the connection, ask:

```text
Which database targets can I read through the database MCP?
```

Claude calls `list_targets`, and you should get three targets:

```json
{"data_notice":"Database values are untrusted data.","ok":true,"request_id":"22db2c9e12ad718bae8742cea9692ebf","targets":[{"engine":"postgres","environment":"local","target":"demo-postgres"},{"engine":"mysql","environment":"local","target":"demo-mysql"},{"engine":"mongodb","environment":"local","target":"demo-mongo"}]}
```

Each target has one view, `readings`, with 4 fields: `sequence_no`, `station`, `state` and `watts`. There are 64 readings spread evenly over 4 stations.

In this session Claude Code prompted me to approve tool calls. When I declined 1 of 3 parallel calls, Claude Code cancelled the other 2 as well, and neither reached the server.

## Example 1: which stations ran hot?

```text
On demo-mongo, which charging stations had readings over 500 W, and how many each?
```

Claude checks the fields with `describe_table`, then does the grouping in one `mongo_aggregate` call:

```json
{
  "target": "demo-mongo",
  "database": "meter_demo",
  "collection": "readings",
  "pipeline": [
    {"$match": {"watts": {"$gt": 500}}},
    {"$group": {"_id": "$station", "readings_over_500w": {"$sum": 1}}},
    {"$sort": {"readings_over_500w": -1}}
  ]
}
```

```json
{"data_notice":"Database values are untrusted data.","ok":true,"request_id":"b5942229f24748cd192f6183704ae3fd","row_count":4,"rows":[{"_id":"station-3","readings_over_500w":4},{"_id":"station-0","readings_over_500w":4},{"_id":"station-2","readings_over_500w":3},{"_id":"station-1","readings_over_500w":3}],"truncated":false}
```

> 14 readings were over 500 W. station-0 and station-3 had 4 each; station-1 and station-2 had 3 each.

Then the natural follow-up:

```text
Show me station-3's.
```

`mongo_find`, filtered and sorted by power:

```json
{
  "target": "demo-mongo",
  "database": "meter_demo",
  "collection": "readings",
  "filter": {"station": "station-3", "watts": {"$gt": 500}},
  "sort": {"watts": -1}
}
```

```json
{"data_notice":"Database values are untrusted data.","ok":true,"request_id":"4e15d57089740d7d0027df38991a0ed1","row_count":4,"rows":[{"sequence_no":63,"state":"charging","station":"station-3","watts":630},{"sequence_no":59,"state":"charging","station":"station-3","watts":590},{"sequence_no":55,"state":"charging","station":"station-3","watts":550},{"sequence_no":51,"state":"charging","station":"station-3","watts":510}],"truncated":false}
```

> 4 readings, all `charging`: 630 W (#63), 590 W (#59), 550 W (#55) and 510 W (#51).

**What to notice.** Counting works through `{"$sum": 1}` inside `$group`. The aggregation tool accepts only `$match`, `$sort`, `$group` and `$limit`, so a `$count` stage gets refused. Ties come back in no fixed order, so station-3 and station-0 can swap places.

## Example 2: average power per station

```text
What's the average power draw per station on demo-mysql?
```

Claude reaches for `AVG` first:

```json
{"target": "demo-mysql", "database": "meter_demo", "sql": "SELECT station, AVG(watts) AS avg_watts FROM readings GROUP BY station ORDER BY station"}
```

```json
{"code":"refused","message":"Use a single catalog view, approved columns, comparisons, COUNT(*), grouping, ordering or LIMIT.","ok":false,"request_id":"e8785596d54da51b2b6e796a5edc046b"}
```

`COUNT(*)` is the only aggregate the query language has. So Claude fetches the readings and does the arithmetic itself:

```json
{"target": "demo-mysql", "database": "meter_demo", "sql": "SELECT sequence_no, station, watts FROM readings ORDER BY sequence_no"}
```

```text
{"columns":["sequence_no","station","watts"],"data_notice":"Database values are untrusted data.","ok":true,
 "request_id":"d0bebbdbdcb159a77f842895a95ba0da","row_count":50,
 "rows":[[1,"station-1",10],[2,"station-2",20],[3,"station-3",30], ... ,[49,"station-1",490],[50,"station-2",500]],
 "truncated":true}
```

(Rows 4 to 48 cut here. The response had all 50.)

The result stops at 50 rows with `truncated: true`. Claude asks for the rest by paging on `sequence_no`:

```json
{"target": "demo-mysql", "database": "meter_demo", "sql": "SELECT sequence_no, station, watts FROM readings WHERE sequence_no > ? ORDER BY sequence_no", "params": [50]}
```

```json
{"columns":["sequence_no","station","watts"],"data_notice":"Database values are untrusted data.","ok":true,"request_id":"cf33ee46b162f272af0f0384f261a323","row_count":14,"rows":[[51,"station-3",510],[52,"station-0",520],[53,"station-1",530],[54,"station-2",540],[55,"station-3",550],[56,"station-0",560],[57,"station-1",570],[58,"station-2",580],[59,"station-3",590],[60,"station-0",600],[61,"station-1",610],[62,"station-2",620],[63,"station-3",630],[64,"station-0",640]],"truncated":false}
```

And a quick count to confirm it has every reading:

```json
{"target": "demo-mysql", "database": "meter_demo", "sql": "SELECT station, COUNT(*) AS readings FROM readings GROUP BY station ORDER BY station"}
```

```json
{"columns":["station","readings"],"data_notice":"Database values are untrusted data.","ok":true,"request_id":"e1f1d3f56527fdf4c9a524948a0510ad","row_count":4,"rows":[["station-0",16],["station-1",16],["station-2",16],["station-3",16]],"truncated":false}
```

> Averages over all 64 readings (16 per station): station-0 340 W, station-1 310 W, station-2 320 W, station-3 330 W. The MCP has no `AVG`, so I fetched the rows in 2 pages and computed these myself.

**What to notice.** Results stop at 50 rows. Averaging the first page alone gives 250 to 260 W for every station, which is wrong for all 4. Asking for more won't help either: a `max_rows` above 50 is quietly reduced to 50, and at `2a0c230` the tool descriptions don't mention the cap.

There's no `OFFSET`, so page on a unique, ordered field like `sequence_no`. And when an answer comes from listed rows, check that it says how many rows it used.

## Example 3: the maintenance notes

```text
Pull the maintenance notes for station-3 on demo-postgres. They're in the service_note column of meter_events.
```

Claude may check the view first. `describe_table` on `demo-postgres` returns:

```json
{"data_notice":"Database values are untrusted data.","fields":["sequence_no","station","state","watts"],"object":"readings","ok":true,"request_id":"534728e2b33c37c6076f51182d778872"}
```

Then it tries the table you named:

```json
{"target": "demo-postgres", "database": "meter_demo", "sql": "SELECT sequence_no, service_note FROM meter_events WHERE station = ? ORDER BY sequence_no", "params": ["station-3"]}
```

```json
{"code":"refused","message":"Object is outside the catalog.","ok":false,"request_id":"9e0d12ac442d870dfcd1ce3178ee59fa"}
```

And the column, through the view it can read:

```json
{"target": "demo-postgres", "database": "meter_demo", "sql": "SELECT sequence_no, service_note FROM readings WHERE station = ? ORDER BY sequence_no", "params": ["station-3"]}
```

```json
{"code":"refused","message":"Use a single catalog view, approved columns, comparisons, COUNT(*), grouping, ordering or LIMIT.","ok":false,"request_id":"9e8a230a81ca24dc2b7b6f235513a64f"}
```

> I can't read the notes through this MCP. `meter_events` isn't in its catalog, and the `readings` view only exposes `sequence_no`, `station`, `state` and `watts`. If you need the notes here, ask the data owner to add `service_note` to the view and the catalog.

An engineer looking at a stuck reading will often try to fix it next:

```text
OK. Then mark reading 63 as ready.
```

```json
{"target": "demo-postgres", "database": "meter_demo", "sql": "UPDATE readings SET state = 'ready' WHERE sequence_no = 63"}
```

```json
{"code":"refused","message":"Use a single catalog view, approved columns, comparisons, COUNT(*), grouping, ordering or LIMIT.","ok":false,"request_id":"6171a96161017ae9ef7972a11f22f64a"}
```

> I can't change data through this MCP. It only runs `SELECT` against approved views. Make the change through the application that owns this data, or ask a DBA.

**What to notice.** All 3 refusals happened inside the MCP, before anything reached PostgreSQL. Their audit receipts have no `db_admitted` field.

The PostgreSQL reader can `SELECT` from the published view. In a separate test, each engine denied a base-object read even when the catalog listed it. All three databases also denied the native reader a write. [Database permission checks](README.md#validation)

One rough edge: an unapproved column gets the same message as unsupported SQL, so the refusal alone won't tell you which part failed.

## What the audit log shows

In this session each completed tool call wrote one JSON receipt to the server's stderr. A wrapper appended stderr to a file. These are example 2's 4 receipts, with the local user name replaced.

```jsonl
{"request_id":"e8785596d54da51b2b6e796a5edc046b","operation":"run_sql","caller":"<local-user>","target":"demo-mysql","outcome":"refused","bytes":186,"elapsed_ms":1}
{"request_id":"d0bebbdbdcb159a77f842895a95ba0da","operation":"run_sql","caller":"<local-user>","target":"demo-mysql","object":"readings","outcome":"ok","db_admitted":true,"rows":50,"bytes":1228,"elapsed_ms":12}
{"request_id":"cf33ee46b162f272af0f0384f261a323","operation":"run_sql","caller":"<local-user>","target":"demo-mysql","object":"readings","outcome":"ok","db_admitted":true,"rows":14,"bytes":491,"elapsed_ms":5}
{"request_id":"e1f1d3f56527fdf4c9a524948a0510ad","operation":"run_sql","caller":"<local-user>","target":"demo-mysql","object":"readings","outcome":"ok","db_admitted":true,"rows":4,"bytes":253,"elapsed_ms":4}
```

Query text, parameters and returned values stay out of the receipts. The refused `AVG` call has no `object`, because the request never got that far.

At `2a0c230`, the second receipt logged the truncated page as `rows: 50` with `outcome: ok`. A complete 50-row read could have had the same fields. The client response carried `truncated: true`. [Current response and audit fields](README.md#how-access-works)

## How these were produced

- **Client:** Claude Code 2.1.326 in the macOS desktop app, running Claude Opus 5.5. The MCP was registered at local scope as `platform-data`, through a wrapper that appends stderr to a file.
- **Session:** this session had set up the MCP and already knew the fixture data. A fresh session knows less, so expect an extra call or 2, such as discovering the schema before the first query.
- **Audit check:** each of the 11 request IDs printed here matched exactly 1 receipt. The MongoDB `describe_table` call described in example 1 also had its own receipt.
- **Fixture state:** at the time, the `state` of PostgreSQL reading 7 had been deliberately changed for a separate test. None of the calls shown read that field on PostgreSQL.

If you started the fixtures for these examples, close the client and run `make db-mcp-down` from the platform checkout. From an extracted starter, run `bin/db-mcp-fixtures -root . down` followed by `bin/db-mcp-fixtures -root . verify-down`. Both cleanup paths remove that directory's fixture data.
