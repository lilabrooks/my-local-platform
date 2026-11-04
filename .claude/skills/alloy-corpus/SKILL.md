---
name: alloy-corpus
description: Run the full Alloy corpus loop for one unit target in one shot — generate the context bundle, act as the authoring agent to write or refresh the corpus docs against real source, then validate and stamp until the quality gate passes. Use when the user says "document <kind>/<name>", "refresh the <name> corpus docs", "run alloy end to end for <target>", or wants a stale corpus folder re-verified.
---

# Skill: Alloy Corpus (end-to-end)

> The `alloy` entry skill is Alloy's front door; it routes here when a user wants one unit authored. Reached here directly is fine too - this skill owns its full loop.

**Goal:** Take one target (e.g. `service/audit`, `sdk/customer`) from context bundle to validated, stamped corpus documents in the corpus root the CLI resolves, in a single run. That root is `packages/corpus/` for a repo using the root-level layout (this repo) and `.alloy/corpus/` for a repo hosting its own knowledge base under `.alloy/` - never assume the literal; the bundle's `**Doc home:**` line and the manifest are authoritative for where docs land.

**Your Role:** You are BOTH halves of Alloy's split: the deterministic CLI assembles the bundle; you are the probabilistic authoring agent that turns it into documents. Never skip the CLI steps and never write corpus prose that the bundle's source files don't support.

**One principle above all: the CLI is authoritative; the skill carries no source knowledge.** Where the docs go, which files exist, what sections each carries — the bundle and the manifest answer all of it. If you find yourself inferring a path or a doc shape, you have skipped a step.

## Input

A target of the form `<kind>/<name>` - any kind any configured source declares. It may be source-qualified as `<source>:<kind>/<name>` to pin resolution to one source when the same `<kind>/<name>` exists in several; pass the qualified form verbatim to every `alloy` command. `alloy discover` lists every unit; on an ambiguous or unknown target, relay the CLI's suggestions to the user and stop.

## Step 0 — Preflight

All commands run from anywhere inside the repo the corpus belongs to; the CLI walks up to the alloy root (a top-level `alloy.config.yaml`, or `.alloy/alloy.config.yaml`) and resolves every path from there.

1. Use a current CLI: with `npx`, use `@latest`; in a repo that builds the CLI from source, rebuild before running (a stale build runs the old engine silently).
2. For any source used via a local checkout: export `ALLOY_SOURCE_PATH_<NAME>` (source name uppercased, non-alphanumerics -> `_`, e.g. `ALLOY_SOURCE_PATH_ENGINEERING11_PLATFORM`) and verify the checkout is clean - `git -C "$CHECKOUT" status --porcelain` prints nothing. A dirty checkout is recorded into the bundle at *generate* time and `alloy stamp` refuses it at the very end of the loop - cleaning up before stamping does not cure a dirty generate. A `self: true` source needs no override - its referent is the enclosing repo's own HEAD, so it is exempt from this env-var and clean-checkout step (the working tree is legitimately dirty with the authored docs at stamp time, and self mode warns rather than refuses).
3. Every `alloy` command below is the Alloy CLI however this repo reaches it: `npx @engineering11/alloy-cli@latest` in a repo that does not depend on the package, the workspace-linked bin (e.g. `pnpm alloy`) where one exists, or a built checkout's `dist/bin/alloy.js`.

Never write machine-local paths into `alloy.config.yaml` — it is committed and pathless; local overrides live in the env var above.

## Step 1 — Generate the bundle

```bash
alloy generate <kind>/<name>
```

Output lands at `.alloy-output/<kind>/<name>/context-bundle.md`. When the docs already exist, `alloy regenerate <kind>/<name>` is the right entry point: it assembles the same bundle and lists the existing docs it expects you to refresh. Keep the bundle directory — `alloy stamp` (Step 5) reads its sidecar for the provenance it records.

Then two assertions, both STOP-and-report:

1. **The bundle header's `**Source mode:**` must read `dev` when a local override is intended.** `cache` means authoring from a possibly-stale GitHub clone — generate exits 0 and every gate stays green, so this check is the only guard.
2. **The bundle must carry ≥ 2 code input files** (count the `### \`...\`` entries under `## Source Files`, or read `**Input files included:**` against the Included Files table's Class column). Fewer means a rule pack is not reaching this unit's source, and anything authored over it is confident and hollow. Report the unit; do not paper over it.
   If the header's `**Declared files:**` line contains `UNREACHED`, stop and report those paths too.

## Step 2 — Resolve the doc home

Read the bundle header's `**Doc home:**` line — that is where the docs go, and it is CLI-computed. A `folder`-layout home is a directory of leaves; a `flat` home is a single `<name>.md`.

Fallback, only for a bundle written by a pre-`Doc home` CLI: read `docCategory` and `source` from `context-bundle.manifest.json` beside the bundle, then resolve `sources.<source>.categories.<docCategory>` (`dir`, `layout`) in the corpus manifest at `<corpus-root>/meta/corpus-manifest.yaml` (`packages/corpus/` for the root-level layout, `.alloy/corpus/` otherwise). There is no routing table in this skill; the manifest is the single source of truth.

## Step 3 — Author or refresh

**The bundle is authoritative for shape.** Follow, section for section:

- its `## Output Files` table — which leaves exist and which rules feed each (single-output packs emit one doc from the one `## Document Template`);
- its `### Required Sections` (per leaf for multi-output packs);
- its `## Document Template:` blocks and `### Required Frontmatter Fields`.

**Refresh mode** (the doc home already has docs): read every existing doc and verify each concrete claim against the bundle source — exported classes/functions/constants, type signatures, queue names, endpoints, file paths in extension guides, persistence details. Then:

- Fix drift and wrong file pointers; document significant exports the docs omit.
- Keep accurate existing content — this is a verification pass, not a rewrite.
- Where a claim cannot be verified from the bundle, either delete it or mark it: `> ⚠️ GAP: [what could not be verified]`. Never leave unverifiable claims unmarked.

**The easy out (refresh mode):** you may judge the source change immaterial to the docs - a rename
the docs never cite, an internal refactor, formatting. That judgment is legitimate and first-class,
not a shortcut. If you take it: make NO prose change, then still run Step 4 (validate) and Step 5
(`alloy regenerate <target>` was your Step 1; `alloy stamp <target>` re-records provenance at the
tip) - the unit was genuinely re-verified against the tip and must be re-stamped, or it re-queues
on every future drift check forever. Report the outcome as `no-material-change` with one line on
why it was immaterial. The one forbidden exit is "leave it drifted": either the change moved the
docs (refresh them) or it did not (re-stamp them).

**Author mode** (no docs exist): create exactly the doc set the bundle instructs, following its templates.

**Conventions (both modes):**

- Author strictly from the bundle's `## Source Files` (with `## Native Docs` under its trust preamble) — they are your only source of truth. Read the ENTIRE section before writing anything.
- Fences: ` ```typescript ` only for copy-runnable examples with real `import` statements; ` ```ts ` for inline fragments.
- `related:` paths and Related-section links must point at real corpus files (the bundle's Cross-Reference Context lists them all).
- Never guess: gap markers over hallucinations.

## Step 4 - Validate until green

Validate the authored file(s); single-file validate runs the per-file quality gate:

```bash
alloy validate <each doc file from Step 2>
```

- Fix every error and rerun until exit 0.
- Fix fence-convention `imports` warnings (usually `typescript` → `ts`).
- Leave a warning standing only when fixing it would mean fabricating content (say so in the report). Never edit template files or promote/demote validator severities to force a pass.
- Do NOT validate the whole doc-home directory as the per-unit gate: directory validate adds the corpus-wide map-integrity check that `alloy finalize` owns, which a single unit cannot satisfy.

## Step 5 — Stamp the provenance

```bash
alloy stamp <kind>/<name>
```

Only once Step 4 is green. Stamp re-runs the gate, refuses to write anything if it fails, and otherwise records `last_verified` plus the provenance record (`source`, `source_ref`, `source_hash`, `source_contract`) on every current doc, copied from the bundle sidecar — the commit the docs were actually authored from, not today's tip.

**This is the step that makes your work honest.** Stamp asserts *"these docs were authored/reviewed against `<sha>`"*, and the gate cannot check that assertion for you — **it validates shape, not derivation**. No check anywhere in this loop reads a source file and confirms that a sentence you wrote is true of it. That guarantee is yours alone: only stamp docs you actually wrote or re-verified against the bundle's `## Source Files` in Step 3. Stamping a doc you did not read is the one way to make `alloy status` lie. If the CLI warns that the source tip has moved since the bundle was written, re-run Step 1 and re-author rather than stamping stale work.

Never hand-write these fields.

## Step 6 — Report

Run `alloy status <doc home from Step 2>` and finish with:

- Mode (authored vs refreshed) and per-doc summary of what changed, with the specific drift found.
- Gap markers added/remaining, validation result, staleness state.
- Reminder: in a repo that publishes its corpus package, content changes need a changeset (usually patch for corrections / minor for new docs). Do not commit unless the user asks.
