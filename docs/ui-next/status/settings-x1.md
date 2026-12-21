# settings-x1: plugin custom settings views (X1) and their security tests (X2)

Branch `wip/settings-x1` (on `wip/settings-h4`).

## What was built

- **Catalogue.** `placements.v1.json` gains `settings-editor` and `settings-page` (kind `view`, unscoped, `load` `visible` / `chosen`, contributor caps 32 / 8). `read` is `false` and `surface` is 2, not the plan's `true` and 1: the catalogue-driven authority tests (`placements.test.ts`, `extensionAuthority.arrangement.test.ts`) require a placement that offers an owner read to be scoped, and need two offers on a surface to prove ordering. Neither reaches Settings, which reads each placement's `contributor` cap only. `node scripts/gen-placements.mjs` regenerated `placements.ts` and `placements_gen.go`; `extensionWords.ts` names both.
- **Published contract** (`packages/omniviewdev-runtime/src/ui/extensions/settingsViews.ts`, types re-exported from `@omniviewdev/runtime/ui/extensions/v1`, point ids from `@omniviewdev/runtime/internal/extensions-v1`): `SettingsEditorV2`, `SettingsPageV1`, `SettingsEditorPropsV2`, `SettingsPagePropsV1`, `ScopedSettingsV1`. The author entry stays free of React and DOM types (its own test checks), so components are structural (`SettingsViewComponent`).
- **Contract check** `ui-next/plugins/contract/settingsViews.ts`: reads a bundle's `extensionRegistrations` at the two point ids, admits only well-formed entries (version, id `[A-Za-z0-9][A-Za-z0-9._-]{0,63}`, a component), within the placement's contributor cap, and drops both of two entries with one id.
- **Host** `ui-next/shell/settings/plugins/`:
  - `slotIds.ts`: a declared `plugin:<id>` is qualified with the page's own plugin (`plugin:<pluginId>:<id>`); on a plugin's page `host:` names and other plugins' names name nothing.
  - `pluginViews.ts`: per-view handles (`idle → loading → ready | failed | disabled`), one bundle import per plugin per epoch through `importBundle(pluginId, 4000, signal)` (plus a local 4 s deadline), `fence()` moves the epoch and drops bundles, three render failures switch a view off for the window's life, failures reported through an injected reporter (`main.tsx` sends a thrown error to `telemetry.boundary({ source: 'placement', pluginId })`).
  - `pluginSlots.tsx`: `createPluginSlotResolver` (slots made on first ask, bundle loaded on first draw), the editor and page components, loading placeholder after 300 ms, fallback notice "Custom editor unavailable: <reason>. Showing the standard control." with Retry; a failed page draws its declared rows (`pageOnly`) or an `EmptyState` when it declares none.
  - `PluginSlotBoundary.tsx`: error boundary per view.
  - `scopedSettings.ts`: the one object a page gets. Bound to the plugin and the page's declared ids, `get` tells a secret as `{ secret: true, present }`, `set`/`validate` go through the form's commit and the session's host check, every call checks the epoch (also after an await), the object is frozen.
- **Plumbing.** `SlotRegistry` gets `registerResolver` / `fence`; `EditorSlotContext.standard`; `PageSlotContext` carries `pluginId`, `declaredId`, `pageOnly`, `rows`; `PageView.pluginId`; `SettingsPlugins.onRefreshed` (every inventory read, the epoch signal: `Body` calls `slots.fence`); `ScopeSession.validate`. Policies and group slots of the host never answer a plugin's page (their keys are host ids).
- **Fixture plugin example** `ui-next/plugins/fixture/src/entry-settings-views.tsx` (a swatch editor and a board page), drawn by the real Settings in `settings-views.test.tsx` and in the probe fixture (`settings-fixture.tsx`: `&plugins=views`, `&views=fail`).

## Security tests (X2) and the negative controls (rule 28)

Each guard was removed in turn and the test named for it went red (run with the fault, restored after):

| Guard removed | Test that goes red |
| --- | --- |
| declared-id check of `ScopedSettings` | `gives a page only the settings it declares…`, `refuses an id the page does not declare…` |
| epoch check at the head of each call | `refuses every call of a page after the plugins changed…`, `refuses every call, and stops listening, once its epoch has ended` |
| epoch check after the awaited write | `does not let a write that was in flight across a reload report success to the old plugin` |
| secret as presence only | `tells a secret as whether one is held, and nothing of it ever…` |
| `slotKeyOf` rejecting `host:` / foreign names | `names nothing on a plugin's page for a host slot…`, `never lets a plugin page name the host's slots or another plugin's…` |
| failure limit | `keeps the row alive when a view throws…`, `keeps a view that was switched off switched off across a reload` |
| editor `onChange` epoch check | `refuses every call of a page after the plugins changed…` |
| epoch moved by `fence` | `refuses every call…`, `does not let a write that was in flight…` |
| duplicate registration dropped | `draws neither of two views registered under one id` |
| local import deadline | `says it took too long when the bundle does not answer in time` |

Also covered: no bundle imported for a host page, a search or another plugin's page (`runs no plugin code until…`); writes reach the host only through the form (`commits through the host…`); host validation; fallback on import failure, timeout, missing registration, throw; Retry; disable.

## Decision row (for `decisions.md`, supersedes the "settings-section kind is deferred" sentence of A29 for the Settings window)

| A31 | Plugins may contribute custom settings views (DATE, the owner: plugins may contribute custom settings views like JetBrains' `Configurable`, with security handled well): **A plugin may register a custom editor for one of its own settings (`editor: "plugin:<id>"`, placement `settings-editor`) and a custom page for one of its own categories (`page: "plugin:<id>"`, placement `settings-page`) in its bundle's `extensionRegistrations`.** The host loads the plugin's bundle only when a person opens a row or page that declares such a view (never at the window's start, never for search; the bundle is bounded to 4 s), draws the view in the row's control column or the page body (the host owns the label, message lane, revert marker, header and focus order), and falls back to the standard control or rows with the reason and a Retry when the bundle does not load, is slow, does not provide the view or the view throws; a view that throws three times is off for the window's life. **A view reaches only its own plugin's settings:** an editor proposes a value through `onChange`, a page is given one `ScopedSettingsV1` bound to its plugin and its page's declared ids (no host setting, no other plugin's, no `SettingsClient`); every write is the host's own commit (validation, apply on change, restart flags, revert baseline); a secret is told as presence only and never read back. **Epoch fencing and call binding hold (rule 9):** the epoch moves whenever the plugin inventory is read again (plugin installed, reloaded, stopped), the views of the old epoch are refused and unmounted, and the plugin is imported again; bundle integrity is `importBundle`'s. **No consent (A28)**: the view grants no capability the plugin's trusted host-realm code does not already have. Rejected: a cross-origin iframe (breaks the shared kit, theming and focus; R10 says no containment), shadow DOM (no security value), a looser CSP (the window keeps the host's, no `unsafe-eval`). The old `omniview/settings/editor` (`SettingsEditorV1`) is left to the old UI. Built in X1/X2 (`status/settings-x1.md`). |

## Left for others

- The telemetry event `settings.slot.failed` is not declared in `telemetry/registry.yaml` (it needs `task telemetry:gen` and the ingest allow-list); thrown view errors are reported as placement errors of the plugin (`ui.error`, source `placement`) instead.
- No seam-check scenario (rule 37) and no fixture-plugin build entry yet: the fixture bundle is exercised in vitest and the probe fixture, not through `importBundle` over HTTP.
- Rule 36 review: this touches the plugin channel; it needs an independent review before merge.
- 8 tests fail at the base commit as well (`Surface.test.tsx` ×5, `Appearance.test.tsx`, `PrivacySettings.test.tsx` ×2: focus after a search jump; H3Nav's tree rows, per `settings-h4.md`). `ui-next/shell/settings/view/Nav.tsx` fails eslint `no-restricted-imports` at the base too.

Checks: `pnpm vitest run ui-next/shell/settings ui-next/plugins`, `cd packages/omniviewdev-runtime && npx vitest run`, `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json`, `pnpm lint:css`, eslint on the touched files, `GOWORK=off go test ./backend/pkg/plugin/extplace/...`, `node scripts/gen-placements.mjs --check`. Evidence: `/tmp/settings-evidence/X1-plugin-page-{void,light}.png`, `X1-fallback-{void,light}.png`.

## Review fixes (F1 to F4)

- **F1.** The epoch is per plugin. `SettingsPlugin.generation` is `extension.generation | revision | metadata.version | phase` of `PluginManager.ListPlugins` (the host issues `extension.generation` on every load: a reload, an update or a rebuild gives a new one; a stop and start changes `phase` across the events the inventory already listens to). `createPluginPages` remembers each plugin's generation and calls `onReloaded(ids)` only for plugins whose generation changed or that are gone (never for an unchanged read, never for a first sighting); `fence(ids)` moves only those plugins' epochs and resets only their views; `valid(epoch)` compares that plugin's epoch. A plugin reload without any inventory event cannot be seen from here; the listed events and the state-change event cover reload, update, dev reload, recovery and unload.
- **F2.** `ScopedSettings.current()` is a lease made with the object for one mount, form and session: revoked on unmount and replaced (the old one revoked) when the form, session, fields, epoch or handle change.
- **F3.** `subscribe` calls the listener only when the answers of `get` for the declared ids differ (values, and whether a secret is held); a secret draft or an undeclared setting says nothing.
- **F4.** `validate` refuses a secret id and passes the form's visible values to the host's check (`ScopeSession.validate(id, value, values)`).
- Negative controls (named test red when the guard is removed): per-plugin reset, per-plugin bump, change-only fence, removal fence, lease on unmount, lease on rebind, subscribe diff, validate refusing a secret, validate passing values.
- `settings.slot.failed` stays undeclared (needs registry codegen and ingest allow-list): recorded gap.
