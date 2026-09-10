---
name: alloy-campaign
description: Run the Alloy corpus loop across many units of one source in a single command - derive the worklist from the CLI, fan out one alloy-corpus subagent per unit (≤6 concurrent), verify done-ness from stamps, and report. Use when the user says "run the corpus campaign", "document all of <source>", "document the <kind> units", "resume the campaign", or wants to author/refresh a whole source (or a wave of it) at once. For a single unit, use alloy-corpus directly.
---

# Skill: Alloy Corpus Campaign (orchestrator)

> The `alloy` entry skill is Alloy's front door; it routes here when a user wants a whole source (or a wave of it) authored. Reached here directly is fine too.

**Goal:** Take a source (e.g. `engineering11-platform`) and a unit selection from nothing-done to stamped, by dispatching one [alloy-corpus](../alloy-corpus/SKILL.md) run per unit and verifying the result mechanically.

**Your role:** You are the orchestrator, not the author. You derive _which_ units to run, fan out subagents that each run the `alloy-corpus` skill on one unit, and confirm each unit landed by reading its stamp. You never author corpus prose yourself and never trust a subagent's self-report. All source knowledge (unit list, doc shape) comes from the CLI, never from this skill.

**One principle: the CLI is authoritative; stamps are the state.** A unit is DONE iff its docs carry `source_ref:` frontmatter (written only by `alloy stamp`). There is no state file, so **resume = run the same command again** - re-derive, skip everything stamped.

## Pipeline mode (the corpus-propose workflow)

When the invocation supplies an explicit worklist - a `propose-plan.json` produced by
`alloy propose --json` - that worklist **supersedes Step 1's derivation and Step 2's scope
questions entirely**: run exactly the plan's `dispatch` tasks (`tasks[] | select(.kind=="dispatch")`,
unit ids stripped to `kind/name` as in Step 1), no more, no less. The planner has already filtered
to material changes; do not re-derive, do not ask.

Pipeline-mode deltas, everything else unchanged (rolling window, verify-from-stamps, one
re-dispatch):

- **Cache mode is correct in CI.** No local override is intended; the machine-global checkout at
  the verified tracked tip IS the canonical referent. Replace the `Source mode: dev` bullet in each
  subagent prompt with: "The bundle header may say `Source mode: cache` - in this pipeline that is
  expected; do not stop over it."
- **Add the easy-out bullet verbatim** to each subagent prompt:

  > You may judge this change immaterial to the docs. If so, make NO prose change; instead run
  > `alloy regenerate <target>` then `alloy stamp <target>` (the unit was genuinely re-verified
  > against the tip and must be re-stamped, or it re-queues on every future run forever) and record
  > outcome `no-material-change`. Otherwise refresh the docs per the bundle and record `updated`,
  > or record `failed` with the validator output if the gate cannot be passed.

- **Pass each unit's changed-file list** from its plan task into the subagent prompt (hash-drift
  tasks have none: say "full refresh - the stamped ref no longer resolves, so no file list").
- **Write `campaign-outcomes.json`** at the repo root when the wave completes: a JSON array with
  one entry per dispatched unit -
  `[{ "unitId": "<source>:<kind>/<name>", "outcome": "updated" | "no-material-change" | "failed", "notes": "..." }]`.
  Every dispatched unit MUST appear; outcomes come from Step 4's stamp verification, never from a
  subagent's self-report. `notes` carries the validator output for `failed` and the why-immaterial
  for `no-material-change`. The workflow reconciles this file against the working tree and discards
  everything on a mismatch, so an omitted or embellished entry turns the whole run into a failure.
- Step 5's finalize/report/handoff still runs; the residue checklist lands in the workflow log
  instead of a chat reply. Do not commit - the workflow owns branch and PR mechanics.

## Input

`/alloy-campaign [source] [selector...]`

- **source** - an Alloy source name. The valid set is the top-level `sources:` keys in the alloy config (`alloy.config.yaml` in the hub, `.alloy/alloy.config.yaml` in a spoke repo) (also `npx alloy discover --json | jq -r '.[].sourceName'`). If omitted and only one source is configured, use it; if omitted and several exist, ask which. Run every command from anywhere inside the target repo - the CLI walks up to the alloy root and resolves the corpus home from there (hub `packages/corpus/`, spoke `.alloy/corpus/`). In a spoke repo that does not depend on the package, invoke the built CLI directly (`node <alloy>/packages/cli/dist/bin/alloy.js`) or `npx @engineering11/alloy-cli` rather than `pnpm alloy`.
- **selector** - zero or more of:
  - nothing → **ask** via AskUserQuestion (see Step 2);
  - `all` / `remaining` → the full derived worklist minus stamped;
  - a kind → that wave only (the valid kinds are whatever `discover` reports for the source: `pnpm alloy discover <S> --json | jq -r '[.[].units[].kind] | unique | .[]'`);
  - explicit `kind/name` targets (`service/auth lib/outbox`) → exactly those.

## Step 0 - Preflight (once, not per unit)

Run from anywhere inside the target repo (the CLI walks up to the alloy root). STOP and report on any failure:

1. **Build fresh:** if `packages/cli/dist/bin/alloy.js` is missing or older than any file under `packages/*/src`, run `pnpm build` (after `pnpm install` if needed). A stale dist runs the old engine silently.
2. **Source override + clean checkout** for any source used via a local checkout: `ALLOY_SOURCE_PATH_<NAME>` set (name uppercased, non-alphanumerics → `_`, e.g. `ALLOY_SOURCE_PATH_ENGINEERING11_PLATFORM`) and `git -C "$CHECKOUT" status --porcelain` prints nothing. Dirtiness is baked into the bundle at _generate_ time and `alloy stamp` refuses it at the end of each unit's loop - cleaning up mid-run does not cure an already-generated bundle. A `self: true` spoke source is exempt: its referent is the enclosing repo's own HEAD, so it needs no override and its tree is legitimately dirty with the authored docs at stamp time (self mode warns rather than refuses).
3. **Launch shell matters:** subagents inherit this session's environment. If the session was not launched from a shell with the override exported, the whole wave runs in `cache` mode and stops on the first unit's dev-mode check. Confirm the var is visible here before dispatching. (A pure `self:`-source spoke campaign needs no such override.)
4. **Surface UNKNOWN slices** (only when the source declares a `coverage:` block, so `accounting` is present):
   ```bash
   pnpm alloy status --json | jq '.coverage.sources[]
     | select(.sourceName=="<source>") | (.accounting.unknown // [])'
   ```
   A source with no `coverage:` block returns `null`, normalized to `[]` here - nothing to check. A non-empty list is NOT an automatic stop: UNKNOWN can be a deliberate owner ruling (a bespoke slice held un-ruled so it keeps announcing itself - e.g. the platform's `read`/`members-read`/`realtime`). Print the list with each entry's unit and ask the user to confirm proceeding. Units with an UNKNOWN slice still author from their ruled slices only; a unit whose ONLY code slice is UNKNOWN will trip the <2-code-files tripwire at dispatch, which is correct - report it, don't paper over it.

## Step 1 - Derive the worklist (never hardcode)

Let `S` = the source name. `drift.units` spans the WHOLE corpus, so every query that reads it filters to `S` first. Unit ids come back as `<source>:<kind>/<name>`; strip the prefix with `sub("^[^:]*:";"")` to get the `kind/name` target the per-unit skill takes.

```bash
# To author (undocumented units):
pnpm alloy status --json | jq -r --arg s "<S>" '.coverage.sources[]
  | select(.sourceName==$s) | .undocumented[].unitId | sub("^[^:]*:";"")'

# To re-author (docs exist but source/contract moved) - SCOPED to S. contract-drift, drifted,
# hash-drift all need action:
pnpm alloy status --json | jq -r --arg s "<S>" '.drift.units[]
  | select((.unitId | startswith($s + ":")) and
           (.drift.state=="contract-drift" or .drift.state=="drifted" or .drift.state=="hash-drift"))
  | .unitId | sub("^[^:]*:";"")'

# Attention (do NOT auto-author over these) - `unverified` state: torn stamp, vanished unit, or a
# rulepack that failed to load. A human decides the remedy; surface them in the Step 5 report.
pnpm alloy status --json | jq -r --arg s "<S>" '.drift.units[]
  | select((.unitId | startswith($s + ":")) and .drift.state=="unverified") | .unitId'

# Stranded (docs on disk but never stamped - invisible to .undocumented, which is presence-based,
# and to drift, which only sees already-stamped docs). A crash between author and stamp leaves these.
# Layout-agnostic: grep every doc for a missing stamp, then drop the category-map index.md files
# `alloy finalize` maintains - they live one level below the source, at <category>/index.md, and
# carry no stamp. <corpus-root> is what the CLI resolves: packages/corpus in the hub, .alloy/corpus
# in a spoke (`pnpm alloy status --json | jq -r .corpusPath` prints it).
grep -rL '^source_ref:' --include='*.md' <corpus-root>/sources/<S>/ \
  | grep -vE '/sources/<S>/[^/]+/index\.md$'
# Convert each hit → a `<kind>/<name>` target. <name> is the unit: a folder-layout hit
# `.../<category>/<unit>/<leaf>.md` gives <unit> (dedupe its leaves); a flat-layout hit
# `.../<category>/<unit>.md` gives the basename without `.md`. Recover <kind> by matching that name in
# `pnpm alloy discover <S> --json` (units[].name → .kind) - the category DIR is not always the kind.
# Fold the results into the author list.
```

`pnpm alloy discover <S> --json | jq -r '.[].units[] | "\(.kind)/\(.name)"'` is the full denominator (every documentable unit), useful for sanity-checking counts and for resolving a bare-kind selector.

**Apply the selector** to the derived lists:

- `all` / `remaining` → author-list ∪ re-author-list ∪ stranded.
- a kind → the above, filtered to units whose kind segment matches.
- explicit targets → exactly those (still skip any already stamped).

## Step 2 - Resolve scope (ask only if no selector)

With no selector given, ask via AskUserQuestion with these defaults:

1. **Everything remaining** (recommended) - the full worklist minus stamped; resumable.
2. **One wave** - then a follow-up choosing the kind (kinds derived from `discover`, per Step 1). Order the waves cheap-and-isomorphic first: single-doc kinds before any multi-doc kind, and the multi-doc kind(s) last. Derive multi-doc-ness from `discover --json` - a kind whose units carry more than one member dir (`units[].dirs | length > 1`) emits several docs per unit, so it is the expensive wave; run it after the single-doc kinds.
3. **A sample** - one unit of each kind present (derive the kinds from `discover`), as a trial before the full run.

Then **print the resolved unit list and count and confirm before spending tokens.** This is the last cheap checkpoint. Each unit is a separate agent run, so cost scales with the count: on a large worklist (dozens of units) recommend a wave or sample first rather than the full run.

## Step 3 - Dispatch (≤6 concurrent)

Launch one subagent per unit via the Agent tool, holding a **rolling window of at most 6 running at once** - as each finishes, start the next, rather than draining a whole batch of 6 before dispatching more. Each subagent runs the `alloy-corpus` skill on its one `kind/name` target. It gets no context but its task, so repeat these non-negotiables **verbatim** in every subagent prompt:

> Run the alloy-corpus skill on `<kind>/<name>`. Non-negotiable:
>
> - Assert the bundle header says `Source mode: dev` (or `self` for a spoke's own repo); STOP and report on `cache` unless this is a CI pipeline run.
> - STOP without authoring if the bundle carries fewer than 2 code input files - a rule pack is not reaching this unit's source. Report the unit; do not paper over it.
> - Author STRICTLY from the bundle's `## Source Files`, following its Output Files / Required Sections / Document Template blocks. Gap-mark (`> ⚠️ GAP:`) anything unverifiable.
> - Do NOT touch any category `index.md` or any `meta/*-matrix.yaml` - both are regenerated by `alloy finalize`. For matrix selection judgment, edit `meta/<name>-matrix.policy.yaml`, never the generated matrix.
> - The router `index.md` MUST carry the roll-up frontmatter cells the bundle's purpose instructions name (e.g. `owns`, `load_when`) - `alloy finalize` projects them into the category map.
> - Done = `alloy stamp` succeeded (its per-file quality gate passed). Do NOT gate the unit on `alloy validate <doc home>`: directory validate adds the corpus-wide map-integrity check that only `alloy finalize` (Step 5) can satisfy, so a single freshly-stamped unit can never pass it.
>   Report: docs written, gap markers, validator warnings, and anything that surprised you.

## Step 4 - Verify from stamps

Re-derive done-ness from the tree, never from a subagent's claim: a unit is done iff every doc in its home carries `source_ref:`. Re-run Step 1's **full** derivation - the author query, the re-author query, AND the stranded sweep. A unit that authored but failed to stamp (the likeliest failure: dirty checkout, moved tip, or the gate flaking at stamp) shows up on neither the undocumented nor the drift list; only the stranded sweep catches it, so that sweep is non-optional here. Anything still on any of the three lists did not land. **Re-dispatch a failed unit once; a second failure is reported, not retried.**

## Step 5 - Finalize, report, hand off the residue

**Run the deterministic tail yourself** (idempotent, and byte-stable - safe for the orchestrator):

```bash
pnpm alloy finalize <S>            # regenerate every category map + every matrix the source spans
pnpm alloy finalize <S> --check    # verify: exit 0 = maps and matrices in sync
```

A unit missing a map-projected frontmatter cell surfaces here as an informational gap - list those in the report (the authoring agent should have written them; a gap means re-author the router, not hand-edit the map).

Final report: units stamped (grouped by wave/kind); every validator warning (each is a mandatory human read); gap-marker counts per unit; units that tripped the <2-files tripwire; any `unverified`-state units from Step 1 (a human must decide these - they were never auto-authored); missing roll-up cells from `finalize`; anything re-dispatched or abandoned.

Then hand the owner the **residue checklist** (the judgment-bearing steps this skill never runs):

- **Gate + changeset:** `pnpm alloy validate <corpus-root>` (0 failed - includes the map-integrity gate; `<corpus-root>` is `packages/corpus` in the hub, `.alloy/corpus` in a spoke), then `pnpm changeset` (minor for new docs, patch for corrections; a spoke that does not publish the package skips the changeset).

Matrix rows are never hand-authored - `alloy finalize` regenerates every `meta/<name>-matrix.yaml` from the corpus tree, the package dependency edges, and the sibling `meta/<name>-matrix.policy.yaml`. `alloy status` tracks span-eligible documented units that lack a policy entry; report that count as an engine-tracked policy gap (edit the policy file to close it), not as a hand-edit to the matrix.

Do not commit. The owner commits per wave.
