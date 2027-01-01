# Flow: curate - canonicalize named material into the corpus

The user names a folder, docs, or a pattern-in-code and wants it canonical. Curation
is for what lives only in human heads - architectural rationale, conventions,
patterns, team practices. Everything derivable from code is generated with provenance
instead; if the material describes what code already asserts, say so and point at the
generated lane rather than duplicating it.

## 1. Take the material and the intent

Read ALL of the named material before proposing anything. Skimming produces doc
boundaries that mirror the files you happened to open, not the topics.

## 2. Propose the doc set, one confirmation

Propose which shared category each doc belongs to - categories read from the corpus
manifest, never assumed - one doc per bounded topic. A topic = one "how/why do we do
X" question; a doc that needs an "and" in its title is two docs. Each proposal gets a
title and a one-line scope. Then one confirmation: "Approve, trim, or redraw the
boundaries."

## 3. Scaffold and author

For each approved doc:

1. Run the curated-scaffold verb - it emits a skeleton that already passes the gate,
   governed from birth with an owner and a review date.
2. Physically author the content from the named material and the real source it
   points at. Every doc declares when to load it - a retrieval trigger phrased as
   the reader's question - so the corpus stays an index, not a library.
3. **Negative knowledge is your explicit job.** Every doc says when NOT to use the
   thing and names the anti-patterns; it is what agents most lack and what raw
   source can never show. If the material is silent on when NOT to use the thing,
   ask the owner one targeted question per doc rather than inventing boundaries -
   that knowledge is precisely what only humans hold.
4. Where something cannot be verified, leave a gap marker as an honest unknown.
   A marked gap beats a confident guess.

## 4. Validate until green

Run the validation verb until every doc passes, then present a per-doc digest: what
it claims, the negative knowledge captured, any gap markers left as honest unknowns.

## 5. Close

"K curated documents, gated and governed. Review and commit; your review date will
nag you when they age." Never commit for the user.
