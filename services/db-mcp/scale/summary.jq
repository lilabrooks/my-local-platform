# jq -s -f services/db-mcp/scale/summary.jq observations.jsonl
def p95ms:
  if length == 0 then null else sort[(((length * 0.95) | ceil) - 1)] / 1000 end;

["postgres", "mysql", "mongodb"][] as $engine |
["alone", "indexed", "broad"][] as $condition |
[.[] | select(.engine == $engine and .kind == "block" and .data.condition == $condition) | .data] as $blocks |
if ($blocks | length) != 2 then error("expected two blocks per condition") else . end |
[$blocks[] | .app[]] as $app |
[$blocks[] | .mcp[]?] as $mcp |
{
  engine: $engine,
  concurrent_mcp: $condition,
  app_offered: ([$blocks[].app_offered] | add),
  app_completed: ($app | length),
  app_missed: ([$blocks[].app_missed] | add),
  app_read_p95_ms: ([$app[].read_us] | p95ms),
  app_write_p95_ms: ([$app[].write_us] | p95ms),
  app_arrival_to_readback_p95_ms: ([$app[] | .start_us - .slot * 15000 + .write_us + .read_us] | p95ms),
  mcp_offered: ([$blocks[].mcp_offered] | add),
  mcp_completed: ($mcp | length),
  mcp_p95_ms: ([$mcp[].elapsed_us] | p95ms),
  database_container_cpu_ms: ([$blocks[].counter_delta.container_cpu_us] | add / 1000),
  database_container_block_read_bytes: ([$blocks[].counter_delta.container_block_read_bytes] | add)
}
