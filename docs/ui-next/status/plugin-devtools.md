# WS4 · Plugin developer tooling in the window and over MCP

Worktree `~/Repos/omniviewdev/worktrees/ws4-plugin-devtools`, branch `feat/ws4-plugin-devtools` (from `origin/main` `655b6b004`). PR: the pull request that merges this branch (non-draft, against `main`).

The old shell had developer tools for a plugin linked from a checkout: start, stop, rebuild, the build output. The new window had none, and an agent could not drive any of it. This row restores them in `ui-next` as a host page, and exposes the same service to agents through the MCP relay.

## What changes

- **`backend/pkg/plugin/devserver`.** Problems are parsed from the Go compiler's output and from Vite's transform errors and kept for each plugin (`plugin/devserver/problems` replaces `plugin/devserver/error`; the old shell's bridge follows). Every output line has a number, so a reader continues after a cursor (`LogsAfter`); log events are sent in batches of 50 ms; the output and the problems of an instance that stopped, or whose start failed, stay readable; a line is stamped to the nanosecond (the window's log clock read `.000`).
- **`backend/pkg/plugin/devtools` (new).** One service for the plugins linked from a checkout, read by the window and by the agent tools: for each plugin its phase (ready, starting, building, failed, stopped), its stages (build, interface, backend, controllers), its problems, and the actions it offers in the order it needs them, each with the reason when it cannot run now. It runs start, stop, restart, rebuild and reload, serves the output (after a cursor, or the last N lines), tells the windows with `plugin/devtools/changed`, and has a host-only Wails binding. A plugin the manager lists no more while it loads it again (a reload takes its record out of the list for about 250 ms) stays described while its dev server runs or an action runs for it.
- **`internal/mcprelay`: host tools, and no Kubernetes in the relay.** `toolcatalog.HostTools` (once `actions.HostFamily`, before that `mcprelay.HostTools`) is an extension point: a family of tools declared the way a plugin declares them (the SDK's `tools.Tool`), listed, governed and consented to as a plugin's, and trusted for its annotations because it is host code. A host tool is named by the host's id rule, not a plugin's (graph phase G7): the id of a development tool is `omniview/dev.<verb>.v1` (`ident.HostActionID`), and its name in MCP is `omniview_dev_<verb>`. The development family is `omniview_dev_plugins`, `_load`, `_unload`, `_reload`, `_rebuild`, `_logs` and `_problems`, offered only while a plugin is linked for development. The removal of the Kubernetes branches is listed in the pull request.
- **`main.go`, audit policy, bindings.** The service is built over the plugin and dev server managers and bound before the bootstrap, so it hears the plugin events from the first load. `List`, `Logs` and `Tail` are allowed to a remote view-only browser as the dev server's reads are; `Start`, `Stop`, `Restart`, `Rebuild` and `Reload` are denied, and tests pin it. `task bindings` ran; the vite-plugin shim follows the new exports.
- **Kit.** `ProblemList` (severity said in words, a wrapped and selectable message, the place cut at its start, the tool) and `createPushLogFeed` (a producer-driven feed for `LogView`), with examples, tests with negative controls, the API report and the kit-docs guidance.
- **`ui-next/shell/dev-plugins-page`.** The Dev plugins page (`host:dev-plugins`, palette command "Dev plugins"): a card for each plugin, drawn from the host's descriptor, with a README. The Problems tool has a producer, `devtools` (one row for each problem a build left, which opens the page through a new `host` subject kind).
- **Docs.** `README.md` (the relay's resource tools, now the same for every plugin, and the development tools), `docs/plugin-development.md` and `docs/development-audit-gateway.md` (the events), `evidence/ws4-plugin-devtools/` (screenshots, `mcp-demo.md`, the scripts).

## Not on the page, and why

No Toolchain card, no Ports card and no "Rebuild all": the mock draws them and the host's descriptor carries nothing for them (Backend catalog below). The kit's wrench stands where the mock draws a hammer. There is no developer-mode gate: ui-next has no such setting.

## The agent's error text

The relay never gives an agent the error text of a plugin (`agent_error_boundary_test.go`). `omniview_dev_logs` and `omniview_dev_problems` are the exception: their answer is the developer's own build output and compiler messages, with the paths of the checkout, which an agent needs to fix a build. They exist only while a plugin is linked for development, which is the developer's own act. The relay's policy still applies (the tools are switchable, and a destructive tool asks for consent). The trade-off is the reviewer's to confirm.

## What ran

Surface of every check: macOS arm64, `origin/main` `655b6b004` plus this branch. Load average 16 to 25 throughout (rule 27), so timings are loose.

- `pnpm test`: 649 files passed, 1 skipped; 15,153 tests passed, 3 skipped (44 s).
- `pnpm lint` (eslint on `ui`, `ui-next`, `bench`, `packages`, `e2e/tests`, then `lint:ui-policy` and `lint:css`): exit 0, 0 errors and the 8 warnings that are on `main` (6 files under `ui/` and `packages/omniviewdev-runtime`; none in `ui-next` or the kit).
- `task check:ui-typecheck` (both tsc projects and the kit's): exit 0. `pnpm --filter @omniviewdev/kit run verify` (generate:check, typecheck, lint:css, tests, build, API report): exit 0. `pnpm --filter @omniviewdev/runtime run api:check`: exit 0.
- The vocabulary guard and the kit's other guards (`eslint/vocabulary.test.mjs`, `guards.test.mjs`, `plugin.test.mjs`): 106 tests pass. `pnpm --filter @omniviewdev/kit-docs run prepare:docs`: 802 docs generated, 710 example bundles typechecked.
- `node --test scripts/react-compiler.test.mjs`: 13 pass. `node --test scripts/ci/*.test.mjs`: 283 pass.
- Go: golangci-lint v2.15.0 on the pull request's diff (`status/N24-L2.md` recipe): 0 issues. `goimports` v0.53.0 (the one CI pins) on every Go file the branch changes: clean.
- Before the rebase, WS4Wiring ran the devtools tests with `-race`, the relay's tests and the dev server's tests without `-short` (104 s), and the audit tests: green.

- `task check:go-build`, `task check:go-vet`: exit 0. `task check:go-test -- -short` on the tree before the last two rebases: 89 packages pass; `backend/pkg/terminal` and `backend/pkg/terminal/linkresolve` fail (the same on `origin/main`, below) and `backend/pkg/plugin` failed 2 tests (`TestReadsDuringEditsNeverMixGenerations`, `TestAPluginThatClosesItsSideOfTheBindWhileItsProcessLivesIsRecoveredAsANewProcessWithANewBind`) that pass alone in 1 s at load 30. The devtools, devserver (new tests), mcprelay and auditgate packages pass after the review fixes.
- Reviews: a fresh-model review of the three Go areas (the devtools service, the dev server diff, the relay diff) found six defects, and the reviewer agent of rule 36 (`WS4Review`) five more; each is fixed with a test, and each test of the second round fails with its fix removed (7 of 7): a Stop offered and then refused; a stale failure after an unlink; a build killed with the watcher, or one that printed nothing, reported as a problem; a host family's tools sorted in place; a plugin bearing a family's ID sharing its switch; log lines told out of order when two writers write at once (the window's cursor then shows a gap or repeats a line); an error the host prefixed shown as JSON; a build failure of the host shown as JSON in a problem; a failure kept for a plugin whose dev server still ran; the agent tools asking the plugin manager for its whole list at each change of the relay's tools. Open and not changed: the output of a plugin that is being stopped reads empty until it is stopped, and numbering restarts with the app. By the lead's decision, the user's per-plugin switch (Settings, AI Tools) now holds for the development tools: a plugin switched off for agents is neither listed nor acted on (`mcprelay.PluginGated`, `SetPluginGate`).
- Probes (kit, shell, strip, rail, table, fonts, tooltip, detail with `FONT_DELAY_MS=40`, and the seam): not run when this note was written; the pull request says what ran after it.

## Real host

Surface: the real Go host, the server build with the new UI (`OMNIVIEW_UI=next task build:server RELEASE=true`), `HOME=/tmp/ws4/home`, driven in Chromium and WebKit through Playwright at 1440 x 900. **Not run: the native WKWebView window.** Two plugins linked for development through the real `InstallDevPluginFromPath` binding: copies of the Vault plugin's source (a backend-only plugin), one left healthy and one given a source file with three compile errors. Screenshots are in `evidence/ws4-plugin-devtools/` (`NN-name.png` Chromium, `NN-name-webkit.png` WebKit):

| | |
|---|---|
| `01-dev-plugins-ready` | Both plugins ready: the header says Ready, each card its stages, last build and the four actions |
| `03-dev-plugins-building` | A Rebuild asked of one plugin: the header and the card say Building, the other three actions are disabled, the stages are Building, Pending, Pending, the output is open |
| `02-dev-plugins-output-open` | The same plugin once built: the output, with the clock to the millisecond |
| `04-dev-plugins-failed-problems` | A source with three compile errors: Failed, the host's sentence, the three problems with file, line, column and tool, Rebuild offered first |
| `05-dev-plugins-failed-output` | The same with the output open: the compiler's lines, as errors |
| `06-problems-panel` | The Problems panel: three Go build errors of the failed plugin (and two "Did not load" rows that are not from this change, below) |
| `07-problems-row-opens-the-page` | The Open button of a Go build error row opens the Dev plugins tab |

What the run showed that the unit tests could not: a removed file does not trigger a rebuild (Backend catalog), a card is drawn from the host's descriptor in both engines alike, a rebuild changes the DOM of its own card only, and the page asks the host for nothing while it is idle.

`evidence/ws4-plugin-devtools/mcp-demo.md` is the same service called as an agent: `tools/list`, list, reload, rebuild, logs, problems with a real compile error, load, unload, refused calls and the audit trail, against a live host. Its first run found the reload gap (the `omniview_dev_*` tools vanished from `tools/list` while the manager loaded a plugin again, so reload and rebuild answered "tool invocation failed" after doing their work); the service now keeps describing such a plugin and the tools stay at seven throughout.

### Cost

Chromium `Performance.getMetrics`, the real host, median of 7 loads, machine load average 23:

| | TaskDuration | ScriptDuration | LayoutDuration | RecalcStyleDuration | Nodes |
|---|--:|--:|--:|--:|--:|
| Window on Home | 0.115 s | 0.083 s | 2.3 ms | 4.1 ms | 500 |
| Dev plugins page, 2 cards, Output closed | 0.124 s | 0.091 s | 2.0 ms | 4.4 ms | 501 |
| The same, both Outputs open | 0.180 s | 0.102 s | 3.6 ms | 5.9 ms | 840 |

The page costs 9 ms of task time over Home with its output closed, which is inside the noise of this load, and its output costs 55 ms and 340 nodes more once opened. With the page open and nothing happening, the window made one call to the host in 10 s, as it does on Home (it is not the page's). A rebuild of one plugin changed its own card's DOM 122 times and the other card's 0 times. The native WKWebView recorder (`task build:wkperf`, which needs a named native workspace and its app bundle) was not run, and no WebKit timeline exists for this page.

## Not verified

- The native window (WKWebView) and the native recorder.
- A plugin with an interface: the plugins linked were backend-only, so the card's Dev server fact, the Interface stage and a Vite problem were not drawn in the real host. They are drawn from the descriptor in the page's tests.
- No probe compares the page with the mock yet (`ui-next/shell/probes`).
- The pull request's CI run and the independent review (rule 36): see the pull request.

## Seen, not from this change

- A linked plugin with no interface is listed by the new UI as "did not load" (its dev server "is not ready") and puts a row in Problems: the two rows below the Go build errors in `06-problems-panel`, and the two red marks on the rail. `#1010` saw it for the Vault plugin installed.
- The audit of a destructive MCP tool that nobody confirms: after 2 minutes the relay logs `consent-timeout` but the HTTP client received `200`, `text/event-stream` and an empty body, where `internal/mcprelay/server.go` returns `errorResult("confirmation timed out after 2 minutes")` (WS4McpDemo, `mcp-demo.md`, "Unload"). Not changed.
- `backend/pkg/terminal` and `backend/pkg/terminal/linkresolve` tests fail the same way on `origin/main` `189b8e7a7` on this machine under load (8 failures: shell xtrace, signal and walk tests); the branch touches nothing they build.

## Backend catalog

- TANGENTIAL · `backend/pkg/plugin/devserver/gowatch.go:378`. The Go watcher rebuilds on a create or a write of a Go file, not on a remove. Evidence: the real-host run removed the file that broke the build; the card stayed Failed until Rebuild. Interim: the card offers Rebuild first, and an agent has `omniview_dev_rebuild`.
- TANGENTIAL · `backend/pkg/plugin/devtools/describe.go`. The descriptor has no toolchain versions, no ports and no "all plugins" action, which the mock's cards show. Interim: the page draws none of them.
- TANGENTIAL · `ui-next/plugins/host/pluginStore.ts:68`. A linked plugin with no interface is held as "did not load" (see above). Interim: none; the Dev plugins page shows it ready, with its stages.
- TANGENTIAL · `internal/mcprelay/server.go:1007`. The unanswered consent (see above).

## Dev tools

- `evidence/ws4-plugin-devtools/tools/`: `drive.mjs` (calls a bound method of the host through the page's own `/wails/runtime` endpoint: link, unlink, list), `shoot.mjs` (the screenshots above, in Chromium or WebKit: ready, building, failed, output, panel), `perf.mjs` (the metrics and the isolation count), `idle.mjs` (the host's calls while idle), `rowopen.mjs` (a Problems row opens the page). Playwright from the root `node_modules`.
- The host: `OMNIVIEW_UI=next task build:server RELEASE=true`, then `HOME=/tmp/ws4/home WAILS_SERVER_HOST=127.0.0.1 WAILS_SERVER_PORT=34399 bin/Omniview-server` (the dev channel refuses to start without a workspace). A plugin is linked with `node drive.mjs link <checkout>`; its `plugin.yaml` `id` must be the ID its `pkg/main.go` declares.
- `evidence/ws4-plugin-devtools/mcp-demo.md` records how the MCP run was set up (`omniview-dev` workspace, relay config seeded before the start).

## Log

- 2026-12-08: devserver problems and cursor, the `devtools` service, the relay's host tools and the removal of its Kubernetes branches, wiring, audit policy, bindings (WS4PluginDevtools, WS4Wiring).
- 2026-12-08: the kit parts, the Dev plugins page and the Problems producer (WS4KitUi).
- 2026-12-08: a live run of the MCP tools found the reload gap; fixed (WS4McpDemo, WS4Wiring).
- 2026-12-08: rebased on `origin/main` `655b6b004`, a log line stamped to the nanosecond, README for the page and the relay, real-host screenshots and cost, checks, pull request (WS4Release).
