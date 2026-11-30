# EX3 · Conformance fixture pair and seam phase (test-only)

PR #850, merge `cf711dd02`. The pair is the author guide's worked example; what it holds is summarised in [the host reference, "Verification"](../slices/extension-runtime-v1.md#verification).

Worktree `~/Repos/omniviewdev/worktrees/ex3-fixture-pair`, branch `ext/ex3-fixture-pair`, cut from `ext/ex2-generation` and rebased onto `origin/main` `a16ea0c85`. PR: <https://github.com/omniviewdev/omniview/pull/850>.

One owner, `fixture-x-owner`, and one route-less contributor, `fixture-y-peer`, are built by the real packager from the sources the packager's own test builds (`packages/omniviewdev-vite-plugin/scripts/fixtures/extension-pair.ts`, `ui-next/plugins/fixture/build.mjs` `writeExtensionPair`, `ui-next/plugins/fixture/src/entry-extension-owner.tsx`) and installed into the real Go host. Scenario x of the seam (phase `extensions`, `SEAM_PHASES=extensions`, nightly unit `extensions` with `controls-extensions`) holds that, with no grant, pin or signature, the contributor's contributions are drawn at the owner's points, fenced by generation across an update, a reload and an uninstall, and gone with either side. The phase fails against the host of `e83183caf`, before EX2 (the host published no source for a local archive).

## What the phase proves on the real host

| Step | Asserted |
|---|---|
| 0 | Before the install nothing of the contributor is drawn and the host lists no contributor. |
| 1 Install of the first archive with `InstallPluginFromPath` (a local file: no registry, signature, grant or pin) | The host publishes the contributor as a source of `generation` and `manifest` only; the window draws its tabs after the owner's, a card with its value, the owner's menu items, a sidebar group; an offer built against another definition of a protocol draws no card (and does against the owner's own contract); the tab body draws the owner's fact; a throwing view says `View unavailable` with the owner's page intact. |
| 2 Update (a second archive) with the sidebar tool mounted | The mount is withdrawn (`View unavailable`) and runs no new code until Retry; the card says the new build; the host refuses the old generation's module and reads the new one's; Back returns to the owner's page in the same tab. |
| 3 Reload with a tab on screen | The mounted tab is withdrawn, the contributions return under a third generation, the second generation's module is refused and the third's is read. |
| 4 Uninstall, then the same archive again | Every contribution is gone, no module of the last generation is read, and the reinstall is drawn under a generation no load had; the host wrote no `ui-extensions` directory and no `.ui-archive-*` receipt. |
| 5 Owner turned off, then on, reloaded, its connection started | The window says the owner is turned off in place of its page and draws none of the contributions while the contributor still runs; they return with nothing asked of the contributor, which keeps its generation. |

Later stages add their kind, read or switch to the pair and one assertion each; the phase's table of controls is in `seam.check.mjs`. Every control perturbs the page just before the assertion it is named for, undoes it just after, must fail with its own words, and with `SEAM_REMOVE=<name>` must pass undetected (rule 28). One of them (`update-fence`) forges the check's own variable: it proves the comparison is sensitive to an unfenced answer, not that the host fences; the host's fence is what the real reads before it assert (a 422 for the old generation, a 200 for the new).

## Decisions

- **The owner has a process** (the connections fixture's, which now takes its plugin ID from its install directory): the host places a detail outlet only in a connected connection, so an owner with no connection places nothing.
- **The contributor is installed from archives at run time** (`first`, `second` for the update, `compatible` built against another contract version), not written as a directory, because an update, a reinstall and an uninstall need an install to repeat. The archives come from a short ustar writer in `build.mjs`.
- **`compile(root, extensions)` takes the Vite plugin**: the packager's test passes the source, the seam the built package.
- **The IDs are fixed in the shared sources** (`fixture-x-owner`, `fixture-y-peer`), and the vocabulary guard that scans the seam is why a fact is `Thing`, not a Kubernetes kind. `legacy` is a section point, the only kind an Overview can place twice.

## Limits

- The `seconds` of the seam units `extensions` (20) and `controls-extensions` (25) in `scripts/ci/seam-units.mjs` are laptop figures from before later stages added steps and controls; set them from the first nightly.
- No related read is driven natively by this phase beyond the unavailable state (the owner gives no native root); the evidence budget was exercised on a kind cluster by EX12.

## Not verified

The CI image (Linux, GNU `tar`, its Node and Playwright browsers): the phase was run on macOS only; Windows (`go vet` of the one Go file); the registry origin of an install (EX2's Go tests cover it).

## Log

- 2026-11-29 done (packager, fixture): the pair's sources moved out of the packager's test to `scripts/fixtures/extension-pair.ts`; `entry-extension-owner.tsx` (the owner's pages) and `build.mjs` `writeExtensionPair`.
- 2026-11-29 done (seam): scenario x, phase `extensions`, 15 controls, units `extensions` and `controls-extensions`; `seam-shards.mjs` and its test know them.
- 2026-11-29 real host: the phase passes in Chromium and WebKit (12 of 12 runs, 8.1 to 8.8 s); each control is detected for its own words and passes undetected when its assertion is removed; the phase fails against the host before EX2.
- 2026-11-29 review (Main): the reload step asserts the mounted tab's withdrawal before the redraw (`reload-fence`, the 15th control); `owner-off` asserts that the window says the owner is turned off.
- 2026-11-29 finished: PR #850 merged `cf711dd02`. Exit test: 12 of 12 phase runs, 15 of 15 controls, the phase fails on the host before EX2, the packager's test 10 of 10. Next: EX4 and lanes B and C; K1 after EX3.
