# Flow: onboard - "give me a knowledge base in this repo"

The full guided walk, nothing-to-first-doc. You run every command; the human's only
acts are judgment, review, and commit. One confirmation per phase, never per step;
announce before anything long; show digests, never raw dumps; every question carries
a recommended default.

## 1. Orient

One short paragraph before doing anything: "I'll survey your repo and draft what
should be documented; you approve the plan; I author a first document; you review and
commit. You'll be asked for judgment twice." Silence during work then reads as
progress, and the two checkpoints arrive announced.

## 2. Create the knowledge base, quietly

Read the contract (Rule 0). Run the zero-choice create verb - the one that writes the
repo's own `.alloy/` knowledge base, installs the authoring skills, and registers the
MCP server, and that declares nothing external. Report in two lines what now exists:
the knowledge-base frame, the authoring skills. No output walls.

Add shared knowledge only when the owner asks for it (a company standard, another
repo, or a published foundation package): the add verb declares it, fetches it into
the machine cache, and pins it in the committed lock - one command per source.

**Already-created early-exit:** a repo whose `.alloy/` frame is already present skips
to its first missing beat - no survey yet → step 3; a draft awaiting review → step 4;
everything done → say so and offer the campaign or query flows instead.

## 3. Survey

Hand off to the `alloy-survey` specialist - it owns the sniff/draft/check loop; do
not reimplement it here. Announce first: "Reading your repo to work out what's
documentable - a few minutes."

## 4. The owner briefing - the flow's centerpiece

The specialist's report step REQUIRES the briefing, built from the template below -
one briefing, one producer; never draft a second one here. This beat's job is
delivery: relay it to the OWNER in the repo's own vocabulary and open the
conversation on its question set. A conversation opener, never a data dump.

**The briefing template** (the one canonical home - the survey skill's report step
points here). Every number derived from the check's enumeration, every term from the
repo's own draft:

```markdown
## What I'll document in <repo>
- <kind>: N units - <this repo's definition of the kind, one line> (e.g. <2-3 real unit names>)
Grain: one document-unit per <chosen grain>. Rule of thumb: a unit is a thing one
team ships and owns - a service, a package, an app.
Also considered: <rejected grain> - would give M units; it <captures/drops what>. Your call to overrule.

## What I'll skip (each one is your veto)
- <path> - <rationale, cited to repo evidence>

## Still undecided (needs your ruling)
- <candidate> - <why it resisted classification>

## What a finished document looks like
Each <kind> unit gets <its leaves/sections>. Every document must state when NOT
to use the thing and its anti-patterns (machine-enforced), and is stamped with
the exact commit it was verified against - it can tell you when it goes stale.

## Questions only you can answer
1. Is the grain right - one document per <grain>? [recommended: yes, because <why>]
2. Any skipped path that should be documented after all?
3. <the draft's specific bundling/boundary call, if any>
4. Which unit matters most to you? I'll document it first.
```

Two to four questions, never more; each with a recommended answer so "all defaults"
is a one-word reply.

## 5. Iterate conversationally

The owner reacts in plain language ("those three aren't services, they're deploy
glue"; "one doc per app is too coarse"). Apply the edits through the specialist's own
draft/check/triage steps - route, do not absorb; its anti-anchoring and coverage
guardrails stay in force. Re-brief ONLY the delta ("folded those 3 into an exclusion
with your rationale; 14 units now, was 17"). Loop until the owner says go. Never
re-print the full briefing.

## 6. Install the approved draft

The survey specialist's install step owns the mechanics of landing the draft in the
repo's corpus frame. Then verify it took: run a discovery/status pass and report one
line - the units on disk match the approved briefing (N units across K kinds,
nothing unexpectedly undocumented or unknown).

## 7. First value, fast

Author ONE representative unit via the `alloy-corpus` specialist - the unit the owner
cares most about (the briefing's question set asks; default to the largest unit by
member-dir count in the discovery verb's JSON). Then show a digest: the doc(s)
created, one telling excerpt, the gap markers ("things I could not verify - honesty,
not failure"), and the validation verdict.

The provenance stamp refuses a bundle generated from an uncommitted tree - honest
provenance needs a commit to point at. If that happens, the ask is the owner's
commit of the reviewed frame (their act, never yours); then regenerate and finish
the loop.

## 8. Close with the map

"You have: an approved documentation plan for N units, and your first stamped
document. Next moves: (a) document everything - recommended, I fan out and it runs
unattended; (b) review and commit what's here first." Option (a) continues into
`flows/campaign.md`. Never commit for the user.
