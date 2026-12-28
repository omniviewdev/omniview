# Ground the mock in the real app

Paths below are relative to the host checkout unless noted. Re-check them with a targeted search; source moves, this list does not.

## Capture real pixels

Select and observe the running instance with **omniview-instance-verification** first; capture is read-only observation and does not authorize resets or connections. Native MCP `screenshot_dom` returns DOM structure, **not pixels** — it cannot tell you colors, antialiasing or spacing as rendered.

Linux native app on an X display (the local dev setup uses Xvfb `:99`; use the display the instance actually runs on). `$PID` is the owned host process from the instance descriptor:

```sh
DISPLAY=:99 xdotool search --onlyvisible --pid "$PID"     # window id(s)
DISPLAY=:99 import -window "$XID" current.png
```

Browser-mode instance: screenshot the actual `instance.endpoints.browser` URL in a fresh context. Other OSes: use that OS's window capture; do not substitute a DOM dump.

Zoom into regions to read details (header, tab strip, footer, menus):

```sh
convert current.png -crop 900x80+0+0 +repage -scale 200% header-zoom.png
```

## Sample colors

```sh
convert current.png -format '%[hex:p{120,19}]' info:
```

Sample the header, tab strip, content, side panel, field/input backgrounds, borders, muted/strong text and the accent, a few pixels away from edges and text antialiasing. Coordinates are captured pixels (account for device scale). The running theme can differ from raw token values; use **sampled values for surfaces/text** and tokens for radius/motion.

## Theme tokens

- Source: `packages/kit/tokens/manifest.ts` and `themes.ts`, the one token manifest, which generate `packages/kit/src/generated/tokens.css`.
- Layers: `ov.tokens, ov.reset, ov.base, ov.plugin, ov.components, ov.shell`, declared once in `packages/kit/src/styles/layers.css`; the host entry writes `ov.reset` and `ov.shell`.
- Families: colours `--ov-<role>` (for example `--ov-bg-island`), spacing `--ov-spacing-<px>`, radii `--ov-radius-<role>`, type `--ov-fs-N` and `--ov-lh-N`, motion `--ov-duration-short` and `--ov-easing-standard`.

## Real sizes and structure

Use a read-only scout (via **omniview-repo-map**) to collect component names, sizes, shortcuts and routes; put the paths in the issue's implementation notes.

| Concern                                                   | Source                                                                                         |
| --------------------------------------------------------- | ---------------------------------------------------------------------------------------------- |
| Window frame: top row, rail, sidebar, status bar          | `ui-next/shell/{Shell,TopRow,Rail,Sidebar,StatusBar}.tsx` and their `.module.css`              |
| Bar items (what stands in the top row and the status bar) | `ui-next/shell/chrome/`                                                                        |
| Which plugins the rail offers                             | `ui-next/shell/pluginRail.ts`                                                                  |
| Command palette structure                                 | `ui-next/shell/palette/`                                                                       |
| Plugin pages                                              | the contract `packages/omniviewdev-runtime/pages-v1/index.d.ts` and the plugin's own UI source |
| Plugin name/icon                                          | each plugin's `plugin.yaml` (`icon: SiKubernetes`)                                             |

Anything not in source (for example a tab-strip height) is measured from the capture, not guessed.

## Check existing rules before inventing lists

Reuse the app's filters. Example: the rail offers every plugin that contributes and no other (`ui-next/shell/pluginRail.ts`), so a mock that lists a plugin without a contribution is wrong. Likewise use each plugin's real first page rather than an invented landing page.

## Real icons

Plugin icons are react-icons export names from `plugin.yaml`; the app UI uses Lucide (`react-icons/lu`). Extract the real SVGs instead of drawing look-alikes:

```sh
RI="$(readlink -f <install-root>/node_modules/react-icons)"   # package exports block require.resolve('react-icons/package.json')
node .agents/skills/omniview-ui-mocks/scripts/extract-react-icons.mjs \
  --react-icons "$RI" --out ~/omniview/mocks/<topic>/icons.js SiKubernetes SiProxmox LuPlus LuSearch
```

The pack comes from the name prefix (`Si`→`si`, `Lu`→`lu`, `Fa`→`fa`); use `fa6/FaGithub`-style `pack/Name` for packs sharing a prefix (`fa6`, `hi2`, `io5`). Missing names exit non-zero. Output is `window.ICONS = {...};` with kebab-case attributes (except `viewBox`) and `fill="currentColor"` by default.
