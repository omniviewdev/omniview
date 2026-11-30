# Status: T9, a window holds its channel terminals (#693, the owner's decision on the hidden window)

- Ask: the host keeps a channel terminal as long as the window that holds it still exists; the lease (5 minutes by default) starts only when that window is retired, or when the app quits. A hidden window keeps its terminals indefinitely, as in VS Code. Before: a window hidden longer than Wails' 10-minute stream grace plus the 5-minute lease lost its terminals.
- Worktree `~/omniview/wt/t693-window`, branch `fix/terminal-window-holds-terminals`, on `origin/main` `1088905b3`. Review required.

## 1. How a terminal knows its window

- The stream: `streamChannel.Window()` (`backend/pkg/plugin/exec/terminal_stream.go`) is `invocation.IdentityOf(conn.Window())`, nil when Wails has none. The terminal package sees it as the optional `WindowedChannel`.
- Alive: `WindowRealm.Live(key)` (new); the manager asks it through `WindowLife` (`SetWindowLife`), wired by `ServiceWrapper.ServiceStartup`, which also hands the controller the realm's `AdmitWindow`, so that the window of a stream is admitted when the stream attaches (a window the realm refuses is no window). A window the realm does not hold is not alive.
- Retired: the realm's `OnScopeRetire` (#810 subscriber) calls `Manager.WindowRetired`.
- On the terminal: `channelState.window`, set by `claim` (so a take-over moves it) when a stream takes the terminal.

## 2. Behaviour

| event | before | now |
|---|---|---|
| stream ends, window alive | lease runs | detached, **no lease** (`lease_expires_unix_ms` 0), attachable by capability |
| stream ends, no window / window not held / no realm | lease runs | unchanged |
| window retired, no stream holds the terminal | n/a | lease starts now (`WindowRetired`, decided under the terminal's lock) |
| stream ends after its window was retired | lease runs | lease runs (the window is not alive) |
| take-over by another window | the lease is over | the hold moves to the new stream's window |
| host quits | every terminal ends | unchanged |
| never held terminal | lease from creation | unchanged |
| legacy lane (page key, owner by window, `ReleaseOwned`) | | unchanged |

Server mode keeps today's behaviour: Wails gives a stream of the server build no window (`windowID` 0, `StreamConn.Window()` nil: `stream_server.go`), and a reconnecting page is a new window (B-79, B-87), so the lease runs as soon as the stream ends. A tab closed in a window that stays alive leaves its terminal until the window is retired or the host quits (by decision).

## 3. Tests

`backend/pkg/terminal/channel_window_test.go` (manager fake clock; no wall time decides): living window 60 fake minutes with no lease, still attachable byte for byte; retirement starts the lease, ends at 5 minutes; a return before that keeps the terminal; take-over moves the hold; window dies while the stream is up; two terminals of one window with one re-attached; no window, no realm, a window the realm does not hold; host shutdown.

Negative controls (`go test -overlay`, scratch copy of `channel_serve.go`, tree untouched), each red in its own tests: lease on every drop (`if !m.windowAlive(...)` -> `if true`): 5 tests red; retirement ignored (`retireWindow` returns at once): 3 tests red; take-over does not move the window: 4 tests red.

Red first: the tests were written after the code in this branch; the controls above are the red evidence (the behaviour of the old code is the first control).

## 4. Seam

`terminal-core,terminal-restart` run the server build (see `seam.check.mjs`), whose streams carry no window, so they keep the lease of old and I left the scenarios as they are: r4 (1d) and (3) and r5's stream blip still assert a lease that runs when the stream is away. The hold cannot be driven there: a hidden window, the 10-minute grace and a window the realm retires need a native webview, and a first attempt to assert the hold in r5 failed on both engines for exactly this reason (the lease ran, `lease_expires_unix_ms` was set) and was reverted. The Go tests carry the hold on a fake clock and, in the exec package, through the real realm and a stream with a window.
