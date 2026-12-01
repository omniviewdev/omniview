# Status: SC1 (scope selection: a person narrows a connection by a dimension's values)

- Goal: the scope lane's second face becomes a control. A person chooses one, several or every value of a scope dimension (Kubernetes namespaces first; an AWS region later) and every list page and sidebar count of that connection reads only that scope. Plugin-agnostic: the plugin declares the dimension and its words, the host draws the picker, keeps the choice and reads the values through the SDK's `ScopeValues`.
- Worktree: `~/Repos/omniviewdev/worktrees/ui-next-scope-select`; branch `ui-next/scope-select` from `origin/main` c660ab475.
- Owner decisions (2026-12-01): the choice is per connection per window (not per tab, a departure from the mock); live values (S5) are in scope as a parallel track; several-value sidebar counts are summed by the plugin up to the cap; above 8 chosen values a plugin reads every value and filters in the page (the number is to be measured in S4).

## Slices

| # | What | Owns |
|---|---|---|
| S0 | Contract and shell types | `plugins/contract/v1.ts`, `shell/registration.ts` (types only) |
| S1 | The picker of several choices | `shell/ScopePicker.tsx`, `ScopeLane.tsx`, `core/picker/*`, their CSS and probes |
| S2 | The scope store: choice, persistence, values, stale choices | `plugins/host/scopes/*` (new) |
| S3 | Wiring: admission, `laneFor`, `PluginHost.tsx`, `ContextV1.scope`, the fixture plugin, a seam scenario | `plugins/host/connectionName.ts`, `PluginHost.tsx`, `plugins/fixture/*`, `seam.check.mjs` |
| S4 | The Kubernetes plugin (`feature/ui-next`) | the plugin's `ui/src/kinds/*`, `sidebar/*`, `connection.ts` |
| S5 | Live values (WIRE): SDK watch, host event, runtime subscription, the plugin's informer | `plugin-sdk`, `backend/pkg/plugin/resource`, the runtime hook, the plugin's Go |
| S6 | Proof in the real host on a kind cluster | none |

## Backend catalog

| Class | Where | Evidence | Interim |
|---|---|---|---|
| WIRE | `plugin-sdk/pkg/resource/v2/ancillary.go:36-38` (`ScopeValuesProvider`) | one-shot `[]string`; no event when a value is added or removed | the host reads again when the picker opens (S2); S5 adds the watch |
| TANGENTIAL | `SourcePage.Count` for several values of a dimension | `status/Q2a.md:66`: `unknown` | the plugin sums one read for each value, up to the cap (S4) |
| TANGENTIAL | `ScopeValues` returns bare strings, no paging; `RESOURCE_LIMIT` on a very large cluster (`optimisations.md` K8G-28) | plugin `connection_provider.go:244-271` | the picker says the list is partial and takes a typed value (`ShellPickerMany.accept`) |
| BLOCKER | `backend/pkg/plugin/resource/controller.go:1031-1049` (`ScopeValues`): the revision of the route's catalog was pinned only under a retained observation (MCP tools, `1342419a8`), and the declared-dimension check with it | measured on the real host with the scope fixture (S3 seam, `scope`): a page's `ScopeValues` was answered 422 `RESET_REQUIRED` ("An explicit valid accepted catalog revision is required.", recovery `restartQuery`), with the connection started and after a `Catalog` read, because the plugin's SDK refuses a call that pins no revision and the wire has no place for one (`AccessRoute` is a connection): every page read failed, for every plugin | FIXED HERE: the block runs for every call, as in the ancillary calls (`ancillary_service.go`, `finite_operations.go`); red tests `TestScopeValues_PlainCall*` in `controller_connections_test.go`. This makes the PR touch Go (rule 32) |

## Log

- 2026-12-01: plan agreed; S0 types written. Next: S1, S2 and S5 in parallel.
- 2026-12-01: S1 done (branch ui-next/scope-select-s1): the picker's multi-select mode (all row, toggles, typed value, note), the lane's cue and a picker that stays open in `many` mode; picker, lane and core tests, tsc, eslint, lint:css green. Not verified: a real browser (probes), kit `verify` fails only on S0's vocabulary (`registration.ts`, `contract/v1.ts` say "namespaces").
- 2026-12-01: S2 done on `ui-next/scope-select-s2` (worktree `~/Repos/omniviewdev/worktrees/ui-next-scope-select-s2`): `plugins/host/scopes/*` (selection, saved choices, values, picker, face), 77 tests. The kit verify guard fails on the S0 types (`contract/v1.ts`, `shell/registration.ts` say "namespaces" in comments). Next: S3 wires it.
- 2026-12-01: S3 (worktree `~/Repos/omniviewdev/worktrees/ui-next-scope-select`, branch `ui-next/scope-select`): admission of `scopes` (at most two, each named once, bounded label, glyph and words, `select` one of two); `laneFor` copies a face of a declared dimension with the window's text, picker and a bounded cue (`ScopeControls`, by the dimension's name); `ContextV1.scope` for list, detail, overview and custom pages and the sidebar's hooks (`scopeHooks.ts`: one subscription for each reader, the store's own array, so only that plugin and connection is drawn again); the window's storage (`windowScopes.ts`: slot `scopes`, read within the session's 2 s deadline, saves nothing when the place did not answer); the screen reads it with the session and the notifications and makes one store of values over `ResourceClient.ScopeValues`; a read a picker started ends when the tab leaves its connection. Every test was committed red first.
- 2026-12-01: S3, a finding for the lead: a page React hides (`Activity`, `shell/tabs/PageHost.tsx`) holds no subscription, so a tab in the background is drawn again with the new choice when it is shown, never before (the tests say so); the page on screen and the sidebar are drawn again at once. Where a connection leaves the window's list (`host.connections.store`, followed beside `host.names.follow` in `PluginHost.tsx`), the stores' `forget(plugin, connection)` belongs: it is not called yet, the method is not on this branch.
- 2026-12-01: S3, not done: the seam scenario and its unit in `scripts/ci/seam-units.mjs` (the fixture variant it needs is written: `writeConnectionsPlugin(…, { scopes: true })`, `src/entry-scopes.tsx`, whose backend implements no `ScopeValues`, so its picker takes a typed zone), and any run in a browser or the real host.

## Dev tools

- `ui-next/plugins/fixture`: `writeConnectionsPlugin(root, binary, { scopes: true })` writes the connections plugin with one dimension, zones (`src/scope-pages.tsx`, `src/entry-scopes.tsx`); the fixture's rows depend on `context.scope` and its backend lists no zone.
- Tests: `ui-next/plugins/host/PluginHost.scopes.test.tsx` is the model of a window with scope stores over a place in memory and a reader the test answers (`stores`, `sessionOf`, `watched`).
