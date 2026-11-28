# Status: T7-reveal (#696 step 5, the host half: reveal a resolved file in the file manager)

- Branch `feat/host-reveal-file` on `origin/main` `520c64673`. Not pushed as a PR. Red `e0b091fc6`; green and the pins follow it.
- Owner decision (#696): until an editor exists, a click on a file link reveals the file in the OS file manager and copies `path:line:col`. It never starts a program that runs, opens or edits the file. The page half (the click, the clipboard) comes after the file links PR.

## The call

`ServiceWrapper.ChannelTerminalRevealFile(capability, rowDirectory, path) -> terminal.RevealResult { revealed, reason? }`, bound like #815's `ChannelTerminalResolveLink`: capability-bound (a wrong capability is the one not-found, nothing sent comes back), pinned `deny` in `internal/auditgate/policy.json`, listed by capability in the channel-isolation test, a span with no attribute and no log line. Code: `backend/pkg/reveal` (the platform part, no terminal import), `backend/pkg/terminal/links.go` (`Manager.ChannelRevealPath`, the check), `backend/pkg/plugin/exec` (the binding).

## Decisions

1. **Shape.** Not `AppService.RevealFile(id, path)`: a reveal must be for a path the host resolved for THAT terminal, so it takes the terminal's capability and the same `rowDirectory` as `ChannelTerminalResolveLink`. Windows has no channel terminals; its stub answers `unsupported` like every terminal call.
2. **The page's path is not believed.** The check resolves the path again as a candidate link (the same resolver: containment in the row directory (vouched) and the roots, never `/dev`, `/proc`, `/sys`, no look outside) and requires the answer to be the path itself. So the path must be the REAL path of a resolution (what `ResolveLink` answered): a relative path, a link, a path with `..` that stays inside, or one with a `:line:col` is `mismatch`; `/etc/shadow` and any file outside the roots is `outside`; `/dev/*` is `denied`; a missing one `not-found`; a directory the shell did not prove `unvouched`; a URL `url`; empty or with a control character `invalid`; over the cap `too-long`. Nothing is asked of the file manager for a refusal (tested: the count of requests does not move).
3. **macOS** `open -R <path>`; **Windows** `explorer.exe /select,<path>` with the exact command line `/select,"<path>"` (the name quoted once, as explorer reads it; Go would quote the whole argument), a path with `"` is `invalid`; **Linux** `org.freedesktop.FileManager1.ShowItems([file:// URI], "")` on the session bus (`github.com/godbus/dbus/v5`, now a direct dependency; it was already in the build through Wails), and only when no file manager answers (`ServiceUnknown`, `NameHasNoOwner`, no session bus) the PARENT directory with `xdg-open`; the file is never handed to a program that opens it (tested). A D-Bus failure that is not "no file manager" is `failed`, with no fallback.
4. **No shell, no injection.** Every program is started with an argument array. A path must be absolute for the platform, so it can never begin with `-` as a first argument; `/tmp/--help; touch pwned` arrives as one argument; `-rf`, `--help`, `-R` and relative names are `invalid` in the platform part (and `not-found` or `mismatch` before that, in the terminal's check).
5. **Server mode** (the `server` build tag, as `main.serverBuild`): `server-mode`, nothing started. #818's opener has no such rule (the server build's `OpenExternalURL` opens a browser on the host's machine); that is a gap for a later PR, not changed here.
6. **Canary.** A secret in a file name is in the file manager's request and nowhere else: no log line, span or error (test).

## After the review (LOWs)

- The Linux fallback hands `xdg-open` the parent directory WITH a trailing slash: `dir/` does not name a file (stat gives ENOTDIR), so a parent swapped for a file, a `.desktop` file or a script after the check is not opened. The root stays `/`.
- The D-Bus call waits 800 ms at most (`CallWithContext`). Only `ServiceUnknown` (no FileManager1 name on the bus) and no session bus fall back to `xdg-open`; a timeout or the bus's `NoReply` is `{revealed: false, reason: 'timeout'}` with nothing else tried (the file manager may be showing the file, and a second way would show it twice); any other D-Bus error is `failed`.
- A Windows path ending in a backslash (`C:\`, `C:\Users\`) is `invalid`: it would end explorer's quoting.
- Known limit (INFO): a name that is not valid UTF-8 cannot be revealed (`invalid`).

## Commands

`go test -race` of `backend/pkg/reveal` (also `-tags server`), `backend/pkg/plugin/exec/...` (and `streamroute` with `-tags server`) and the root audit tests: pass. `golangci-lint --new-from-rev=origin/main`: 0 issues; `task check:fmt-check`: 0; vet linux, darwin and windows of `backend/pkg/reveal`; `task bindings` then `task check:bindings-check`: exit 0; `task packages` and `task check:ui-typecheck`: exit 0 (the models shim `task packages` dirtied was restored, not committed). Not verified: macOS and Windows (argv per OS is tested behind the launcher; the programs are not run), a real file manager on D-Bus (the call is the specification's; the tests use a recorder).
