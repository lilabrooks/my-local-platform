# Flow: query - "what does the corpus say about X"

Two lanes. Classify first: a content question ("what does the corpus say about
auth?") vs a state question ("what's undocumented / stale / excluded?"). Answer from
the corpus and the real verbs, never from memory of either.

Honesty note baked in: resolve/search exist as MCP tools and console views, not as
CLI verbs - do not pretend otherwise.

## Content lane

1. Locate the corpus root - the status verb's JSON names it.
2. Navigate the manifest and the category index maps - their load-when column is the
   routing table - to the right leaf or leaves, and read them.
3. Answer citing the doc path. When the question is "should I", quote the doc's
   negative knowledge (when NOT to use, anti-patterns). Surface gap markers honestly:
   "the corpus flags this as unverified."
4. A miss is a signal, never a dead end: "the corpus doesn't cover this - want me to
   curate it?" and hand to `flows/curate.md`.
5. When a corpus MCP server is registered in the repo, its resolve/search tools are
   the faster lane - use them. The query verb in the contract resolves the same way
   from the CLI.
6. Every resolve answer ends with a `[scope]` line naming the primary root, the other
   open roots, and the referenced sources (other repos' knowledge bases, or the
   foundation) that were considered. Read it before answering: a source listed as
   `unavailable` was declared but not fetched here, and the sync verb is the fix.
   Cite a doc from a referenced source with its qualified key
   (`<source>/<category>:<unit>`) so the answer says where the knowledge came from.
7. A not-found carries exactly one reason - relay it, never guess around it:
   **ambiguous** (several sources declare the category; qualify the key),
   **out-of-scope** (no source in scope answers; the message names the add verb that
   would bring one in - offer it), **absent** (in scope, the unit is not there; this
   is the miss step 4 curates).

## State lane

Run the status verb (JSON for precision) and translate, never paraphrase from memory:

- **Drift** answers name the changed files: "these 2 files this doc was built from
  changed."
- **Coverage** answers name the undocumented units and the excluded-with-rationale
  set - and treat UNKNOWN as a demand for a ruling, never a shrug.
- **Governance** answers name the docs past their review date and their owners.

## Offer the console

For anything better explored than narrated - the graph, the coverage board, search -
offer to serve the read-only console (find its verb in the contract) and mint the
relevant URL.
