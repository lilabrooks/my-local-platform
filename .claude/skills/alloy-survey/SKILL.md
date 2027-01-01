---
name: alloy-survey
description: Act as the drafting agent for `alloy survey` — take a repo Alloy has never seen from survey brief to a checked, human-reviewable source-config draft. Use when the user says "survey <path-or-repo>", "onboard <repo> into alloy", or wants a survey draft written or re-checked.
---

# Skill: Alloy Survey (drafting agent)

> The `alloy` entry skill is Alloy's front door; it routes here when a user wants to onboard a repo or add a source. Reached here directly is fine too.

**Goal:** Take one target repo from `alloy survey` brief to a green `--check` draft under `.alloy-output/survey/<name>/draft/`, ready for human review.

**Your Role:** You are the probabilistic half of Alloy's split: the CLI deterministically sniffs markers and assembles the brief; you read the brief AND the real source tree and draft the source config as reviewable YAML. The CLI never invokes you — you are operator-run.

**You run every command; the human's only acts are review and commit.** One utterance names a target and you go from nothing to a green `--check` draft without asking for a hand on the keyboard. Never commit anything yourself.

## Input

A target: a local directory path (dev mode — the common case) or a git URL plus a ref.

## Step 0 — Preflight

Run every command from inside the target repo; the CLI walks up to the alloy root and resolves config, rulepack and output paths from there.

1. Use a current CLI: with `npx`, use `@latest`; in a repo that builds the CLI from source, rebuild before running (a stale build runs the old engine silently).
2. Check the target exists (local dir) or that you have a git URL and `--ref`.
3. Every `alloy` command below is the Alloy CLI however this repo reaches it: `npx @engineering11/alloy-cli@latest` in a repo that does not depend on the package, the workspace-linked bin (e.g. `pnpm alloy`) where one exists, or a built checkout's `dist/bin/alloy.js`.

## Step 1 — Survey

```bash
alloy survey <path-or-repo> [--name <n>] [--ref <ref>]
```

Output: `.alloy-output/survey/<name>/survey-brief.md`. Re-running refreshes the brief only; your `draft/` survives.

## Step 2 — Investigate, then reconcile

The brief is **reference, not evidence** — the repo is the evidence. It carries the sniff report, bounded skims, the existing rule packs and manifest categories, the pinned `repo`/`ref`, and the drafting reference. It is bounded by design.

**This order is mandatory.** It exists to stop you anchoring on the corpus's existing ontology and "recognising" it in a repo that does not have it:

1. **Enumerate** the candidates from the scanner output.
2. **Enumerate the decompositions.** The sniff's scanner pick is an ecosystem read, not your unit grain. List every grain the tree actually supports (the workspace-member grain, a coarser path/service grain with `groupBy`, ...) - do not silently adopt the sniff's, and revise the list if the next step's reading disagrees. The brief's "Unit grain is YOUR decision" reference says how to diff and choose; the choice and the rejected alternative land in Step 6's report.
3. **Read the repo.** Workspace/solution manifests first (workspace globs, `.sln`, `Cargo.toml`, ...), then **at least 3 member manifests and entry points per population you can distinguish**. Prefer the repo's own declarations over path guessing.
4. **Draft each kind's intension** - `definition` + `membership` - from that reading, **before** you read the brief's reuse inventory. Write what this repo's populations actually are, in this repo's vocabulary.
5. **Then reconcile.** Where a drafted intension matches an existing kind's, adopt the existing kind instead of drafting a duplicate.

Anti-anchoring first, anti-duplication second. Reversing the order produces a draft that describes the corpus rather than the repo.

Other ground rules:

- Never invent units the tree does not support.
- Where an ecosystem has no scanner, configure the `glob` fallback now and propose the scanner in `follow-ups.md`.
- Where paths do not predict units (markerless/inventory), classify files into units semantically — by content — and draft `units.yaml`.

## Step 3 — Write the draft

Into `.alloy-output/survey/<name>/draft/`, per the brief's Deliverables checklist:

- `source-entry.yaml` (required) — exactly one source, the pinned `repo`/`ref` verbatim, no `path:` key.
- `rulepacks/<kind>.yaml` + `rulepacks/templates/<kind>.md` — only for NEW kinds.
- `manifest-categories.yaml` — proposed `categories.<kind>` entries for NEW kinds.
- `units.yaml` — inventory tier only.
  Its `files` entries are checkout-relative and additive to `dir`; `--check` reports any declared file no rule reaches.
- `follow-ups.md` — scanner proposals, doubts, anything the human must decide.

## Step 4 — Check until green

```bash
alloy survey <path-or-repo> --check [--name <n>]
```

Fix every error and rerun until it exits 0 AND the printed enumeration matches the repo's reality (right units, right kinds, unmatched count explained). Use `--json` to diff the inventory when precision matters. If Step 2 enumerated more than one viable decomposition, run `--check` under each shape (swap the `units:`/`scanners:` block) before settling on one, and keep the unit-set diff for Step 6. Addressing warnings (e.g. `TODO-set-repo`) is the human's call — surface them, do not fabricate values.

## Step 5 — Triage every candidate to a state (rider DR1/DR5)

`--check` prints a `coverage:` line. **`UNKNOWN` is your remaining work, and leaving it non-zero is not "done".** Extraction is a whitelist: a directory nobody decided about is never opened, never bundled, and never missed — which is exactly how three real packages went undocumented while the corpus reported itself complete.

For each candidate in `residualUnknown`, pick one:

- **It IS a documentable unit** → add a unit definition for it. Do not exclude it.
- **It is NOT** → add an `exclude` entry to `source-entry.yaml` (source level, beside `coverage`) **with a reason**.

```yaml
    exclude:
      - path: impl/**
        reason: >-
          Composition sandbox/showcase, not a product (impl/README.md:7).
    coverage:
      reconcile: false           # true if any rule pack ENUMERATES (see below)
      strict: false              # true → UNKNOWN fails `alloy status --gate`
```

**Write the reason for a reviewer who wants to disagree with you.** Cite the evidence - "sandbox/showcase, not a product, per `impl/README.md:7`" - not an apology. The schema accepts an exclusion without one; never write one: an exclusion with no reason is a silent ignore wearing a config hat. Excluding something is a legitimate decision; failing to record why is not.

At the inventory tier there are no candidates beyond `units.yaml`, so `residualUnknown` is empty by construction and any `exclude` entry is reported STALE. Record the triage of non-unit directories in `follow-ups.md` there, and propose a scanner that would make them candidates.

Two things `--check` will tell you and you must act on:

- **A STALE exclusion** (it matches nothing) is a typo, or a decision that has already rotted. Fix it; do not leave it.
- **A DR3 violation** means you selected a rule pack that enumerates named inputs (`core/src/ports.ts`) rather than globbing its tree (`src/**/*.ts`). Enumeration is the only pack style that can silently drop source, so it MUST be paired with `coverage.reconcile: true`. Set it.

## Step 5b — Triage every kind against its own intension

Step 5 makes every *candidate* land in a state. This step does the same for every *kind*: a kind whose intension does not actually partition its members is a bundle, and a bundle is how one `frontend` kind came to hold 12 domain SDKs, 8 infrastructure packages, and 5 residuals while reporting itself complete.

For every kind you drafted or reused:

1. **Sample its members** — take several from the `--check` enumeration, not the ones you had in mind when you wrote the intension.
2. **Test each against the `membership` bullets**, including the "not an X if…" boundary tests.
3. **Any failure → split the kind, or record the bundling decision** in `follow-ups.md` with the evidence a reviewer needs in order to disagree with you.

**Intension tripwires** — either of these means split or record:

- a `definition` that needs an "or" to span two populations;
- a `membership` bullet naming two naming conventions.

**Prefer identity predicates — where the scanner can carry them.** Give a kind a `matchPackage` so it is closed-world: a candidate that matches no kind lands in `unmatched` → UNKNOWN → Step 5's forced decision. A path-only catch-all silently absorbs the residue instead, which is the failure mode this step exists to catch. Remember definition order is priority — a path-only kind listed above a predicated kind sharing its path makes that predicate dead code.

**At the glob tier there is no `matchPackage` protection, and you must say so.** `matchPackage` reads a package name, which only `js-workspace` yields, so a glob-tier kind cannot be closed-world on identity: where a name would discriminate two populations that share a path, glob cannot enforce it.

**Coverage is a different axis, and at the glob tier you close it with `enumerate`.** By default the glob scanner emits only directories some `match` pattern already claimed, so `unmatched` is empty by construction, coarse UNKNOWN is 0, and a green coverage line measures nothing - Step 5's triage loop is a no-op. Set `enumerate` on the source entry (glob scanner only) to a list of the repo's own unit-bearing manifest globs (`**/*.csproj`, `**/Cargo.toml`, ...): the scanner then adds each matched manifest's parent directory as a candidate independent of your `units`, so a unit-bearing dir no definition claims lands in `unmatched` -> UNKNOWN -> Step 5's forced decision. With `enumerate` configured, UNKNOWN at the glob tier counts real directories, `exclude` STALE reports are judged against a populated `unmatched` and mean what they say, and a newly added project surfaces as UNKNOWN instead of vanishing. One residual: a manifest at the checkout root maps to a directory the match grammar cannot express, so it stays UNKNOWN rather than becoming claimable - resolve that one by hand. Configure `enumerate`, run `--check`, triage its UNKNOWN exactly as Step 5 requires, and report the count in Step 6. Where an ecosystem has no dedicated scanner at all, still propose one in `follow-ups.md` - an ecosystem scanner resolves the package identity that `enumerate` does not.

**None of this makes `js-workspace` strictly better than `glob` - the two trade on different axes.** `js-workspace`'s membership+manifest filter DROPS any dir that is not a workspace member or carries no `package.json`, so it is more accurate on package identity and LESS complete on coverage; `glob` with `enumerate` matches and surfaces directories regardless of membership, catching exactly what the member grain drops (a non-member service dir, a manifest-less preset). Choose the grain per the brief's "Unit grain is YOUR decision" note and defend the choice in Step 6.

## Step 6 — Report

Finish with:

- **The owner briefing (required):** produce a summary a non-Alloy human can act on,
  per the briefing template in the alloy entry skill's `flows/onboard.md` (installed
  beside this skill, so the reference always resolves) - closing with 2-4 judgment
  questions only the owner can answer, each with a recommended answer.
- The draft location and a per-file summary of what you drafted and why.
- **Decompositions considered** (required line): the grain you chose, the rejected alternative(s), and the coverage delta between them - every unit one grain captures that the other drops. Record the same rejected decomposition and delta in `follow-ups.md`, so the reviewer can veto the grain, not just the draft.
- The final `--check` output: units per kind, unmatched candidates, warnings.
- **The coverage triage:** every exclusion you wrote and its reason; any residual UNKNOWN you could not resolve, and why (that is a question for the human, not a thing to bury).
- **The ontology triage (Step 5b):** each kind's intension, the members you tested against it, and any bundling you chose to record rather than split.
- Judgment calls made (unit classifications, pack reuse vs new) and open questions in `follow-ups.md`.
- Repeat instructions: how the human re-runs `--check` and what to look for before committing the draft.

## Step 7 - Install into a repo's own knowledge base (`.alloy/` frame)

When the survey target is a repo that hosts its OWN knowledge base under `.alloy/`, the reviewed draft lands in that `.alloy/` frame. `alloy init` scaffolds the frame first (config skeleton with a `self: true` source, `ecosystems.yaml`, an empty `rulepacks/`, the corpus manifest, and the `.alloy-output/` gitignore line), so the flow is: `alloy init` -> `alloy survey .` -> draft -> green `--check` -> `alloy install-draft` -> human commits.

Install the reviewed draft with one deterministic command (no agent, no manual weave):

```
alloy install-draft
```

It gates on a green draft (no residual UNKNOWN - resolve each with a unit definition or an `exclude` entry first), then weaves every drafted artifact into the committed `.alloy/` frame, all additive:

- `source-entry.yaml` -> `.alloy/alloy.config.yaml` under `sources:`, replacing the init placeholder in place. The installed source is `self: true` (the repo IS the source; referent = local HEAD), stripped of `repo`/`ref`/`path`/`track`/`drift`; `corpusRoot: .alloy/corpus` and the `# TODO(survey)` comments are removed.
- `rulepacks/*.yaml` + `rulepacks/templates/*.md` -> `.alloy/rulepacks/`.
- `manifest-categories.yaml` -> `.alloy/corpus/meta/corpus-manifest.yaml` under `sources.<name>.categories`.
- `units.yaml` (inventory scanner only) -> `.alloy/units.yaml`, with `inventoryPath` set on the entry.

The draft source key must match the source `alloy init` scaffolded, or install refuses; an already-installed source needs `--force` to overwrite. Then the human commits `.alloy/` on its own branch (suggested `feat/alloy-knowledge-base`) - the commit is always theirs. Run the loop from anywhere inside the repo (the CLI walks up to `.alloy/alloy.config.yaml`); invoke the built CLI directly (`node <alloy>/packages/cli/dist/bin/alloy.js`) or `npx @engineering11/alloy-cli` when the repo does not depend on the package.

A drafted category key that also appears in a declared dependency is not a hazard: own categories win unqualified, and the dependency's category stays reachable through its qualified key (`<dependency>/<category>:<unit>`). No rename is required.
