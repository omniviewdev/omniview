# T8-bfcache: a page restored from the back-forward cache attaches the terminals it left (#698 item 20, epic #692)

**Status: for review (see the PR).** Branch `fix/terminal-bfcache-reattach` on `origin/main` 520c6467. Worktree `~/omniview/wt/t698-bfcache`.

## 1. The fault

`terminals.ts` leaves every terminal at `pagehide` (`sessions.leave()`: the feed sends the DETACH frame, `terminalChannel.ts:653`, and sends nothing after). A page the engine keeps in the back-forward cache is not loaded again when it comes back, so nothing attached its terminals again, and the host held them on a 5-minute lease (`channel.go:514-523`) until it ended them.

## 2. The change

- `TerminalSessions.resume()` (new): every host terminal whose feed the page left and whose status says it runs or starts gets a new feed from the window's `reattach` target (the one a take-back and a reload use: `attachLocalTerminal`), in the same session, so the tab, the pane and the place in the strip are the ones it left; the host replays the scrollback to the new feed. The old feed is let go of by the same path as a take-back (`replaceFeed`). A terminal that was over before the page went, a feed that was not left and one the registry let go of are not touched.
- `terminals.ts`: a `pageshow` listener, added with the `pagehide` one and removed with it; it calls `resume()` only when `event.persisted`.
- What the host says is the new feed's status, as after a reload: a terminal that vanished is answered `not-found` and shown as "not there any more" (nothing is created); one whose shell ended is shown as it ended with its last words; one that is not found is not made again.
- **Decision: a restored page attaches as a reload does.** An attach takes the terminal from whoever holds it. A third tab that took a terminal while this page was cached is told it was taken over, exactly as when a reload takes a terminal back; the page does not ask who holds it first (the W8 precondition, `expected_attachment`, is item 21 and is closed by the channel of #693). Say so if a restored page should ask first.

## 3. Tests (red first)

- `ui-next/shell/panel/terminal/terminals.test.ts`, "and comes back from the back-forward cache": seven tests, red on `origin/main` (commit `test(terminal): a page restored ... (red)`), then green with the change. Each re-attached feed once; `persisted: false` does nothing; a second `pageshow` does not attach again; only what was left is attached; a terminal gone on the host is reported (the session shows the status of the feed the attach gave) and `localShellTarget` is never asked; the listener is removed at stop. A synthetic `PageTransitionEvent('pageshow', { persisted })` after `pagehide`.
- Written so that each fault trips ONE test: the tests that follow from the first (second `pageshow`, only-what-was-left, gone, stop) pass when nothing is attached, so the positive claim lives in one test.

## 4. The probe: what the engines actually did

`PART=reattach-g` (`terminal-reattach-g-probe.mjs`, sections in `terminal-reattach-followups.mjs`, host `terminal-host.mjs`), WebKit and Chromium at 1440x900 and 1280x800: 24 assertions pass.

| Section | Assertion | What it does |
|---|---|---|
| `reattach-bfcache-real` | `reattach.bfcache-real` | The engine's own Back: `page.goto('about:blank')` then `page.goBack()`, with `pagehide`/`pageshow` recorded in the page. Each of two terminals is attached once, in its tab, the screen replayed, input working. |
| `reattach-bfcache` | `reattach.bfcache` | `pagehide` then `pageshow` with `persisted: true`, dispatched through the page: two detaches, then one `ready` attach for each terminal, no terminal made, the same tabs, the replay on screen, `again` typed reaches the shell. |
| `reattach-bfcache-fresh` | `reattach.bfcache-fresh` | `pageshow` with `persisted: false` after a `pagehide`: no attach. |
| `reattach-bfcache-once` | `reattach.bfcache-once` | A second `pageshow` with `persisted: true`: no attach. |
| `reattach-bfcache-gone` | `reattach.bfcache-gone`, `reattach.bfcache-ended` | One terminal vanishes and the other's shell ends (`exit 7`) while the page is away: one `not-found` answer, the lane says "The terminal is not there any more", none made; the other says "Exited with code 7" with its last words. |

**What the engines did.** Playwright's WebKit and Chromium did NOT restore the page from the back-forward cache: after `goto('about:blank')` and `goBack()` the page loaded again in both (the page's own `pagehide`/`pageshow` recorder was gone: `events seen: null`), so `persisted` was never true and the reload path attached the terminals. [INFERENCE] Playwright's Chromium turns the cache off by default and its WebKit build did not keep the page either; no flag was tried. So the bfcache path itself is proved by dispatching the real event sequence (`PageTransitionEvent('pagehide', {persisted:true})`, then `PageTransitionEvent('pageshow', {persisted})`) through the page, against the real page, real emulator and the probe's host. `reattach.bfcache-real` is the engine's own sequence: it passes in either outcome and its note says which one happened. A native WKWebView or a headed Chrome with the cache on was not run.

## 5. Controls

`ui-next/shell/probes/terminal-bfcache-controls.sh`, run whole (exit 0, "every control was seen"). Each fault trips its named assertion only, and passes undetected with that assertion removed.

| Control | Kind | Assertion |
|---|---|---|
| the page never listens for `pageshow` | source (line deleted) | test "attaches each terminal it left, once" |
| the page does not look at `persisted` | source (`if (true)`) | test "does nothing when the page was not restored from the cache" |
| the page attaches a terminal that was over | source | test "attaches only what it left" |
| the page never stops listening for `pageshow` | source | test "listens from the moment the window attaches until it stops" |
| `bfcache-no-listener` | probe: the window never delivers `pageshow` | `reattach.bfcache` |
| `bfcache-persisted-ignored` | probe: `persisted` is always true | `reattach.bfcache-fresh` |
| `bfcache-gone-transient` | probe: the host answers a gone terminal with a plain close | `reattach.bfcache-gone` |
| `bfcache-ended-code-lost` | probe: the shell's end lost its code | `reattach.bfcache-ended` |

"Assertion removed" for a source control is the named test left out with a negative `-t` pattern; for a probe control it is `ASSERTION_OFF`. Two first attempts were WRONG and fixed: a capturing listener that did not stop the page's `pageshow` listener in Chromium (replaced by a `dispatchEvent` that drops it), and an ended-terminal fault the host's `end()` bypassed (the probe now ends the shell with `exit 7`).

## 6. Verification

Load average 5 to 18 during the runs (`uptime`).

| Check | Result |
|---|---|
| `tsc` app, test, kit | pass |
| `pnpm lint` | 0 errors, 8 warnings (the baseline) |
| `vitest run ui-next/shell/panel/terminal` | 53 files, 2620 tests pass |
| `node scripts/ci/probe-shards.mjs check` | ok (110 units, 60 control units, 492 controls) |
| `terminal-reattach-g-probe.mjs`, both engines, both viewports | PASS (24 assertions) |
| `terminal-bfcache-controls.sh` | every control was seen |
| seam `terminal-core,terminal-find` (the given command) | PASS in webkit and chromium (terminal 38, programs 34 to 39, reattach 100 to 111, find 50 s) |
| stable `pnpm run build` | built |
| `node --test scripts/ui-flavour.test.mjs` | 7 of 7 pass |

Not verified: a real back-forward cache restore (see section 4); WebKit on macOS in a native window; the nightly runner's seconds for the two new units (100 s each are the laptop's measures times 1.3 and one guess for the controls unit).

## Dev tools

- `ui-next/shell/probes/terminal-reattach-g-probe.mjs`: `PART=reattach-g`.
- `ui-next/shell/probes/terminal-bfcache-controls.sh`: the controls of this change, whole.
- Fixture build: `OMNIVIEW_UI=next node ui-next/shell/probes/terminal-build.mjs <dir>` (and `development`), reused with `FIXTURE_DIST`/`FIXTURE_DIST_DEV`.

## Backend catalog

None. The host's lease (`channel.go:514-523`) is unchanged; the page now comes back inside it.
