# EX6 · List facts; conditions on every binding

PR #854, merge `c83304b54`. What an author writes: [author guide, "Kinds, facts and conditions"](../slices/extension-api-v1.md#kinds-facts-and-conditions); how the host projects and matches: [host reference, "Admission and binding"](../slices/extension-runtime-v1.md#admission-and-binding).

Worktree `~/Repos/omniviewdev/worktrees/ex6-conditions`, branch `ext/ex6-conditions`, cut from `origin/main` `a16ea0c85` (EX2) and rebased onto `90e6c5190`. PR: <https://github.com/omniviewdev/omniview/pull/854>.

An owner can publish a fact that is a list of strings, and any binding (a section, a detail tab, a menu item, a sidebar view) can test a fact: `equals` for a string or number, `includes` for a list (A29). A contributor's entry shows under an owner's sidebar only for the connections whose published list holds its value. Touched: the wire decoder, bounds and author types (`packages/omniviewdev-runtime/src/ui/extensions/`), the packager, the host's projection, authority, role loader and sidebar mount, and the contract.

## Decisions

- **The owner's `useOutletContext` hook runs in a component of its own**, not inline in the sidebar host: `PluginHost` and `MountedLocation` are not keyed by owner and a plugin's hook is another plugin's hook count, so calling it inline would throw "rendered more hooks" when the rail changes owner or a plugin reloads. `SidebarFacts` is used at both mounts of the point (each with its own lease), inside a `ContributionBoundary` keyed by plugin and generation, whose `resetKey` is the visit (compared by identity), around a `Suspense` whose fallback is `NoFacts`.
- **Three states (the lead's decision).** An object is *known*; `undefined` is *not known yet* (what was known stays, nothing with a condition is listed before the first object, the mount is `pending`, a restored view draws the host's loading page until the hook first answers); a hook that throws or suspends, or none, is *no facts*. **Unknown is never true.** `ExtensionView` refreshes a sidebar Body in place when a list it requested changes and still matches.
- **A lease is needed to test a condition**, so a mount never attached lists nothing; `observeSidebar` no longer takes the visit (`attach(visit)` does), one observation lives for an owner and a scope, and the leaves stay drawn across a navigation. The lease is new for each visit.
- **Leaves come from `eligible()` where a placement exists**, so EX4's limits (8 of one contributor, 16 in all, after the conditions) apply and the group counts nothing of its own. A tab's face (`viewFace`) and the switch of a tab's connection (`viewBinding`) have no lease and no facts: they ask whether the point declares the leaf.
- **Read rows and facts have two types** (`Row` and `Fields` in the wire types; `RowFields` and `Fields` in the author types), so `defineRead` refuses a list at compile time and the decoder at build time. The author's build error names the offer and the field (`Extension manifest condition on "tags" of offer "gated-tab": expected includes, not equals, for a list field`).
- **`loadExtensionBody` no longer refuses a sidebar Body that requests a field** (a condition's field must be requested); the refusal of a `read` stays.
- **No coercion, bounded.** A string for a list, a non-string in a list, a hole, an accessor, an array-like or a nested list is no fact; 64 strings of 256 UTF-16 units, own array only, counted against the 16 KiB projection (63 strings of 256 units fit, 64 do not); no other field is inspected on a non-match (`extensionProjection.test.ts` "reads the tested facts in order").

## Limits

- **The face of a restored conditional view** (`describeView` has no lease): a background or restored tab of a conditional leaf shows the leaf's label while its page says "View unavailable" where the list does not include the value. The same gap exists for an entry past its contributor's limit. A title that agrees needs the facts of a mount that is not on screen.
- **A hook that answers `undefined` for ever** leaves a restored conditional tab loading for ever: there is no deadline, by the lead's decision that unknown is not false.
- **An owner switch on the rail draws the extension group one render later** than before: a mount lists nothing until it is attached, where it listed the point's declared leaves at once.

## Held by

`wire.test.ts`, `extensionProjection.test.ts`, `extensionAuthority.test.ts` (one gating test per kind), `PluginHost.sidebarMount.test.tsx`, the packager test, and four seam assertions with four controls, on the pair's `gated-tab`, `gated-tool` and `loaded-tool` offers.

## Not verified

Go and Windows (no Go file changed), Linux; a real owner (K2a and K2b re-vendor and place the points); the `loading` page's wording (asserted by its busy state, not read in a browser).

## Log

- 2026-11-29 done (runtime, packager): `MAX_LIST_ITEMS = 64` and `MAX_LIST_ITEM = 256`; the `list` tag in a point's `fields`; `includes` on every kind of binding; the packager's own "when requires a menu or detail-tab point" refusal dropped (the decoder is the one place a condition is judged).
- 2026-11-29 done (host): list copy in `extensionProjection.ts` (an own array of at most 64 strings of at most 256 units, frozen); the sidebar's `useOutletContext` and its three-state facts; the fixture pair's `tags` and `capabilities` and the `gated-tab`, `gated-tool` and `loaded-tool` offers; docs.
- 2026-11-29 review (Main): the owner's hook runs in a component of its own, unknown is never true (see Decisions).
- 2026-11-29 rebased onto EX7a and EX4 (#852, #853).
- 2026-11-29 finished: PR #854 merged `c83304b54`. Exit test: `pnpm test` 518 files, 12,065 tests; runtime 1,086 passed; the seam passes in WebKit (9.2 s) and Chromium (8.1 s) with 23 of 23 controls in each. Next: EX5a, EX7b.
