# LH3a · Host display names (Go)

Row LH3a of `~/Notes/omniview/landing-held-plan.md` (§3 LH3, §4.4, §5, Q1). The host keeps the name a person gave a connection, says it in every list a window reads, in the two events that carry a list or a name, in the bound `GetConnection` and in what the MCP relay tells a person, and changes nothing else of the connection. Go and bindings only: no UI (the verb and the person-visible exit are LH3b's).

Worktree `~/Repos/omniviewdev/worktrees/lh3a-display-names`, branch `landing/lh3a-display-names`, cut from `origin/main` `f20cab13c` (EX11 tests) and rebased on `069757424` (LH2). The independent review of the first version (2026-11-30) asked for eight changes; they are in the second part of the log below and in this note.

## Contract

`RenameConnection(pluginID, connectionID, name)` is a bound method of the resource service (`service_wrapper.go`; bindings regenerated with `task bindings`: one function in `servicewrapper.ts`, and a second `task bindings` after the review changed nothing). An empty name gives the source's own name back. The plugin must be running and list the connection (404 otherwise); the one exception is clearing a name that is kept for a connection that is no longer listed. A plugin keeps at most 4,096 names. A refusal changes nothing, tells no window, and has its own title and one sentence that never holds the text.

**The name** is kept in its canonical form: trimmed, in Unicode normal form C, at most 120 characters counted after that, on one line (no control character, U+2028 or U+2029), with no bidirectional control and no other format character (`Cf`: U+202A-202E, U+2066-2069, U+200B, U+200E, U+200F, U+2060, U+FEFF, U+00AD, the tag characters; **a zero-width joiner and non-joiner stay**, for emoji and for scripts that need them), and with at least one character that shows (a letter, number, punctuation or symbol other than U+2800 and the default-ignorable ones: U+3164, U+115F, U+1160, U+FFA0). A name of nothing but spaces and marks is refused, not taken for a reset. Two connections may have the same name: the connection ID is the key, and a list sorts by name and then by ID (`ListConnections`).

**Refusals** (`connection_names.go`, `renameError`): `INVALID_REQUEST` "Name not accepted" with the rule that failed; `RESOURCE_LIMIT` "Too many names" ("Omniview keeps at most 4,096 connection names for one plugin. Reset a name to make room for another."); `UNAVAILABLE` "The name could not be saved" for a store that cannot be read ("The names saved earlier could not be read, so none can be changed now. Check that Omniview's data folder can be read, then try again.") and for a write that failed ("Omniview could not save the name in its data folder. Check that the disk has room and that the folder can be written to, then try again."); the cause stays attached for the log and is not shown. `INTERNAL` would have shown the class's fixed text, so no refusal is `INTERNAL`.

The cache of a plugin's connections (`controller.connections`) stays what the source said. A name is put on a copy, by `displayed`, at each place the host answers a window.

## The choke point (the plan's guess was half right)

There is no single publication path. What a window reads comes from the cache `controller.connections`. The cache has one list writer, `publishProfileConnections` (`connection_change.go:255-273`), and two status upserts (`StartConnection`, `StopConnection`) and the removal in `profile_invalidation.go`. The `connection/sync` event had two emit sites that did not agree: `controller.go` sent the cache, `connection_change.go:313` sent the provider's own list and bypassed the cache. `connection/status` had three. `LoadConnections`, `StartConnection`, `StopConnection`, `CheckConnection` and the bound `GetConnection` return connections to a window too.

The slice makes the payloads and the reads go through one place each: `emitConnectionSync` and `emitConnectionStatus`, and `displayed` / `displayedName` / `displayedStatus` / `GetDisplayedConnection` (`connection_names.go`) at `ListConnections`, `ListAllConnections`, `GetAllConnectionStates`, `LoadConnections`, the results of a start, a stop and a check, and the bound `GetConnection`.

## Store

`<state root>/plugins/<pluginID>/store/connection-names-v1`: `{"version":1,"names":{"<connection id>":"<name>"}}`.

- A file that is not what this version wrote **as a whole** (not JSON, another version, a field it does not know, a second document, more than 4,096 names, more than 4 MiB) is moved aside with `Quarantine` (`connection-names-v1.invalid.<unix seconds>`), counts as empty, and is reported in one line of the log (class and file name only, never the content).
- An **entry** that is not a name (an empty connection ID, a connection ID that is not text, a name that is not exactly what a rename would have stored: untrimmed, not in normal form C, one of the refused characters, nothing that shows) is **left out**; the rest are shown, the file is not moved, and one line says how many were left out. The next write rewrites the file without them. This replaces the first version, which moved the whole file aside for one bad entry: a later tightening of the rules would have cost every person every name.
- A file that cannot be read at all (an I/O error: tested with a directory in its place) is not touched: the source's names are shown, no name can be given (`UNAVAILABLE`), and it is reported once.

## File operations (rule 36)

| Operation | Where | What |
|---|---|---|
| Read | `names.start`, from `onPluginStart` (`controller.go`), and before a rename, a removal or an erase if the file was not read | `OpenFile(O_RDONLY)`, `ReadAll` of at most 4 MiB + 1 byte, closed before anything is renamed. A list never reads. |
| Quarantine | the same read | `ScopedRoot.Quarantine` renames the unusable file aside; it is never copied or deleted. |
| Write | `names.persist` | `writeStoreFile` (shared with the profile store): `MkdirAll` of the store, a private temporary file `connection-names-v1.<uuid>.tmp` (0600, exclusive), write, fsync, close, rename over the file, fsync of the directory (not on Windows). The temporary file is removed on failure. A rename that took effect with a directory-sync error counts as saved. |
| Remove | `persist` when the last name is cleared; `names.erase` (uninstall) | `Remove`; not-exist and closed-root are not errors. |

Nothing else: no scan of the directory and no sweep of temporary files (a crash mid-write leaves one, as it does for the profile store).

## Locks (rule 36)

- `connectionNames.mu`: the map of plugins and nothing else; a leaf. `existing` looks a plugin up and makes nothing; `pluginOf` makes one, and is called only by a plugin that starts and by a rename (or a removal) of a plugin that runs. A list names whatever plugin it is asked about and makes no entry (test: 50 made-up plugin IDs).
- `pluginNames.mu` (one per plugin): orders the plugin's file (read, change, erase); held across the disk I/O. Under it only `controller.connsMu` (a read of the cache, a leaf) and `connectionNames.mu` are taken.
- `pluginNames.shown` (an atomic pointer to a map nothing changes): what lists read. A change installs it after its write has committed, so a list takes no lock a write holds and touches no disk.
- `pluginNames.stopped` (atomic) and `gone` (under `mu`): see below.
- `controller.syncMu`: orders every event that carries a list. The payload is built from the cache and the names as they are at emit time, inside it, so of two events the later never says less than the earlier did. Order: `profilesMu` → `syncMu` → `connsMu` / names locks; a rename holds none of `profilesMu`, and takes `syncMu` after it let go of `pluginNames.mu`.
- A rename takes `pluginsMu.RLock` once (`getProvider`), before `pluginNames.mu`. It never takes `profilesMu`, so it does not wait for a refresh of the source, a profile transaction or a start, and a provider may call it from inside a start (`docs/plugin-development.md`). `RemoveConnection` erases the name after `changeConnectionProfile` returned, outside `profilesMu`; a rename checks that the connection is listed under `pluginNames.mu`, so it cannot put the name back.

**Stop and uninstall (review item 6, mirrors `lastKnown`).** `OnPluginStop` calls `names.settle` (next to `lastKnown.settle`, after the lifecycle lock is released): it sets `stopped` first, then waits for the write that is running (it takes and drops `pluginNames.mu` inside `within`, 3 s at most: a disk that hangs does not hold the stop), and `set` refuses every write after that until `names.start` runs again. `OnPluginUninstalled` calls `names.erase`: under the lock it marks the plugin `gone`, drops the names and removes the file, and **the entry stays in the map, gone**, until the plugin starts again (the first version deleted the entry, so a rename that was waiting for the old entry's lock found the file missing, read it as empty and wrote it back). The reviewer's race, 150 rounds of three renamers against `OnPluginUninstalled`, is `TestNoRenameBringsTheFileBackAfterAnUninstall`; a reused plugin ID starts with none of the old names.

## What receives the name

Receives it: every window answer listed above (the host's own UI, the plugin's own UI bundle through `useConnections` and `listConnections` of `@omniviewdev/runtime/ui/v1`, which read the same lists, the old UI), the bound `GetConnection` (the old UI's `ResourceBrowser.tsx` and the plugin hook `useConnection.tsx`), and **everything the MCP relay says to a person or to their own AI client** (review item 5): `list_connections` (a plugin's own rows and the ones it borrows), the policy view, the confirmation prompt and the denial text. The relay reads the name from `ListConnections` of the plugin whose connection it is (the owner's for a borrowed one) by connection ID; a plugin it cannot list keeps the name it has.

Does not receive it, each held by a test: the plugin's backend process (`GetConnection` on the controller, which exec, logs, metric, networker and the relay's tool calls build the plugin context from, says the source's name; `BorrowedConnections`, which gives a plugin's tool a borrowed connection, says the source's; the provider is given IDs for start, stop and check and the desired profiles for the overlay; nothing a recording provider was given holds the name); the profile a person edits (`ListConnectionProfiles`); the decision to start a connection again (`autoConnectConnectionSignature`, judged by the source's list at the plugin's start and at each refresh); the last-known metadata; the extension read path; spans (IDs only); logs (class only). The audit gateway denies `RenameConnection` (`policy.json`). Not published as an extension fact: the host builds none. The plugin-side fact builder must go on taking only its five facts (plan §5.4, LK2's test), because `useConnections` now says the display name to the plugin's own code.

## Catalog B-81 (a save that overlaps a plugin update fails on Windows)

Shared. The names go through the same `writeStoreFile`. `settle` narrows the exposure for the names (a write that is running ends before the stop returns, and none begins until the plugin starts again, so none opens a temporary file under a store that an update is moving); it does not remove it: a write can still meet the move on Windows through a handle that was open before the stop, and the fix B-81 names, a bounded retry of the rename in `writeStoreFile`, covers both stores. Not run on Windows.

## Tests (`connection_names_test.go`, `connection_names_fixture_test.go`, `internal/mcprelay/server_test.go`) and mutants

Red first: `417bbaae4` (12 test functions against a stub that refuses). Green: `43f916a7a`. The review changes: `d7213fe9f` (host) and `c8f3ed0a6` (relay).

| Behaviour | Test |
|---|---|
| Rename, then the source changes its labels, description, name and data: they follow, the name stays; no client made or destroyed, still connected, last-known facts equal; empty name gives the source's current name and removes the file | `TestARenamedConnectionKeepsItsNameWhileItsSourceChanges` (real SDK controller in process) |
| **The same against the connections fixture's plugin process** (the exit test): built with `go build`, installed as the host does, started over a unix socket, the host's own `OnPluginStart` over it; rename through the bound `ServiceWrapper`; the source's file changes its description (the connection stays connected) and then its data (the data follows); the bound `GetConnection` says the name and the plugin context the source's; a second host controller on a second process and the same state says the name after the restart | `TestARenamedConnectionOfTheFixtureProcessKeepsItsNameWhileItsSourceChanges` (skips under `-short`: 1.6 s plus the build) |
| Every answer to a window says the name (4 lists, 2 events, start, check, stop, their events, a failed start's event), sorted by the displayed name | `TestEveryAnswerToAWindowSaysTheName` |
| The bound `GetConnection` says the name, the plugin context the source's, a missing connection is the same 404 | `TestTheBoundGetConnectionSaysTheNameAndAPluginContextDoesNot` |
| Name rules, one subtest per input: accepted (trim, NFC, 120 characters after NFC, ZWJ emoji family, ZWNJ Persian), refused (121 characters, controls, bidi, ZWSP, BOM, word joiner, soft hyphen, tag character, U+3164, U+2800, ZWJ alone, a mark alone, spaces, U+115F U+1160, U+FFA0); the sentence is the host's and never holds the text | `TestAConnectionNameIsChecked` |
| Duplicates allowed; a list orders equal names by ID | `TestTwoConnectionsMayHaveTheSameNameAndAListOrdersThemByID` |
| Whole-file faults (not JSON, another version, unknown field, two documents, 4,097 names, a good document padded past the size limit): source names, one log line, file moved aside, next rename works; one entry in a good file that is not a name is left out and the rest shown, with one line and no quarantine; at the exact size limit is read, one byte more is moved aside; unreadable: left alone, refused with its own title and sentence, one line | `TestAnUnusableNamesFileFailsClosedToTheSourceNames`, `TestOnlyTheEntriesThatAreNotNamesAreLeftOut`, `TestTheNamesFileHasALimitOfSize`, `TestANamesFileThatCannotBeReadIsLeftAlone` |
| A list makes no entry for a plugin it has not heard of | `TestAListMakesNothingForAPluginItHasNotHeardOf` |
| Stop: waits for the write that is running (observed through the `stopped` flag), refuses the ones after it until the plugin starts again, and does not wait for ever on a disk that hangs | `TestTheStopOfAPluginSettlesItsNames` |
| Uninstall: file and names gone, the plugin stays gone and refuses a rename until it starts again, and starts with none; 150 rounds of renames against it never bring the file back | `TestAnUninstallMarksThePluginGoneUntilItStartsAgain`, `TestNoRenameBringsTheFileBackAfterAnUninstall` (the stress writes without fsync: 1.5 s under `-race`), `TestConnectionNamesAreErasedByRemoveConnectionAndByUninstall` |
| Limits: 4,096 names, refusal with its title and sentence | `TestTheHostKeepsAtMostAsManyNamesAsItsLimit` |
| Concurrency: 16 renames at once, two names per connection: listed = file = last event; a rename during a gated refresh does not wait and both survive; two events that cross; a list during a gated write | `TestTheNamesOfRenamesAtOnceAreAllKept`, `TestARenameDuringARefreshOfTheSourceDoesNotWaitForItAndKeepsBoth`, `TestTheLastOfTwoEventsThatCrossSaysTheLatestName`, `TestAListDoesNotWaitForAWriteThatIsRunning` |
| A failed write changes nothing and says `UNAVAILABLE` "The name could not be saved" without the cause; a committed rename with a directory-sync error is saved | `TestAWriteThatFailsChangesNothing` |
| The plugin's backend, borrowed inventory and profiles never see the name | `TestTheNameIsNotGivenToThePluginsBackend` |
| An automatic connection is judged by the source's list | `TestAnAutomaticConnectionIsJudgedByWhatTheSourceSaid` |
| Relay: denial text, confirmation prompt (display name; the plugin's tool is given the source's), `list_connections` and the policy view for own and borrowed rows, and the plugin a name is read from | `TestRelayConnectionPolicyAndConfirmation`, `TestRelayTellsAPersonTheNameTheyGaveAConnection` |

Mutants (a copy of the tree, the names and relay tests run, one batch of independent changes at a time): 20 in the first round and 26 in the second, all caught; the second round: no NFC, bytes for characters, whitespace-only names allowed, ZWJ/ZWNJ refused, U+2800 shows, default-ignorables show, no format-character refusal, an untrimmed stored name kept, a bad entry that moves the whole file aside, **no `len(data) > limit` check** (the one the review found surviving), the check at `>=`, `of()` that makes entries, no ID tiebreak, bound `GetConnection` raw, `GetDisplayedConnection` not naming, `INTERNAL` for a save, no `stopped` flag, a stop that does not call `settle`, a wait that never ends, a write that ignores the stop, an erase that does not mark `gone`, and in the relay the denial text, the confirmation prompt, the borrowed list rows, the borrowed policy rows and the plugin the name is read from. The first round's mutant that survived (an auto-connect test that raced its goroutine) was fixed then.

## Gates

Run at the code head `621677d30` (macOS arm64, `GOWORK=off GOTOOLCHAIN=local`, load average 16 to 28 from other agents on the machine, branch rebased on `origin/main` `069757424`):

- `gofmt -l` clean; `go build .` ok; `go vet` of `./backend/pkg/plugin/resource/...`, `./internal/mcprelay/...` and `./internal/auditgate/...`, and the same with `GOOS=windows GOARCH=amd64`, clean; `go vet ./backend/... ./internal/...` (it compiles every test that embeds `resource.Controller`) clean.
- `go test -race -count=1`, without `-short`: `backend/pkg/plugin/resource/...` (87 s: every test, the fixture-process test included), `internal/mcprelay`, `internal/auditgate`: ok. `go test -run Audit .` (the policy covers every bound method): ok.
- Changed-lines `golangci-lint` v2.15.0 over `./...` (recipe `N24-L2.md`): `0 issues`. A first run of the review changes found three in the tests (a received error that was not looked at, a named result, a shadowed error): fixed in `621677d30`.
- `task bindings`: no change (the bound method list and signatures are the same after the review; `GetConnection` keeps its signature).
- `task packages` (the vite-plugin shim and `dist/.gitkeep` restored), `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json`, the kit's typecheck: exit 0. Root `pnpm lint`: 0 errors, the 8 warnings that are on main. (Before the rebuild of the packages both `tsc` projects failed on `InspectorPanel` and `pluginData`, which LH4a and LH2 added to `main`: the stale `dist/` of the packages, not this slice.)

Size, measured against `origin/main` at the code head: product Go 10 files, +707 -37 (`connection_names.go` is 592 lines, 432 of them code, the rest the comment that records the rules and the locks; the relay +51 -4); policy, two docs and the bindings +8 -2; tests +1,428 -5 in three files (25 new test functions: 24 in the host's two test files, one in the relay's). The plan estimated 220 lines for the slice; the rules, the reader, the settle and the relay that the review asked for are the difference.

## Backend catalog (rule 22)

- TANGENTIAL, `internal/mcprelay/server.go:949`, `service_wrapper.go:582`: **closed** by the review (item 5): the relay says the display name wherever a person or their AI client reads a name, and the source's goes only to a plugin's tool.
- TANGENTIAL, B-81: shared, see above.
- WIRE-adjacent, LH3b: rename refusals arrive as `UNAVAILABLE` (503) with the class's `recovery: reconnect` for a store that could not be read or written. The rename UI must show `title` and `detail` and must not offer to reconnect, nor pass them through `connections/words.ts` `classOf` (it would read the 503 as "Not responding").

## Hand-offs for the next slices (not built here)

1. **The profile editor's Name field is now the source name.** `ListConnectionProfiles` and `SaveConnectionProfile` work on the source's configuration (`profileConfig`), so the old UI's connection editor and any plugin editor that uses `useConnectionProfiles` show and save the source's name, while every list says the person's. Label the field "Name in the source" (or similar) where it is drawn, and say that the person's name is set elsewhere (LK14, the identity sheet).
2. **ui-next tab faces persist the name at save time** (`ui-next/plugins/host/connectionName.ts` `restoredFace`, about line 177): a restored or background tab keeps the name it was saved with until its page is drawn again, so after a rename it can say the old name. LH3b / LK14 decide whether a rename event rewrites the faces the window holds.
3. **Names of connections the source stops listing are never pruned.** That is deliberate: a kubeconfig can be absent for a while, and the person's names should be there when it comes back. The cost: the 4,096 cap is reachable; at the cap a rename is refused with a sentence ("Too many names… Reset a name to make room"), and clearing a name (`RenameConnection(id, "")`) always works, also for a connection the plugin no longer lists. And **a connection ID that is used again inherits the old name** (a context renamed back, a different cluster that takes an ID): the UI that offers "Reset name" is the person's way out.
4. The rename refusals' recovery hint (above).
5. `useConnections` and `listConnections` now say the person's name to a plugin's own UI code, and to a contributor's copy (`extensionRuntime.ts`, bound to its plugin ID): a plugin must not turn the name into an extension fact (plan §5.4).

## Not verified

- Windows (cross vet only), the native window, a real host in server mode, CI. The fixture-process test runs on unix only (it skips on Windows) and under `-short` only when asked to.
- `go test ./...` of the whole module; the seam, the kit probes and the Pods check (no UI changed). The LH3b seam step is the person-visible exit.
- The unbounded wait of a hung disk on `pluginNames.mu` by `RenameConnection` and `RemoveConnection` is as long as the disk's (only the stop's wait is bounded).
- The ordering of `syncMu` is shown by a failing mutant, not by a proof.

## Dev tools

A copy of the tree at `/tmp/lh3a/mut` and `/tmp/lh3a/mut2`, and `/tmp/lh3a/run.sh` and `run2.sh` (apply one batch, run the names and relay tests, restore) for the mutants; golangci-lint v2.15.0 at `/tmp/lh3a/bin`. None is committed.

## Log

- 2026-11-30 plan read (§3 LH3, §4.4, §5, Q1); worktree cut from `origin/main` `f20cab13c`. Verified the choke point: no single path (above).
- 2026-11-30 red commit `417bbaae4`: 12 tests, all failing for the right reason. `43f916a7a`: implementation, audit policy row, docs. A first design that read the file on a list broke 15 existing tests; reads moved to the plugin's start.
- 2026-11-30 `fe34b08ba` the ordering test; mutants (20 changes; the auto-connect one survived, its test rewritten in `62b17ffb3`); `c057f04ee` bindings; `94f86608e` lint fixes; first gates; the note.
- 2026-11-30 independent review of the first version: funnel, locks, store and event order held under a 25 s `-race` stress (139,920 events, 0 regressions); eight changes asked.
- 2026-11-30 rebased on `origin/main` `069757424` (LH2); no conflict.
- 2026-11-30 review items 1 to 6 and 8 in `d7213fe9f` (host) and `c8f3ed0a6` (relay), item 7 above. 26 mutants, all caught. The exit test against the fixture's process was made small (one test file, 160 lines, no new helper in the product) and passes.
- 2026-11-30 gates as above; lint fixes `621677d30`; pushed to `origin/landing/lh3a-display-names`. Exit test: the fixture-process test and the names tests; the person-visible exit is LH3b's seam step.
