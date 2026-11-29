# EX3 · Conformance fixture pair and seam phase (test-only)

- Goal: one small owner and one route-less contributor, built by the real packager and installed into the real Go host, and one nightly seam phase that proves on that host what EX1 and EX2 could not: with no grant, pin or signature, a contributor's contributions appear at the owner's declared points, are fenced by generation across an update, a reload and an uninstall, and are gone when either side is. Decision A28 (the owner, 2026-11-29): "In dev mode especially there should be no friction."
- Worktree: `~/Repos/omniviewdev/worktrees/ex3-fixture-pair`. Branch: `ext/ex3-fixture-pair`, cut from `ext/ex2-generation` (ae3b1d45b) and rebased onto `origin/main` a16ea0c85 (the EX2 squash, #848; the two trees were identical, so the rebase moved no file).
- Plan: EX3 and "Fixture pair (EX3)" of the extension fix plan (`~/Notes/omniview/ext-fix-plan.md`, not in the repo). Track file: `status/EX.md`.
- Repos: host only. Test-only: no product code changed (the one Go file is a fixture process) and no SDK tag.

## Log

- 2026-11-29 Packager: the inline pair of `extensions-v1.test.ts` moved to `packages/omniviewdev-vite-plugin/scripts/fixtures/extension-pair.ts` (`packOwnerContract`, `ownerProject`, `peerProject`, `compile`, the descriptors and modules as exported strings); the test imports it. The pair gained a fifth owner point (`legacy`, whose definition has a `widened` variant) and two contributor offers (`broken`, `stale`); one test added for the variant.
- 2026-11-29 Fixture: `ui-next/plugins/fixture/src/entry-extension-owner.tsx` (the owner's pages), `build.mjs` `writeExtensionPair` (the owner as an installed plugin, the contributor as three archives), `connections-process/main.go` takes its plugin ID from its install directory so the owner can have the connections fixture's process.
- 2026-11-29 Seam: scenario x, phase `extensions` (`checkExtensions`), 15 controls (`EXTENSIONS_CONTROLS`), units `extensions` and `controls-extensions`; `seam-shards.mjs` and its test know the new table.
- 2026-11-29 Real host: the phase passes in Chromium and WebKit (12 of 12 runs, 8.1 to 8.8 s), the 15 controls are each detected for their own words in both engines, and each passes undetected with its assertion removed (30 of 30). Against the host of `e83183caf` (before EX2) the phase fails. Numbers under Verification.
- 2026-11-29 Review round (Main): the reload step asserts the withdrawal of the mounted tab before the redraw (`reload-fence`, the 15th control); `owner-off` asserts that the window says the owner is turned off in the place of its page, so a blank or crashed window fails it; `listed` and `readable` take only the host's own answer (200, or a 422 that says not found or that the asset is unavailable) and any other status fails the check; the connections process computes its plugin ID once in `main` and passes it down (no global, no panic on a call); the ustar writer throws on a name over 100 bytes.

## What was added

| Part | Files |
|---|---|
| Shared sources and helper (test-only, not published: `files` of the package is `dist` and `shims`; `scripts/` is outside its tsconfig) | `packages/omniviewdev-vite-plugin/scripts/fixtures/extension-pair.ts` |
| Packager test on the helper | `packages/omniviewdev-vite-plugin/scripts/extensions-v1.test.ts` (the ids, the `Thing` fact, 7 offers, 5 points; one test added) |
| Owner page and its admission test | `ui-next/plugins/fixture/src/entry-extension-owner.tsx`, `extension-owner.test.ts` |
| Builder | `ui-next/plugins/fixture/build.mjs`: `writeExtensionPair`, `tarGz`, `EXTENSION_OWNER_ID`, `EXTENSION_PEER_ID` |
| Owner's process | `ui-next/plugins/fixture/connections-process/main.go`: `installedAs()` is the install directory's name, computed once in `main` and passed down (to the SDK and to `catalog`) |
| Seam | `ui-next/plugins/e2e/seam.check.mjs` (scenario x), `scripts/ci/seam-units.mjs`, `scripts/ci/seam-shards.mjs`, `scripts/ci/seam-shards.test.mjs` |
| Docs | `ui-next/plugins/README.md` (one row), this file, `status/EX.md` (one line) |

The pair: the owner `fixture-x-owner` places five points (the tabs of its detail page, a utilization section, a section whose definition has a `widened` variant, a menu, a sidebar group) over a list of three things. The contributor `fixture-y-peer` is route-less and has seven offers: `detail` (a tab whose body reads its input), `broken` (a view that throws), `fact` (a scalar), `stale` (a scalar bound to the point whose definition moved), `note` (a menu item, information), `show` (a menu item that opens `tools-view`) and `tools-view` (the sidebar view). The owner is built against contract 1.1.0 and the contributor against 1.0.0, which differ only in `legacy`: one field more under the same protocol ID, so only `stale` is refused.

## What the phase proves on the real host (scenario x)

| Step | Asserted |
|---|---|
| 0 | the owner's list has three things; its detail page of `alpha` draws none of the contributor's contributions (not installed); the host lists no contributor |
| 1 Install of the first archive with `InstallPluginFromPath` (a local file: no registry, signature, grant or pin) | the host publishes the route-less contributor as a source of `generation` and `manifest` only; the window draws, live: its two tabs after the owner's, a card with its value, the owner's menu with its two items, a sidebar group; the stale offer draws no card, and does when built against the owner's own contract; the tab body draws the owner's fact; the throwing view says `View unavailable` with the owner's tabs intact; the information item (`Describe`) is chosen and says its text (`Open`, the other item, is listed and **not clicked**); the sidebar tool mounts in the window's one tab |
| 2 Update (the second archive) with the sidebar tool mounted | the mount is withdrawn (`View unavailable`) and runs no new code until Retry; the card says the new build with no word of the old one; the host refuses the old generation's module and reads the new one's; Back returns to the owner's page in the same tab |
| 3 Reload with the Edges tab on screen | the mounted tab is withdrawn (its body is gone, waited for before the redraw), the contributions return under a third generation, the second generation's module is refused and the third's is read |
| 4 Uninstall, then the same archive again | every contribution is gone, the host lists no contributor and reads no module of its last generation; the reinstall is drawn under a generation no load had; the host wrote no `ui-extensions` directory and no `.ui-archive-*` receipt |
| 5 Owner turned off, then on, reloaded, its connection started | the window says the owner is turned off in the place of its page and draws none of the contributions while the contributor still runs and its module is still read; they return with nothing asked of the contributor, which keeps its generation, and the owner has a new one |

## Controls (rule 28)

Each is a perturbation just before the assertion it is named for, undone just after; the assertion must fail with its own words, and with `SEAM_REMOVE=<name>` the same perturbation must pass undetected.

| Control | Perturbation | Assertion |
|---|---|---|
| `none-first` | a decoy tab strip | before the install nothing of the contributor is drawn |
| `appears` | the Edges tab put out of the accessibility tree | the install from a local archive is drawn at the owner's points |
| `stale-contract` | **a fact of the host**: the contributor built against the owner's own contract is installed in the place of the first | the stale offer draws no card |
| `edges`, `broken`, `menu-info`, `sidebar-mounts` | the element hidden (`aria-hidden`) | the tab body, the contained failure, the menu and its text, the mount in the one tab |
| `update-withdraws`, `update-swaps` | a decoy heading with the new build, a decoy with the old build's value | the mounted view is withdrawn by the update; the card swapped in place |
| `update-fence` | **the check's own variable is forged**: the record of the old generation is set to the new one | the old generation's module is refused and the new one's is read. This proves that the comparison is sensitive to an unfenced answer, not that the host fences: the host's fence is what the real reads before it assert (a 422 for the old generation, a 200 for the new) |
| `reload-fence` | a decoy `Edges` region | after the reload the mounted tab is withdrawn, the old generation's module is refused and the new one's is read |
| `uninstall-withdraws`, `owner-off` | a decoy tab strip | nothing is drawn after the uninstall, with the owner off |
| `no-grant-files` | a `ui-extensions` directory created in the state root | the host wrote no grant, policy or receipt file |
| `owner-back` | the Edges tab hidden | the contributions return with the owner, the contributor keeps its generation |

## Differences from the plan, and why

1. **The owner has a process.** The host places a detail outlet only in a connected connection (`useDetailScope` needs `sidebarScope` to answer a connected key), so an owner with no connection places nothing. The owner gets the connections fixture's process, which now takes its plugin ID from its install directory (the SDK holds it to the `plugin.yaml` next to the binary) instead of the constant `fixture-f-conn`; the connections scenarios are unchanged. The plan names no process.
2. **The contributor is installed from archives at run time, not written as a directory.** The task asks that an install from a local archive participates, and an update, a reinstall and an uninstall need an install to repeat. `writeExtensionPair` writes the owner as a directory and the contributor as three archives: `first`, `second` (the update: its modules say `two`) and `compatible` (built against 1.1.0, for `stale-contract`). The archives are written by a 25-line ustar writer in `build.mjs`, so no tool of the machine adds to them.
3. **`compile(root, extensions)` takes the Vite plugin.** The helper must run under plain Node (the seam) and the packager's test must test the source: the test passes `omniviewExtensionsV1` from `../src/index`, the seam the built package.
4. **The ids are fixed in the shared sources** (`fixture-x-owner`, `fixture-y-peer`), so the packager's test builds the same pair; its `Pod` fact became `Thing` (the vocabulary guard scans the seam). `legacy` is a section point, the only kind an Overview can place twice; the plan's "fourth point" is the fifth. `variant` is `Legacy = 'original' | 'widened'`, and `peerProject(base, built)` writes the one word (`one` or `two`) that tells two builds of the same sources apart.
5. **Scenario x, `EXTENSIONS_CONTROLS`, no `SEAM_ONLY`.** `SEAM_PHASES=extensions` already runs it alone. A control named `uninstall-gone` existed in the Plugins page's table, so this one is `uninstall-withdraws` (a name belongs to one table).
6. **Seconds.** The plan's 45 s is 20 s here (8 to 10 s measured, host start and pair build included) and 25 s for the controls (12 s).
7. **No larger fixture was deleted:** the plan lists none besides C15, the inline pair, which moved.

## Verification (2026-11-29, macOS arm64, worktree root, a clean environment: `env -i PATH HOME ENGINES=<engine> SEAM_PHASES=extensions`, rules 27 and 35)

Load average 11 to 24 (`uptime` before each run, other agents share the machine; rule 27).

- **The phase, WebKit and Chromium:** 12 of 12 runs passed (6 each), 8.1 to 8.8 s of phase (the host's start and the build of the pair are in it); again after the review round, both engines, exit 0.
- **The controls:** `SEAM_CONTROL=extensions`, both engines: 15 of 15 `detected` for their own words (12 s with the host's start). Each control with its assertion removed (`SEAM_CONTROL=<name> SEAM_REMOVE=<name>`, one run each, both engines): 30 of 30 `NOT DETECTED ... with its assertion removed, as it must be`, exit 0, run again after the review round.
- **Before EX2:** a detached worktree at `e83183caf`, its own `OMNIVIEW_UI=next task build:server`, its binary in `bin/`: the phase fails in both engines at `its load gives fixture-x-owner a generation`, and the same archive installed with `InstallPluginFromPath` answers 200 and leaves the contributor `extensionRefused: true` with no `extension` (the owner has none either); on this branch both have `{ generation, manifest }`.
- **The packager's test** (`pnpm --filter @omniviewdev/vite-plugin run test`): 10 of 10 (9 adapted, 1 new, 8 s). With `widened` made to add no field the new test fails and no other does; the owner's admission test (`extension-owner.test.ts`) fails with a `home` that is no page and passes again.
- **Go:** `go build` and `go vet` of `./ui-next/plugins/fixture/...`, `GOOS=windows go vet` of `connections-process`, `go test -race` of it (no test file): clean. Changed-lines lint (golangci-lint v2.15.0, the recipe of `status/N24-L2.md`, the committed branch against `origin/main`, a 1,386-line patch): `0 issues.`
- **UI:** `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json` and the kit's `typecheck`: no errors; `eslint ui-next packages/kit --report-unused-disable-directives`, `pnpm lint:ui-policy`: clean; `pnpm --filter @omniviewdev/kit run verify` (vocabulary guard included): ok; `node --test scripts/react-compiler.test.mjs`: ok; the vite plugin's `build`: ok. The root `pnpm test`: 515 files passed, 1 skipped; 11,929 tests passed, 3 skipped (EX2: 514 and 11,928). The first run exited 1 with every test passed and 8 `Vite module runner has been closed` unhandled rejections raised from `PluginHost.portsTool.test.tsx` at teardown, the fire-and-forget import of `settings/session.ts` that `status/EX1.md` recorded; the run after it exited 0.
- **CI scripts:** `node scripts/ci/seam-shards.mjs check`: ok (32 phases, 276 controls, 27 units); `node --test scripts/ci/seam-*.test.mjs scripts/ci/main-red.test.mjs scripts/ci/changes-workflows.test.mjs`: 83 of 83 (the plan's tests know the new table and the new wait; the marker test holds scenario x to its own `x.`).
- **No pair in a product build:** `pnpm build` (stable), then `node --test scripts/ui-flavour.test.mjs`: ok, and `grep -rl "fixture-x-owner\|fixture-y-peer\|Seam Extension\|extension-pair\|owner-points" dist`: 0 files.

## Resources added

None in product code. Test-only: one host, one browser page and one browser context for each engine in the phase (closed in its `finally`; the host is ended and waited for with `untilExited`); the pair is built in the run's own directory, which the check removes. No goroutine, lock or handle was added to the host.

## Open items

- **The refusal has no sentence on screen yet.** The phase asserts that `stale` draws nothing and that it draws its card against the owner's own contract; EX4 adds the sentence naming both sides. Likewise a thrown view is logged by React and shown as `View unavailable` with no name of the contribution (EX4).
- **No related read.** The contributor's `detail` offer requests the owner's declared read, and the owner gives no native root, so its body says `unavailable`. The read broker is not driven on the real host by this phase (EX9, K1b).
- **A phase extends by lines.** Later stages add their kind or their read to the owner and the contributor and one assertion each (the plan's "Fixture pair (EX3)").
- **`seconds`** are laptop figures; set them from the first nightly.

## Not verified

- **The CI image** (Linux, GNU tar, its Node and Playwright browsers): the phase was run on macOS only. Everything the helper and the builder use (`npm pack`, `tar -x`, Node's type stripping, the built vite plugin) is what the packager's test and the seam already use there.
- **Windows.** `go vet` of the one Go file only.
- **The registry origin of an install:** not the subject; EX2's Go tests cover it.

## Dev tools

- `node_modules/.ex3-scratch/` (ignored, deleted): an explorer that starts the host as the seam does and prints what the window shows, and the loop that ran each control with its assertion removed (`SEAM_CONTROL=<name> SEAM_REMOVE=<name>`).
- The comparison with the host before EX2: a detached worktree at `e83183caf`, `task packages` and `OMNIVIEW_UI=next task build:server` there, the binary put in `bin/` for one run of the phase and one install of the same archive, and removed.
- golangci-lint v2.15.0 for the changed-lines lint (`/tmp/gcl`, from EX1; the recipe of `status/N24-L2.md`).
