# Codebase violations ledger

Running list of structural problems, what each one costs, and the rule that stops it from coming back. Baselines were measured on `934b6c2d8d` (0.37.0).
A row is closed when its count is zero and its rule is on. A count may only go down.

Status: `open`, `rule on` (new cases blocked, old ones listed), `closed`.

## Structure

| ID | Violation | Baseline | Rule that holds it | Status |
|---|---|---|---|---|
| S1 | Feature code in the root `package main` | 33 Go files, 3,053 source lines, 109 package imports (at the baseline: 142, 10,104, 115) | `internal/repolayout`: the root files are listed; a new file or a stale line fails, and the list has a fixed length (33) that is only lowered | rule on |
| S2 | `main()` builds everything in one function | 1,392 lines in `main.go` (at the baseline: 1,918). The split into named functions stopped here: the four phases left (resources; checks and plugins; services; registration, windows and run) each take 12 to 66 inputs from `main`, and the first makes 54 values that later code uses. Next, as a refactoring of its own: a type that holds the host's objects, filled phase by phase | `funlen` without a suppression on `main` | open |
| S3 | God objects: one type is the whole package | `resource.controller` 626 methods, 84 fields, 91 files; `plugin.pluginManager` 532 methods, 83 fields, 74 files (now: 630 methods, 84 fields; 523 methods, 83 fields) | `internal/repolayout`, `TestCoreTypesDoNotGrow`: the methods and fields of both types are pinned, under every build tag and system; more fails, and fewer fails until the number is lowered. Not seen: a method added to an embedded type (`*actions.Hub`) or brought by a newly embedded one, which costs one field, and a method declared on an alias of the type. Splitting the types is a project of its own, not part of a patch release | rule on |
| S4 | An interface is taken, then cast to the private concrete type | 35 casts to `*controller` or `*pluginManager` | `forbidigo` or `ruleguard` on the two casts | open |
| S5 | `backend/` and `internal/` import each other, and nothing says what belongs in which | 54 edges each way | `internal/repolayout`, `TestInternalDoesNotImportBackend`: `internal/` is below `backend/`, under every build tag and system; 20 directories listed in `testdata/internal_importing_backend.txt`, a fixed length that is only lowered | rule on |
| S6 | `ui-next/shell` and `ui-next/plugins` import each other | 377 edges down, 92 up | Oxlint `no-restricted-imports` override in `.oxlintrc.json`; 37 files listed in its `excludeFiles`, a fixed length that is only lowered. Tests and probe harnesses (`probes/`) mount the host and are outside the rule. Not seen: `require`, inline `import('…').T` types, a re-export through a listed file, `../plugins/testing`, unusual path spellings, `oxlint-disable` | rule on |
| S7 | Flat folders too large to scan | `plugin/resource` 628 files, `plugin` 385, `ui-next/plugins/host` 377, `internal/devworkspace` 228, `internal/mcprelay` 211 | File ceiling for each folder, only lowered | open |
| S8 | A UI file that is a subsystem | `PluginHost.tsx` 3,941 lines; `graph/core/model.ts` 4,009 | `max-lines` on new files, listed exceptions | open |
| S9 | Import cycle | 1 (4 files in `ui-next/graph/view`) | `import/no-cycle` in oxlint | open |
| S10 | Components import generated bindings directly instead of an adapter | 47 files import bindings; most are not a `service.ts` or `api.ts` | `no-restricted-imports` with adapters exempt | open |

## Duplication

| ID | Violation | Baseline | Rule that holds it | Status |
|---|---|---|---|---|
| D1 | The same store `subscribe` body written again | 139 identical copies, and about 40 near copies | One `createStore`; a restricted-syntax rule for hand-written listener sets | open |
| D2 | The same function under different names in different Go packages (`cutBytes`, `cutText`, `cut`, `clip`) | 87 groups across packages, 169 in all, 2,213 lines | `dupl` is on but misses short bodies; review when a package is touched | open |
| D3 | Same as D2, in TypeScript | 127 groups across files, 154 in all, 3,112 lines | As D2 | open |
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

## Lint debt

| ID | Violation | Baseline | Rule that holds it | Status |
|---|---|---|---|---|
| L1 | golangci-lint backlog | 6,407 (4,512 outside tests); 1,127 in `internal/devworkspace` | CI lints changed lines only | rule on |
| L2 | Error handling findings in that backlog, outside tests | `errcheck` 48, `errorlint` 15, `nilerr` 6, `ineffassign` 3, `bodyclose` 1 | Fix to zero, then lint the whole tree for these | open |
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
