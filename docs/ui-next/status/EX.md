# EX · Extension points: remove consent, then finish the system

Resume file for the track (AGENTS rule 12). One status file per stage may sit beside it (`EX1.md` and so on); this one holds the goal, the order and one dated line per stage.

## Goal

Host #805 (ed2f5b68c) put UI extension points on `main`, unreleased. It asks a per-binding profile consent, pins packages and contracts, and admits only plugins installed from the signed registry. The owner ruled on 2026-11-29 (A28, `decisions.md`):

> "This should not have friction for users. Do not require them to approve extension point contributions. The permission should happen at install/update time, and using bad extensions is on them for now. There shouldn't be signing or per-point approval. In dev mode especially there should be no friction."

The track removes consent and pins, makes every installed, enabled, running, non-builtin plugin a source whatever its origin, fences by generation, then adds debugging, menus, commands, a contribution's access to its own backend (A29) and owner adoption. The owner's declaration stays the control. Plugin install integrity (the registry signature check, the extracted-archive digest check) stays.

- Worktree for this file: `~/Repos/omniviewdev/worktrees/ex0-decisions`, branch `ext/ex0-decisions` from `origin/main` 2d3f05030.
- Rule 9 has the A28 exception (`AGENTS.md`). The tracker row is KL-rest.

## Order

```
EX0 (docs) ─────────┐
EX1 consent out ────┴─> EX2 any origin ─> EX3 fixture pair + seam phase ─┬─> Lane A: EX4 diagnostics ─> EX5a settings ─> EX5b Extensions page
                                                                          │                └────────────────────────────> EX9 own backend
                                                                          ├─> Lane B: EX6 list facts/conditions ─┐
                                                                          └─> Lane C: EX7a header menus ─> EX7b rows/custom ─┴─> EX8 commands
EX10 publish kit: any time.   EX11 docs: last.   K1 after EX3.   K2a/K2b after EX6 + EX7b (K2 commands optional, after EX8).
```

| Stage | Title | Size | Rule 36 |
|---|---|---|---|
| EX0 | Record A28/A29; make status true | S | |
| EX1 | Remove consent | L | yes |
| EX2 | Every installed plugin is a source; generation-only fencing | L | yes |
| EX3 | Conformance fixture pair + seam phase (test-only) | M | |
| EX4 | Attribution, refusal sentences, timings, Problems | M | |
| EX5a | Recovery switches in host settings | S | |
| EX5b | Extensions page, slot overlay, Plugins-page listing | M | |
| EX6 | List facts; conditions on every binding | M | |
| EX7a | Header menus (detail/overview); overview outlets; one menu helper | M | |
| EX7b | List-row and custom-page menus | M | |
| EX8 | `command` action | M | |
| EX9 | Contribution reaches its own backend | S | yes |
| EX10 | Publish the kit beside runtime/vite-plugin | S | |
| EX11 | Docs consolidation (last) | M | |

## Log

- 2026-11-29 EX0: A28 and A29 recorded in `decisions.md`; the A28 exception added to AGENTS rule 9; `KL-rest.md`, the three `slices/extension-*-v1.md`/`-scenarios.md` status lines and the TRACKER KL-rest row now say extension points v1 are on main, unreleased, still enforcing consent and the signed-registry requirement until EX1 and EX2. Docs only; no code changed. Next: EX1.
- 2026-11-29 EX1: consent removed. `backend/extensionpolicy`, its Wails service, event, bindings and audit entries are gone; the authority joins every compatible installed edge with no grant, continuity or policy read; the consent and policy sections of the runtime and API documents are deleted. Pins, contract fingerprints and the receipt-based admission stay for EX2. Checks, differences from the plan and what was not run: `status/EX1.md`. Next: EX2.
- 2026-11-29 EX2: every installed plugin is a source. The install receipt, the archive observer, the Go JS parser, the second and third manifest decoders, the read fingerprints and the pinned page route are deleted; the host issues a generation on every load and the renderer and the native broker fence by it (`ownerPin`/`contributorPin` are gone from the broker binding, `ReadExtensionAsset`, the authority and every surface that compared them); registry and local-archive installs publish alike, and so does the development workspace's archive runtime (`--plugin-runtime archive`); a plugin the workspace links to its source tree (the default runtime) publishes no source until EX2b serves one from its dev server. The registry signature and the extracted-archive digest check are untouched. What prevents a stale answer, stale code, a foreign asset and a half-rebuilt view, with a test for each, the independent review's findings and the differences from the plan: `status/EX2.md`. Next: EX3 (EX2b before any claim that dev mode has no friction).
- 2026-11-29 EX3: the conformance pair and its seam phase. `fixture-x-owner` (five points over a list and a detail page, the connections fixture's process for its connection) and `fixture-y-peer` (route-less, one offer of each kind, a view that throws, an offer whose protocol the owner's next minor changed) are built by the real packager from the sources the packager's own test builds (`packages/omniviewdev-vite-plugin/scripts/fixtures/extension-pair.ts`); scenario x of the seam installs the contributor from a LOCAL archive into the real host and holds that its contributions are drawn at the owner's points with no grant, pin or signature, fenced by generation across an update, a reload and an uninstall, and gone with either side, in Chromium and WebKit, with 15 controls. The phase fails against the host of `e83183caf`, before EX2 (the host publishes no source for a local archive). Differences from the plan, the controls and what was not verified: `status/EX3.md`. Next: EX4 and lanes B and C, K1 after EX3.
- 2026-11-29 EX7a: header menus on detail and overview pages. An owner places a menu point in a page header (`DetailView.headerMenuOutlet`, which replaces `DetailTabContent.menuOutlet`); the kit's `PageHeader` takes one optional, append-only `extendMenu: { present, items }`: the contributed items follow the owner's own behind a separator, named by their contributor, from one lease per opening, and the ⋯ is drawn for them alone when the owner has no item of its own. `extensionMenu.ts` is the one composition: the terminal menu is rebuilt on it and the Overview's separate "⋯ <point>" button is gone; overview pages get the owner's section outlets. The `extensions` seam phase passes in both engines with all 18 controls detected. The plugin stage must re-vendor and move `menuOutlet` to `view.headerMenuOutlet`. Details, differences and open items: `status/EX7a.md`.
- 2026-11-29 EX7b: list-row and custom-page menus. A list page's definition gives each row a menu point and its facts (`rowOutlet`, with the page's own items in `rowMenu`) and its view a header point (`headerMenuOutlet`); the page registers ONE menu for the table and the host makes a row's items when its menu opens, from the row in memory, after the page's own behind a separator; a custom page, the landing included, asks `context.extensions.menu(outlet, scopeKey, own)` inside the `useMenu` it registers itself, for a header, a card or a row. One helper (`contributedMenu`) and one set of rules (order, three of one contributor, twelve in all, destinations, facts placed again while a menu is open, ended with the contributor, the page or its connection); a view opens from a menu only where the page has the plugin's sidebar (a page read in a connection), and a landing is offered information alone. The `extensions` seam phase passes in both engines with all 30 controls detected. The plugin stage must re-vendor. Details, differences, the review round and open items (a row's contributed tab is designed, not built): `status/EX7b.md`.
- 2026-11-29 EX9: a contribution reaches its own plugin's backend. A view's (and a feature's) import of `@omniviewdev/runtime/ui/v1` is linked to a frozen copy, one for each load of the contributor in a window, in which every plugin ID is the contributor's whatever the caller passes (`extensionRuntime.ts`); `extensionRootOf` is withheld (and refused by name at build); the copy and every function a hook handed back refuse calls once the load is withdrawn, and the log streams it opened are closed; the copy counts each load's calls and failures (`authority.backendCalls`), and a failed read that the runtime tells the activity centre of is told under the contributor's name; a plugin with no process gets the sentence "It has no backend, so it has no data to read.", attributed by the boundary that names the binding; the view is rendered with the window's query cache and no plugin context. The contributor of the fixture pair has a backend of its own and its Edges tab shows its data; the `extensions` seam phase passes in both engines with all 34 controls each detected. The per-export binding, every escape route and its test: `status/EX9.md`. The independent review (rule 36) found the binding sound and six smaller things, fixed before the merge.
- 2026-11-29 EX5a: recovery switches. The next shell's host declares a settings category `extensions` (`enabled`, and `disabled`, a JSON list of `<plugin>/<offer>`; the shipped shell's host does not, by the build tag `ui_next`); the window reads it as it changes (`extensionSettings.ts`) and tells the authority, which places no contribution until it has been told (at most 1.5 s, the window is drawn meanwhile); the authority leaves out what is off, withdrawing it as a retired generation's contributions are, and says `off` in the catalogue with a sentence; turning it on draws it again with no reload. Settings draws `enabled`; the Extensions page (EX5b) writes `disabled` through the store's `setOfferOff`. `OMNIVIEW_DISABLE_UI_EXTENSIONS=1` is unchanged and wins. Scenario x of the seam gains a step and four controls. Differences, the review round, checks and what was not run: `status/EX5a.md`. Next: EX5b.
- 2026-11-29 EX7c: a contributed tab on a row. A list says where each row's own detail page is (`ListPageDefinition.rowDetail`, the value the row's link to it is given, built with the same function, with the key the page gives its object: a row's key is not a page's where the page names its objects by a uid); the row's menu then offers the items that open a tab of that page (a detail page may state the tab points it places, `DetailPageDefinition.tabPoints`), and the choice opens the page in the tab the menu was opened in, Back returning to the list, with the contributor's tab selected once the page is ready and settled (`rowActs`, a row origin for `openDetail`, `heldOf`); a page that does not show the tab is said once in the console when it names another key, and the person is told by one notice from the contributor. A pending choice is for the very showing of the page it pushed (the tab model's `staleOrigin`), so Back and Forward no longer leave it armed; this holds for the terminal's choice too. An open menu is dismissed when a view its items open is withdrawn or switched off. A card of a custom page is still offered no tab. Checks, the review round, differences and what was not run: `status/EX7c.md`.

## Not verified

The rest of the plan's sentences to correct (the body of the runtime, API and scenarios documents, `KL-rest.md` Gate 4) wait for the stage that changes the code they describe (EX1, EX2, EX5b, EX6, EX9, EX11).
