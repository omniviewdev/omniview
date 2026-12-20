# settings-h5: SettingRow on the kit SettingsRow, new controls

Branch `wip/settings-h5` (on `wip/settings-int`), worktree `~/Repos/omniviewdev/worktrees/settings-h5`.

- `view/SettingRow.tsx` draws the kit `SettingsRow` (aligned, stacked for list and multiselect): modified bar and reset button (`resetLabel` keeps "Reset <label> to default"), the model's message lane, `restart` note from the field's restart need, `disabledReason`, `readOnly`, `info` tip (`helpAs="tip"`), `matcher` highlight, `flash`, `divider` (the list sets it; the last row leaves it off). The sibling box-shadow divider is gone.
- Kit `SettingsRow` gained optional `info`, `readOnly`, `lane`, `resetLabel` (api report updated). Reset glyph is now `undo`.
- New controls: `MultiselectControl` (checkbox per option, value keeps option order, applies at once), `ColorControl` (swatch + six-hex text, checked by the model). `ListControl` is stacked and as wide as the control column cap. Number controls pass `unit`, `min`, `max`, `step` (tested).
- Adapter draws `multiselect` (needs options and scalar values) and `color` (previously `notDrawn: type`).
- `focusSetting` finds the first tabbable control outside the reset slot (the row has no `control` part any more).
- Hand-off for H4Page: pass `divider` on every row but the last, `matcher` from search, `flash` for a deep link; `Page.module.css` `[data-ov-layout='row']` selector no longer matches (concise rows are `aligned` now).
- Not done: `radio`/`textarea` display hints; `depth` indent of dependent rows (the row supports `depth`, no source for it yet).

Checks: `pnpm vitest run ui-next/shell/settings ui-next/shell/core/fields` (857 pass), `tsc -p tsconfig.app.json`, `tsc -p tsconfig.test.json`, `pnpm --filter @omniviewdev/kit run verify` (api updated).

Evidence (Chromium 1440x900, settings fixture window case with an extra plugin; temporary fixture edit reverted): `/tmp/settings-evidence/H5-controls-{dark,light}.png`, `/tmp/settings-evidence/H5-vs-jetbrains-{dark,light}.png`.

## Dev tools
`/tmp/h5shot.mjs` (Playwright), vite dev on a spare port with `shell/probes/settings-fixture.html?case=window`.
