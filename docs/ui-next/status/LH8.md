# LH8 · a plugin-scope page says what its tab is about, and a connection says whether its name was given by the person

Two gaps the Kubernetes landing found (LK14, LK17). Host only. Worktree `~/Repos/omniviewdev/worktrees/lh8-page-face`, branch `landing/lh8-page-face`, cut from `origin/main` `f56bba19d`. Not pushed. Commits: `a8043063c2` (B: Go, bindings, contract, store, handle), `ad6bcf4533` (A: `subject`, admission, `describe`), `c18879392c` (fixture and the two seam controls), `885db80d71` (a test made sharper, lint), and this note.

## A. Two tabs of one plugin-scope page can read differently

**Found.** A custom Body publishes nothing to the host: the faces in `frames` come from a list page's or a detail page's hook, and from `ConnectionFace`, which the HOST mounts for a page of scope `connection`. So there was no published path or crumb to reuse for a page of scope `plugin`; a page-published text would be a new verb, and it would also need a bridge for restore (a restored tab that was never drawn has no frame, so the plugin's description would drop the saved text).

**Built (no verb, no page code).** `CustomPageV1.subject?: string` names the route parameter that holds the key of one connection of THIS plugin the page is about (`{ scope: 'plugin', subject: 'id' }`, opened with `openPage({ page, params: { id: key } })`). `describe` says that connection by the NAME the host's live list gives it (`names.named`, the layer a page of a connection already uses) in the path (`Plugin › name › title`) and in `facets`, so the tab model's own rules do the rest: the qualifier of tabs that read alike (accessible name `Connection settings, north`), the palette's tab row context, the window title, the saved face. No scope is made for it (a page read in no connection claims no connection).

- **Live.** `names.onListed` already tells the tab model on every rename, so tabs follow with no reload and no call of the page.
- **Restore.** While the host does not hold the connection (list not read yet, or it does not list it) the description is `provisional`: a stand-in that a tab with a face never takes over (`Description.provisional`, whose doc says so now), so a restored tab shows its saved text until the list has the connection, and a tab moved to another route takes the unqualified stand-in, never the old name (`tabs.replace`, a test).
- **Bounded and clean.** Only the host's own name is said (`nameText`: trimmed, at most 200 characters; the tab model trims and keeps four facets); the key, which is page data, is drawn nowhere. Admission refuses a `subject` that is not a non-empty string. A page of scope `connection` ignores `subject`.
- **Not handed to others.** The name is read for the route's own plugin only (`names.named(route.plugin, key)`: a key another plugin lists says nothing), and it goes to the tab model, which is the window's. It reaches no other plugin, no contributor (their `about` is the page's own title), no console and no log.
- **Not covered.** A page about something that is not a connection (a topic) has no way to qualify its tab; there is no consumer, and a verb for it can be added on the same `Description` when one appears. The plugin adopts with one line (`subject: CONNECTION_PARAM` in its `connectionPage`).

## B. `ConnectionV1.sourceName`

`ConnectionState.sourceName` (Go, `json:"sourceName,omitempty"`) → `StateRecord` → `HostConnection.sourceName` (cut as a name is) → `ConnectionV1.sourceName?`. It is the source's own name, present only while the name shown differs from it (`GetAllConnectionStates` compares the displayed copy with the source's list, index for index: no new read, no new lock, one comparison); absent for a connection nobody named, and after `RenameConnection(id, '')`. It follows the source (it is the one the source says now). A name a person typed that equals the source's says none (nothing to give back that a person could see; a pin of that kind still holds in the host).

**Where it goes.** The window's store reads it through `GetAllConnectionStates` and the plugin's OWN handle (`context.connections`, cut to one plugin) gives it to that plugin's pages and sidebar hook; a test pins that another plugin's handle holds none.

**Where it does not go (decided).** `ListConnections`, `ListAllConnections`, `LoadConnections`, `GetConnection`, the two events (`<plugin>/connection/sync`, `connection/status`) and the results of start, stop and check are the SDK's `types.Connection`, which has no field for it: they say the person's name alone (a test marshals every one and finds the source's name in none). **MCP: none.** The relay says the person's name wherever a person or their AI client reads a name (LH3a), reads only the IDs and readiness from `GetAllConnectionStates`, and a test makes the fake state carry `sourceName` and asserts the relay's listing never says it. Contributor facts, the console and the logs have none (nothing in the host builds them from `HostConnection`; the plugin's own privacy test covers what it passes on). A plugin's own `useConnections()` still has the display name only.

## Numbers

Product against `origin/main`: **44 lines added** (Go 11, TypeScript 32, README 1), 10 changed; 20 of the 44 are comments or contract paragraphs; the limit was 200. Tests **+163 lines**, trimmed from 333 to one test per behaviour (still 3.7 times the product: the product is small, and each guard is held by a mutant). The fixture's own unit test of the placeholder and Reset was dropped; the seam holds both on the real host. Fixture and seam +131 (not product).

## Verification (macOS arm64, `GOWORK=off`, load average 5 to 11; the seam from a clean environment)

Red first: the Go test failed on the declared field, the three TS test files failed for the missing members (store, handle; contributions, admission and the restored window).

- **Real host, server mode, Chromium and WebKit.** `OMNIVIEW_UI=next task build:server` after the last product edit. Phase `rename` passes in both (8.5 s, 9.1 s), and `connections`, `problems-operations` and `extensions`, which share the fixture, pass (28.9/46.1/21.0 s and 30.6/45.9/22.0 s). The fixture's landing shows the source's name as the rename field's placeholder and `Reset to original name` only for a renamed connection, and a card's `Settings` opens a plugin-scope page (`subject: 'id'`) in a new tab, twice with different keys. Controls (`rename-source-name`, `rename-settings-tabs`), each alone, both engines: detected with their own words; with `SEAM_REMOVE=<name>`: `NOT DETECTED ... with its assertion removed, as it must be`; `SEAM_CONTROL=rename`: all nine detected, exit 0. The fault of each is a `marking` of the element (the placeholder; the stale name in the tab's accessible name), outside the assertion, undone to the found value; the waits before them name no text. The phase also holds, as plain steps: two tabs of the page differ before the rename, and after a reload the restored tabs say the name.
- **Mutants (8 of 8 killed):** the handle drops `sourceName`; `reuse` ignores it; the store does not cut it; the subject read in another plugin's list; no stand-in; a page of a connection reads its subject (the test was made sharper for it); Go: every connection says a source name; the source name is the displayed name.
- **Gates, once, after the last edit:** root `pnpm lint` 0 errors, the 8 baseline warnings; `tsc -p tsconfig.app.json` and `tsconfig.test.json` exit 0; `pnpm lint:ui-policy && pnpm lint:css` exit 0; kit `verify` exit 0 (nothing of the kit changed, no report to refresh); root `pnpm test` (cold cache, `env -u CI`) 544 files and 1 skipped, 12,704 tests and 3 skipped; `node --test scripts/react-compiler.test.mjs` exit 0; `node scripts/ci/seam-shards.mjs check` ok (34 phases, 360 controls, 31 units) and `node --test scripts/ci/` exit 0; Go `gofmt`, `go build .`, `go vet`, `GOOS=windows go vet` and `go test -race` of `backend/pkg/plugin/resource/...` (74 s) and `internal/mcprelay/...`; changed-lines `golangci-lint` v2.15.0 (recipe `N24-L2.md`): 0 issues. `task packages` ran at the start and the shim and `dist/.gitkeep` were restored; bindings regenerated with `task bindings` (one model changed).
- **Showcase** (`~/Notes/omniview/landing-shots/`, 1440 x 900, both engines): `2026-12-01_LH8_two-tabs-of-one-page-differ-<engine>.png` (two `Connection settings` tabs told apart by `south` and the person's `North prod`, and the status path) and `2026-12-01_LH8_rename-field-with-source-name-<engine>.png` (the empty field showing `north` as its placeholder, with `Reset to original name`).
- **After the trim** (tests 333 to 163 lines): the 8 mutants re-run against the trimmed tests, all 8 killed again, each by the test of its behaviour: the handle drops it (`connectionsHost.test`); `reuse` ignores it, and the store does not cut it (`store.test`); a list of another plugin read, and no stand-in (`contributions.test`; the stand-in also by the restored window in `PluginHost.names.test`); a page of a connection reads its `subject` (`contributions.test`); every connection says a source name, and the source name is the displayed name (the Go test). The tests of the changed files (350 in 6 files), both `tsc` projects, `go test` of the two packages and `seam-shards check` were run again after the trim.

## Not verified

- **Open item: the seam's first step with the default macOS `TMPDIR`.** With the long default `TMPDIR` (`/var/folders/.../T/`), `ENGINES=chromium SEAM_PHASES=rename node ui-next/plugins/e2e/seam.check.mjs` failed twice at its first step, before any step of this slice (the plugin never appeared on Home):

  ```
  locator.click: Timeout 30000ms exceeded.
  Call log:
    - waiting for getByRole('region', { name: 'Plugins you can open' }).getByRole('button', { name: 'Seam Connections', exact: true })
      at checkRename (ui-next/plugins/e2e/seam.check.mjs:16642:133)
  ```

  With `TMPDIR=/tmp/<short>` every run passed (the phase, the three phases that share the fixture, the controls). Probably the length of the unix socket path the plugin process listens on (macOS limits it to about 104 bytes, and the temporary directories nest); not proven. Until it is, run the seam with a short `TMPDIR`.

The native window (Wails, WKWebView); Windows; CI (the seam runs at night); the `seconds` of the two `rename` units (laptop: 8.5 and 9.1 s of phase, estimate 12 kept); the old UI's use of `GetAllConnectionStates` (one optional field more); the plugin's adoption (its `subject` line and the identity sheet's placeholder and Reset).

## Backend catalog

TANGENTIAL, SDK `types.Connection`: it has no place for host-owned data, so `sourceName` rides on the host's `ConnectionState`; the lists a plugin's own code reads (`useConnections`) cannot carry it without an SDK field.

## Dev tools

Scratch, not committed: `/tmp/lh8-ctl/*.log` (the control runs), `/tmp/lh8-shots` (the seam's `SEAM_SHOTS` output), the mutants were made with the edit tool and undone with `git checkout` of the committed file.
