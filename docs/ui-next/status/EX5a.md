# EX5a · Recovery switches in host settings

PR #857, merge `858b666fa`. What the switches do: [host reference, "Settings and recovery"](../slices/extension-runtime-v1.md#settings-and-recovery); how a person uses them: [author guide, "Debugging"](../slices/extension-api-v1.md#debugging).

Worktree `~/Repos/omniviewdev/worktrees/ex5a-switches`, branch `ext/ex5a-switches`, cut from `origin/main` `90e6c5190` and rebased onto EX6 (#854), EX7b (#858), EX9 (#860) and EX2b (#859). PR: <https://github.com/omniviewdev/omniview/pull/857>.

A person turns off every extension, or one offer, without a file or a restart, and on again the same way, in two settings of the host's own settings service (`internal/settings/extensions.go`: category `extensions`, `enabled` and `disabled`), declared by the next shell's host only (`definitions_next.go`, build tag `ui_next`; the shipped shell would list the toggle and the raw JSON list). Nothing is off by default and nothing asks anything (A28).

## Decisions

- **A window does not place what is off while it waits for the host's answer, and does not wait for the host to be drawn.** (A hang at load is what the switch is for.) The authority takes `awaitSwitches`: it makes no row until `setSwitches` is first told, and the screen tells it when the store has settled: at the host's answer, or after at most 1.5 s (`extensionSettings.ts:15`, `PluginHostScreen.tsx:157-165`). **The exception:** if the answer takes longer than 1.5 s the authority is told that nothing is off, so an offer that is turned off is placed, and its code may load, until the answer arrives; it is then withdrawn as any turned-off offer is (open item 36 in `EX.md`). The first version held the screen's first paint for the settings; the review moved the wait into the authority.
- **The store has its own small client** over `SettingsService`, `Events` and `onEventsReconnect` for the host's scope, not `runtimeClient()` of `shell/settings/runtime.ts` (which imports the Settings session model and the sheet's lazy chunk); only the newest question's answer is published and an event always asks again.
- **The store holds what is live.** A write answers `{ applied, message }`; one the host saved and did not take into effect (`applied: false`), or whose outcome it cannot vouch for (`uncertain`), is not published, and the host's reads that then show exactly what it saved are not live either until a read shows something else or a write takes effect. `setOfferOff` is built from the host's list, saved or live. (Today the host's apply handler returns nothing for this category, so this does not occur.)
- **`off` comes before `refused`, `waiting` and `over`** in the catalogue; an offer that is off is not a problem (not in `refusals()`, and its failure and slow records go with its binding); a refused source stays listed; an off offer whose owner nobody runs is listed as `waiting` with state `off` so it can be turned on. Sentences: "Turned off on the Extensions page." for one offer; "All extensions are turned off." for all.
- **A mounted view of a withdrawn offer is not given back by turning the offer on:** it says "View unavailable" until Retry, as after an update. Tabs, cards, menu items and the sidebar group come back by themselves.
- The validator returns `settings.ValidationResult`, the SDK's `Setting.Validator` type; the reasons of `NotDrawn` are kept by the Settings model and drawn by nothing.

## Limits

- **The startup override is not said by the state.** With `OMNIVIEW_DISABLE_UI_EXTENSIONS=1` the host publishes no source, so the Settings toggle still reads on and only its description says why (Settings is a separate window that carries no plugin facts). The Extensions page and the Plugins card say it (`PluginInfo.ExtensionsOff`, EX5b).
- **No pruning.** The list keeps an offer of a plugin that is gone; it is capped at 1,024 IDs and 64 KiB (`internal/settings/extensions.go:11-13`) and nothing removes IDs of plugins that no longer exist.
- **A lost update** needs two people writing the list within one round trip: a write replaces the whole list and the service has no compare-and-set (accepted).
- The shipped shell's old Settings no longer lists the category.
- **A host that takes more than 1.5 s to answer** leaves a turned-off offer placed until its answer arrives (the exception in the first decision; open item 36 in `EX.md`).

## Held by

`extensionSwitches.test.ts`, `extensionSettings.test.ts`, the Go tests of the category and both flavours' definitions, integration tests in `PluginHost.detailOutlets.test.tsx`, `PluginHost.sidebarMount.test.tsx` and `PluginHost.pageMenus.test.tsx` (an open menu ends when the offer it lists is switched off), and seam step 6b with controls `switch-all`, `switch-all-on`, `switch-one`, `switch-kept`, `switch-menu-closes`, `switch-row-menus`, `switch-board-menus`.

## Not verified

The native window with a Settings window of its own (the event reaches every window by the same bridge as the terminal's settings; not run), Windows and Linux; a real plugin of an owner (Kubernetes); the old UI's Settings page in a browser (the stable host's snapshot is the evidence that it is not offered).

## Log

- 2026-11-29 done (Go): `internal/settings/extensions.go` (category `extensions`: `enabled`, a toggle on by default, and `disabled`, a JSON list of `<plugin>/<offer>`), declared per flavour.
- 2026-11-29 done (authority, store, screen): `ExtensionSwitches`, `setSwitches` (an offer that is off is left out before it is counted); `extensionSettings.ts`; `PluginHostScreen` tells the authority; Settings draws the toggle; seam step 6b with four controls.
- 2026-11-29 review (Main, six items): the category is declared only under `ui_next`; the authority, not the screen, waits for the switches; a failed read is asked again. Round 2 (CodeRabbit on #857): the store publishes only what is live.
- 2026-11-29 rebased onto EX7b (#858), EX9 (#860) and EX2b (#859): conflicts in `status/EX.md` and `seam.check.mjs`, both stages' lines kept.
- 2026-11-29 finished: PR #857 merged `858b666fa`. Exit test: Go build and vet in both flavours, tsc, `pnpm lint`, kit `verify` ok; 76 guard mutants killed; seam phases `extensions` and `settings` pass in Chromium and WebKit. Open: the 1.5 s fallback (item 36 in `EX.md`). Next: EX5b draws the switches.
