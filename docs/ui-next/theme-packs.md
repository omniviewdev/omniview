# Distribute a theme for ui-next

Start with the [Arctic example](../../ui-next/plugins/fixture/theme-pack). The plugin consists of `plugin.yaml` and the JSON family files listed under `themes.families`. It needs no `bin/`, `assets/`, Go module, JavaScript entry point, or UI capability. The manifest's plugin accent is branding, not a window theme.

Give each variant a stable ID and scheme. To inherit, set `extends` to a built-in (`builtin:void`, `builtin:light`) or sibling (`variant:night`) of the same scheme. Omit individual colors to inherit them. Without `extends`, provide every required role in the declared contract. Cross-plugin parents, cycles and chains deeper than three edges (counting the final built-in edge) are invalid.

The [Fjord example](../../ui-next/plugins/fixture/fjord-theme) shows the second form. Both variants share a family `palette`; `dusk` inherits `night`'s link but overrides its accent. Siblings can appear in either order. Palette keys start with a lowercase ASCII letter and contain at most 64 lowercase letters, digits or hyphens. Each palette value is literal `#RRGGBB` or `#RRGGBBAA`. Each [color role](../../packages/kit/tokens/manifest.ts) accepts a literal or one whole reference such as `"{palette.foam}"`. Palette entries cannot reference other entries. Tints follow the resolved hue and surface unless a variant or its parent supplied that tint explicitly.

Each file supports at most eight variants, 256 palette entries, 2,048 combined declared palette and role entries, and 256 KiB. The optional `$schema` identifies the SDK's `schema/theme/v1.json`; the host never fetches it. Schema validation checks the shape; installation and marketplace admission also check names, references, base schemes and cycles. Do not ship CSS, scripts, fonts, selectors, or remote assets.

### Start from the command line

`ov-theme` is the SDK’s standalone author tool. In a host checkout, `omniview-dev theme` exposes the same commands.

```sh
ov-theme new tideglass --variants dark,light,hc-dark,hc-light
ov-theme lint tideglass --json
ov-theme report tideglass
ov-theme preview tideglass
ov-theme pack tideglass
```

Use `report` to distinguish authored, inherited and derived roles. Use `preview` to render the actual gallery for every variant. A recipient needs only the archive, not the author tools. A high-contrast variant has separate selected-text, fill and edge paints: keep text readable on the fill and make `border-control` distinguish the selected row from its neighbors.

### Customize and share a personal theme

In ui-next, open **Settings → Appearance → Customize**. Start from a built-in or installed variant. The editor changes a personal family, never the installed pack. Edit a palette entry to update every linked role, or override one role directly. Use the gallery to inspect the draft before saving.

Personal families live under `themes/<family-id>.theme.json` in the host’s state directory. Renaming changes the display name, not the file’s ID. A personal theme can inherit an installed plugin variant. Removing that plugin uses the scheme default; installing it again restores inheritance.

For sharing, export from the desktop editor and choose a destination directory. The new plugin folder contains `plugin.yaml` and a standalone family. It does not require the original plugin or a binary. Run `omniview-dev theme lint <folder>` before packaging; add `--json` for structured results. The author lint command needs Node, but the installed theme does not. Personal themes, portable packs and built-in palettes must meet the same required contrast thresholds.

### Color contract

Use `"contract": 3` for new families. The contract includes focus rings, terminal chrome and 16 ANSI colors, seven status inks and tints, data hues and chart axes, graph paint, and diff colors. The [token manifest](../../packages/kit/tokens/manifest.ts) lists exact names. A role's availability in the contract does not mean every view has migrated; see the [consumer tracker](status/theme-packs-requirements.md).

Use `data-purple` and `data-cyan` rather than `chart-purple` and `chart-teal`. The host upgrades old spellings before inheritance. It rejects a variant declaring both names for the same color. Contract 2 uses the old vocabulary; new roles derive from the resolved palette. Unknown contract versions are rejected rather than guessed.

Fjord Dusk sets `ansi-red` without changing the UI error color or `ansi-bright-red`. Terminal background, cursor and selection are independent overrides too.

### Style, shape and material

Use `author: { "name": "…", "url": "https://…" }` and `description` on the family. These fields are metadata, not asset requests. On a variant, `syntaxStyle` maps syntax roles to `normal`, `bold`, `italic`, `underline`, or combinations in **bold italic underline** order. Omit a style to inherit it. Use `normal` to clear an inherited style. These rules apply to Monaco's built-in languages and plugin-defined language tokens.

Set `presets.shape` to `default`, `sharp`, or `round`. Set `material` to `any` or `opaque-only`. Forcing opaque paint does not overwrite the user's material preference. Set `contrast` to `high` to request the stricter accessibility policy. The [Signal family](../../ui-next/plugins/fixture/status-pack/themes/signal.theme.json) combines these declarations with independent graph and status colors.

Set `shadow-color` to change the ink of popup and tooltip shadows without changing their size or blur. Themes that omit this role inherit it or use the kit's black default.

### Check contrast

Validate the JSON against the SDK schema, then call `compileThemeVariant(family, variantId, { owner: pluginId })` from `@omniviewdev/kit/theme` for each variant. The compiler needs no browser. Check `ok`; `report.roles` distinguishes authored colors, inherited colors and derivations. Required contrast failures prevent registration in the UI, even when the archive passes structural validation. Older sparse packs may need overrides for colors inherited from built-ins. WCAG ratios use the actual layered paint; CIE76 and simulated color-vision warnings identify colors that may be hard to distinguish. Warnings alone do not block selection.

Run `pnpm --filter @omniviewdev/kit run contrast:audit` in the host checkout to see built-in results. Add `--json` for measurements. A built-in contrast error or warning fails CI. For personal and published themes, warnings remain advisory. Informational exemptions do not fail either check.

### Theme graphs and charts

The [Signal example](../../ui-next/plugins/fixture/status-pack/themes/signal.theme.json) separates graph structure from chart series and status. Set `graph-canvas` for a live graph and `graph-canvas-past` for a historical view. Use `graph-edge`, `graph-edge-weak`, `graph-ring`, and `graph-selected` for connections, rings, and selection.

Use the seven `data-*` hues for categories and `chart-grid` and `chart-axis` for guides. Set `tint-*` only if a category needs an explicit fill instead of its derived tint. A category named red is not an error: use `data-red` for the series and `status-error` for an error state. Changing series colors does not require changing plugin branding, links, or control focus colors.

### Theme a plugin status

Set a shared role such as `status-error` to change the error glyph across plugins. Set `status-error-tint` independently for surfaces. To change one plugin's more specific state, use `pluginColors` in the variant. The [Signal example](../../ui-next/plugins/fixture/status-pack/themes/signal.theme.json) sets all seven status inks and one refinement:

```json
"pluginColors": {
  "fixture-a-ok": { "status-crashloop": "{palette.orchid}" }
}
```

Use the declaring plugin's ID, not the theme pack's ID. Owner and role names each start with a lowercase ASCII letter. Each allows lowercase letters, digits and hyphens, up to 64 characters. Values are hex literals or family palette references. Each leaf counts toward the file's 2,048-entry limit. A child can replace one leaf without losing the owner's other colors.

The plugin declares `refines: "status-error"` and supplies the handle to its status component. The glyph and accessible state word retain their meaning. Only its ink changes: the theme override wins, followed by the plugin's scheme default, then the shared status ink. An override needs no installed target plugin at theme installation time.

On a running ui-next host, `?screen=parts&installedThemes&part=Status` includes installed variants in the gallery's **Next theme** control.

To distribute locally, archive the **contents**, not the containing directory. For the example:

```sh
cd ui-next/plugins/fixture/theme-pack
COPYFILE_DISABLE=1 tar -czf /tmp/arctic.tar.gz plugin.yaml themes/arctic.theme.json
```

Install the archive through Plugins in the next host. To use the source folder directly, choose **Add a plugin → Link a development folder…** in the desktop app. Neither path needs a registry. In **Settings → Appearance**, pick a variant from its family. Installation alone does not change the current theme. **Follow System** lets you choose light and dark themes separately. When the OS requests more contrast, the window prefers an admitted high-contrast variant of that family and scheme. Switching back to fixed mode restores your fixed selection.

Open **Change theme** in the command palette to preview variants. Moving the highlight previews only that window. Escape cancels; confirming saves the selection.

Keep the plugin, family and variant IDs stable across releases. A same-ID update repaints open windows. If a release removes a selected variant, the window tries a same-scheme sibling before the built-in scheme default. The requested ID stays saved, so reinstalling the original variant restores it.

### Submit a theme to a registry

Create the plugin listing under your publisher first. Set `OMNIVIEW_MARKETPLACE_API_KEY` in your environment to a publisher key with the publish scope. From the theme plugin folder, submit one archive for every supported platform:

```sh
ov-theme pack . --out theme.tar.gz
registry-cli submit-theme theme.tar.gz --publisher my-team
```

Use `--registry <api-url>` for a private marketplace. The command submits for validation; it does not report release approval. The registry lints data-only archives, renders the same gallery as `theme preview`, and signs accepted releases. Keep local preview PNGs outside the archive.

For CI with `omniviewdev/publish-plugin-action`, run the theme-aware `registry-cli package` from a checkout of your theme and stage the target files under the names expected by the action:

```sh
registry-cli package . --out build
mkdir -p release
for archive in build/*.tar.gz; do
  cp "$archive" "release/arctic-${archive##*/}"
done
```

Set the action's `artifact-path` to `release`, `plugin-id` to the manifest ID, and `version` to the manifest version. Replace `arctic` in the filenames for your plugin. List the target keys in `architectures`, for example `darwin_arm64,linux_amd64,windows_amd64`. These files contain identical data; they do not require architecture-specific builds. Use normal marketplace submission and signing, not the CLI's legacy `--publish` bucket index. Both the marketplace worker and ui-next host must support theme packs. Local installation does not need a registry.

### Install from a private registry

In **Settings → Extensions → Plugin registries**, add the registry name and URL. For a team that signs its own packages, enter its Ed25519 public key. Confirm the key fingerprint with your administrator using a separate trusted channel. Leaving the key blank trusts Omniview’s marketplace keys, not arbitrary keys returned by that URL.

If authentication is required, save the reader token in the native app. Omniview uses the OS credential store; it does not put the token in the theme pack or team settings. The browser-server host supports tokenless registries without substituting file storage for the keychain.

In **Plugins → Marketplace**, select the registry and open the theme. **Try theme** previews a variant in the current window without installing it. Closing the preview or restarting restores the saved appearance. Installing verifies the reviewed archive and records its registry source. A local archive remains installable without a registry and is marked unsigned.

### Share a theme selection with a team

Install the signed theme pack from the team's registry first. Share a settings file containing only the stable appearance IDs, not the registry token or a copy of `settings.db`. For example, `team-appearance.json` for the SDK Windward pack:

```json
{
  "appearance.themeMode": "system",
  "appearance.themeDark": "plugin:windward/windward/dark",
  "appearance.themeLight": "plugin:windward/windward/light"
}
```

Apply it to a running ui-next development workspace through the [settings CLI](../development-cli.md):

```sh
omniview-dev settings set-many --workspace "$WORKSPACE" --scope host --values - --wait < team-appearance.json
```

This selects variants; it does not install a pack, grant registry trust, or lock users out of changing their appearance.
