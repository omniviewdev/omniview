# EX11 · Tests of the extension track: the seam's controls audited, the unit tests held to their mutants, the dead code and the waits taken out

- Goal: the closing review of the extension track's tests. The owner's standing instruction: "thorough review after each stage, including cleanup of bloat, dead code and unnecessary code"; he has been burned by test bloat and slow CI. No behaviour changed: product code changed only where it was proved dead.
- Worktree: `~/Repos/omniviewdev/worktrees/ex11-tests`. Branch: `ext/ex11-tests`, cut from `origin/main` a2c4f4297. The other half of EX11 (the documents) is `status/EX11-docs.md`'s.
- Track file: `status/EX.md`. Rule 28 (a control can fail for the right reason) and the owner's test-size rule are what this holds the tests to.

## Step 1. Measured first (2026-11-30, macOS arm64, load average 3 to 7, other agents share the machine)

Lines are `wc -l` of the files. Product is the files that exist for the extension track alone (the mixed files, `PluginHost.tsx`, `sidebarMount.ts`, `palette.ts`, are not counted); tests are the files that test them.

| Area | Product lines | Test lines | Ratio | Tests | Test time (sum of tests) |
|---|---|---|---|---|---|
| Host authority (`extensionAuthority`, `Contract`, `Declarations`, `Diagnostics`, `Limit`, `Projection`, `Window`, `Words`, `Settings`, `Runtime`, `RoleLoader`, `Feature`, `Related`, `ExtensionView`) | 4,004 | 4,702 | 1.17 | 261 | 0.62 s |
| Host menus (`extensionMenu`, `MenuNavigation`, `pageMenus`, `detailMenuTarget`, `ListWithMenus`, `terminalExtensionMenu`, `TerminalMenuContent`, `DetailOutlets`, `OverviewOutlets`, `DetailScalar`) | 1,811 | 3,418 | 1.89 | 192 | 7.20 s |
| Host commands (`extensionCommand`, `ExtensionCommandQuestion`) | 510 | 1,004 | 1.97 | 104 | 0.33 s |
| Extensions page | 821 | 766 | 0.93 | 47 | 0.50 s |
| Slot overlay (`SlotOverlay`, `slotMarkers`, `slotBadges`, `slotLabels`, `slotSwitch`) | 881 | 795 | 0.90 | 50 | 1.26 s |
| **Host extension code** | **8,027** | **10,685** | **1.33** | **654** | **9.9 s** (10.1 s wall for the 30 files, cold transform cache) |
| Runtime UI (`ui/extensions`: `json`, `v1`, `wire`) | 745 | 474 | 0.64 | 212 | 1.1 s |
| Packager (`vite-plugin/src/extensions`; `extensions-v1` and `extensions-dev` tests; the pair fixture is not counted) | 1,965 | 921 | 0.47 | 41 | 20 s wall (real Vite builds and a type check each) |
| Go read broker (`extensionread` and the `extension_read*`, `extension_root`, `extension_shell_route` files of `resource`) | 2,184 | 2,132 | 0.98 | 49 | 0.3 s of tests, 0.6 s with the package |
| `internal/devcompose` | 3,226 | 2,783 | 0.86 | 73 | 1.0 s |

(`PluginHost.menuCommand.test.tsx` is the native window's menu commands, not the extension track's: it is out of the table.)

The three heavy files are the menus' integration tests: `PluginHost.pageMenus.test.tsx` 3.3 s, `PluginHost.detailOutlets.test.tsx` 2.2 s, `terminalExtensionMenu.test.tsx` 1.1 s. Everything else of the host runs in well under a second.

The seam (`SEAM_PHASES=extensions`, `bin/Omniview-server` of this tree, clean environment, one engine at a time): the phase takes 20.4 s in WebKit and 20.5 s in Chromium (host start excluded); `SEAM_CONTROL=extensions` takes 22.9 s and 23.5 s with all 73 controls detected in each. Three fixed sleeps are 3.6 s of each run (600 ms, 1,500 ms, 1,500 ms).

## Step 2. The 73 controls of the `extensions` group audited (`seam.check.mjs`)

Each control was held to four rules, now written above `EXTENSIONS_CONTROLS`: (a) its fault is made by its perturbation, outside the assertion that `SEAM_REMOVE` leaves out; (b) its undo gives back what the perturbation found, never the value the assertion expects; (c) its assertion pins the identity or the exact text of what it reads, not a count or a role; (d) the perturbation changes what the assertion reads: in a control run the assertion now passes just before the perturbation (`asserting` in `checkExtensions`), fails with its words under it and passes again after the undo, for all 73.

| Defect found | Controls | Fix |
|---|---|---|
| (a) the fault was a flag that the assertion's own reading consumed (`decoy.on` planted the decoy item inside `readMenu`; `tamper.mode` rewrote the item inside `stateOf`): with the assertion left out nothing opened a menu and the fault was never made, so "passes undetected" proved nothing | `menu-own`, `menu-alone`, `row-menu`, `list-header`, `board-menus`, `lobby-menus`, `switch-row-menus`, `switch-board-menus`, `row-own`, `command-menus`, `command-gone`, the menu halves of `uninstall-withdraws` and `owner-back`, `command-busy`, `command-free` (15) | the perturbation opens the menu the assertion reads first, plants the fault in it (a decoy item, or the item's `aria-disabled` and `aria-description`), checks that the fault is in the open menu, and leaves it open (`inMenu`); the assertion takes that menu in the place of opening one and the undo puts it away. Shown on the real host: with `SEAM_REMOVE` the open menu still lists `Delete` (`menu-own`, `command-gone`) or says `free` (`command-busy`) |
| (a) the host was asked inside the removable assertion and the fault was a variable it read | `update-fence` | the two answers are asked outside it; the control forges the recorded answer and puts back the one the host gave |
| (b) the undo set the value the assertion expects | `command-danger` (focused Cancel), `slots-focus-returns` (focused the tab that must have it), `switch-kept` (reset the watcher's record to `false`) | each saves what it found (the focused element, the record) and gives that back, so a page that was wrong before the control still fails the check that follows the undo |
| (b) the layer's marker and the view's were given back by a hard-coded value found by another selector | `slots-pill`, `slots-labelled`, `slots-row-lights-outline`, `slots-badge-lights-row`, `slots-clear`, `extensions-running-only` | `marking` keeps the element and its attribute and gives both back; `hiding` is built on it |
| (c) a count of `role=menu` after a wait that threw first, so the assertion could never be what failed | `switch-menu-closes`, `row-closes` | the control keeps the menu that was open by its element; the wait does not throw; the assertion asks whether that element is still in the document, and the perturbation puts it back |
| (c)/(d) the perturbation removed the layer, so the assertion failed on the count of badges and never on what it names | `slots-row-lights-outline`, `slots-badge-lights-row`, `slots-clear` | the first two take off the lit attribute, the third lays one badge over another |
| (d) the claim could not fail: the held probe returned before it asked its backend when its signal was aborted, so "its call never reaches the wire" was true of any host; and the check could uninstall before the command began | `command-withdrawn` | the probe asks its backend whatever the signal says; the check waits for the command to have begun, and for its end |

Run on the real host (`bin/Omniview-server` of this tree, Chromium and WebKit): `SEAM_CONTROL=extensions` detects 73 of 73 in each engine; every one of the 73 controls was run with `SEAM_REMOVE=<name>` in both engines (146 runs, 8 at a time): 145 `NOT DETECTED ... with its assertion removed, as it must be`, and one, `command-flipped` in WebKit, failed at the end of the phase on four `activity session unavailable` 422s at the teardown of a machine at load average 20; it passes alone in both engines.

## Step 3. Unit tests: not consolidated

The target of the step (tests at most about 1.2 times the product, with the kills of every mutant kept) is not met and the tests are unchanged but for one echo: the host extension code is still 10,685 test lines against 8,027 product lines (1.33), 654 tests, 9.9 s of tests. What was built and found:

- A harness (`/tmp/ex11-mut`, not committed) that takes the stage notes' mutants, applies one at a time in six private worktrees, and records the failing tests by name. The stage harnesses of EX5a, EX5b, EX6 and EX8 hold 298 mutants; 183 still apply, once, to this tree (the rest name code that moved). With the 42 test files that exercise the extension code (1,113 tests): **178 killed, 5 survived** (`EX5a A9` copy of the set, `EX5a S12` first question shared, `EX8 C01` second run of one demand, `EX8 C21` fenced throw recorded, `EX8 H02` second choice runs), 74 tests are the sole killer of a mutant. The EX4, EX7a to c, EX9, EX13 and EX14 notes name their mutants in words and no harness survived, so they are not in the 183.
- 805 of the 1,113 tests kill none of the 183: the stage lists are narrow (167 of the 168 tests of `admit.test.ts` test the contract, not these guards), so they cannot show a test redundant outside the guards they name. The surfaces' tests (`PluginHost.pageMenus`, `PluginHost.detailOutlets`, `terminalExtensionMenu`, 3,418 test lines against 1,811) are where the excess is, and need operator mutants of their own product files: 722 were generated (`if (c)` made false and true, `&&` and `||` and `===` swapped, one-line calls dropped), and the run was stopped at 20 of 722 because about 40 % of them hang the suite (an infinite render) and each costs the 60 s that its process group is given. The next step is the same run with a loop guard and `--bail`, then the greedy cover over the 1,113 tests.
- Changed: `fixture/src/extension-owner.test.ts` asked for the ids and kinds of the owner's pages as well as for admission; it asks for admission, which is what a broken fixture fails first. Nothing else was deleted, so the kills and survivors above are unchanged.
- By reading, the repeated parts are: the `SURFACES` loops of `PluginHost.pageMenus.test.tsx` (five surfaces, two tests each, for three code paths: a row, a list's header and a custom page's `menu`), its `COMMAND_SURFACES` loops, the header-menu fences of `PluginHost.detailOutlets.test.tsx` that `extensionMenu.test.tsx` and the authority's tests also hold, and the focus and tone assertions of the dialog in `detailOutlets` (`ExtensionCommandQuestion.tsx` maps `destructive` to the danger tone, which only the surfaces' tests kill, so one of them must stay unless the seam gets a control for the tone: `command-danger` perturbs the focus only).
- Runtime UI (0.64), packager (0.47), the Go read broker (0.98) and `internal/devcompose` (0.86) are under the line, and were not cut. `devcompose`'s claim that each test is the sole killer of a mutant is not verified: the harness of EX2d wrote its kill file over by a later one-mutant run, and the Go runner written for the check (`/tmp/ex11-mut/run-go.py`, 163 mutants that apply) was not run.

## Step 4. Dead code

A scan with the TypeScript compiler's checker (`/tmp/ex11-dead.mjs`: every export of the 42 extension host files, imported by name or by namespace anywhere in `ui`, `ui-next` and `packages`) found 50 exports with no importer in production code. 26 have no importer at all, tests included, and every one of them is used inside its own file: the `export` keyword is the only excess, which is not dead code and was left. What was dead is the re-export of two of them, `EXTENSIONS_PAGE` and `EXTENSIONS_ROUTE`, by `extensions-page/index.ts` (`PluginHost.tsx` imports only `extensionsPage` from it): both are gone from the barrel. The other 24 are imported by tests alone (constants, factories and types of the stores, the diagnostics and the overlay): left. No offer or point of the fixture pair is unused (each of the 16 offers and 6 points is driven by a seam step), and no class of the extension CSS modules is unused. `tsc` with `noUnusedLocals` is clean.

## Step 5. Fixed waits

The three fixed sleeps of the `extensions` phase are gone: the 600 ms after a toast came in is the wait of the picture alone (`shoot` waits for the animations that end, and only under `SEAM_SHOTS`); the 1,500 ms after Cancel is a barrier of two frames, a read of the contributor's own record that its command never began (`__purgeSeen`, a line of the fixture's `purge`), and a wait for the cancelled item to be offered again; the 1,500 ms after a held command was let go is a wait for the command's own end (`__commandEnded`, set in a `finally` of the fixture's `probe`) and the same barrier. Removing the Cancel sleep alone made `SEAM_REMOVE=command-cancel` fail in 2 of 5 Chromium runs (the next choice came before the host had let the cancelled one go): the wait for the item closed that race (9 of 9 removal runs after, 6 in Chromium and 3 in WebKit, and every phase and control run since). The polls of `waitUntil` (200 ms between two reads of a condition) are the check's one helper for every scenario and were left. In the unit tests there is no real-time wait: the five timers are fake or `setTimeout(0)` yields. The packager's two 3 s real-clock loops (`extensions-dev.test.ts`, a build that must not happen again) say why they are real in their own comments and were left.

| | before | after |
|---|---|---|
| `extensions` phase, WebKit / Chromium (host start excluded, one run at a time, no other run beside it) | 20.4 s / 20.5 s | 17.9 s / 17.6 s |
| `SEAM_CONTROL=extensions`, WebKit / Chromium | 22.9 s / 23.5 s | 21.1 s / 21.2 s |
| controls detected | 73 / 73 | 73 / 73 |
| controls run with their assertion removed | not run for the group | 73 in each engine |

## Gates (2026-11-30, after the last edit)

Root `pnpm lint` (eslint, `lint:ui-policy`, `lint:css`): exit 0. `tsc -p tsconfig.app.json` and `tsc -p tsconfig.test.json`: exit 0. Root `pnpm test` on a cold transform cache (`TMPDIR=$(mktemp -d)`): 537 files passed, 1 skipped; 12,570 tests passed, 3 skipped, 30 s. The 30 extension test files: 663 tests, 6 s. `node --test scripts/react-compiler.test.mjs`, `node scripts/ci/seam-shards.mjs check` (32 phases, 335 controls, 27 units) and the CI script tests: pass. `@omniviewdev/vite-plugin` tests (the pair fixture changed): pass. `task packages` and `OMNIVIEW_UI=next task build:server` after the last edit: exit 0, and the phase and its 73 controls on that binary in both engines.

## Not verified

- Step 3 as above (the 1.2 target; the mutation kill table after a deletion; `devcompose`'s sole-killer claim).
- `@omniviewdev/runtime`: 62 files, 1,118 tests pass; `src/errors/resourceErrorTransport.test.ts` stops in this environment with "C02_ERROR_CORPUS is required in CI" (the Go transport corpus is not generated here). `api:check` passes. The kit's `verify` was not run: nothing of the kit changed.
- Go: no Go file changed, so no build, vet, `-race` or lint of Go was run.
- The WebKit `command-flipped` teardown flake is seen once in 146 removal runs under load; its cause (an activity session that is gone while the page closes) is not investigated.
