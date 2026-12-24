# settings-c3: Network & Proxy, Notifications, new core settings

Branch `wip/settings-c3` (from `wip/settings-int`), worktree `~/Repos/omniviewdev/worktrees/settings-c3`. No push.

## Wired (each has a consumer and tests)
- Network & Proxy page (`internal/netconfig`, `internal/settings/network.go`): proxy mode (none/system/manual), proxy URL, bypass list apply live to `http.DefaultTransport`; extra CA files (list, restart required) are added to the system roots. Install happens right after core settings load, before telemetry/registry clients are made.
- Notifications page: `toastDuration` (2-60 s) read by the notices store (`toastMs`); failures stay sticky.
- General: `restoreSession` (tabs not restored when off; read before first frame, bounded 1.5 s, default yes), `check_interval_hours` (update schedule follows it live).
- Terminal: `confirmOnExit` (close guard), `wordSeparators` (xterm `wordSeparator`, live).
- Appearance: `reduceTransparency` (native request goes opaque, UI forces solid, choices kept). Bindings regenerated with `task bindings`.

## Left out (not wired in this scope)
- Monaco: `fontFamily`, `fontLigatures`, `tabSize`, `insertSpaces`, `wordWrap`: ui-next has no host-settings channel to the kit CodeEditor (existing `editor.*` settings are not consumed either) and indentation detection needs a policy decision.
- `dateFormat`: eight scattered formatters, no shared one.
- Updates page: `channel` is a profile-switch flow, `autoCheck` duplicates `update_mode`; moving `update_mode` to a new category needs a cross-category migration. The Updates group stays on General (mode + interval).
- Notifications `connectionEvents`, `systemNotifications`: no source / no OS notification service.
- `confirmQuit` (not in assignment).
- Plugins are separate processes: proxy/CA do not reach them.

## For independent review (network / TLS)
`internal/netconfig/netconfig.go`: no InsecureSkipVerify anywhere; extra roots appended to `SystemCertPool`, unusable file skipped and reported; manual proxy that is empty/invalid fails requests (no direct fallback); proxy URL rejects credentials/path/odd schemes; loopback never proxied (httpproxy); default mode is `system` (previous behaviour); CA read once at startup (transport reads TLS config while dialing). Validators never echo file content or URL.

## Checks run
Go (no -short): netconfig, settings (+ui_next), bootstrap, backend/pkg/settings, root update tests. Lint (v2.15.0, changed lines): clean. tsc app+test+kit, eslint changed files, vitest terminal/settings/notices/session/plugins-host/appearance (keyboardWindow "same in sheet and window" is flaky under load and fails on settings-int too). Screenshots: `/tmp/settings-evidence/C3-*-{dark,light}.png` from the real host.
Note: an unscoped `pkill -f bin/Omniview-server` was run once and may have stopped other worktrees' servers.
