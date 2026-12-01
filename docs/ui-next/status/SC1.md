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

## Log

- 2026-12-01: plan agreed; S0 types written. Next: S1, S2 and S5 in parallel.
- 2026-12-01: S1 done (branch ui-next/scope-select-s1): the picker's multi-select mode (all row, toggles, typed value, note), the lane's cue and a picker that stays open in `many` mode; picker, lane and core tests, tsc, eslint, lint:css green. Not verified: a real browser (probes), kit `verify` fails only on S0's vocabulary (`registration.ts`, `contract/v1.ts` say "namespaces").
- 2026-12-01: S2 done on `ui-next/scope-select-s2` (worktree `~/Repos/omniviewdev/worktrees/ui-next-scope-select-s2`): `plugins/host/scopes/*` (selection, saved choices, values, picker, face), 77 tests. The kit verify guard fails on the S0 types (`contract/v1.ts`, `shell/registration.ts` say "namespaces" in comments). Next: S3 wires it.
