# Plugin settings: pages, groups and custom views

Use a plugin SDK that has the settings metadata (v0.54.0) with a host that draws it. A host or plugin on an older side keeps working: an old plugin shows as one page, and an old host ignores the new fields.

A plugin declares its settings in Go. The host draws them as native rows, so most plugins write no UI. Write a custom view (last section) only for a control or page the schema cannot say.

## Declare one page

`PluginOpts.Settings` is shorthand for one page. A setting with no `Order` takes its position in the list.

```go
sdk.PluginOpts{
    Settings: []settings.Setting{
        {ID: "timeout", Label: "Request timeout", Description: "How long a request may take.",
            Type: settings.Integer, Default: 30, Unit: "s", Min: ptr(1.0), Max: ptr(300.0)},
    },
}
```

Setting ids are unique across the whole plugin, not only a page. Stored values do not move when you add pages or groups.

## Declare pages and groups

Use `PluginOpts.SettingsPages`, in display order, instead of `Settings` (not both). The first page is the plugin's root page, id `plugin`. Every other page sets `Parent` to `plugin` or to another of the plugin's pages.

```go
SettingsPages: []settings.Category{
    {
        ID: "plugin", Label: "Kubernetes",
        Groups: []settings.Group{
            {ID: "requests", Label: "Requests", Order: 1},
            {ID: "retries", Label: "Retries", Parent: "requests", Collapsed: true},
        },
        Settings: map[string]settings.Setting{
            "timeout": {ID: "timeout", Label: "Request timeout", Type: settings.Integer, Group: "requests", Order: 1},
        },
    },
    {ID: "logs", Label: "Logs", Parent: "plugin", Order: 2, Keywords: []string{"tail", "stream"}},
}
```

- Page: `ID`, `Label`, `Description`, `Parent`, `Order`, `Keywords`. A page with no settings and child pages becomes a landing page that lists them.
- Group: a titled separator in the page. `Label` is Title Case, at most four words. `Parent` nests a group in another group of the same page (depth at most 2). `Collapsed` folds it by default. `Order` sorts siblings; ties sort by label. `VisibleWhen` hides it.
- A setting with `Group` empty sits at the top of the page, under no header. A group that holds no visible row draws nothing.
- Sorting is `Order` ascending, then label. Give `Order` when the label order is not the order you want.
- `NewCategory(id, label, settings...)` builds a page whose settings keep their declared order.

The host rejects a page whose group ids do not exist, whose `Setting.Group` names no group, whose condition names no sibling, whose group depth is over 2, or whose `Parent` page does not exist or loops.

## How a setting looks

| Field | Effect |
| --- | --- |
| `Type` | The control: `Toggle` (switch), `Select`, `MultiSelect`, `Integer`, `Float`, `Color`, `Text` (with `FileSelection` for a path, `Display: list` for an array), `Password`. `DateTime` is not drawn yet. |
| `Display` | A hint: `segmented`, `slider`, `radio`, `textarea`, `list`, `color`, `mono`. An unknown value draws the type's control. |
| `Options` | Choices. An option may set `Disabled` and `Group` (a select draws groups as `optgroup`). |
| `Placeholder`, `Unit`, `Min`, `Max`, `Step` | Hints for the control. They are not validation: write a `Validator`. |
| `Keywords` | Extra search terms. Page titles, group labels, labels, descriptions and keywords are searchable without loading your bundle. |
| `Advanced` | Rarely needed. A group of only advanced settings starts folded. |
| `Deprecated` | A message. The row is hidden unless the value differs from the default; then it shows the message. |
| `RequiresRestart` | The row says a restart is needed. |
| `Sensitive`, `Password` | The value is never sent to the page: the row says "Saved" or not. |

Settings apply when the person changes them. There is no Save. A row that differs from its default shows a start bar and a Reset button, and the page shows "Revert changes" for the session.

## Conditions

`VisibleWhen` hides a setting or group unless the condition holds. `EnabledWhen` greys a setting out; `DisabledReason` says why.

```go
{ID: "proxyURL", Label: "Proxy URL", Type: settings.Text,
    VisibleWhen: &settings.Condition{Setting: "proxyMode", Equals: "manual"}},
{ID: "retryLimit", Label: "Retry limit", Type: settings.Integer,
    EnabledWhen:    &settings.Condition{Setting: "retries", Truthy: ptr(true)},
    DisabledReason: "Turn on retries first."},
```

A condition names a sibling setting of the same page by `Setting`, and tests it with `Equals`, `NotEquals`, `In` or `Truthy`. `All` and `Any` combine nested conditions. The host drops a condition that names an undrawn setting or a non-scalar value, rather than guessing.

**Never name a secret setting in a condition.** A condition carries the compared value, so the host drops any condition (on a setting or group) that names a `Sensitive` setting anywhere in its tree.

## Custom views

A custom view is React code in your plugin's bundle. Two kinds exist:

- an **editor** replaces the control of one of your settings; the host still draws the label, help, message, reset marker and focus order;
- a **page** replaces the body of one of your pages.

Declare the setting `Editor: "plugin:<id>"` or the page `Page: "plugin:<id>"`. A page with `PageOnly: true` hides its rows; otherwise they draw below the page. A page must still declare its settings, unless it has none.

Register in the bundle's `extensionRegistrations`. The point ids are `omniview/settings/editor@2` and `omniview/settings/page@1`. An id matches `[A-Za-z0-9][A-Za-z0-9._-]{0,63}`; two entries with one id are both dropped.

```ts
import type { SettingsEditorV2, SettingsPageV1 } from '@omniviewdev/runtime/ui/extensions/v1';

const swatch: SettingsEditorV2 = { schemaVersion: 2, id: 'swatch', editor: SwatchEditor };
const board: SettingsPageV1 = { schemaVersion: 1, id: 'board', page: BoardPage };

export const extensionRegistrations = {
  'omniview/settings/editor@2': [swatch],
  'omniview/settings/page@1': [board],
};
```

The editor gets `SettingsEditorPropsV2`: `settingId`, `setting` (label, description, kind, options, `sensitive`, `requiresRestart`), `value` (`undefined` for a secret), `disabled`, `validation`, `inputId`, `labelledBy`, `describedBy`, `onChange(value)` and `registerFocusTarget(el)`. Put `inputId` on the control, `labelledBy` and `describedBy` on it as `aria-labelledby` and `aria-describedby`, and register the focusable element so a search jump and an error can focus it.

The page gets `{ pageId, settings }`, where `settings` is a `ScopedSettingsV1`: `ids()`, `get(id)`, `set(id, value)` (a promise of `applied`, `unchanged`, `refused`, `invalid`, `failed` or `stale`), `validate(id, value)` and `subscribe(listener)`.

Build the view from `@omniviewdev/kit` so it matches the theme, density and focus rules.

### Security rules

Plugin code is trusted code in the host's window (decision R10). Settings is a high-value surface, so the host limits what a buggy view can do. These rules are enforced by the host. Do not design around them.

1. **Your own settings only.** A view sees only your plugin's settings. A page can reach only the ids its page declares: any other id is refused. A view never receives the host's settings, another plugin's, or the settings client.
2. **Writes are the host's.** `onChange` and `set` go through the host's commit: validation, apply on change, restart flags, revert baseline. A refusal shows in the host's message lane and the value reverts. A view cannot write the store.
3. **Secrets are presence only.** `get` of a secret returns `{ secret: true, present }`. A view may write a new secret and never reads one back. An editor's `value` for a secret is `undefined`, and `validate` refuses a secret id. Do not log, cache or render a secret you typed.
4. **Reload ends your view.** When your plugin is installed, updated, reloaded or stopped, its views unmount and every call from the old epoch fails (`ScopedSettingsStaleError`). Never keep a `settings` object past unmount, and do not retry a stale call. The host imports your bundle again on the next open.
5. **Loaded late, bounded.** The bundle loads only when a person opens a row or page that declares a view. Never for search, for the host's pages or for another plugin's page. Import must finish in 4 s, or the host shows "Custom editor unavailable: took too long. Showing the standard control." with Retry. Do no work at import time.
6. **Fails safe.** An error boundary wraps each view. A missing or throwing view falls back to the standard control, or to your declared rows (an `EmptyState` if the page declares none). A view that throws three times is off until the window closes.
7. **A fixed place.** A view draws only inside the row's control column or the page body. The host owns the header, breadcrumb, Revert and focus order. A view cannot register keybindings or menus from Settings.
8. **No consent prompt** (A28): a view gives you nothing your plugin code does not already have in the window. There is no sandbox; do not rely on one for hostile code.
9. **Always declare a standard form.** The fallback is only as good as your schema: give every custom editor a `Type`, `Label` and `Description`, and every custom page its settings.

A thrown view error is reported as a placement error of your plugin. Test your view with the fixture plugin in `ui-next/plugins/fixture/src/entry-settings-views.tsx` as a model.

Decision: A31 (proposed text in `docs/ui-next/status/settings-summary.md`). Host code: `ui-next/shell/settings/`.
