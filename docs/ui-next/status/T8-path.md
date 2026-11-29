# T8-path: the launch PATH's user entries stay in front of path_helper's (#698 item 11, epic #692)

- Agent: LaunchPath. Worktree: `~/omniview/wt/t698-path`. Branch: `fix/terminal-launch-path-order`, from `origin/main` a20f041f.
- Seam `terminal-core` (SEAM_SHELL=bash): rc 0. `go test -race` of backend/pkg/terminal/...: ok. golangci-lint v2.15.0 `--new-from-patch`: 0 issues. `task check:fmt-check`: rc 0.
- Owned: `backend/pkg/terminal/{path_order.go,path_order_test.go,integration.go,env.go (comment)}`, `integration_scripts/{bash/bashrc,zsh/zshenv,zsh/zprofile}`, this file, `T8-path/mutations.sh.txt`. Not touched: `manager.go`, `ladder.go`, the proctable files (#834).

## 1. The decision: option A

On macOS `/etc/profile` (bash) and `/etc/zprofile` (zsh) run `/usr/libexec/path_helper`, which puts the entries of `/etc/paths` and `/etc/paths.d/*` first and every other entry of the PATH behind them. A host started from a terminal whose PATH has the user's directories in front therefore got them behind the system's (`T1-go.md` 2.8.1; the comment in `env.go` only documented it).

The shell integration (#694) now puts them back, once, at the one point that is safe: **after the system's profile, before the user's own files**.

- **Which entries.** The host reads the launch PATH of the shell (the environment it starts from: `launch.env` included) and keeps only the entries that stand IN FRONT of its first system entry (a line of `/etc/paths` or of a file of `/etc/paths.d`), in launch order, once each (`userPathEntries`). What the user placed behind a system entry (`PATH=$PATH:x`, a `.`, a relative entry) is never handed back: it stays where path_helper and the profile put it, so a `.` can never shadow `/usr/bin` (review of #836, blocker). The list goes to the script in `OMNIVIEW_USER_PATH`; the script reads it at the top and unsets it before any file of the user's runs (a `OMNIVIEW_*` name cannot come in from the launch environment or `launch.env`: both refuse it).
- **How.** bash: `bashrc` runs `/etc/profile` itself (non-login with an emulated login), then re-applies, then runs the user's first login file. zsh: `/etc/zshenv`, then the shim's `.zshenv`, which runs the user's `.zshenv` and then fixes the ORDER of the list to the PATH as it is after that file (a `path=(/u/two $path)` there stands); `/etc/zprofile` (path_helper) runs next; then the shim's `.zprofile` re-applies and sources the user's `.zprofile`.
- **What it does to the PATH.** An entry is put back only if the system's profile left it in the PATH (a profile that removed one is respected); every occurrence is removed from behind and it goes in front once. Nothing is added that the launch PATH did not have.
- **The user's rc wins.** The user's `.bash_profile` / `.zprofile` (and `.zshrc`) run after the re-apply: `PATH=/mine:$PATH` there is in front of the re-applied entries and a file that replaces the PATH replaces it. In zsh the user's `.zshenv` runs BEFORE the re-apply (zsh's order), so its ordering is carried into the re-apply as above and not overridden. A version manager's "prepend unless present" line finds its directory present and in front.
- **Linux and where no `/etc/paths` exists**: nothing is put back (no path_helper). Dock and Finder starts: launchd's PATH holds only system entries, so nothing is put back.
- **Why not B (document only).** It is a visible defect (a user who starts the host from their terminal sees `which node` change), and the fix is local to the scripts the host already owns and tests.

**Not covered (stated, not hidden):** fish and pwsh (fish's `config.fish` runs path_helper after the vendor snippet, pwsh's profile differently: a re-apply there would be in the wrong place and is not claimed); a bash or zsh started without the integration (setting off, macOS's system bash 3.2 which the integration skips, `integration` failed). They keep today's behaviour: the user's directories behind the system's.

## 2. Proof

Linux cannot run `path_helper`, so the tests give the shell a fake system and run a REAL bash and zsh on a pty in a temp HOME (`path_order_test.go`): a root (`systemRoot`, a test seam) with `etc/paths`, `etc/paths.d/10-extra`, a fake `usr/libexec/path_helper` that does what the real one does to the PATH, and an `etc/profile` that evals it. For bash the host passes the profile to run as the second line of the channel (it was an unused line); zsh's `/etc/zprofile` is zsh's own and cannot be faked, so the zsh tests run the fake path_helper from the user's `.zshenv`, which runs before the shim's `.zprofile` exactly as `/etc/zprofile` does.

| Test | Shows |
|---|---|
| `TestUserPathEntriesAreTheLaunchPathsThatAreNotTheSystems` | only the entries before the first system one; none behind it; none without `/etc/paths` |
| `TestBashAnEntryTheUserPlacedBehindTheSystems...` | an appended entry, a `.` and a relative entry stay behind the system's |
| `TestBashARepeatedEntryAfterThePathHelperIsInFrontOnce` | the de-duplication: a profile that repeats an entry after path_helper leaves one, in front |
| `TestZshTheUserPathVariableIsNotLeftInTheShell` | the zsh twin of the unset test |
| `TestZshTheOrderTheUsersZshenvGaveIsKept` | a `.zshenv` `path=(/u/two $path)` keeps `/u/two` first |
| `TestBashPutsTheLaunchPathsUserEntriesBackInFrontAfterPathHelper`, `TestZsh...` | PATH at the first prompt starts with `/u/one:/u/two:` |
| `TestBashAUsersOwnPathStillWinsOverWhatTheIntegrationPutBack`, `TestZsh...` | a user's file with `PATH=/rc/first:$PATH` ends with `/rc/first:/u/one:/u/two:` |
| `TestBashAnEntryTheProfileDroppedIsNotPutBack` | only what path_helper moved is put back |
| `TestTheUserPathVariableIsNotLeftInTheShell` | `OMNIVIEW_USER_PATH` is unset at the prompt |

**Red first:** with the host code and the tests in place and the scripts unchanged, the five shell tests failed by their own assertions (`Should be true` on the prefix, `expected "unset" actual "/u/one"`), not by a build error. Then the scripts.

**Negative controls** (`T8-path/mutations.sh.txt`, `go test -overlay`, worktree untouched), run 2026-11-29: `bash-no-reapply` RED (2 tests), `zsh-no-reapply` RED (2), `bash-reapply-last` (the re-apply after the user's files) RED (`...UsersOwnPathStillWins`), `bash-put-back-dropped` RED, `bash-var-left` RED; after the review of #836 also `zsh-var-left`, `bash-no-dedupe`, `zsh-launch-order`, `all-user-entries` (every non-system entry handed back): RED each.

## 2.1 Review of #836 (2026-11-29)

FIX FIRST. Held: injection attempts, growth, the Finder start, the Linux no-op, HostPrivate. Fixed, red first: (1) blocker, entries behind a system entry were handed back, so a `.` shadowed `/usr/bin`; now only the entries before the first system entry; (2) zsh forced the launch order over the user's `.zshenv`; now the order is taken after it; (3) no test saw zsh's unset line; added; (4) the de-duplication loop was untested; added.

## 3. What must be run on a real Mac (not run here)

1. `/usr/libexec/path_helper` is the real one: start the host from a terminal with `PATH=$HOME/bin-test:$PATH`, open a terminal tab with zsh (the default) and check `echo $PATH` starts with `$HOME/bin-test:`; run `which -a` for a tool in it and in `/usr/bin`.
2. Same with `brew` bash 4.1+ set as `terminal.defaultShell`.
3. A `.zprofile` with `eval "$(/opt/homebrew/bin/brew shellenv)"` and one with `PATH=/mine:$PATH`: `/mine` is first.
4. A host started from the Dock: `$PATH` is what Terminal.app gives (no extra entry).
5. A user directory that is also in `/etc/paths.d` (for example a `/usr/local/bin` entry): not duplicated in front.
6. macOS's system bash 3.2 and fish: unchanged from today (documented above).

## 4. Dev tools

`T8-path/mutations.sh.txt`: the negative controls. `systemRoot` in `path_order.go` is the test seam (a package variable set only by tests, never in parallel).

## 5. Backend catalog

Nothing for the SDK or plugins. Host side: `T1-go.md` 2.8.1 should say the shell integration re-applies the launch PATH's user entries (this file).

## 2.2 Second round of ReviewPath (MERGE with two notes), fixed

(1) With no system entry in the launch PATH nothing is handed back, and `.`, an empty entry and a relative entry are never handed back (`userPathEntries` keeps absolute entries only); (2) tests: `/etc/paths.d` counts as the system's (`/u/one:/sys/extra:/u/two` gives `/u/one`), a zsh twin of the repeated-entry test; controls `no-paths-d`, `relative-back`, `no-system-all`, `zsh-no-dedupe`: red. 13 of 13 controls red.

## 2.3 CodeRabbit on #836

Valid and fixed: zsh re-applies only when the global files ran (`[[ -o globalrcs ]]`; a `.zshenv` with `unsetopt GLOBAL_RCS` keeps its PATH; red-first test and control `zsh-ignores-globalrcs`); the controls script uses `mktemp -d` and cleans up; each control is RED only when its named assertion's message is in the output (the dedupe controls had hidden a syntax error in the mutation, found by this: now fixed). Not done: showing each fault passes with its assertion removed. 14 controls, all RED.
