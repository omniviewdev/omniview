# LH3a · Host display names (Go)

Row LH3a of `~/Notes/omniview/landing-held-plan.md` (§3 LH3, §4.4, §5, Q1). The host keeps the name a person gave a connection, says it in every list a window reads and in the two events that carry a list or a name, and changes nothing else of the connection. Go and bindings only: no UI (the verb and the person-visible exit are LH3b's).

Worktree `~/Repos/omniviewdev/worktrees/lh3a-display-names`, branch `landing/lh3a-display-names`, cut from `origin/main` `f20cab13c` (EX11 tests). Not pushed, no PR.

## Contract

`RenameConnection(pluginID, connectionID, name)` is a bound method of the resource service (`service_wrapper.go`, bindings regenerated with `task bindings`: one function in `servicewrapper.ts`). A name is trimmed, 1 to 120 characters, one line, no control character (`unicode.IsControl`, U+2028 and U+2029 are refused too); an empty name gives the source's own name back. The plugin must be running and list the connection (404 otherwise); the one exception is clearing a name that is kept for a connection that is no longer listed. A plugin keeps at most 4,096 names (`RESOURCE_LIMIT`). A name that is refused changes nothing, tells no window, and the error sentence never holds the text. A successful change emits the plugin's existing `<plugin>/connection/sync` event.

The cache of a plugin's connections (`controller.connections`) stays what the source said. A name is put on a copy, by `displayed` (`connection_names.go:372`), at each place the host answers a window.

## The choke point (the plan's guess was half right)

There is no single publication path. What a window reads comes from the cache `controller.connections`. The cache has one list writer, `publishProfileConnections` (`connection_change.go:255-273`), and two status upserts (`StartConnection`, `StopConnection`) and the removal in `profile_invalidation.go:100`. The `connection/sync` event had two emit sites that did not agree: `controller.go:410` sent the cache, `connection_change.go:313` sent the provider's own list and bypassed the cache. `connection/status` had three (`controller.go` start and stop, `connection_start_failures.go:111`). `LoadConnections`, `StartConnection`, `StopConnection` and `CheckConnection` return connections to the window too.

The slice makes the two payloads and the lists go through one place each: `emitConnectionSync` (`connection_names.go:406`, also at `controller.go:423` and `connection_change.go:313`), `emitConnectionStatus` (`:413`) and `displayed`/`displayedName`/`displayedStatus` (`:372`, `:386`, `:394`) at `ListConnections`, `ListAllConnections`, `GetAllConnectionStates`, `LoadConnections`, and the results of a start, a stop and a check. `ListConnections` sorts by the displayed name.

## Store

`<state root>/plugins/<pluginID>/store/connection-names-v1`: `{"version":1,"names":{"<connection id>":"<name>"}}`. A file that is not exactly that (not JSON, another version, a field it does not know, a second document, a name that fails the rules above or is not trimmed, more than 4,096 names, more than 4 MiB) is moved aside with `Quarantine` (`connection-names-v1.invalid.<unix seconds>`), counts as empty, and is reported in one line of the log (class and file name only, never the content). A file that cannot be read at all (an I/O error: tested with a directory in its place) is not touched: the source's names are shown, no name can be given (`UNAVAILABLE`), and it is reported once.

## File operations (rule 36)

| Operation | Where | What |
|---|---|---|
| Read | `names.start`, from `onPluginStart` (`controller.go:317`), and before a rename or an erase if the file was not read | `OpenFile(O_RDONLY)`, `ReadAll` of at most 4 MiB + 1 byte, closed before anything is renamed. A list never reads. |
| Quarantine | the same read | `ScopedRoot.Quarantine` renames the unusable file aside; it is never copied or deleted. |
| Write | `names.persist` | `writeStoreFile` (shared with the profile store): `MkdirAll` of the store, a private temporary file `connection-names-v1.<uuid>.tmp` (0600, exclusive), write, fsync, close, rename over the file, fsync of the directory (not on Windows). The temporary file is removed on failure. A rename that took effect with a directory-sync error counts as saved. |
| Remove | `persist` when the last name is cleared; `names.erase` (uninstall) | `Remove`; not-exist and closed-root are not errors. |

Nothing else: no scan of the directory and no sweep of temporary files (a crash mid-write leaves one, as it does for the profile store).

## Locks (rule 36)

- `connectionNames.mu`: the map of plugins and nothing else; a leaf.
- `pluginNames.mu` (one per plugin): orders the plugin's file (read, change, erase); held across the disk I/O. Under it only `controller.connsMu` (a read of the cache, a leaf) and `connectionNames.mu` are taken.
- `pluginNames.shown` (an atomic pointer to a map nothing changes): what lists read. A change installs it after its write has committed, so a list takes no lock a write holds and touches no disk (`of`, `:128`). Test: a list during a gated write says the saved name.
- `controller.syncMu`: orders every event that carries a list. The payload is built from the cache and the names as they are at emit time, inside it, so of two events the later never says less than the earlier did. Order: `profilesMu` → `syncMu` → `connsMu`/names locks; a rename holds none of `profilesMu`, and takes `syncMu` after it let go of `pluginNames.mu`. The refresh already emitted under `profilesMu`; this adds no new class of risk.
- A rename takes `pluginsMu.RLock` once (`getProvider`), before `pluginNames.mu`. It never takes `profilesMu`, so it does not wait for a refresh of the source, a profile transaction or a start, and a provider may call it from inside a start (`docs/plugin-development.md` lists it with the paths that return). `RemoveConnection` erases the name after `changeConnectionProfile` returned, outside `profilesMu`; a rename checks that the connection is listed under `pluginNames.mu`, so it cannot put the name back.

## What receives the name

Receives it: every window answer listed above, so the host's own UI, the plugin's own UI bundle (`useConnections` and `listConnections` of `@omniviewdev/runtime/ui/v1`, which read the same lists; a contributor's copy is bound to its own plugin ID, `extensionRuntime.ts`), the old UI, and the MCP relay's connection listing and policy view (they call the same list methods).

Does not receive it, each held by a test: the plugin's backend process (`GetConnection`, which exec, logs, metric, networker and the MCP relay's tool calls build the plugin context from, says the source's name; the provider is given IDs for start, stop and check, and the desired profiles for the overlay; none of what a recording provider was given holds the name); another plugin (`BorrowableConnections`); a person editing a profile (`ListConnectionProfiles`); the decision to start a connection again (`autoConnectConnectionSignature`, judged by the source's list at the plugin's start and at each refresh); the last-known metadata; the extension read path (`extension_read*.go` and `extension_root.go` read no connection name); spans (IDs only); logs (class only). The audit gateway denies `RenameConnection` (`policy.json`); an external agent's authorizer refuses an operation it does not list. Not published as an extension fact: the host builds none. The plugin-side fact builder must go on taking only its five facts (plan §5.4, LK2's test), because `useConnections` now says the display name to the plugin's own code.

## Catalog B-81 (a save that overlaps a plugin update fails on Windows)

Shared. The names go through the same `writeStoreFile` (a temporary file open under `store/` while the update may move the directory). The exposure is the length of one write: only a connection the running plugin lists can be renamed, an update stops the plugin first and the stop drops the cache, so only a write already past those checks when the stop begins can meet the move. I built a barrier in the stop for it (a flag, a bounded wait, a test) and removed it before the first commit as scope beyond the row; the fix B-81 names, a bounded retry of the rename in `writeStoreFile`, covers both stores. Not run on Windows.

## Tests (`connection_names_test.go`) and mutants

Red first: `4d8f03912` (12 test functions against a stub that refuses). Then green: `9e84aa9a7`.

| Behaviour | Test |
|---|---|
| Rename, then the source changes its labels, description, name and data: they follow, the name stays; no client made or destroyed, still connected, last-known facts equal; empty name gives the source's current name and removes the file | `TestARenamedConnectionKeepsItsNameWhileItsSourceChanges` (real SDK controller in process) |
| Every answer to a window says the name (4 lists, 2 events, start, check, stop, their events, a failed start's event), sorted by the displayed name | `TestEveryAnswerToAWindowSaysTheName` |
| Restart: the first list and the start's event say it | `TestConnectionNamesSurviveARestartAndAreInTheFirstList` |
| Erased by `RemoveConnection` and by uninstall (memory and file) | `TestConnectionNamesAreErasedByRemoveConnectionAndByUninstall` |
| Rules, 404s, no sync event or file change on a refusal, the sentence never holds the text | `TestAConnectionNameIsChecked` |
| Corrupt, another version, unknown field, two documents, bad name, past 4,096: source names, one log line, file moved aside, next rename works; unreadable: left alone, refused, one line | `TestAnUnusableNamesFileFailsClosedToTheSourceNames`, `TestANamesFileThatCannotBeReadIsLeftAlone` |
| Size limit (lowered to 200 bytes) and the 4,096 limit | `TestTheNamesFileHasALimitOfSize`, `TestTheHostKeepsAtMostAsManyNamesAsItsLimit` |
| Concurrency: 16 renames at once, two names per connection: listed = file = last event; a rename during a gated refresh does not wait and both survive; two events that cross; a list during a gated write | `TestTheNamesOfRenamesAtOnceAreAllKept`, `TestARenameDuringARefreshOfTheSourceDoesNotWaitForItAndKeepsBoth`, `TestTheLastOfTwoEventsThatCrossSaysTheLatestName`, `TestAListDoesNotWaitForAWriteThatIsRunning` |
| A failed write changes nothing; a committed rename with a directory-sync error is saved | `TestAWriteThatFailsChangesNothing` |
| The plugin's backend, borrowed inventory and profiles never see the name | `TestTheNameIsNotGivenToThePluginsBackend` |
| An automatic connection is judged by the source's list | `TestAnAutomaticConnectionIsJudgedByWhatTheSourceSaid` |

Mutants (a copy of the tree, one change each, the names tests run): 20 changes, all caught. Start event raw, stop name raw, `LoadConnections` raw, `GetAllConnectionStates` raw, watch-refresh event raw, `GetConnection` named, auto-connect judged by the named list (at the start, and at the refresh), the plugin's start not reading the names, `RemoveConnection` not erasing, uninstall not erasing, an untrimmed stored name accepted, no listing check in `set`, cap `>=`, memory before disk, no quarantine, control characters accepted, a list taking the plugin's write lock (caught by the 90 s test timeout: a deadlock), a rename taking `profilesMu` (fails after its 10 s guard), no `syncMu`. **One survived the first time**: the auto-connect test asserted that no second start had run, which raced the goroutine that starts it, so the mutant that judged the connection by the named list passed; the test now reads the signature the host records when it schedules the start (`51ae0198e`). Not mutated: the sort by displayed name (the exits test asserts the order).

A first version read the names the first time a list asked for them. It panicked the 15 existing tests whose controller has a `pluginStoreFn` that panics ("these tests never exercise the local store path"). Lists now read nothing: the file is read at the plugin's start, which also makes "never block listing" absolute.

## Gates

Run at `033a2623c`, macOS arm64, `GOWORK=off GOTOOLCHAIN=local`, load average 16 to 28 (other agents on the machine): `gofmt -l` clean; `go build ./...` ok; `go vet` of the resource package and `internal/auditgate`, and the same with `GOOS=windows GOARCH=amd64`, clean; changed-lines `golangci-lint` v2.15.0 over `./...`: `0 issues` (a first run found 8: exhaustruct, five shadowed errors in the tests, a named return, De Morgan; fixed in `033a2623c`); `go test -race -count=1` without `-short` over the resource package (every test, 83 s) and its subpackages, `internal/auditgate`, exec, logs, metric, networker and `internal/mcprelay`: all ok; `go test -run Audit .` ok (the policy covers every bound method); `task bindings` (one function added in `servicewrapper.ts`, committed); `pnpm install --frozen-lockfile` and `task packages` (the vite-plugin shim and `dist/.gitkeep` restored), `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` and the kit's typecheck: exit 0; root `pnpm lint`: exit 0 (0 errors, the 8 warnings that are on main).

Size: product Go 8 files, +519 -31 (`connection_names.go` is 456 lines, 349 of them code; the rest are comments); policy, two docs and the generated binding +8 -2; tests +897 (one file, 16 test functions and helpers). Over the plan's 220 lines: the row's list (atomic write, validation, caps, a corrupt file, erasure at remove and uninstall, the concurrency cases) is longer than its estimate.

## Backend catalog (rule 22)

- TANGENTIAL, `internal/mcprelay/server.go:949`, `service_wrapper.go:582`: the MCP relay's confirmation prompt names the connection from `GetConnection` (the source's name) while its connection listing and policy view say the display name. Interim: none. Decision for the lead: leave, or have the relay say one of them everywhere.
- TANGENTIAL, `connection_names.go` (`set`): a name outlives a connection the source stops listing (it is there when the connection comes back). It is cleared by `RenameConnection(id, "")` for a stored ID, with no UI path; at 4,096 names nothing can be added until one is cleared. No collection of names of connections that are gone (it would lose a person's names when a kubeconfig is briefly missing).
- TANGENTIAL, B-81: shared, see above.

## Not verified

- **The exit test against the connections fixture process** (`ui-next/plugins/fixture/connections-process`, a real plugin process under the real host) was not run: it needs a harness that builds the fixture and starts it with go-plugin under the controller (nothing of the kind exists for it today) and the budget ran out. What ran instead is the same scenario against a real SDK controller in process (`startNamesHost`: the SDK's own overlay, readiness, metadata and client counts) and against the in-process mock provider. The LH3b seam step is the person-visible exit.
- Windows (only a cross vet); the native window; a real host in server mode; CI.
- `go test ./...` of the whole module; the seam, the kit probes and the Pods check (no UI changed).
- The ordering of `syncMu` is shown by a failing mutant, not by a proof; the unbounded wait of a hung disk on `pluginNames.mu` by `RenameConnection` and `RemoveConnection` is as long as the disk's.

## Dev tools

A copy of the tree at `/tmp/lh3a/mut` and `/tmp/lh3a/run.sh` (applies one change, runs the names tests, restores) for the mutants; golangci-lint v2.15.0 at `/tmp/lh3a/bin`. Neither is committed.

## Log

- 2026-11-30 plan read (§3 LH3, §4.4, §5, Q1); worktree cut from `origin/main` `f20cab13c`. Verified the choke point: no single path (above).
- 2026-11-30 red commit `4d8f03912`: 12 tests, all failing for the right reason.
- 2026-11-30 `9e84aa9a7`: implementation, audit policy row, docs. Full resource package under `-race`: ok. A first design that read the file on a list broke 15 existing tests; reads moved to the plugin's start.
- 2026-11-30 a barrier in the plugin's stop for B-81 built and removed (scope). `285f90f66`: the ordering test.
- 2026-11-30 mutants: 20 changes; the auto-connect one survived, its test rewritten (`51ae0198e`) and then caught.
- 2026-11-30 `70938bd4a` bindings; `033a2623c` lint fixes; gates as above (resource package with its subpackages, auditgate, exec, logs, metric, networker, mcprelay under `-race`: ok; root `pnpm lint`: 0 errors).
- 2026-11-30 finished at the code head `033a2623c`. Exit test: the names tests above (not the fixture process, see "Not verified"). Next: LH3b adds `rename` to `ConnectionsHostV1` over `ResourceClient.RenameConnection`.
