# EX5a · Recovery switches in host settings

PR #857, merge `858b666fa`. What the switches do: [host reference, "Settings and recovery"](../slices/extension-runtime-v1.md#settings-and-recovery); how a person uses them: [author guide, "Debugging"](../slices/extension-api-v1.md#debugging).

A person turns off every extension, or one offer, without a file or a restart, and on again the same way, in two settings of the host's own settings service (`internal/settings/extensions.go`: category `extensions`, `enabled` and `disabled`), declared by the next shell's host only (`definitions_next.go`, build tag `ui_next`; the shipped shell would list the toggle and the raw JSON list). Nothing is off by default and nothing asks anything (A28).

## Decisions

- **A window must not place what is off, whatever it does while it loads** (a hang at load is what the switch is for), **and must not wait for the host to be drawn.** The authority takes `awaitSwitches`: it makes no row until `setSwitches` is first told, and the screen tells it when the store has settled (the host's answer, or 1.5 s with nothing off, `extensionSettings.ts:15`). The first version held the screen's first paint for the settings; the review moved the wait into the authority. A host that does not answer leaves everything on and takes the answer when it comes.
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

## Held by

`extensionSwitches.test.ts`, `extensionSettings.test.ts`, the Go tests of the category and both flavours' definitions, integration tests in `PluginHost.detailOutlets.test.tsx`, `PluginHost.sidebarMount.test.tsx` and `PluginHost.pageMenus.test.tsx` (an open menu ends when the offer it lists is switched off), and seam step 6b with controls `switch-all`, `switch-all-on`, `switch-one`, `switch-kept`, `switch-menu-closes`, `switch-row-menus`, `switch-board-menus`.

## Not verified

The native window with a Settings window of its own (the event reaches every window by the same bridge as the terminal's settings; not run), Windows and Linux; a real plugin of an owner (Kubernetes); the old UI's Settings page in a browser (the stable host's snapshot is the evidence that it is not offered).
