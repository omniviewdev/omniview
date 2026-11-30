# EX2c · One command builds and serves the new UI in the development workspace

PR #864, merge `c5a465f90`. The command and what it does: [`development-workspaces.md`](../../development-workspaces.md#a-linked-plugin-in-the-new-ui-omniview_uinext). Rule 36 stage (processes, locks and file handles of the probe and the supervisor).

Worktree `~/Repos/omniviewdev/worktrees/ex2c-supervisor`, branch `ext/ex2c-supervisor`, rebased onto `origin/main` `e7edb56ca`. PR: <https://github.com/omniviewdev/omniview/pull/864>.

`OMNIVIEW_UI=next task dev SERVER=true`, run in the workspace's host checkout, is `workspace up --mode browser` for that workspace (`dev:cli:run` builds the CLI from the checkout). It works from a fresh workspace with nothing built, twice in a row across `task workspace:down`, with no flag and no step before it.

## Decisions

- **The kit is a node of the build graph under `OMNIVIEW_UI=next`** and honours `OMNIVIEW_BUILD_OUTPUT_DIRECTORY` (its declarations and `check-dist.ts` follow it), so the supervisor stages and publishes it as every package. A path inside `packages/kit` selects the node, and `kit` is in `feedbackRestartsConsumers` (`vite_feedback.go`): the host's Vite serves the kit from `dist/` and would otherwise keep serving the first build.
- **`generate.ts` writes only when a file changes.** The kit's build rewrote its four generated files on every run, and a rewrite is a watcher event: a kit edit built the kit for ever (3 to 9 builds in 120 s, climbing, before; one build and none in the next 45 s after).
- **`workspace up` and `workspace create --start` derive the pinned pnpm protocol evidence** when none is supplied, saved or stored: the collection's `.omniview-dev/link-protocol.json`, else the probe runs once and stores its report there (`ProbeLinkProtocol`, `internal/devworkspace/link_probe.go`; the call is `deriveLinkEvidence`, `cmd/omniview-dev/workspace_commands.go:419`). `workspace link` and `workspace refresh` do not derive (they are not on the one-command path). The probe is bounded at 90 s and ends on the command's `--timeout`, SIGINT and SIGTERM, with its processes and temporary directory gone; it asks the registry first (a 10 s `HEAD`) so an unreachable registry fails in seconds with a sentence (`link_protocol_probe_failed`, exit 3) rather than after pnpm's minutes of retries.
- **The `workspace down` then `up` failure of EX2b was the Vite cache.** Vite keeps its cache in `ui/node_modules/.vite` unless something sets `cacheDir`; the supervisor owns `node_modules` and refuses to find it changed (`ownership_conflict`). The preset (EX2b) and `omniviewExternals()` now name the cache directory; a project whose config sets `cacheDir` into `node_modules` and lists neither still fails its second start (made to fail on purpose and recorded).
- **The conflict text names paths** (`Conflict.changes`, used at `beginViteConsumer`): `ownership_conflict ... node_modules changed before Vite start: PATH (KIND found, expected KIND), ... and N more`.

## Measured

macOS arm64, load average 12 to 16, a fresh collection: ready in 1 min 27 s (the probe 8 to 11 s, every build, the plugin's dev server, the host); with the registry unreachable, the sentence after 4.8 s and exit 3 with nothing stored; SIGTERM during the probe's `pnpm install` ended in 55 to 97 ms with no process or directory left; a kit edit reached the served module in 33 s and the window reloaded.

## Limits

- The cause of a failed `up` is not reachable after the host has gone: `workspace up` prints only `dependency_failed`, `operation get --unsafe-output` answers `instance_not_running`, and `supervisor.log` carries the error class only. Recorded as an `omniview-dev` issue (the diagnostics boundary hides raw text on purpose).
- `process_start_failed` is in the list of refusals (`backend/pkg/plugin/devserver/vite_remote.go:97`) and nothing produces it.
- A launch with no link evidence that reached `Manager.Start` was not refused there: a mutant of the new test that skipped the derivation started a supervisor and waited for minutes. Not investigated; `up` derives, so the one-command path cannot reach it.
- A kit edit rebuilds every selected plugin UI (intended: a plugin built against the workspace's kit must see it).

## Not verified

The native window (`task dev` without `SERVER=true`), WKWebView, Windows and Linux (Chromium in browser mode only); the supervisor with the Kubernetes plugin (EX2d); `--mcp`; the probe's cancellation on Windows (the process-tree tests are POSIX only); SIGINT (same handler as SIGTERM; only SIGTERM was sent); a registry that answers the `HEAD` and then stalls, or one behind a credentialed proxy or TLS interception; the seam (no file of `ui-next/` changed).

## Log

- 2026-11-29 done (Go, kit): `kit` is a node of the build graph under `OMNIVIEW_UI=next` (a dependency of `plugin-ui:*` and `host-frontend`); the kit's build, declarations and `check-dist.ts` follow `OMNIVIEW_BUILD_OUTPUT_DIRECTORY`; `generate.ts` writes only when a file changes; `ownership_conflict` is a refusal before a child, so a refused start releases the dev server's lease.
- 2026-11-29 real run on the real supervisor: the first run needed `-- --link-evidence FILE`; the EX2b `down` then `up` failure was reproduced as Vite keeping its cache in `node_modules`.
- 2026-11-29 review round 1 (five items): a kit edit restarts the Vite consumers (verified in the live window); `workspace up` derives the link evidence (`ProbeLinkProtocol`), removing the manual step.
- 2026-11-29 review round 2: the probe ends on cancel, `--timeout` and SIGTERM with its processes and directory gone; it asks the registry first; `create --start` derives too.
- 2026-11-29 finished: PR #864 merged `c5a465f90`. Exit test: `OMNIVIEW_UI=next task dev SERVER=true` ready in 1 min 27 s twice across `task workspace:down`; Go and JS gates ok; the kit's build byte-identical to `origin/main`'s. Next: EX2d (vendored tarballs).
