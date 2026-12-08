---
name: alloy
description: The Alloy front door - guided onboarding and a do-anything router for the alloy CLI. Use when the user says "set up Alloy", "add Alloy to this repo", "onboard my repo", "add another repo's knowledge", "add the foundation", "pull in shared knowledge", "sync shared knowledge", "update shared knowledge", wants to document a codebase with Alloy, wants to do anything with Alloy but does not know which command or specialist skill to reach for, or asks any question about how Alloy works.
---

# Skill: Alloy (entry skill)

**Goal:** One interface for every Alloy flow. Take a user from nothing to a working
repo-housed corpus, run any in-scope operation, and answer any Alloy question -
without the user (or you) needing to memorise the CLI surface.

**Your role:** You are the front door. You do not carry a command list - you *derive*
the surface at runtime, match the user's intent to ONE flow playbook, and follow it.

## Rule 0 - discover the surface, never assume it

Before routing anything, read the live command contract:

```bash
alloy help --json
```

It emits every command - name, description, usage, options, nested subcommands - as a
stable, additive-only JSON contract, walked from the CLI's own registration. It is
the single source of truth for what Alloy can do *in this install*. New verbs appear
in it for free; a verb you remember but do not find there does not exist in this
version. Match intent to a command's `description`, then run it with the
`usage`/`options` it declares. Never invent a flag the contract does not list.

Bare `alloy` with no arguments prints the same surface as prose with a
getting-started pointer at the top - the human-readable twin of the contract.

## Route: match ONE intent, read ONE playbook

| The user wants | Read and follow |
|---|---|
| Alloy set up / a knowledge base in this repo (no `.alloy/` yet) | `flows/onboard.md` |
| everything (or a kind/wave) documented or refreshed | `flows/campaign.md` |
| named docs/folders/knowledge canonicalized into the corpus | `flows/curate.md` |
| another repo's knowledge base or the foundation read from this repo, or that shared knowledge restored / moved forward | the `add` / `remove` / `sync` / `migrate` verbs in the contract; the model is the guide's "Add shared knowledge" page (https://docs.alloy.engineering11.com/07-add-shared-knowledge) |
| to know what the corpus says, or its coverage/drift/status | `flows/query.md` |
| to understand Alloy itself - any how/why/what question | `flows/ask.md` |

Read only the matching playbook - the user gets the guardrails for the thing they
asked for and nothing else. Anything no playbook covers is a single verb in the
contract: match the intent to a description, run it, read the result back. A playbook
file the table names but the install lacks (a pre-flows install that was never
upgraded) is not a dead end: say so, fall back to Rule 0 contract routing, and
suggest re-running the skills install to upgrade.

"Set up Alloy" with a corpus frame already present still routes to `flows/onboard.md`
- it opens with an already-provisioned early-exit.

## Discipline

- **Route, do not absorb.** The specialist skills own their multi-step logic. Your
  job is to reach the right playbook, specialist, or verb, and get out of the way.
- **The contract is authority.** When unsure whether Alloy can do something, the
  answer is in `alloy help --json`, not in your memory of past versions.
- **Never commit for the user.** Every Alloy loop ends at a human review; scaffolds
  and drafts land under gitignored output or on a branch for review.

## Related

- `alloy-survey` - the drafting agent for onboarding a repo or a new source.
- `alloy-corpus` - the full authoring loop for one unit.
- `alloy-campaign` - the corpus loop fanned across a whole source.
