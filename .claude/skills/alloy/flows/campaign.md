# Flow: campaign - document everything (human mode)

Human-mode orchestration around the `alloy-campaign` specialist, plus the finale that
makes the result land: the corpus as a live map. The specialist owns the loop; this
flow owns the framing, the aha moment, and the console handoff.

This flow is HUMAN MODE ONLY. The `alloy-campaign` specialist is also invoked
headless by CI with an explicit worklist; it never boots a console and never detects
CI - the invocation path IS the mode switch. Never edit or duplicate the specialist's
loop here.

## 1. Scope in one exchange

Relay the user's selection to the `alloy-campaign` specialist. It derives the
worklist, asks scope when none is given, and prints the resolved list and count for
confirmation - the last cheap checkpoint. Do not duplicate its questions.

## 2. Set expectations, then go quiet

"Dispatching N units, up to 6 in parallel; this is the long part. I'll verify every
unit mechanically when the wave lands." Progress notes at wave boundaries only.

## 3. Delegate wholly

The specialist owns dispatch, verify-from-stamps, one re-dispatch, finalize, and the
residue checklist. This playbook adds nothing to that loop.

## 4. The aha moment (entry-skill-owned, HARD RULE)

After the specialist's final report, re-derive the headline numbers mechanically,
never from a subagent's claim: total docs and the corpus path are top-level in the
status verb's JSON; the per-source unit/kind split lives in its coverage section,
which is empty for a source with no coverage block - when it is, take the units/kinds
denominator from the discovery verb's JSON instead. Then announce:

> "You now have a full, validated, provenance-stamped corpus: N documents across M
> units - every one machine-gated, and stamped with the exact commit it was verified
> against, so it knows when it goes stale."

## 5. Boot the console and land on the graph

Find the console verb in the contract - the read-only server. Launch it BACKGROUNDED
(it blocks until stopped); read the printed base URL; verify it answers; then MINT
the full graph URL (the printed base + the graph route, `/graph`) and print it as its
own clickable line - never describe where to click in place of the link:

> Open this - it's your corpus as a live map: every document a node, every
> relationship an edge. Filter by kind, click a node to inspect its provenance.
> Read-only - it can't change anything.
>
> http://localhost:<port>/graph

You own the background process: say that the console keeps serving until stopped and
exactly how to stop it (the backgrounded process id, or Ctrl-C when they relaunch it
themselves). If the port is taken, retry with the verb's port option and say so.

## 6. Close the mechanical loop, then hand over the judgment

Run the corpus-wide validation verb over the corpus root and report its result - the
campaign specialist hands this to the owner as residue; in human mode you run it. The
human's remaining acts are judgment and commit. Then relay the specialist's judgment
items (validator warnings, gap counts, units needing a human ruling) as a checklist,
and close on the trust story:

> "Review and commit when you're happy - nothing lands without you."
