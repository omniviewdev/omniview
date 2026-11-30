# EX2c · The development workspace supervisor builds and serves the new UI with one command (rule 36)

- Goal: a developer runs one command for the new UI, `OMNIVIEW_UI=next task dev SERVER=true` in the workspace's host checkout, and gets a working host with a dev-linked plugin, twice in a row across a `workspace down` and `up`, with no manual step (decision A28: "In dev mode especially there should be no friction").
- Worktree: `~/Repos/omniviewdev/worktrees/ex2c-supervisor`. Branch: `ext/ex2c-supervisor`, from `origin/main`, rebased onto EX10 (80190051d).
- Repos: host only (Go: `internal/devworkspace`, `internal/devoutputs`, `backend/pkg/plugin/devserver`; the kit's build scripts; docs). No SDK tag, no contract change.
- Brief: the reviewer's diagnosis (the build graph has no kit node; `down` then `up` failed at `starting-plugins`), the lead's order to find what `task dev` is relative to `workspace up`, and, found by the Kubernetes agent, the vendored `file:` tarballs (below: not built, with its design).

## Log

- 2026-11-29 Go: `kit` is a node of the build graph under `OMNIVIEW_UI=next` (`planBuildNodes`, inside `HostPackages`), a dependency of `plugin-ui:*` and `host-frontend`; `nextUI()` is the one reader of the flavour (`hostUITags` uses it). Tests: the node and its order for the three flavours; the affected closure of a kit edit.
- 2026-11-29 Kit: the Vite build, the declarations (`scripts/build-declarations.ts`, which runs the package's own TypeScript 7 `tsc` with `--outDir`) and `scripts/check-dist.ts` all follow `outputDirectory()` (`OMNIVIEW_BUILD_OUTPUT_DIRECTORY`, else `dist`). A default build and a staged build are byte for byte the build of origin/main (253 files, `diff -r`), and the staged build leaves `dist/` alone. `scripts/generate.ts` writes a file only when it changes (`writeIfChanged`): see "The watch loop".
- 2026-11-29 Go: `ownership_conflict` joins the codes that `startRemoteTask` knows to be a refusal before a child (`BeginVite` runs before the command is created), so a refused start releases its lease; `beginViteConsumer`'s refusal names the first three differing paths and how many more (`Conflict.changes`).
- 2026-11-29 Real run on the real supervisor (below); counterfactual of the EX2b failure; the watch loop; mutation table.
- 2026-11-29 Docs: `development-workspaces.md` ("A linked plugin in the new UI": the one command, what stops a start), `AGENTS.md` (commands, the supervisor paragraph), this file.
- 2026-11-29 Review round (the independent review's five items; "Review round" below): the kit restarts the Vite consumers (verified in the live window); `workspace up` derives the link evidence by running the pnpm protocol probe once (`ProbeLinkProtocol`, moved out of the test) and a fresh `task dev` with no flag reaches ready; the check-dist, `+N more`, reuse-key and docs items.

## What `task dev` is

`task dev` is `workspace up --mode browser` (`SERVER=true`; else `--mode native`; `WAILS_MCP=1` adds `--mcp`) run through `dev:cli:run`: the CLI is built from the host checkout the command is run in (`scripts/devcli/bootstrap`), the workspace is the one that checkout belongs to (the enclosing `workspace.json`), and what follows `--` goes to the CLI. So it is the same supervisor as `workspace up`, with the mode and the workspace chosen for you. Round 1 needed `-- --link-evidence FILE` the first time (`workspace create` without `--start` kept none, and `up` without `--root` did not look for `$COLLECTION/.omniview-dev/link-protocol.json`); the review round removed that step: `up` derives the report itself (below).

## The real run (2026-11-29, macOS arm64; load average 12 to 16: other agents share the machine, rule 27)

Run on: the real supervisor of the host checkout at this branch (`OMNIVIEW_UI=next`, browser mode, private HOME, the CLI built by `task dev` from the workspace's own checkout), a throwaway plugin (`/tmp/ex2c/sup/plugin`, the EX2b plugin: a page, a sidebar point from `@ex2b/points` served by a one-package registry on loopback, a view offer for it; its `vite.config.ts` lists `omniviewExtensionsV1()` and no `cacheDir`), the registry versions of the runtime and the preset linked to this checkout's packages by `hostPackages`, and Chromium of Playwright as the window. A workspace made by `workspace create` and nothing else: no `node_modules`, no builds.

| Step | Result |
|---|---|
| `OMNIVIEW_UI=next task dev SERVER=true` (round 1) | `link_evidence_required` (exit 3): the report was a manual step. The review round removed it: see "Review round". |
| `... -- --link-evidence FILE` | Composition and install, the builds of providers, runtime, the Vite plugin, **the kit** (`pnpm run generate && vite build && node scripts/build-declarations.ts && node scripts/check-dist.ts`, staged and published by the supervisor), the plugin and the host, the plugin's dev server and the host: ready in 1 min 31 s, exit 0. No manual kit build. |
| The window | Page loaded (`SUP-PAGE`), its hook state worked; an edit visible after 258 ms (same document, URL and tab; the page's state is lost, no Fast Refresh); a syntax error shown after 736 ms with Vite's message and fixed after 734 ms; an extension source that does not compile shown after 738 ms (`The extension files failed to build: ...`) and recovered after 1,006 ms; the contribution mounted in 33 ms, an edit of it withdrew it after 991 ms (`View unavailable`), Retry mounted the new generation in 33 ms, an edit of the offer's label changed its row after 964 ms. The two console errors are the 500s of the deliberate build errors. |
| `task workspace:down` | 3.5 s. |
| `OMNIVIEW_UI=next task dev SERVER=true` (no flag: the evidence was kept) | Ready in 10.5 s (the builds were reused). The window, opened on the plugin's page before the `down`, showed the plugin's page again 109 ms after load from its session; "not installed" was never shown. |

Run after the rebase onto EX5a: the CLI and the build graph were those of the commit before the rebase; the rebase touched no file of this stage (the same commit rebased).

### The watch loop (found by reading `watch.go`, then measured)

The supervisor watches every selected repository; a path inside `packages/kit` selects the `kit` node and what depends on it. The kit's build runs `generate`, which rewrote its four generated files (`src/index.ts`, `src/generated/*`) on every run, and a rewrite is a file event: a kit edit would have built the kit for ever. Measured in the live workspace (kit builds counted in `supervisor.log`): with `writeIfChanged`, an edit of `src/entry.ts` gave one build (1 to 2) and none in the next 45 s, and its revert one more (2 to 3); with the original `generate.ts` put back, the count went 3 to 9 in 120 s and was still climbing (a build every 15 to 20 s); with `writeIfChanged` put back it stopped at 11 and stayed there.

### The EX2b failure (`workspace down` then `up`): diagnosis

It did not recur: the second `up` above started the plugin. The cause is the one the review named, and a counterfactual shows it. The plugin's Vite keeps its cache in `ui/node_modules/.vite` unless something sets `cacheDir`; the supervisor owns `node_modules` and its `Finish` records only the three cache roots, so the next `BeginVite` finds `node_modules` changed and refuses (`ownership_conflict ... vite-start`). EX2b's preset now sets `cacheDir` from `OMNIVIEW_VITE_CACHE_DIRECTORY` (the plugin of this run sets none), and `omniviewExternals()` always did (it throws for a project that names another directory).

Counterfactual: a second workspace of the same plugin whose `vite.config.ts` says `cacheDir: 'node_modules/.vite'` (Vite's default place). First `task dev`: ready, and `ui/node_modules/.vite/deps/*` written. `task workspace:down`. Second `task dev`: `dependency_failed: plugin build or readiness failed` (exit 5) at `starting-plugins`; the host's log shows `starting dev server instance`, then `stopping dev server instance` and `dev server instance stopped` (the lease released: before the fix `Stop` answered `managed process start is unconfirmed`), then `plugin install failed ... errorClass INTERNAL`.

What the developer does not get: the cause. `workspace up` prints only `dependency_failed`; `launch-status.json` names `operation get ID --unsafe-output --workspace UUID`, which answers `instance_not_running` because the host is already gone; `supervisor.log` has no message (the install log carries the error class only, `install_observability.go`). The path-naming message is in `Conflict.Error()`, so it reaches `operation get --unsafe-output` while a host runs and every caller of `BeginVite`; it does not reach the CLI after a failed `up`. Recorded as an `omniview-dev` issue, not fixed here (the diagnostics boundary is `internal/devcontrol`'s, and it hides raw text on purpose).

## Differences from the brief, and why

1. **`generate.ts` writes only when a file changes** (not in the brief): without it the kit node loops the watcher (above).
2. **The conflict text names paths in `Conflict.changes`, used at one site** (`beginViteConsumer`, as the brief says) and not in `Conflict.Error()` for all conflicts: a substitution conflict already names its path in its cause, and the other "changed" refusals were not asked for. The helper is there for them.
3. **The brief's `build-tsup.mjs` model:** the declarations step is `scripts/build-declarations.ts`, which runs `@typescript/native`'s `tsc` (TypeScript 7), not the JavaScript API of `typescript` (6, binary `tsc6`): a different compiler would change the declarations and the API report.
4. **`process_start_failed` stays in the list of refusals although nothing in the repository produces it** (found while reading; not removed: unrelated).
5. **Round 1 only: `task dev` needed `-- --link-evidence FILE` the first time.** The review round removed that step (below).

## Not built: the vendored `file:` tarballs (the lead's later order), with the design and its size

The lead's order: the supervisor must compose a plugin whose `@omniviewdev/*` dependencies are vendored `file:` tarballs (the Kubernetes plugin on `ext/k1-points`: `ui/vendor/*.tgz`, `peerDependencyRules`, `autoInstallPeers` and `overrides` in `ui/pnpm-workspace.yaml`), by substituting the workspace's own built host packages for exactly those specifiers, with the plugin's files untouched, and refusing anything else; proved by `workspace up` over that plugin and an edit. **Not done**: the change is inside the composition's lock handling, which is install-path code under rule 36, and it needs a decision of the lead's (item 3), so it is reported with its design and size instead of a partial change.

What the code says (read at this commit):

- `internal/devcompose/lockfile.go:377-384` refuses, in every source lock, a repository-relative or credential-bearing resolution (`safePolicyValue`), a `resolution.directory` and a `resolution.tarball` with no `://`.
- `lockfile.go:93-117` covers only unconditional bare-name overrides with exact, caret or tilde versions. The plugin's overrides are a `name@version` selector with a `file:` value, a `>` selector with a `$name` value and a pinned transitive; `peerDependencyRules` and `autoInstallPeers` are not merged by `policy.go`.
- `lockfile.go:696-790` (`validateManifestDependencies`, `validateLocalDependency`, `rewriteImporter`): a dependency whose name is in `plan.Targets` is rewritten to a link to the workspace's package when its specifier is a registry version; a `file:` specifier is not accepted. `links.go:218,238` lists the targets: providers, runtime, Vite plugin. **The kit is not a target** (the plugin vendors it).

Design:

1. `links.go`: add `packages/kit` to the host targets (and to the refused-redirect list); `validateLinkedPeerContracts` checks its peers (react, react-dom). The kit node of this stage is what builds it.
2. `devcompose`: an importer dependency whose name is a target and whose specifier is `file:<p>.tgz` is accepted as the vendored copy of that target when `<p>` resolves, canonically and with no symlink, to a regular file inside the importer's own directory, the tarball's `package.json` has that name, and its sha512 equals the lock's `integrity`; it is then rewritten exactly as a registry specifier is, and its lock record (and what only it required) is dropped, because the link replaces it. A `file:` specifier for any other name, a path outside the importer, a name or digest mismatch and a missing lock record stay refused, each with a message naming the dependency and the path.
3. `pnpm-workspace.yaml` settings: merge `peerDependencyRules.ignoreMissing` and `autoInstallPeers` as per-root policy (the same value in every root that sets them, else refuse); accept an override only when its selector is a bare name or `name@version` of a dependency the plugin declares and its value is `$name` or an accepted vendored specifier. **Decision needed from the lead:** the plugin also vendors `@omniviewdev/kubernetes-extension-points` (the contract package, `overrides: 'name@1.0.0': file:vendor/...`). It is not a host package, so "exactly those specifiers" cannot substitute it: either it is published (then it is a registry dependency and nothing more is needed), or the composition accepts a `file:` tarball inside the plugin's own `ui/vendor` for a non-host name, verified by the lock's integrity and installed from the tarball: a second and wider rule.
4. The plugin's files stay untouched (the composition writes only the aggregate root's files and the `node_modules` trees it owns).
5. Tests: one per refusal and one for the acceptance, each with its mutation; rule 36's independent review with its own stress run (install path and file handling); then the real proof over a scratch copy of the Kubernetes plugin (it also has a Go backend, which the supervisor builds against the published SDK).

Size: about 350 to 500 lines of Go in `internal/devcompose` and `links.go`, 500 to 700 lines of tests, one doc paragraph. Large for the stage's remaining capacity, and security-sensitive (the lock is what the install trusts).

## Review round (2026-11-29: the independent review's five items)

Rebased onto EX10 (`check-dist.ts` keeps both imports: `outputDirectory` and `published`). The real runs of this round are on a FRESH collection and workspace (`workspace init`, `workspace create`) made from the review commit, with no `--link-evidence` anywhere.

1. **A kit edit never reached the window (medium).** Confirmed by the reviewer: the kit rebuilt and published `dist/index.js`, and the host's Vite kept serving the first one on the same `/@fs/.../packages/kit/dist/index.js`, with no HMR message. The sentence of "Open items" that the kit is not loaded by Vite was wrong: `/main.tsx` imports it. `"kit"` is now in `feedbackRestartsConsumers` (`vite_feedback.go`), so a kit edit restarts the Vite consumers and the window reloads (`TestFeedbackRestartsConsumersForEveryBuiltPackageTheyLoad`). **Live:** an `export const EX2C_KIT_PROBE_... = 'v1'` appended to `packages/kit/src/entry.ts` of the workspace's checkout was in the module the host served 33.1 s later, the window had reloaded (a new document) after 33.2 s, and `import()` of the kit's URL from the reloaded window had the export (`typeof` was `string`; `/tmp/ex2c/sup/kitedit.mjs`). The revert of the edit built the kit again: three kit builds in all (the first `up`, the edit, the revert). The `kit -> plugin-ui` edge also rebuilds every selected plugin UI on each kit edit; that is intended, because a plugin built against the workspace's kit must see it.
2. **The first run needed `-- --link-evidence FILE` (the lead's decision: removed).** `workspace up` with no `--link-evidence` uses, in this order, the evidence the workspace was launched with, the collection's `.omniview-dev/link-protocol.json`, and otherwise runs the pinned pnpm protocol probe itself, once, and stores the report there (a private file, replaced atomically), saying what it does. A probe that fails is `link_protocol_probe_failed` (exit 3) and stores nothing. The probe is `ProbeLinkProtocol` (`internal/devworkspace/link_probe.go`), moved out of `links_probe_test.go` with the same fixtures, gates and native pnpm runs; `TestLinkPinnedProtocolProbe` is now a thin caller and passed in 9.6 to 10.0 s with the registry. **Fresh run:** `OMNIVIEW_UI=next task dev SERVER=true` with no flag printed `No protocol report for pnpm 12.14.0 in .../.omniview-dev/link-protocol.json: running the probe once ...`, then `The pnpm 12.14.0 protocol probe passed; its report is stored in ...`, and was ready in 1 min 27 s (the probe, every build, the plugin's dev server and the host), exit 0. Not derived: `create --start`, `link` and `refresh` take the flag, the workspace's saved evidence or the stored report (`docs/development-cli.md`). `up`'s call itself is not unit-tested (the supervisor start is not); the stored-report read of `workspaceLaunchInputs` and `ensureLinkProtocolEvidence` are, each with a mutant.
3. **The smaller items.** A script test that an empty staged directory fails `check-dist.ts` and that it is that directory it read (`scripts/checkDist.test.ts`: the mutant that ignores the variable passed every other test). The `+N more` branch of the refusal is tested, and its paths are quoted (`%q`). The reuse key reads the flavour through `nextUI()` (as a boolean: an unset variable and `current` share their keys), and `TestBuildReuseKeysTellTheUIFlavoursApart` pins that the keys of `host-frontend`, `bindings` and `host-backend` differ per flavour (`host-backend` through `newHostReuseFixture`: the reuse fixture plans JavaScript and bindings nodes only).
4. **Docs.** The watch-graph build order names the kit node; `development-workspaces.md` says what the link evidence is and that it is derived; `development-cli.md` and `AGENTS.md` follow.
5. **For the record:** the `kit -> plugin-ui` edge rebuilds every plugin UI on each kit edit (intended).

Down and up again on the fresh workspace, after the kit edit: `task workspace:down` took 4.6 s and the same command 31.1 s (it rebuilt what the revert of the kit edit had changed). The window, opened on the plugin's page before the `down`, showed the page again 108 ms after load, from its session; "not installed" was never shown.

The probe is production code now, so the repository's linters judge it as they judge any: the first run of the changed-lines lint found about 48 findings in it (cognitive complexity of the 300-line test function, repeated fixture strings, unkeyed literals of other packages' structs, shadowed `err`, a global seam, a `git` subprocess); the probe is split into small steps with named constants, runs `git` through the package's own helper, and has two justified `nolint` directives (a command that the owned runner alone cancels; fixture paths under its own temporary directory). The first full `-race` run also found that a typed error of a new code must be in the exit-code table: the typed error of a failed probe is made in `cmd/omniview-dev`, which that scan does not read.

## Rule 36: locks and file handles touched

- `internal/devoutputs`: **none.** `Conflict.changes` reads `c.Differences`, which `conflict()` had already built, and `beginViteConsumer` sets the message of the conflict it was already returning. The journal lock (`locked`), `snapshotPath` and the directory handles it uses are as before.
- `backend/pkg/plugin/devserver`: **none.** `remoteStartUnconfirmed` is written where it was written, under the `vp.mu` that `Start` holds, and read where `Stop` read it.
- `internal/devworkspace`: the kit node and `nextUI()` touch none. **The probe (`link_probe.go`) does.** It makes one temporary directory (`os.MkdirTemp`; `RemoveAll` at the end, best effort); runs `git` (`init`, `add`, `commit`) through the package's `git()`; registers, opens and creates a throwaway collection and workspace in it (`Init`, `Open`, `Create`: the registry and lifecycle locks they take are the throwaway collection's, inside the temporary directory, never the user's); takes the composition install writer of that workspace (`devoutputs.BeginCompositionInstall`: its journal lock is the throwaway collection's, released by `Finish`); and runs native pnpm and node through `RunRepositoryCommand` (owned: the call returns after the process subtree has ended, or the run fails). `EnsureLinkProtocolEvidence` reads the collection's `.omniview-dev/link-protocol.json` (`ReadFile`: no handle outlives the call) and writes it with `os.CreateTemp` in the same directory: one write, `Close`, `Rename`, and a `Remove` of the temporary file on failure: one file handle, closed before the rename. It takes no lock of the user's collection: two `up`s of one collection may both probe, and both write the same valid report (the rename is atomic).
- `cmd/omniview-dev`: `workspaceLaunchInputs` stats the default report path; nothing else.
- Kit scripts: `writeIfChanged` opens the generated file once to read it and once to write it, only when it differs (`readFile`, `mkdir`, `writeFile`: no handle outlives the call); `build-declarations.ts` spawns the compiler and waits for it.
- The review that rule 36 asks for (a fresh agent, its own stress run) is the lead's to order; it now has the probe (install path and file handling) to read as well as the watcher loop above.

## Mutation table (rule 28; a throwaway harness, `/tmp/ex2c/mutate.sh`, changes one string, runs the test named for it and restores the file from git; nothing of it is committed)

| Guard | Mutant | Killed by |
|---|---|---|
| refusal before a child releases the lease | `ownership_conflict` out of the list | `TestStopReleasesTheLeaseOfAStartTheSupervisorRefusedBeforeAnyChild/ownership_conflict` |
| the kit is built for the new UI | `if nextUI()` becomes `if false` | `TestBuildGraphBuildsTheKitOnlyForTheNewUI/OMNIVIEW_UI=next` and `TestBuildGraphBuildsTheKitBeforeItsConsumers` |
| the kit is built for the new UI only | `if nextUI()` becomes `if true` | `TestBuildGraphBuildsTheKitOnlyForTheNewUI/OMNIVIEW_UI=` |
| the kit precedes its consumers | `packageDeps` no longer holds it | `TestBuildGraphBuildsTheKitBeforeItsConsumers` |
| the refusal names paths | the names are not read | `TestViteStartRefusalNamesTheFirstPathsThatChanged` |
| `writeIfChanged` | always writes | `writeIfChanged.test.ts`, "does not touch a file that already holds the content" |
| `outputDirectory` | `??` for `\|\|`; ignores the variable | `outputDirectory.test.ts` (the empty variable; the staged and the relative directory) |
| the kit restarts the Vite consumers | `"kit"` out of the case | `TestFeedbackRestartsConsumersForEveryBuiltPackageTheyLoad` |
| the reuse key tells the flavours apart | the raw variable for `nextUI()`; `host-backend` out of the condition | `TestBuildReuseKeysTellTheUIFlavoursApart` |
| evidence in hand, the stored report, a failed probe | in hand is probed again; the stored report is not read; a failed probe's report is stored | `TestEnsureLinkProtocolEvidence...` (one for each) |
| the refusal's paths | not quoted; no `+` for the paths the conflict does not keep | `TestViteStartRefusalNamesTheFirstPathsThatChanged`, `...SaysWhenThereAreMorePathsThanItKeeps` |
| the collection's report is read only when stored | read though absent | `TestWorkspaceLaunchInputsReadTheCollectionsReportOnlyWhenOneIsStored` |
| `check-dist` reads the staged directory | ignores the variable | `checkDist.test.ts` (and `outputDirectory.test.ts`) |

## Open items

- The vendored `file:` tarballs (above): design and size; a decision on the contract package.
- The cause of a failed `up` is not reachable after the host has gone (CLI issue); the path naming helps `operation get --unsafe-output` while a host runs.
- A kit edit rebuilds the kit, then every plugin UI and the host frontend, and restarts the Vite consumers (fixed in the review round, item 1: the host's Vite loads the kit, `/main.tsx` imports it, and this item had said that it did not).
- `process_start_failed` is in the list of refusals and produced nowhere.

## Not verified

- The native window (`task dev` without `SERVER=true`, with the macOS app bundle), WKWebView and Windows; Linux. Browser mode in Chromium only.
- The supervisor with the Kubernetes plugin (the `file:` tarballs: not built).
- The seam: no file of `ui-next/` or of the host's runtime changed, so the `extensions` phase was not run.
- `OMNIVIEW_UI=next task dev` with `--mcp`.

## Dev tools

`/tmp/ex2c/` (not in the repo): `sup/env.sh` (private HOME and the variables), `registry.mjs` (the one-package registry), `lib.mjs` and `sup/proof.mjs`, `sup/restart.mjs` (Chromium through the host's browser endpoint), `sup/loop-experiment.sh` (the watch loop), `sup/counterfactual.sh` (the cacheDir failure), `mutate.sh`, `gates-go.sh`, `gates-js.sh`.

## Verification (the rebased tree; `/tmp/ex2c/gates-go.sh`, `gates-js.sh`, `final-go.sh`)

- Go (`GOWORK=off GOTOOLCHAIN=local`): `gofmt -l` empty; `go build .`; `go vet` and `GOOS=windows go vet` of `internal/devoutputs`, `internal/devworkspace` and `backend/pkg/plugin/devserver`; the new tests under `-race` (3 runs); the three packages' tests without `-short` (rule 40): devoutputs 37.6 s, devworkspace 122.4 s, devserver 54.5 s, all ok; `golangci-lint` v2.15.0 on the changed lines (built with the repo's Go 1.27.4, the recipe of `status/N24-L2.md`): 0 issues (the first run found a cognitive complexity of 22 in one test and a magic number, both fixed: the test is two, the count is `namedChanges`).
- JavaScript: the kit's `verify` (generate:check, typecheck, lint:css, tests, build, API report) exit 0, run before the lint fix below; both root tsc projects and the kit's; `pnpm lint:ui-policy` and `pnpm lint:css`; root `pnpm lint` 0 errors and 8 warnings, the baseline (the first run had 3 errors in the new kit scripts, `dot-notation` and `prefer-nullish-coalescing`, fixed: `outputDirectory` tests for an empty variable and `||` could not become `??`, which would have built into the package root); root `pnpm test` 525 files passed and 1 skipped, 12,220 tests passed and 3 skipped; `node --test scripts/react-compiler.test.mjs` 13 of 13. After the lint fix: eslint of the kit, the two scripts' tests, the kit's typecheck and both builds again.
- Kit build: a default build and a staged build are each byte for byte the build of origin/main (253 files, `diff -r`); the staged build leaves `dist/` alone.
- `git diff --stat origin/main -- dist` is empty; the Vite plugin's tracked shim and `dist/.gitkeep` were restored after every build.
- Not run: the `extensions` seam and the CI script tests: no file of `ui-next/`, of the seam or of CI changed.

## Verification of the review round (`/tmp/ex2c/final3.sh`, `finish2.sh`)

- Go (`GOWORK=off GOTOOLCHAIN=local`): `gofmt -l` empty; `go build .`; `go vet` and `GOOS=windows go vet` of `internal/devoutputs`, `internal/devworkspace`, `cmd/omniview-dev` and `backend/pkg/plugin/devserver`; `go test -race` without `-short` on the four: devoutputs 44.6 s, devworkspace 223.3 s, devserver 106.4 s, cmd/omniview-dev 97.3 s, all ok (an earlier run failed `TestWorkspaceExitCodesCoverEveryTypedConstructor` for the new typed code, which is why the typed error is made in `cmd/omniview-dev`); changed-lines `golangci-lint` v2.15.0 (`--allow-parallel-runners`: another agent's run held its lock): 0 issues after the probe's lint pass.
- Mutants (rule 28): the ten of the table above each failed the test named for it by an assertion; the first harness run had two that failed to compile and so proved nothing, and they were redone.
- JavaScript: the kit's `verify` exit 0 when run alone (130 files, 3,155 tests, the build, the dist check, the API report). **One run beside the `-race` suite and an `up` (load about 15) had one failed kit test that did not repeat**; its name was not captured (the harness kept the counts only), so it is recorded and not investigated. Both tsc projects and the kit's pass; root `pnpm lint` 0 errors and the 8 baseline warnings.
- Real: the fresh workspaces above. The first, from commit 950ebeedc: ready in 1 min 27 s, the kit edit shown in the window after 33 s, down 4.6 s and up again. The last, from the tree before the one-constant lint fix (`3763746a8`): ready in 1 min 43 s with the machine busy, the probe ran and stored its report, exit 0; it was then stopped with `task workspace:down`, as were the others.
- `git diff --stat origin/main -- dist` is empty.
