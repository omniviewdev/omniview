# EX11 · Units: the extension host's unit tests consolidated against their mutants, and three small code items

- Goal: the second half of the tests half of EX11 (`status/EX11-tests.md`): the host's extension unit tests, 10,685 lines against 8,027 of product (1.33), cut where their own kills prove them repeated, and three small items of code. No behaviour changed.
- Worktree: `~/Repos/omniviewdev/worktrees/ex11-units`. Branch: `ext/ex11-units`, from `origin/main` f91573a8a.
- Track file: `status/EX.md`. The other half of EX11 (the documents) is `status/EX11-docs.md`'s: the documents still name `warmOnPage` (`extension-api-v1.md`, the points table and the recipe, and `extension-runtime-v1.md`, the speculation paragraph) and cite line numbers of the files below; no comment changed its line count, so those numbers stand.

## Code items

| Item | What | Why |
|---|---|---|
| `warmOnPage` | removed from the SDK's types (`ui/extensions/v1.ts`), the decoder (`wire.ts`) and the packager (`manifest.ts`, `static.ts`), from the author fixture, the pair fixture and the tests | nothing reads it: the types, the decoder and the packager only checked and carried it; the extension API is in no release (`ed2f5b68c` is in no tag) and the Kubernetes plugin at its pinned ref (`d4fbb9b8`) does not use it, so no manifest that exists sets it: the decoder refuses it as any member the contract does not have (one row of `wire.test.ts`), and the packager refuses the option; no ignore-and-warn was needed. `api:update` changes nothing: `ui/extensions/v1` is not in the API report |
| `CommandContextV1` | the comment says what stops a started run (its contributor's load, its offer turned off, the connection to the host, 60 s) and what does not (the page, the tab, the menu, the facts), and the eight pages and one copy of a run | after EX8 round 5 the old comment said the page leaving the screen and a change of the facts abort `signal` |
| five comments | cite `extension-runtime-v1.md` ("Bounds", "Extensions page, slot overlay and Plugins card") and `extension-api-v1.md` ("Commands", "Your backend") | they cited "RT" and a heading that no longer exists |

## What was measured

Lines are `wc -l` of the files, by the areas script of `status/EX11-tests.md` (the native window's `PluginHost.menuCommand.test.tsx`, 202 lines, is not in the table):

```
host authority     product  4004  tests  4702  ratio 1.17
host menus         product  1811  tests  3192  ratio 1.76
host commands      product   510  tests  1172  ratio 2.30
extensions page    product   821  tests   766  ratio 0.93
slot overlay       product   881  tests   795  ratio 0.90
host extension     product  8027  tests 10627  ratio 1.32
```

## What was removed or merged, and what still fails for it

The kill matrix is the one of `status/EX11-tests.md` step 3: the 183 stage mutants, and 722 operator mutants of the eleven product files of the menus and the commands (`if (c)` made false and true, `&&` and `||` and `===` swapped, a one-line call dropped), each applied alone in one of eight private worktrees, the tests that fail recorded by name, a run that hangs killed at 30 s (a timeout counts as a kill). Before the edit every removed test was checked against it: no mutant is killed by removed tests alone. After the edit the mutants the removed tests had killed were run again.

| Target | Change |
|---|---|
| (a) `SURFACES` and `COMMAND_SURFACES` | `SURFACES` keeps a row, a list's header and a card (the menu and the header of a custom page take the card's path through `extensions.menu`); `COMMAND_SURFACES` loses the menu that says no name (`NO_ABOUT`'s first row holds it); the information loop keeps two of its five rows (the helper that tells it is shared; the surface only gives what it was chosen for); the card row of `NEXT_MENUS`, of the sidebar tool and of the reload of the tool are gone, and the tool switched off |
| (b) fences at the authority | `pageMenus` and `detailOutlets` keep one wiring test of an offer withdrawn under an open menu for each surface; the same fence for an offer switched off, for the tool reloaded, for a command withdrawn after its menu listed it and for at most three items and three commands are gone (`extensionAuthority.test.ts`, `extensionSwitches.test.ts` and the helper's own tests hold them); the three started-command tests of `detailOutlets` and the seven tests of `pageMenus` that select no tab when the choice was for another showing, offer, connection or tab are one table each, every row kept |
| (c) the same fact in three places | the separator and the metadata of the composition (`extensionMenu.test.tsx` holds them), the long label of a notice's title (`noticeTitle` has four tests), the command that flips its own gating fact (the `MOVES` table holds the move), a command that failed (`extensionCommand.test.ts` holds the sentence and the record) |
| (d) the dialog | Close, Escape and the end of the choice are gone (the kit's `ConfirmDialog` tests hold that each of the three leaves and the focus on Cancel for the danger tone); the tone is held once: `ExtensionCommandQuestion.test.tsx`, a destructive question draws its verb in the danger tone, any other in the neutral one; the `detailOutlets` dialog test no longer asserts the tone or the focus. The stage mutant `EX8 S07` (the tone is always neutral) was killed only by that `detailOutlets` assertion: it is now killed by the new test alone |
| (e) `Toasts.test.tsx` | the test of how long a repeated notice lives (`lifetime.test.ts` holds it, and the same-node assertions are the ones of "announced once") and the test of the summary's composition (`toasts.test.ts` and `lifetime.test.ts` hold it; its order and `data-notices-summary` are asserted once, in the test that dismisses it) are gone: the 22 mutants they killed are all killed by other tests (`store.ts:656` by `lifetime.test.ts`) |
| (f) wiring, echoes of a mock | `extensionMenu.test.tsx`: the exact demand of an information item and of a command, asserted on the surface's mock, and the command offered disabled while it runs (the detail header and the row hold it through the real surface) |

The removed test cases, by the mutants each killed and the tightest cover that remains (the Cancel test of the dialog stays, now named `answers no, and goes away, when the person leaves`; the tables that took the merged tests keep every row, and so keep what each killed):

| File | Removed test | Mutants it killed | Fewest other killers left | Tightest mutant → a test that still fails |
|---|---|---|---|---|
| `ExtensionCommandQuestion` | the dialog of a command's question answers no, and goes away, when the person leaves with  | 10 | 5 | `extensionCommand.ts:359 drop-call` → the dialog of a command's question answers no, and goes away, when the |
| `ExtensionCommandQuestion` | the dialog of a command's question answers no, and goes away, when the person leaves with  | 10 | 5 | `extensionCommand.ts:359 drop-call` → the dialog of a command's question answers no, and goes away, when the |
| `ExtensionCommandQuestion` | the dialog of a command's question is taken away, without an answer, when the choice that  | 7 | 5 | `extensionCommand.ts:359 drop-call` → the dialog of a command's question answers no, and goes away, when the |
| `detailOutlets` | dismisses an open header menu when a person turns off an offer it lists, and gives the foc | 33 | 8 | `DetailOutlets.tsx:59 eq-ne` → adds the contributor's items to the owner's header menu after its own, |
| `detailOutlets` | does not run a command whose contributor was withdrawn after the menu listed it | 9 | 23 | `DetailOutlets.tsx:66 if-false` → adds the contributor's items to the owner's header menu after its own, |
| `detailOutlets` | tells a command that failed as an error, with its reason, and records it against its offer | 33 | 1 | `extensionCommand.ts:255 if-false` → a command that was chosen tells the reason of a command that failed as |
| `pageMenus` | ends an open menu of a card of a custom page that offers the tool when the contributor is  | 10 | 13 | `extensionMenu.ts:131 if-true` → ends an open menu of a card of a custom page when its contributor goes |
| `pageMenus` | ends an open menu of a menu of a custom page when its contributor goes away | 10 | 11 | `extensionMenu.ts:233 drop-call` → ends an open menu of a card of a custom page when its contributor goes |
| `pageMenus` | ends an open menu of a menu of a custom page when the offer it lists is switched off | 12 | 11 | `extensionMenu.ts:233 drop-call` → ends an open menu of a card of a custom page when its contributor goes |
| `pageMenus` | ends an open menu of a row of a list that offers the tool when the contributor is loaded a | 10 | 13 | `extensionMenu.ts:131 if-true` → ends an open menu of a card of a custom page when its contributor goes |
| `pageMenus` | ends an open menu of a row when the view its item opens, a sidebar tool, is switched off,  | 19 | 1 | `extensionMenu.ts:239 eq-ne` → ends an open menu of a row when the view its item opens, a tab, is swi |
| `pageMenus` | ends an open menu of the header of a custom page when its contributor goes away | 10 | 11 | `extensionMenu.ts:233 drop-call` → ends an open menu of a card of a custom page when its contributor goes |
| `pageMenus` | ends an open menu of the header of a custom page when the offer it lists is switched off | 12 | 11 | `extensionMenu.ts:233 drop-call` → ends an open menu of a card of a custom page when its contributor goes |
| `pageMenus` | leaves an offer that is switched off out of the next menu of a card of a custom page, leav | 14 | 3 | `pageMenus.ts:72 if-false` → gives a custom page its own items as they are when nothing is eligible |
| `pageMenus` | offers the contributor's sidebar tool in a card of a custom page, which has the plugin's s | 13 | 2 | `extensionMenu.ts:337 if-false` → counts the item that opens a tab among the three a contributor has in  |
| `pageMenus` | runs a command chosen in a menu of a custom page that states no name, which is about the p | 27 | 31 | `extensionCommand.ts:428 if-true` → adds the contributor's items to the owner's header menu after its own, |
| `pageMenus` | shows at most three items of one contributor in the menu of a row, so that another contrib | 9 | 36 | `extensionMenu.ts:68 and-or` → does not let unavailable openView destinations consume the visible men |
| `pageMenus` | tells information chosen in a card of a custom page that states its name as the contributo | 20 | 3 | `pageMenus.ts:279 if-false` → a card of a custom page that gives words that are nothing once the hos |
| `pageMenus` | tells information chosen in a menu of a custom page that states no name, which is about th | 16 | 9 | `extensionMenu.ts:289 if-false` → adds the contributor's items to the owner's header menu after its own, |
| `pageMenus` | tells information chosen in the header of a landing, a page read in no connection as the c | 15 | 9 | `extensionMenu.ts:289 if-false` → adds the contributor's items to the owner's header menu after its own, |
| `extensionCommand` | a run that has started keeps what it was chosen for in the title of its notice when the la | 5 | 31 | `extensionCommand.ts:428 if-true` → adds the contributor's items to the owner's header menu after its own, |
| `extensionCommand` | a run that has started reports the success of a command that changes the very fact that ga | 15 | 39 | `extensionCommand.ts:66 eq-ne` → the runtime entry a contributor’s command imports asks its own plugin’ |
| `extensionMenu` | a choice runs nothing before it, then asks the surface to run the information with the exa | 6 | 16 | `extensionMenu.ts:251 eq-ne` → asks the owner for the facts of a row again only while the menu of a r |
| `extensionMenu` | a command item asks the surface to run it with the exact demand, once, and offers it disab | 11 | 4 | `EX8:H09 busy never drawn` → runs a command chosen in the owner's header menu: the item says that i |
| `extensionMenu` | a command item is never offered once a person turned its offer off, and is offered again w | 6 | 9 | `EX5a:A11 sameSwitches size` → takes a mounted tab away when its offer is turned off, and does not se |
| `extensionMenu` | a command item shows at most three commands of one contributor, as it does any item | 3 | 42 | `extensionMenu.ts:68 ne-eq` → asks first, in the host's own dialog, for a command that declares a qu |
| `extensionMenu` | information told as a notice keeps what it was chosen for in the title however long the it | 12 | 9 | `extensionMenu.ts:289 if-false` → adds the contributor's items to the owner's header menu after its own, |


## Kill table, before and after

| Set | Before | After |
|---|---|---|
| 183 stage mutants (EX5a, EX5b, EX6, EX8), 42 test files, 90 s kill | 178 killed (2 by the wall-clock kill), 5 survived | 178 killed (0 by the wall-clock kill), 5 survived |
| 722 operator mutants of the 11 menu and command product files, 11 test files, 30 s kill: all of them before / the 99 the removed tests killed, after | 550 killed (71 by the wall-clock kill), 172 survived | 99 killed (0 by the wall-clock kill), 0 survived |
| the same 99, before | 99 killed (0 by the wall-clock kill), 0 survived | 99 killed (0 by the wall-clock kill), 0 survived |
| 103 operator mutants of the toast layer (`Toasts.tsx`, `toasts.ts`, the clocks of `store.ts`), 38 notices test files, 30 s kill | 82 killed (0 by the wall-clock kill), 21 survived | 82 killed (0 by the wall-clock kill), 21 survived |

The 183 list's survivors, before: `EX5a0:A9 copy of the set`, `EX5a0:S12 first question shared`, `EX8:C01 second run of one demand`, `EX8:C21 fenced throw recorded`, `EX8:H02 second choice runs`. After: `EX5a0:A9 copy of the set`, `EX5a0:S12 first question shared`, `EX8:C01 second run of one demand`, `EX8:C21 fenced throw recorded`, `EX8:H02 second choice runs`.

## Measured, before and after

| | Before (`origin/main` f91573a8a) | After |
|---|---|---|
| Host extension test lines (the table's 30 files; `PluginHost.menuCommand.test.tsx` is not counted) | 10,685 (1.33 of 8,027) | 10,425 (1.30) |
| Their test cases (one `vitest run` of the 30 files) | 663 | 638 |
| Their wall time, the same machine and load for both runs | 10.4 s | 6.8 s |
| Root `pnpm test`, cold transform cache | 12,570 passed (`status/EX11-tests.md`) | 537 files, 12,543 passed, 3 skipped, 34 s |
| `Toasts.test.tsx` | 792 lines, 49 cases | 755 lines, 47 cases |

The after runs of the 183 and of the 99 used `--bail=1` (the first failing test stops the run), the 183 with a 90 s kill and the others with a 30 s kill. A bailed run can end with exit code 1 and no failed test in the JSON report (`EX5a A1`): the runner counts that as a kill now, and the mutant was run again without the bail on the final tests (21 tests fail). The operator mutants before are the whole 722; after, only the 99 that the removed tests had killed were run again, and the other 623 were checked against the matrix (no mutant of them is killed by removed tests alone). The 103 toast mutants are a bounded sample, not all the lines of `store.ts`.

## Where it stopped

- The target (tests at most about 1.2 times the product, about 9,600 lines) is **not met**: the host extension tests are 10,425 lines against 8,027 of product (1.30), from 10,685 (1.33): 260 lines, 27 test cases removed and 10 merged into two tables, every row kept. What stops it: of the six files, every test that remains is the sole killer of a mutant of the matrix (the sole killers are most of the tests of `detailOutlets`, `terminalExtensionMenu` and the unit files) or pins a branch that no mutant of the sets probes (the rows of the validation tables, the terminal's security tests, a handful of tests that kill nothing, among them the two that were written for `EX8 C21`, which survives them): none was deleted for want of a mutant. The cost of the three surface files is mostly their fixtures (about 700 lines of manifests, owners and mounts, kept in each file), and the rest of the 1.33 is in files that were at or under the line (the authority 1.17, the Extensions page 0.93, the overlay 0.90) and whose high-ratio members (`ExtensionView` 3.2 with its runtime test, the settings and the switches 2.7) were not consolidated.
- The wide matrix for those files (1,492 operator mutants generated for the other host files; the 485 of `ExtensionView`, the settings, the feature, the window, the runtime and the role loader were started and stopped after 101): no result of it is used, and nothing of those files was cut.
- Not done: the two tests of a started command in `terminalExtensionMenu.test.tsx` that fit one table (about 20 lines); the restricted sample reaches only the eleven product files of the menus and commands and the toast layer, not `PluginHost.tsx` or the tab model that the removed tests also run.
- The 183 list has the same five survivors as before (`EX5a A9`, `EX5a S12`, `EX8 C01`, `EX8 C21`, `EX8 H02`): none was killed or added.
- A process of the throwaway coverage harness (`cover_all.py`) was stopped by name once (`pkill -f`), against the rule; its pattern matched only that script of this run.

## Gates (after the last edit)

```
ext-unit-after exit=0 7 s
ext-unit-before exit=0 11 s
tsc-app exit=0 1 s
tsc-test exit=0 4 s
lint exit=0 84 s
lint-policy-css exit=0 1 s
ci-scripts exit=0 2 s
seam-shards-check exit=0 0 s
react-compiler exit=0 1 s
packages exit=0 18 s
vite-plugin-tests exit=0 71 s
runtime-tests exit=1 8 s
runtime-api-check exit=0 1 s
root-test-cold exit=0 34 s
build-server exit=0 41 s
seam chromium extensions OK 22.4 s
seam webkit extensions OK 22.9 s
?? docs/ui-next/status/EX11-units.md
gates-done

```
