# Codebase violations ledger

Running list of structural problems, what each one costs, and the rule that stops it from coming back. Baselines were measured on `934b6c2d8d` (0.37.0).
A row is closed when its count is zero and its rule is on. A count may only go down.

Status: `open`, `rule on` (new cases blocked, old ones listed), `closed`.

## In work

Work goes on while a release is prepared; only merging waits for the tag. A pull request updates its row here when it lands.

S3 is in work now. The order:

1. **S3 and S4:** `resource.controller` and `pluginManager` are being split into modules, one pull request at a time. S2 can go on only after it: the parts that are left in `host.Run` take up to 41 values, because these two types are passed to everything.
2. **S7:** folders for `plugin/resource`, `plugin`, `internal/devworkspace` and `internal/mcprelay`, by subject, as `ui-next/plugins/host` got them.
3. **S5:** the 20 directories of `internal/` that import `backend/`.
4. **D4, S8, X4, L7:** each can be taken alone.

## Structure

| ID | Violation | Baseline | Rule that holds it | Status |
|---|---|---|---|---|
| S1 | Feature code in the root `package main` | None left: 2 Go files, `main.go` (30 lines: the embeds, the build variables, the call of `host.Run`) and the one test that runs the real `main()`. At the baseline: 142 files, 10,104 source lines | `internal/repolayout`: the root files are listed, a fixed length (2) that is only lowered | closed |
| S2 | One function builds the whole host | `host.Run` in `backend/host`, 1,402 lines (as `main()` at the baseline: 1,918). Seven subjects with few inputs are functions of their own. The rest was measured and left: a function for it would take 8 to 41 values, which moves the tangle into its signature | `funlen` without a suppression on `Run`; first S3 | open |
| S3 | God objects: one type is the whole package | `resource.controller` 626 methods, 84 fields, 91 files; `plugin.pluginManager` 532 methods, 83 fields, 74 files (now: 373 methods, 52 fields; 523 methods, 83 fields) | `internal/repolayout`, `TestCoreTypesDoNotGrow`: the methods and fields of both types are pinned, under every build tag and system; more fails, and fewer fails until the number is lowered. `TestModulesAreClosed`: no module that was split off can reach the type again, each is pinned as well, and who in its own package still holds or takes the type, or an interface of all of it, is listed. Not seen: another package that does, a method added to `*actions.Hub`, and a method declared on an alias of the type. The types are being split into modules, one pull request at a time | rule on |
| S4 | An interface is taken, then cast to the private concrete type | 35 casts to `*controller` or `*pluginManager` | `forbidigo` or `ruleguard` on the two casts | open |
| S5 | `backend/` and `internal/` import each other, and nothing says what belongs in which | 54 edges each way | `internal/repolayout`, `TestInternalDoesNotImportBackend`: `internal/` is below `backend/`, under every build tag and system; 20 directories listed in `testdata/internal_importing_backend.txt`, a fixed length that is only lowered | rule on |
| S6 | `ui-next/shell` and `ui-next/plugins` import each other | 377 edges down, 92 up | Oxlint `no-restricted-imports` override in `.oxlintrc.json`; 2 files listed in its `excludeFiles` (at the baseline: 62), a fixed length that is only lowered. Tests and probe harnesses (`probes/`) mount the host and are outside the rule. Not seen: `require`, inline `import('…').T` types, a re-export through a listed file, `../plugins/testing`, unusual path spellings, `oxlint-disable` | rule on |
| S7 | Flat folders too large to scan | `plugin/resource` 650 files, `plugin` 394, `internal/devworkspace` 228, `internal/mcprelay` 213. `ui-next/plugins/host` has 81 at its top, from 377 | File ceiling for each folder, only lowered | open |
| S8 | A UI file that is a subsystem | `PluginHost.tsx` 3,941 lines; `graph/core/model.ts` 4,009 | `max-lines` on new files, listed exceptions | open |
| S9 | Import cycle | None left | `import/no-cycle` in oxlint, about 1 s | closed |
| S10 | Components import generated bindings directly instead of an adapter | 47 files import bindings; most are not a `service.ts` or `api.ts` | `no-restricted-imports` with adapters exempt | open |

## Duplication

| ID | Violation | Baseline | Rule that holds it | Status |
|---|---|---|---|---|
| D1 | The same store `subscribe` body written again | None left of 181 identical and 26 near copies. About 80 sites do more than add and remove, and stay | `addListener` in the `listen.ts` of each package; `layout/hand-written-listener` in oxlint reports the usual form, not every variant | closed |
| D2 | The same function under different names in different Go packages (`cutBytes`, `cutText`, `cut`, `clip`) | 87 groups across packages, 173 in all, 2,135 lines (bodies of 7 lines or more; 93, 178 and 2,274 at the baseline with the same script). Some are coincidence | `dupl` is on but misses short bodies; review when a package is touched | open |
| D3 | Same as D2, in TypeScript | 101 groups across files, 240 copies, 1,473 lines (112, 287 and 1,678 before the seven groups of #2669, with the same script; the baseline was taken another way). What is left is mostly one line long or coincidence | As D2 | open |
| D4 | Capability controllers copied from each other (`exec`, `logs`, `logsv2`, `metric`, `networker`, `settings`) | `dispenseProvider` 7 times, `startOp` and `finishOp` 3 times | One generic dispense and one span helper | open |

## Dead weight

| ID | Violation | Baseline | Rule that holds it | Status |
|---|---|---|---|---|
| X1 | Go code that nothing reaches, tests included | 58 functions on darwin under 7 tag sets at the baseline. #2537 deleted unreachable code, `backend/storage` and `backend/types` with it; not measured again | `deadcode` in the nightly, all three systems | open |
| X2 | Go code that only tests reach, outside test-support packages | About 300 candidates, not triaged | As X1, without `-test` | open |
| X3 | npm dependencies that nothing uses | None left (#2534) | `knip` in `pnpm lint` | closed |
| X4 | TypeScript exports that nothing imports | 145 values, 211 types (some are deliberate `index.ts` surface) | `knip` | open |
| X5 | Names that describe history: `ui-next`, `logsv2`, `feature-ui-next` | n/a | Rename once, last | open |
| X7 | The old window's shared-package path (`omniviewExternals` and 34 shim files, 13,110 lines) | The shims read `window.__OMNIVIEW_SHARED__`, which nothing here sets. The managed development server lives in the same function and is in use | The shims are deleted (#2512); no reference is left outside `docs` | closed |
| X6 | Finished work logs kept as documentation | 712 files in `docs/ui-next/status`, 8 in `plans/`; `pkg/` holds only a README | Status files are deleted when their row closes | open |

## Tests

Measured on `64e7d11c1c` by reading the tests and the CI logs.

| ID | Violation | Baseline | Rule that holds it | Status |
|---|---|---|---|---|
| T1 | A test file runs in two jobs of one pull request | None left | No rule: a check would need the file lists of three Vitest configurations | closed |
| T2 | Test files that no workflow runs | None left of 21 files | `scripts/ci/unrun-tests.test.mjs`: each `*.test.mjs` is run by a workflow | closed |
| T3 | Kit tests that repeat what a stylesheet says | The kit has 306 fewer tests (T3 and T4 together). Those that hold a fixed bug, a hit area, a focus style or a browser quirk stay | Review | closed |
| T4 | One rule tested again for each component (accessibility, root writes, `data-*`, layer) | None left | `packages/kit/src/examples.guard.test.tsx` over all examples; `ov/components-layer` in stylelint | closed |
| T5 | Import boundaries written as tests of source text | None left | The table in `internal/repolayout/import_boundaries_test.go`; `kit/closed-imports`, `kit/no-plugin-names` and restricted globals in oxlint. The security boundaries keep tests of their own | closed |

## Lint debt

| ID | Violation | Baseline | Rule that holds it | Status |
|---|---|---|---|---|
| L1 | golangci-lint backlog | 6,407 (4,512 outside tests); 1,127 in `internal/devworkspace` | CI lints changed lines only | rule on |
| L2 | Error handling findings in that backlog, outside tests | 23 type assertions on values that the package put there or had checked, and 1 finding in a credential file (`errcheck`); the 24 in `*_windows.go` files are not counted | Fix to zero, then lint the whole tree for these | open |
| L3 | Linters that report style in bulk and hide the rest | `govet` shadow 1,540, `exhaustruct` 1,001, `mnd` 914 | Decide: fix, or turn off | open |
| L4 | Deprecated linters | `gomodguard`, `exhaustruct` | Move to `gomodguard_v2`, `exhaustruct_v5` | open |
| L5 | Suppressions | 853 `//nolint` (259 `exhaustruct`, 186 `gochecknoglobals`) | `nolintlint` | rule on |
| L6 | Tool versions behind | CI golangci-lint 2.15.0 (latest 2.16.0); oxlint 1.98.0 (1.99.0 reports `schemaPages/list.tsx:332`); stylelint 18.0.0 (18.3.0 has an unmet peer) | n/a | open |
| L7 | Trees not yet held to the published typed rules (`.oxlintrc.json`, the override on `**/*`) | 3,537: `omniviewdev-runtime` 2,366, `kit-docs` 772, `omniviewdev-vite-plugin` 248, `bench` 132, `kit` 10, `ui-next` 9; `curly` 1,404, `no-confusing-void-expression` 427, `no-floating-promises` 380 | Fix a tree, then take it out of the override | open |

## How the numbers were taken

- Go sizes, casts and repeated bodies: an AST walk without tests and `testdata`. Repeated bodies are equal after identifiers are numbered and literals dropped, six lines or more, so some pairs are coincidence.
- Go edges: `go list`. Unreachable code: `deadcode` on darwin; a Linux or Windows caller is not seen, so check each before deleting.
- TypeScript edges: relative imports without tests, probes and fixtures. Unused exports and dependencies: `knip`, then a search by name.
- `jscpd` finds few exact copies (0.06% of Go, 0.41% of TypeScript). The duplication here is rewritten, not pasted.
