# EX4 · Attribute failures, keep refusal sentences, record timings, feed Problems

PR #853, merge `90e6c5190`. What a person and a developer see: [host reference, "Attribution and diagnostics"](../slices/extension-runtime-v1.md#attribution-and-diagnostics); the states and sentences: [author guide, "Debugging"](../slices/extension-api-v1.md#debugging).

Worktree `~/Repos/omniviewdev/worktrees/ex4-attribution`, branch `ext/ex4-attribution`, cut from `origin/main` `a16ea0c85` and rebased onto `cf7471bb8`. PR: <https://github.com/omniviewdev/omniview/pull/853>.

Every refusal, failure and slow step is attributed to `<plugin>/<offer>` at `<owner>/<point>` in one catalogue (`ExtensionAuthority.catalogue()`, `refusals()`, `diagnostics`; `extensionDiagnostics.ts`) and listed in Problems (`conditions.ts` `extensionConditions`, the producer `extensions` in `panelTools.ts`). The stage also added the per-contributor limit at a point (the starvation case: 32 never-matching offers under `aaa` hid `zzz`'s tab). Host only; no Go change, SDK tag or contract change.

## Decisions

- **The authority owns its diagnostics** (`authority.diagnostics`), with no context and no constructor argument: every place that records already holds the authority, `ExtensionView` can have one context, and the view's `LiveBody` already nulls the authority for the contributor's subtree.
- **A native `extension.error` row is a source with `error` set**, not a separate `refuseSource`: it gets generation fencing and withdrawal like every source, so a stale refusal cannot outlive its load. `ExtensionSource` gained optional `name` and `version` for the sentences.
- **The limit is per contributor and comes after the conditions.** `EDGE_WINDOW = 32` (a contributor's first 32 bindings at a point, in ASCII order, before conditions) and `SOURCE_LIMIT` (3 in a placement, 8 in a sidebar group) replace one window of 32 for the whole point; `eligible` walks rows in host order, evaluates the declarative condition of each (no contributor code) and counts only those that apply and are allowed. There is no priority: the contract declares none.
- **`over` is only what is sure, and a read writes nothing.** An offer past its contributor's first 32 is `over`; so is an offer with no condition past the limit at a placement other than a menu. A menu has no sure count (its destination screen can drop an offer at an opening) and a conditional offer may still be brought in, so neither is `over`. `eligible` keeps no state about what it dropped (a first version did, and a read that woke watchers was a review finding). EX13 later extended `over` (`extensionLimit.ts`).
- **The catalogue is a cheap store** (one revision, bumped when a source, point, edge, refusal or the *set* of failures changes; a time is not one) built only when the Extensions page asks, with `subscribeCatalogue` announcing once per microtask and building nothing. Problems reads `refusals()` (from the index of sources and edges alone) and the diagnostics, never the whole catalogue. `sourceName(id)` names a route-less contributor, which the plugin store has no entry for.
- **Render time is the time to the first commit**, so a wait for a view's data (EX9's data views) is never render time and never "slow". `timed` also clears a failure of the same step.
- **More failure sentences than the plan named**, so that nothing is a bare "unavailable": the views module could not be read, is not valid, threw while loading, does not export the name, did not load or finish rendering within 5 s; an answer that is not a valid label and value or text; the related read failed or did not answer within 5 s. A withdrawal, a cancellation and a role that did not load for the call that waited for it are not failures of the call.
- A section's or information item's failure is recorded by `evaluateExtensionFeature` (stage `evaluate`); `DetailScalar.tsx` has no boundary of its own, so there is nothing of a contributor to catch there.

## Limits

- Problems gets **one row per incompatible offer**; many incompatible offers of one plugin are noisy. Collapsing them per plugin (a row with a count that opens the Extensions page filtered to it) needs a search written into the page's kept memory, a producer change and a seam control.
- A contributor whose feature call timed out is held back for that generation, and its sibling cards are recorded with the sentence "Another extension of the same plugin did not answer in time, so this one is held back until it does." (`extensionFeature.ts`, `HELD_BACK`).
- A cap across contributors (4 tabs or cards, 12 items, 16 leaves) is not modelled in the catalogue: such an offer stays `active`.

## Not verified

The other seam phases, the kit probes and the cluster check; a native window; a contributor that blocks the main thread; the slow thresholds on a real slow load (asserted with a fake clock).

## Log

- 2026-11-29 done: `extensionDiagnostics.ts` (records per binding, bounded at 128; `messageOf` reads only an Error's own `message`); the authority owns the diagnostics, `catalogue()` and `subscribeCatalogue()`; refusal sentences for a manifest that does not decode, one that changed under a generation and a native `extension.error`.
- 2026-11-29 done: attribution in `ExtensionView`, the role loader, `extensionFeature` and `extensionRelated`; Problems (`extensionConditions`, producer `extensions`); seam control `problems-listed`.
- 2026-11-29 review (Main, eleven items): the catalogue became a cheap store, Problems no longer builds it, the limits became a table per placement, a plugin's own words pass the host's text gate.
- 2026-11-29 rebased onto EX7a (#852): one conflict in `seam.check.mjs` (both stages' lines kept); the packages rebuilt.
- 2026-11-29 finished: PR #853 merged `90e6c5190`. Exit test: tsc, eslint, kit `verify` clean; `pnpm test` 518 files, 12,030 tests; the seam passes in WebKit (8.7 s) and Chromium (7.0 s). Next: EX5a and EX5b read the catalogue.
