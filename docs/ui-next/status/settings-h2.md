# settings-h2: adapter maps declared metadata

Branch `wip/settings-h2` (on `wip/settings-c1`). `ui-next/shell/settings/model/adapter.ts` now builds pages and sections from what the host declares; the id tables `PAGE_ORDER`, `APPEARANCE_ORDER`, `LAYOUT_FIELDS`, `NOT_DRAWN`, `THEME_FIELD(S)`, `OWN_EDITOR` and `materialField` are gone.

- Pages sort by `order`, then label; each carries `parent`, `keywords`, `page`, `pageOnly`. Settings sort by `order`, then label (no `byCode`). Plugin scope draws every declared page.
- Groups become nested `SectionSpec`s (`parent`, `order`, `depth`); a section id is `<page>/<group>` (`sectionId`), the page's own section is the page id. An undeclared group falls back to the page; all-advanced groups collapse.
- `visibleWhen`/`enabledWhen` map to the form `Condition` over local ids (`disabledReason` becomes the condition reason). A condition that names an undrawn setting, a secret or a non-scalar value is dropped, never guessed.
- `display`, `editor`, `unit`, `min/max/step`, `placeholder`, `keywords`, `advanced`, option `disabled/group`, `deprecated` (hidden at default, else a warning note) are carried. `FieldSpecView.editor` exposes the editor to views.
- A `host:*` editor other than `host:theme-picker` is left out of generic rows (`notDrawn` reason `elsewhere`); the owning page draws it. A page with such a setting or a custom `page` is still offered.
- Material "reset in progress" is now a field lock set by the session, not a ctx condition.
- `AppearanceGroups` reads the declared sections and the `host:theme-picker` editor instead of id lists (H4 replaces it with generic groups).
- Not done here: the dev-only console warning for an unknown editor (the model is pure; the view's slot registry owns it, H4), plugin child pages in the nav (H4/H5).
- Fixture `testing.ts` mirrors C1's placement, except `textSize` (slider) and `motion` (segmented, layout group), which the existing Appearance tests still pin until H4.

Checks: `pnpm vitest run ui-next/shell/settings ui-next/shell/core/fields`, `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json`.
