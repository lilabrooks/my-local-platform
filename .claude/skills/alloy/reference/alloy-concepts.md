---
title: "How Alloy Works"
owner: alloy-maintainers
review_after: "2027-02-28"
---

# How Alloy works

This is the shipped self-knowledge reference for the ask flow: the concepts behind
Alloy, version-matched to this install, grounded in the system's architecture. It
covers design and mechanism, not command syntax - the live command contract answers
usage questions, and the real verbs answer questions about your own corpus.

## What Alloy is

Alloy is a knowledge corpus system: a versioned library of markdown documents that
teach AI agents how to build software your way, plus the pipeline that produces,
validates, measures, and distributes those documents.

Everyone has a wiki, a docs folder, a RAG index. What almost nobody has is a corpus
that behaves like a **build artifact**: every document is machine-validated before it
can merge, stamped with the exact commit and file set it was derived from,
mechanically declared stale when that source changes, and served through a versioned
contract that consumers pin like a dependency. Alloy treats knowledge the way a
compiler treats code.

The naive alternatives fail in known ways: hand-written docs rot silently; RAG over
source re-derives everything per query with no curation gate and retrieves deprecated
patterns next to current ones; a wiki has no machine contract, so every restructure
breaks every consumer invisibly; and LLM-generated docs without review measurably
hurt agents - the strongest replicated finding behind the whole design. Generation
must be gated, not trusted.

## The three-role split

Corpus production splits into two halves with a hard boundary, closed by a third role:

- **The CLI is deterministic.** It discovers units, gathers source files, assembles a
  context bundle, validates output, computes drift, and regenerates navigational maps.
  No LLM call anywhere - a red-build test enforces that no Alloy package links an
  LLM SDK.
- **The agent is probabilistic.** It receives the bundle and writes the prose.
  Everything an agent could get wrong mechanically (which files matter, which
  sections are required) is pre-decided in the bundle; everything requiring judgment
  (distilling concepts, writing anti-patterns) is left to the agent.
- **The human merges, always.** Detection and drafting automate; curation does not.
  Unreviewed generated context measurably degrades agent performance, so the human
  gate is load-bearing, not ceremonial.

One sanctioned exception: onboarding a repo Alloy has never seen uses an agent to
draft *config* (never content) for human review. Setup is agent-powered once; the
daily pipeline stays deterministic.

## Corpus anatomy

The corpus is pure markdown + YAML, married to no AI vendor, no skill format, no
transport schema. All tooling is a downstream projection over it.

- **Generated docs** describe the units a source declares - the right default grain is
  one document-unit per thing a team ships and owns (a service, a package, an app).
  A unit's docs split into leaves by audience: consuming it, building it, and the
  shared contract are different readers' questions.
- **Curated docs** hold what lives only in human heads - rationale, conventions,
  patterns, team practices. Each carries a named `owner` and a `review_after` date,
  because calendar TTL is the honest freshness answer where no code referent exists.
- **Category index maps** are machine-maintained navigation: each doc declares what it
  owns and a load-when trigger phrased as the reader's question, and a deterministic
  roll-up projects those into the category map. The load-when column turns the corpus
  into an index, not a library.
- **The manifest** is the consumer contract: category trees, doc shapes, and named
  views, shipped inside the artifact and carrying its own version fields, so
  consumers resolve structure from data instead of assuming layout.
- **Views** scope what a consumer sees: a view is a set of sources plus a
  supersession-visibility rule, and a dependency selects one view of the knowledge
  base it points at - no agent ever infers which knowledge applies.
- **Own knowledge base and dependencies:** every repo has its own knowledge base in a
  committed `.alloy/` frame whose source is the repo itself (a `self: true` source),
  so its drift referent is the repo's own HEAD - docs and code share one commit
  history. Shared knowledge (another repo, or a published package) is a declared,
  version-locked dependency, fetched into the machine cache; a repo's scope is its own
  knowledge base plus its declared dependencies, never anything ambient.

## Trust machinery

This subsystem answers "why should an agent trust this file?" in three mechanical steps.

**The quality gate.** Machine-checked validators run on every doc: frontmatter schema,
required sections per document kind, structural minimums, negative-knowledge
minimums, gap-marker surfacing, lifecycle integrity, curated governance. A doc that
fails cannot merge. Two gates deserve emphasis:

- **Negative knowledge is mandatory.** *When NOT to Use* and *Anti-Patterns* sections
  are enforced with minimum entry counts, because negative knowledge is what agents
  most lack and what raw source can never show.
- **Honesty is structural.** When something cannot be verified against source, the
  author must write an explicit `> ⚠️ GAP:` marker instead of guessing. Gaps are
  aggregated into a tracked work queue - a marked gap beats a confident guess.

**The stamp.** Provenance is written only after the gate passes, never at generation
time. Each generated doc records: the exact commit it was derived from (the git
referent that yields a changed-file list), a content hash over the matched input
file set (survives force-pushes, covers non-git sources), and a hash of the
extraction contract itself (catches the drift git cannot see - a widened glob or an
edited template makes a doc stale with no source file touched).

**Mechanical drift.** "Is this doc stale?" becomes a computation: the files changed
between the stamped commit and the tracked tip, intersected with the doc's declared
input set (its extraction surface). A change outside that surface never marks drift.
The states are honest and distinct: fresh, drifted (source files changed), contract
drift (the extraction rules changed), hash drift (the referent could not be diffed -
rebased or unfetchable - and the content hash no longer matches: content changed
under an unresolvable ref), pinned, and unverified (nothing verified it - never
reported as fresh).

**Coverage accounting** is the whitelist's complement: every source element lands in
exactly one of EXTRACTED (a rule covers it), EXCLUDED (a recorded decision with a
mandatory written rationale), or UNKNOWN (a surfaced gap demanding one of the other
two). UNKNOWN is a demand, never a shrug - a new folder in a covered source announces
itself instead of waiting to be missed. An exclusion without a written rationale is
rejected outright: a silent ignore wearing a config hat.

The honest residual, named out loud: the gate checks doc **shape**, not truth. Human
spot-reads against source remain the only truth check.

## The automation ladder

Automation goes exactly two steps up and stops:

1. **Detect** - automatic, continuous: drift and coverage are computed and surfaced.
2. **Propose** - automatic, batched: regenerate, draft scoped to changed files,
   present for review.
3. **Merge** - **human, always.** This step is permanent by design, not by gap.

So: Alloy never auto-merges documentation. Anything that changes the corpus passes a
human review.

## Distribution

Shared knowledge is a declared dependency: a git repo at a ref, or a published
package. Intent lives in the corpus manifest's `dependencies:` block; the exact
resolution (version or commit) lives in the committed `.alloy/corpus.lock`, and the
bytes are fetched into the machine cache, keyed by identity then version-or-commit. A
dependency selects one view of the knowledge base it points at; a restructure is a
major version bump behind a handshake, not a silent breakage. Docs whose homes move
leave loud redirects (a superseded status pointing at the successor), never a silent 404.

Agent access goes through read-only query tools (resolve, search, manifest, matrix)
served over the scope of the open repos - each repo's own knowledge base plus its
declared dependencies, from working trees and the cache, never anything ambient. Own
categories win unqualified, then the single other knowledge base in scope declaring
the category, else a loud ambiguity; `<name>/<category>:<unit>` always resolves. Every
miss is a measurement: unresolved queries are logged (key and outcome only) and ranked
into a coverage-gap queue - what agents look for and do not find is the highest-value
backlog.

**The console** is a local, strictly read-only web UI over the same pure functions
the CLI uses: a corpus browser and doc inspector (provenance, lifecycle, supersession
banners), a live relationship graph, a resolver playground with view switching,
search, and the operations views that make the trust machinery visible - coverage
(EXTRACTED / EXCLUDED / UNKNOWN with the UNKNOWN queue and exclusion rationales),
freshness (per-unit drift with changed-file lists), and the gap queue. Read-only is
structural: no POST route exists, and a full request sweep writes nothing.

## Glossary

- **unit** - one documentable thing a source declares (a service, a package, an app);
  the grain of generation, drift, and coverage.
- **leaf** - one document of a unit's doc set, split by audience.
- **kind** - a unit's type; each kind fixes a doc shape (required sections).
- **rule pack** - the per-kind YAML pairing file globs with extraction prompts; the
  judgment about which files feed a doc, kept in reviewable data, never code.
- **extraction surface** - the union of a rule pack's globs: the unit's declared
  input set, and the unit of drift intersection.
- **scanner** - the small deterministic plugin that enumerates a repo's candidate
  units from what the repo already declares about itself.
- **referent** - the source state a doc was verified against (a commit, or a repo's
  own HEAD for a `self: true` source).
- **stamp** - the post-gate provenance record: commit ref, content hash, contract hash.
- **drift** - changed files since the stamp, intersected with the extraction surface.
- **gate** - the machine-checked validators every doc must pass to merge.
- **gap** - an explicit marked unknown, aggregated into a work queue.
- **view** - a named set of sources plus a supersession-visibility rule; a dependency
  selects one view of the knowledge base it points at.
- **dependency** - another knowledge base this one builds on, declared in the manifest
  and pinned in the lock (a git repo at a ref, or a published package), fetched into
  the machine cache.
- **scope** - the union of the open repos' own knowledge bases and their declared
  dependencies; the repo holding the working directory is primary.

---

Further reading: https://docs.alloy.engineering11.com
