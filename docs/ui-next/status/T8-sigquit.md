# T8-sigquit: the host no longer swallows SIGQUIT (#698 item 4, B-90, epic #692)

Worktree `~/omniview/wt/t698-sigquit`, branch `fix/host-sigquit-dumps`, from `origin/main` `529e3470a`.

## Goal

`forwardSignals` registered SIGQUIT with `signal.Notify`, so a hung host could not be made to dump its goroutines (`docs/ui-next/status/INV2/sigquit.mjs.txt`). Remove it, so Go's default (goroutine dump, exit status 2) applies. Ctrl+\ must still reach the program in front, through the pty.

## What changed

- `backend/pkg/terminal/manager.go`: `signal.Notify(ch, SIGTERM, SIGINT)`; the comment says why.
- `backend/pkg/terminal/sigquit_test.go` (new): `TestControlBackslashTypedIntoATerminalReachesTheForegroundProgramAsSigquit` (a real `sh` terminal, a bash program with `trap QUIT`, the byte 0x1c written through `Manager.Write`; the program records one QUIT); `TestAHostSentSigquitWritesAGoroutineDumpAndExits` (the test binary re-executed as a host that runs the manager and a terminal; SIGQUIT gives exit status 2 and "SIGQUIT: quit" plus the goroutine dump on stderr); `TestAHostSentSigtermOrSigintStillForwardsThemToTheShells`.
  The host test sends SIGTERM first and waits until the shell records it: that proves the manager has registered its signals, so SIGQUIT is never sent before the manager could have asked for it (a first version raced and "passed" on a host that had not registered yet).
- Docs: B-90 rows in `backend-catalog-terminal.md` closed, README row removed.

## Review round

ReviewSigquit: FIX FIRST, fixed: leaked sleeps (trap kills the job; Cleanup by recorded pids), a planted SIGQUIT fails at once (SIGINT is the registration probe), SIGINT test added. See `/tmp/pr-sigquit.md`.

## Limits

The re-exec host is the terminal manager only, not the full app: nothing else in the repo registers SIGQUIT (`grep` of `signal.Notify`/`SIGQUIT` over non-test Go: only `manager.go`), but the full host binary with `OMNIVIEW_PPROF_PORT` unset was not run (`INV2/sigquit.mjs.txt` needs a plugin archive and kubeconfig).

## Not verified

macOS and Windows; the full host binary under `sigquit.mjs`. On macOS run: `go test -race -count=3 -run 'TestControlBackslash|TestAHost' ./backend/pkg/terminal/` (the bash program needs bash 3.2's trap on QUIT: check it) and `sigquit.mjs`.

## Dev tools

`docs/ui-next/status/T8-sigquit/mutations.sh.txt`: three controls (SIGQUIT registered, SIGTERM not forwarded, the keystroke dropped by the host's pty write). Lint: golangci-lint v2.15.0 built with Go 1.27 (`~/go/bin-go127`).

## Backend catalog

B-90 closed.
