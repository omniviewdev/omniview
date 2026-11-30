# LH3b · the `rename` verb

Row LH3b of `~/Notes/omniview/landing-held-plan.md` (§3 LH3, §4.4). A custom page names a connection of its own plugin, and every window says the name with no reload. Host only: no Go change (LH3a has the bound `RenameConnection`), no host dialog, no plugin word.

Worktree `~/Repos/omniviewdev/worktrees/lh3b-rename-verb`, branch `landing/lh3b-rename-verb`, cut from `origin/main` `39dc305ad` (LH3a). **State: PARTIAL.** The product and its unit tests are committed and verified (below). **The real-host exit (the seam phase, its controls in both engines) was not built or run, the showcase pictures were not taken, and the full gates were not all run**: the run reached its request budget at a committed step. "What remains" says exactly what is left.

## What is built (commit `30245c2c7`)

- **Contract** (`ui-next/plugins/contract/v1.ts`): `ConnectionsHostV1.rename?(key, name): Promise<ConnectionVerbResultV1>`, with its paragraph at the head of the file and `ui-next/plugins/README.md` rule 21. Same result shape as the other verbs (`{ ok: true }`, or `{ ok: false, reason }`, never a rejection).
- **Binding** (`connections/api.ts`, `packages/omniviewdev-runtime/src/resource/v2/client.ts`): `ConnectionsApi.rename` calls `RenameConnection`. The runtime's hand-written client had no such export (the generated binding had), so it gained one line.
- **The verb** (`connections/verbs.ts`): holds nothing and asks nothing. It sends the name as typed (an empty text too: the host's way to give the source's name back), and answers the host's refusal as the verb's `reason`, which is the `detail` of the host's envelope (`verbFailure`: "A connection name is 120 characters at most.", "<plugin> is restarting; try again in a moment.", the save-failed sentence). It never goes through `classOf`, so a 503 is not read as "Not responding" (LH3a hand-off 4). On success it calls the new `store.changed()`: a read that began **after** the rename (a read already in flight is not shared), so the page that asked finds its own view saying the name.
- **The handle** (`connectionsHost.ts`): `rename: (key, name) => verbs.rename(plugin, key, name)`, the handle's own plugin, as every verb. A window with no connection data answers `This window has no connections.`
- **Names in every tab** (`connectionName.ts`, `contributions.ts`): `ConnectionNames` follows the host's list (`follow`, `listed`, `onListed`). `describe` says **the list's name over the page's lane and over the learned or persisted one**; those stay the fallback until the list has the connection and again after it drops it (the list's name is learned too, so the fallback is the last name the tab said). A rename, or the first read, tells the tab model (`contributions.subscribe`), which describes every tab again: open, background, restored. The session then saves the refreshed faces. `PluginHost` follows the list in an effect beside the store's `attach`.
- **Lane and palette**: `laneFor(lane, pick, named)` says the list's name in the face that says the connection (a lane drawn before a rename, or by a page that was not drawn again, never says the old name beside a tab that says the new one). The palette's page, tab and chip rows read the list first (`connectionNameOf(frames, names, route)`); its connection rows already read the store and followed it while open (unit test added).
- **Fixture** (`fixture/src/landing-pages.tsx`): the connections fixture's landing: a card's `Rename…` (only when the host has `rename`) opens a plain text field (`New name`, no length clamp, so the host's rules are what answer), `Rename` sends it, the page says `rename: done.` or `rename: <the host's sentence>` in its notice, `Cancel` closes it.

## Window-side caches of a connection's name (what I found and did)

| Where | Was | Now |
|---|---|---|
| `ConnectionNames` (learned: a page's lane, a saved tab's face) | the only source for a tab that was not drawn (background, restored); never refreshed by a rename | the list wins; the learned name is the fallback. `describe` also learns what the list says |
| Tab faces in the tab model (scope label, facets, path crumb) | made from the lane or the learned name; no refresh on a rename | described again on every change of a name in the list (`names.onListed` in `contributions.subscribe`) |
| Saved session faces (`windows.json`, `readTab` → `restoreFace`) | persisted the name at save time and **learned it back**, so a restored tab kept the old name | still learned (fallback before the list arrives), then replaced by the list's; the refreshed faces are saved again |
| `frames` (the lane each page published) | read first by `describe` and by the palette; stale for a page that was not drawn again | `describe`, `laneFor` and the palette's `connectionNameOf` read the list first |
| Palette connection rows | store, live | unchanged; unit test added (same row key, new title, while open) |
| Palette page, tab and chip rows | lane first | list first |
| Home rows, picker options, `mountedScope`, `portNames` (list first), `resolverOf` (Problems, Operations), `ConnectionFace` (custom page), `sidebarMount` | store, live | unchanged |
| `recents` | keys only | unchanged |
| A Detail or Overview page's **own heading**, and a list page's path crumbs | the plugin's lane and the plugin's own crumbs | **unchanged on purpose**: a page that draws its own heading says what its lane says (the plugin takes the name from `useConnections`, which now says the person's). A first attempt that made the host's list win there broke `PluginHost.detailOutlets.test.tsx`, whose lane and list disagree by design, and was reverted |
| Toast text and notification history, a Logs or Terminal session's `scope` text | text written at the time | unchanged: history, and plugin text |

The profile editor: it exists only in the old UI (`ui/`, frozen). `ui-next/` and `packages/kit/src` have no profile call (grep for `ConnectionProfile`), so there is no Name field to relabel here. LH3a hand-off 1 stands for the old editor and for the plugin's own identity sheet (LK14).

## Tests (written first, run red against the baseline: 17 failed for the missing members; then green)

- `connections/verbs.test.ts`: the verb asks the host with the plugin, the key and the name as typed, reads the list again and the view says it (an empty name too); a read in flight is not shared and the older answer takes nothing back; the three refusal sentences reach the page, and the fallback when the host's line is not one to show.
- `connectionsHost.test.ts` (the handle binds the plugin id; a window with no connection data refuses), `connectionName.test.ts` (listed, follow, onListed, laneFor), `contributions.test.ts` (**live name beats persisted**, fallback after the list drops it; the tab model is told), `palette.test.ts` (connection row, page, tab and chip rows), `PluginHost.names.test.tsx` (a restored window and a rename while open: the tabs on screen, in the background and never drawn, the scope lane, the status bar), `fixture/src/landing.test.tsx` (the Rename control).
- **17 mutants in a scratch copy, all killed** (driver `/tmp/lh3b/mutate.py`, not committed): the verb trims the name, answers from a shared in-flight read (also `store.changed` without its version bump), hides the host's sentence, ignores a failure; the handle binds another plugin or drops the name; `describe` ignores the list, does not learn its name, or the contributions do not hear a rename; names tell for a state-only change, or `listed` says nothing; `laneFor` keeps the page's text; the palette ignores the list; the host does not follow the list, or gives the lane no list name; the landing sends no name.

## Gates run (macOS arm64, `GOWORK=off GOTOOLCHAIN=local` not needed: no Go changed)

`pnpm test ui-next` (395 files, 10,903 tests, all pass); `tsc -p tsconfig.app.json` and `tsc -p tsconfig.test.json` clean; `eslint ui-next packages/omniviewdev-runtime/src/resource/v2/client.ts` clean; `pnpm lint:ui-policy`, `pnpm lint:css` clean; `pnpm --filter @omniviewdev/kit run verify` passes; `task packages` (shim and `dist/.gitkeep` restored).

## What remains (not done; the next agent starts here)

1. **The real-host exit.** A new seam phase `rename` over `writeConnectionsPlugin(plugins, binary, { landing: true })` (the landing variant is the connections fixture's custom page; no existing phase writes it). Steps: open the plugin (its landing lists `north` and `south`), open `north` (a tab `Overview, north`, chip `Connection: north`), open Home and the palette; `Rename…` on the `north` card, field `New name`, `Rename` → the card, Home's row (`[data-home-part="connection"]`), the tab (`Overview, North prod`), the chip, the footer crumbs and the palette row (`[data-palette-row$="|fixture-f-conn:north-57a082bd74"]`) say `North prod`; stop the host and start it again over the same state root (`startHost(dir, port, built)`, as `checkSession` does) and they still do; an empty name restores `north`; a bidi control (`\u202E`) and a 121-character name show the host's sentence and change nothing; the source's own change (write the fixture's `connections` file with another description and data, then `callBound(base, RESOURCE_SERVICE, 'LoadConnections', CONNECTIONS_ID)`) keeps the name. Controls: the list, the tab title, the palette, restart, reset, refusal, each after EX11's rules (the fault planted outside the removable assertion, what the perturbation found is put back, the exact text is pinned, the assertion passes just before, fails with its words under the fault and passes after the undo), in both engines, run serially. Wiring for a new phase: `PHASE_IDS`, `RENAME_GROUP`, `RENAME_CONTROLS` and its checks (`SEAM_CONTROL`, `SEAM_REMOVE`, the named-once table, `SEAM_LIST`, the dispatch, the `phases` map) in `seam.check.mjs`; `scripts/ci/seam-shards.mjs` (`KNOWN_TABLES`, `groups`) and its test; `scripts/ci/seam-units.mjs` (a phase unit and a controls unit); a `RUNTIME_ALLOW` entry for the refused `RenameConnection` (422 or 503, only that method, only in this phase). The refusal arrives as `INVALID_REQUEST` or `UNAVAILABLE`: read the real status and body first.
2. **Showcase pictures** (`~/Notes/omniview/landing-shots/<YYYY-MM-DD>_LH3b_<what-it-shows>-<engine>.png`, 1440x900, both engines): the landing with the field open, the renamed card, Home, a tab and the palette. None taken.
3. **Gates not run**: root `pnpm lint` (only `eslint ui-next` and the client file ran), root `pnpm test` on a cold cache (only `pnpm test ui-next`), `node --test scripts/react-compiler.test.mjs`, `node scripts/ci/seam-shards.mjs check` and the CI script tests (nothing in them changed yet), `OMNIVIEW_UI=next task build:server` after the last edit, the seam phases and their controls.
4. Not verified anywhere: a real host, either engine, the native window.

## Hand-offs

- LK14 (the plugin's name field) calls `context.connections.rename?.(key, name)` and shows `reason` as it is; the field must not clamp the length or filter characters, the host's sentence is the answer.
- A plugin whose own heading or path crumbs are built from its backend's data (not `useConnections`) says the source's name there; the host's tab, lane, palette and Home say the person's.

## Dev tools

`/tmp/lh3b/mutate.py` (a scratch copy of the tree at `/tmp/lh3b/mut`: one change, the targeted tests, restore), `/tmp/lh3b/baseline-connections-webkit.log` (the `connections` phase on the unchanged host: passes, 30 s in WebKit). None is committed.

## Log

- 2026-11-30 plan, `AGENTS.md`, LH3a note read; worktree cut from `origin/main` `39dc305ad`; `pnpm install`, `task packages`, `OMNIVIEW_UI=next task build:server`; the `connections` phase passes on the baseline in WebKit.
- 2026-11-30 tests first (verb, handle, names, tab titles, palette, host, fixture): 17 failed for the right reasons. Product: verb, binding, handle, `store.changed`, `ConnectionNames` list, `describe`, lane, palette, host effect, the fixture's Rename.
- 2026-11-30 a first version let the list win in the Detail and Overview headings: one existing test failed (its lane and list disagree by design); reverted. The runtime client lacked `RenameConnection`: one line. Lint fixes. Green; 17 of 17 mutants killed.
- 2026-11-30 committed `30245c2c7`. The run stopped at its budget: the seam phase, the pictures and the remaining gates are listed above.
