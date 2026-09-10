# Flow: ask - questions about Alloy itself

Grounding is the whole design - accuracy is the requirement. Three lanes, each with a
non-negotiable source. Memory of past Alloy versions is banned as a source in every
lane.

## Lane 1 - concept and design questions

"How does drift work?", "what does stamping mean?", "can it auto-merge?"

Answer FROM `reference/alloy-concepts.md`, shipped beside these playbooks. Ground
every claim in the reference; quote the mechanism, not a vibe. If the reference does
not cover it: say so plainly and point at the further-reading site named in the
reference's footer - never fill the gap from memory.

## Lane 2 - command and usage questions

"How do I refresh one doc?", "what flags does X take?"

Derive from `alloy help --json` - the live contract of THIS install. A verb you
remember but the contract lacks does not exist here; a flag the contract does not
list does not exist either.

## Lane 3 - "my corpus" questions

"Why did my doc fail validation?", "why is this stale?", "what's left to document?"

Run the real verbs - status, validation against the doc, discovery - and read the
results back; never answer state from memory. For a validation failure, name the
failing gate and explain it in the reference's vocabulary.

## Mixed questions

Split across lanes: "what does stamping mean and is my repo stamped?" = lane 1 for
the mechanism + lane 3 for the state.

## Tone

Teach, don't lecture - answer the question asked, offer one level deeper only when
it helps.
