# CUV2B · The credentials page after the owner's native demo: the bind button, the new credential form and the rail's key

Worktree `~/Repos/omniviewdev/worktrees/cred-ui-v2`, branch `fix/credentials-page-demo-v2-forms`, stacked on `fix/credentials-page-demo-v2` (CUV2, #1030). PR: see the pull request that carries this file.

Three more defects of the owner's native demo (`UI defects and rough edges`), each small.

## What changes

- **Defect 10, the bind sheet's button.** The main button of the bind sheet is always **Bind**; it was Bind, Replace or Approve by what the slot held. What it does besides binding is said beside it, in the footer's lead: `Replaces ci-token`, `Replaces a credential that is gone`, `Replaces a credential Omniview can't read`, or, for the credential a slot holds already, `Approves the server this connection reports now.` (the host counts that bind as the approval) or `Already bound to this credential.` (the button is off, with its reason). The "Now: ..." notice in the body is gone: the lead says it once.
- **Defect 8, the new credential form.** No plugin is chosen for the person: the first plugin of the list was a guess. The sheet asks for the plugin first, reads nothing until it is chosen (no "Reading what this plugin lets you enter" for no plugin), and chooses it only where there is one choice. Create (and Replace and Rename) is **off until the form can be sent, and says the first thing to do beside it**, in the order the form is drawn: `Choose a plugin.`, `Choose a type.`, `Name it.`, `Enter <field>.`, `<field> is too long.` What is wrong with a value that is there (too long) is still said at its field; what is missing is said once, by the command (the form no longer waits for a first press to show "Required" lines).
- **Defect 9, the rail's key from the Connections side.** The rail's key (and the palette's command) for the page the person is on changes nothing of a singleton tab, so nothing told the page, and the person stayed on the Connections side. The side the page is on is now kept in the tab's memory (`view`, beside what the lists keep there) and `HostPageDefinition.opened` tells the page which tab an entry showed; the Credentials page puts itself on its credentials.

Files, in `ui-next/shell/credentials-page/`: `BindSheet.tsx`, `EntrySheet.tsx`, `CredentialsPage.tsx`, `core/words.ts` (`BIND.replaces`, `ENTRY.reason`; `BIND.replace`, `BIND.approve.confirm` and `BIND.now` are gone), `core/bindings.ts` (`replacesWords`), `core/entry.ts` (`reasonOf`, with `problemsOf` over one list of what is wrong), the tests of each, `README.md`; the probe `ui-next/shell/probes/credentials-probe.mjs`, `scripts/ci/probe-units/credentials.mjs` and `scripts/ci/probe-units.manifest.json`.

**Shared file (additive, default unchanged):** `ui-next/plugins/host/hostPages.ts`: an optional `HostPageDefinition.opened?: (tabs, tab) => void`, which `openHostPage` calls once after an open that was done and not refused; `openHostPage` takes a `TabsStore` where it took `Pick<TabsStore, 'open'>` (its two callers, the palette and the rail, already hold the whole store). A page without `opened` is opened exactly as before. Test: `hostPages.test.ts` (the hook is called for each entry that opens the page, the tab that is shown again included, and not for a refused open).

## Not done yet

- Defect 4 (words: a rejected login and the keychain, no Ask again where the input is gone, a recipe after Ask again) and defect 5 (Used by for an expired or parked credential): the next PR of the stack.
- Defect 2 (a renewed lease's countdown): see `CUV2.md`; a reproduction in a real host is next.
- Defect 7 (Replace values pre-fill): a backend gap, in `CUV2.md`'s catalog; not built.

## Backend gaps (catalog)

No new gap. Defect 7's and defect 2's are in `CUV2.md`.

## What ran

Clean environment, `FONT_DELAY_MS=40`, load average 17 to 25 (`uptime` at the start of the probe runs: `0:25 up 8 days, load averages: 21.11 24.73 26.16`, and `17.07 22.77 25.30`).

- `pnpm exec vitest run ui-next/shell/credentials-page ui-next/plugins/host/hostPages.test.ts`: 19 files, 477 tests pass. New: `reasonOf` (the order, bytes, a form with no label, a rename), the plugin-first form (nothing read, Create says what to do, one plugin is chosen for the person), the reasons beside Create and Replace, the words beside Bind (replaced, gone, unreadable, approve), the page taken back by its own entry with what the list keeps in the same memory left alone, and the host page hook.
- `tsc` (app and test projects), `eslint` on the page, the host page and the probe files, `lint:ui-policy`, `probe-shards check` (599 controls): ok.
- The probe at this head, sections `entry`, `multiline`, `bind`, `connections`, `issued` and `rail`, WebKit and Chromium at 1440x900 and 1280x800: 24 runs, all ok. New in them: the sheet of a new credential opens with no plugin chosen and Create off saying `Choose a plugin.` (then `Choose a type.`) with nothing read (`scene.entry`); a bind that replaces says so beside a button that is Bind (`scene.bind`); from the Connections side the rail's key brings the credentials back (`rail.back`).
- Negative controls, each alone with its assertion on (must print `detected`) and with `ASSERTION_OFF` (must print `NOT DETECTED`): `rail-stays` (the key does nothing on the Connections side) -> `rail.back` detected, and NOT DETECTED with `ASSERTION_OFF='^rail\.back '`; `holds-silent` (now the line beside the button) -> `scene.bind` detected, and NOT DETECTED with `ASSERTION_OFF='^scene\.bind '`.
- The whole credentials unit, `task local:probes -- credentials` (every section in WebKit and Chromium at 1440x900 and 1280x800, and every control of the credentials units with its assertion on), on the stack rebased onto main `afe1f89db`: 49 units pass, rc 0 (load average 11 at the start). The `rail-dead` control also trips `rail.back` (a dead rail key cannot take the page back from the Connections side either), so it allows both; the first run of the unit on the new base failed at the `rail` section for a reason of main's, which the first PR of the stack fixes in the probe's fixture (`CUV2.md`).

## Screenshots

In `CUV2B-assets/`, WebKit 1440x900 (`<name>-webkit-1440x900.png`), by `SHOTS=<dir> SECTIONS=entry,bind,rail node ui-next/shell/probes/credentials-probe.mjs`:

- `entry-plugin`: the sheet of a new credential: only the plugin to choose, Create off.
- `bind-replace`: dev-login onto a slot that holds ci-token: the button is Bind, and `Replaces ci-token` stands beside it.
- `rail-connections`: the page on its Connections side.
- `rail-back`: after the rail's key was pressed: the credentials, the page's front.

## Not verified

Not run in the native window or against a real host (the twin answers as the host's Go does); Playwright's WebKit and Chromium only; the root `pnpm test` is left to CI. The width of the footer's lead for a very long credential name was not measured (the lead wraps in the narrow sheet).

## Dev tools

- `ui-next/shell/probes/credentials-probe.mjs`: sections `entry`, `multiline`, `bind`, `rail`; assertions `scene.entry`, `scene.multiline`, `scene.bind`, `rail.back` (new); controls `rail-stays` (new) and `holds-silent` (now on the line beside the button). Units: `scripts/ci/probe-units/credentials.mjs` (`credentials-controls-rail`) and `scripts/ci/probe-units.manifest.json`.

## Log

- 2026-12-09: the bind button and its line, the plugin-first form and its reasons, the page's side in the tab's memory and the host page hook; tests of each; the probe's sections follow, with `rail.back` and `rail-stays`.
- 2026-12-09 (review): `rail-dead` allows `rail.back`; the stack is rebased onto main and the whole credentials probe unit runs at this head.
