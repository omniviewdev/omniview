# Status: T8-launchenv (#698 item 10: the launch environment fails closed)

- Branch: `fix/launch-environment-fail-closed` on `origin/main` 520c64673. Worktree `~/omniview/wt/t698-launchenv`.
- Red `5674e710d` (tests; the fallback still in), green `5d2f1767d` (the fallback removed).

## Change

- `shellenv.LaunchEnvironment()` now returns `([]string, error)`. With nothing recorded it returns `ErrLaunchEnvironmentUnrecorded` and no environment; it never falls back to `os.Environ()`.
- Its one caller, `Manager.launch` (`backend/pkg/terminal/manager.go`; every terminal of the host, exec's included, starts through it), answers with the typed problem `omniview:terminal/launch-environment-unrecorded`, code `LAUNCH_ENVIRONMENT_UNRECORDED`, 500, and a sentence the page shows. Nothing starts and nothing is announced.
- The page words the code in `ui-next/shell/panel/terminal/state.ts` (`startWords`).
- No other caller of `LaunchEnvironment` exists (`grep`); no binding changed (the error is an `AppError` the bindings already carry).

## Tests

- `internal/shellenv`: unrecorded is the typed error, no environment (control: recorded answers).
- `backend/pkg/terminal/launch_failclosed_test.go`: a child process of the test binary with `WAILS_MCP_TOKEN=CANARY`, `WAILS_MCP_HOST`, `OMNIVIEW_PROCESS_BRIDGE_TOKEN_FILE` and `OMNIVIEW_PROCESS_BRIDGE_ENDPOINT` in its environment: recorded, a real `sh -c env` shell shows none of them (and not the variable added after launch); unrecorded, no shell starts and the problem is typed. Plus the typed problem in process.
- `main_launch_environment_test.go`: an AST pin that the first statement of `main` is `shellenv.RememberLaunchEnvironment()` and `main.go` has no `init`; five faulty sources turn it red.
- Test setup: terminal managers of tests use `liveEnvironment`; exec has a `TestMain` that records one with a throwaway HOME.

## Not done

The red test of the page words was not seen red separately. The `e2eapplication` adapter has an `init` (test tag, starts no shell) that the pin does not cover.
