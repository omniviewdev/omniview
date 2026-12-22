/*
 * The glyph registry: every icon the kit can draw, as data. There is no icon library, no wildcard import and no lookup by an
 * arbitrary string: `IconName` is a closed union and a new glyph is a reviewed change to this file (its bytes are budgeted in
 * docs/ui-next/status/1a.4a.md).
 *
 * A glyph is an artboard and layers. A layer is one <path>: every shape of one paint is merged into it, so a glyph costs one <svg>
 * and one <path> per paint (two elements for every glyph but the four two-tone status glyphs). A paint is `ink` (currentColor: the
 * glyph follows the text colour of its context), a role the artwork pins to a theme token (the chevron grey and the status colours,
 * resolved in Icon.module.css), or a literal colour that is part of the artwork (the white of a status mark).
 *
 * Provenance and licences. The artwork is the design lab's (mock `icons.js`, tree c8e44a445bdbec07ad81d5ec036dd26cc0a8bef0):
 *   - Int UI: JetBrains Int UI icons, pinned at intellij-community c91871ae2864649d952825cff72569e3db0e7ac6. Each entry carries
 *     its own copyright line. Apache License 2.0.
 *   - Lucide: ISC License. The glyphs Lucide derives from Feather carry Feather's MIT notice.
 *   The full texts are in packages/kit/NOTICE.
 * Modified from the mock (Apache-2.0 section 4(b)): neutral paints bind to currentColor; shapes are converted to path data and
 * merged into one path per paint; coordinates are rounded to three decimals; the one stroked rectangle of `copy` is drawn as
 * its outline, and the outline of `undo` (the mock holds the cut-out of a stroke, 1,810 bytes of path data) as the stroke it was cut from;
 * the stroked frame of `list` and ring of `circle-help` are drawn as their outlines, the dark theme's literal fills of `user` are left out
 * (as `folder`'s are), and the mark of `circle-help` is in relative coordinates rounded to two decimals.
 * Each glyph was rasterized beside its original in WebKit and Chromium and matched pixel for pixel; the glyphs of the resource pages
 * (KWA) were compared at 96 px, where merged shapes and outlined strokes differ from the original in edge pixels only.
 */

/** The name of a glyph in the registry: the only icons the kit draws. A new glyph is a new line here and in `GLYPHS`. */
export type IconName =
  | 'activity'
  | 'archive'
  | 'arrow-down'
  | 'arrow-down-to-line'
  | 'arrow-left'
  | 'arrow-right'
  | 'arrow-up'
  | 'arrow-up-from-line'
  | 'arrow-up-wide-narrow'
  | 'badge-check'
  | 'ban'
  | 'beaker'
  | 'bell'
  | 'bell-off'
  | 'blocks'
  | 'bookmark'
  | 'box'
  | 'boxes'
  | 'braces'
  | 'brick-wall'
  | 'bug'
  | 'building-2'
  | 'cable'
  | 'calendar-clock'
  | 'camera'
  | 'case-sensitive'
  | 'chart-column'
  | 'check'
  | 'check-check'
  | 'chevron-down'
  | 'chevron-right'
  | 'chevron-up'
  | 'circle'
  | 'circle-check'
  | 'circle-dashed'
  | 'circle-dashed-check'
  | 'circle-dot'
  | 'circle-half'
  | 'circle-help'
  | 'circle-minus'
  | 'clipboard-check'
  | 'clock'
  | 'close'
  | 'cloud'
  | 'cloud-download'
  | 'cloud-lightning'
  | 'cloud-off'
  | 'code'
  | 'columns'
  | 'compass'
  | 'container'
  | 'copy'
  | 'corner-up-right'
  | 'cpu'
  | 'database'
  | 'dot'
  | 'download'
  | 'ellipsis'
  | 'eraser'
  | 'ethernet-port'
  | 'external-link'
  | 'eye'
  | 'eye-off'
  | 'file-code'
  | 'file-cog'
  | 'file-diff'
  | 'file-json'
  | 'file-text'
  | 'filter-x'
  | 'fingerprint'
  | 'flask-conical'
  | 'folder'
  | 'folder-plus'
  | 'folder-tree'
  | 'gauge'
  | 'git-branch'
  | 'git-compare'
  | 'globe'
  | 'grid-2x2'
  | 'grip-vertical'
  | 'hard-drive'
  | 'hard-drive-download'
  | 'heading'
  | 'heart-pulse'
  | 'history'
  | 'hourglass'
  | 'house'
  | 'inbox'
  | 'info'
  | 'key-round'
  | 'layers'
  | 'layout-dashboard'
  | 'layout-grid'
  | 'layout-list'
  | 'layout-template'
  | 'lightbulb'
  | 'link'
  | 'list'
  | 'list-checks'
  | 'list-filter'
  | 'list-ordered'
  | 'loader'
  | 'loader-circle'
  | 'lock'
  | 'log-in'
  | 'map-pin'
  | 'map-pinned'
  | 'memory-stick'
  | 'message-square'
  | 'minus'
  | 'mouse-pointer-click'
  | 'network'
  | 'octagon-x'
  | 'package'
  | 'paintbrush'
  | 'panel-bottom'
  | 'panel-left'
  | 'panel-right-open'
  | 'paste'
  | 'pause'
  | 'pencil'
  | 'pin'
  | 'play'
  | 'plug'
  | 'plus'
  | 'power'
  | 'power-off'
  | 'puzzle'
  | 'radar'
  | 'refresh'
  | 'regex'
  | 'repeat'
  | 'replace'
  | 'rocket'
  | 'rotate-ccw'
  | 'rotate-cw'
  | 'route'
  | 'ruler'
  | 'scale'
  | 'scaling'
  | 'scroll-text'
  | 'search'
  | 'search-x'
  | 'select-all'
  | 'server'
  | 'server-cog'
  | 'settings'
  | 'settings-2'
  | 'share-2'
  | 'shield'
  | 'shield-alert'
  | 'shield-check'
  | 'shield-half'
  | 'shield-off'
  | 'ship'
  | 'sliders-horizontal'
  | 'split'
  | 'square'
  | 'square-stack'
  | 'square-terminal'
  | 'star'
  | 'star-filled'
  | 'status-error'
  | 'status-info'
  | 'status-success'
  | 'status-warning'
  | 'table'
  | 'tag'
  | 'tags'
  | 'target'
  | 'trash'
  | 'triangle-alert'
  | 'umbrella'
  | 'undo'
  | 'unplug'
  | 'user'
  | 'users'
  | 'waypoints'
  | 'webhook'
  | 'whole-word'
  | 'workflow'
  | 'wrap-text'
  | 'wrench'
  | 'zap';

/** What a layer is painted with: `ink` (the text colour of the context), a role the artwork pins to a theme token, or a literal colour of the artwork. */
export type GlyphPaint = 'ink' | 'chevron' | 'success' | 'error' | 'info' | 'warning' | 'warning-mark' | `#${string}`;

/** One <path>: the merged shapes of one paint. A stroke is 1 wide with butt caps and miter joins unless the layer says otherwise. */
export type GlyphLayer = {
  /** Path data, in the units of the artboard. */
  readonly d: string;
  /** The fill; absent means no fill. */
  readonly fill?: GlyphPaint;
  /** The stroke; absent means no stroke. */
  readonly stroke?: GlyphPaint;
  /** The stroke width in artboard units; absent means 1. */
  readonly width?: number;
  readonly cap?: 'round';
  readonly join?: 'round';
  /** Fill with the even-odd rule. */
  readonly evenodd?: true;
};

/** An artboard (its viewBox is `0 0 box box`) and the layers drawn on it, in order. */
export type Glyph = { readonly box: 16 | 24; readonly layers: readonly [GlyphLayer, ...GlyphLayer[]] };

const STAR_PATH = 'M11.525 2.295a.53.53 0 0 1 .95 0l2.31 4.679a2.123 2.123 0 0 0 1.595 1.16l5.166.756a.53.53 0 0 1 .294.904l-3.736 3.638a2.123 2.123 0 0 0-.611 1.878l.882 5.14a.53.53 0 0 1-.771.56l-4.618-2.428a2.122 2.122 0 0 0-1.973 0L6.396 21.01a.53.53 0 0 1-.77-.56l.881-5.139a2.122 2.122 0 0 0-.611-1.879L2.16 9.795a.53.53 0 0 1 .294-.906l5.165-.755a2.122 2.122 0 0 0 1.597-1.16z';

export const GLYPHS: Readonly<Record<IconName, Glyph>> = {
  /* Lucide activity (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuActivity. */
  activity: { box: 24, layers: [{ d: 'M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide archive (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArchive. */
  archive: { box: 24, layers: [{ d: 'M3 3H21A1 1 0 0 1 22 4V7A1 1 0 0 1 21 8H3A1 1 0 0 1 2 7V4A1 1 0 0 1 3 3ZM4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8M10 12h4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/down_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuArrowDown. */
  'arrow-down': { box: 16, layers: [{ d: 'M12.354 9.654C12.549 9.458 12.549 9.142 12.354 8.946 12.158 8.751 11.842 8.751 11.646 8.946L8.5 12.093 8.5 2.5C8.5 2.224 8.276 2 8 2 7.724 2 7.5 2.224 7.5 2.5L7.5 12.093 4.354 8.946C4.158 8.751 3.842 8.751 3.646 8.946 3.451 9.142 3.451 9.458 3.646 9.654L7.646 13.654 8 14.007 8.354 13.654 12.354 9.654Z', fill: 'ink', evenodd: true }] },
  /* Lucide arrow-down-to-line (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowDownToLine. */
  'arrow-down-to-line': { box: 24, layers: [{ d: 'M12 17V3M6 11l6 6 6-6M19 21H5', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/left_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuArrowLeft. */
  'arrow-left': { box: 16, layers: [{ d: 'M6.346 3.646C6.542 3.451 6.858 3.451 7.053 3.646 7.249 3.842 7.249 4.158 7.053 4.354L3.904 7.504 13.504 7.504C13.78 7.504 14.004 7.727 14.004 8.004 14.004 8.28 13.78 8.504 13.504 8.504L3.911 8.504 7.054 11.646C7.249 11.842 7.249 12.158 7.054 12.354 6.858 12.549 6.542 12.549 6.346 12.354L2.346 8.354 1.993 8 2.346 7.646 6.346 3.646Z', fill: 'ink', evenodd: true }] },
  /* Int UI general/right_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuArrowRight. */
  'arrow-right': { box: 16, layers: [{ d: 'M9.654 12.354C9.458 12.549 9.142 12.549 8.946 12.354 8.751 12.158 8.751 11.842 8.946 11.646L12.089 8.504 2.496 8.504C2.22 8.504 1.996 8.28 1.996 8.004 1.996 7.727 2.22 7.504 2.496 7.504L12.096 7.504 8.946 4.354C8.751 4.158 8.751 3.842 8.946 3.646 9.142 3.451 9.458 3.451 9.654 3.646L13.654 7.646 14.007 8 13.654 8.354 9.654 12.354Z', fill: 'ink', evenodd: true }] },
  /* Int UI general/up_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuArrowUp. */
  'arrow-up': { box: 16, layers: [{ d: 'M12.354 6.346C12.549 6.542 12.549 6.858 12.354 7.054 12.158 7.249 11.842 7.249 11.646 7.054L8.5 3.907 8.5 13.507C8.5 13.783 8.276 14.007 8 14.007 7.724 14.007 7.5 13.783 7.5 13.507L7.5 3.907 4.354 7.054C4.158 7.249 3.842 7.249 3.646 7.054 3.451 6.858 3.451 6.542 3.646 6.346L7.646 2.346 8 1.993 8.354 2.346 12.354 6.346Z', fill: 'ink', evenodd: true }] },
  /* Lucide arrow-up-from-line (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowUpFromLine. */
  'arrow-up-from-line': { box: 24, layers: [{ d: 'M18 9l-6-6-6 6M12 3v14M5 21h14', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide arrow-up-wide-narrow (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowUpWideNarrow. */
  'arrow-up-wide-narrow': { box: 24, layers: [{ d: 'M3 8l4-4 4 4M7 4v16M11 12h10M11 16h7M11 20h4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide badge-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBadgeCheck. */
  'badge-check': { box: 24, layers: [{ d: 'M3.85 8.62a4 4 0 0 1 4.78-4.77 4 4 0 0 1 6.74 0 4 4 0 0 1 4.78 4.78 4 4 0 0 1 0 6.74 4 4 0 0 1-4.77 4.78 4 4 0 0 1-6.75 0 4 4 0 0 1-4.78-4.77 4 4 0 0 1 0-6.76ZM9 12l2 2 4-4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide ban (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBan. */
  ban: { box: 24, layers: [{ d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM4.9 4.9l14.2 14.2', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide beaker (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBeaker. */
  beaker: { box: 24, layers: [{ d: 'M4.5 3h15M6 3v16a2 2 0 0 0 2 2h8a2 2 0 0 0 2-2V3M6 14h12', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI toolwindows/notifications.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuBell. */
  bell: { box: 16, layers: [{ d: 'M6.957 14.458H9.049C8.993 14.587 8.912 14.706 8.811 14.808C8.596 15.022 8.306 15.142 8.003 15.142C7.7 15.142 7.41 15.022 7.195 14.808C7.094 14.706 7.013 14.587 6.957 14.458Z', stroke: 'ink', width: 0.916 }, { d: 'M3.947 8.224C3.982 8.154 4 8.078 4 8V6C4 4.293 4.571 3.185 5.324 2.5C6.088 1.805 7.087 1.502 8.001 1.5H8.009C8.923 1.502 9.919 1.805 10.68 2.5C11.431 3.184 12 4.292 12 6V8C12 8.078 12.018 8.154 12.053 8.224L13.849 11.816C14.006 12.131 13.778 12.5 13.427 12.5H2.573C2.222 12.5 1.994 12.131 2.151 11.816L3.947 8.224Z', stroke: 'ink', join: 'round' }] },
  /* Lucide bell-off (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBellOff. */
  'bell-off': { box: 24, layers: [{ d: 'M8.7 3A6 6 0 0 1 18 8a21.3 21.3 0 0 0 .6 5M17 17H3s3-2 3-9a4.67 4.67 0 0 1 .3-1.7M10.3 21a1.94 1.94 0 0 0 3.4 0M2 2l20 20', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide blocks (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBlocks. */
  blocks: { box: 24, layers: [{ d: 'M15 3H20A1 1 0 0 1 21 4V9A1 1 0 0 1 20 10H15A1 1 0 0 1 14 9V4A1 1 0 0 1 15 3ZM10 21V8a1 1 0 0 0-1-1H4a1 1 0 0 0-1 1v12a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-5a1 1 0 0 0-1-1H3', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide bookmark (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBookmark. */
  bookmark: { box: 24, layers: [{ d: 'M19 21l-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v16Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide box (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBox. */
  box: { box: 24, layers: [{ d: 'M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16ZM3.3 7l8.7 5 8.7-5M12 22V12', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide boxes (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBoxes. */
  boxes: { box: 24, layers: [{ d: 'M2.97 12.92A2 2 0 0 0 2 14.63v3.24a2 2 0 0 0 .97 1.71l3 1.8a2 2 0 0 0 2.06 0L12 19v-5.5l-5-3-4.03 2.42ZM7 16.5l-4.74-2.85M7 16.5l5-3M7 16.5v5.17M12 13.5V19l3.97 2.38a2 2 0 0 0 2.06 0l3-1.8a2 2 0 0 0 .97-1.71v-3.24a2 2 0 0 0-.97-1.71L17 10.5l-5 3ZM17 16.5l-5-3M17 16.5l4.74-2.85M17 16.5v5.17M7.97 4.42A2 2 0 0 0 7 6.13v4.37l5 3 5-3V6.13a2 2 0 0 0-.97-1.71l-3-1.8a2 2 0 0 0-2.06 0l-3 1.8ZM12 8L7.26 5.15M12 8l4.74-2.85M12 13.5V8', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide braces (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBraces. */
  braces: { box: 24, layers: [{ d: 'M8 3H7a2 2 0 0 0-2 2v5a2 2 0 0 1-2 2 2 2 0 0 1 2 2v5c0 1.1.9 2 2 2h1M16 21h1a2 2 0 0 0 2-2v-5c0-1.1.9-2 2-2a2 2 0 0 1-2-2V5a2 2 0 0 0-2-2h-1', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide brick-wall (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBrickWall. */
  'brick-wall': { box: 24, layers: [{ d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM12 9v6M16 15v6M16 3v6M3 15h18M3 9h18M8 15v6M8 3v6', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide bug (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBug. */
  bug: { box: 24, layers: [{ d: 'M8 2l1.88 1.88M14.12 3.88L16 2M9 7.13v-1a3.003 3.003 0 1 1 6 0v1M12 20c-3.3 0-6-2.7-6-6v-3a4 4 0 0 1 4-4h4a4 4 0 0 1 4 4v3c0 3.3-2.7 6-6 6M12 20v-9M6.53 9C4.6 8.8 3 7.1 3 5M6 13H2M3 21c0-2.1 1.7-3.9 3.8-4M20.97 5c0 2.1-1.6 3.8-3.5 4M22 13h-4M17.2 17c2.1.1 3.8 1.9 3.8 4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide building-2 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBuilding2. */
  'building-2': { box: 24, layers: [{ d: 'M6 22V4a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v18ZM6 12H4a2 2 0 0 0-2 2v6a2 2 0 0 0 2 2h2M18 9h2a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2h-2M10 6h4M10 10h4M10 14h4M10 18h4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide cable (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCable. */
  cable: { box: 24, layers: [{ d: 'M17 21v-2a1 1 0 0 1-1-1v-1a2 2 0 0 1 2-2h2a2 2 0 0 1 2 2v1a1 1 0 0 1-1 1M19 15V6.5a1 1 0 0 0-7 0v11a1 1 0 0 1-7 0V9M21 21v-2h-4M3 5h4V3M7 5a1 1 0 0 1 1 1v1a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a1 1 0 0 1 1-1V3', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide calendar-clock (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCalendarClock. */
  'calendar-clock': { box: 24, layers: [{ d: 'M21 7.5V6a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h3.5M16 2v4M8 2v4M3 10h5M17.5 17.5 16 16.3V14M10 16A6 6 0 1 0 22 16A6 6 0 1 0 10 16Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide camera (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCamera. */
  camera: { box: 24, layers: [{ d: 'M14.5 4h-5L7 7H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2h-3l-2.5-3zM9 13A3 3 0 1 0 15 13A3 3 0 1 0 9 13Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide case-sensitive (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCaseSensitive. */
  'case-sensitive': { box: 24, layers: [{ d: 'M3 15l4-8 4 8M4 13h6M15 12A3 3 0 1 0 21 12A3 3 0 1 0 15 12ZM21 9v6', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide chart-column (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuChartColumn. */
  'chart-column': { box: 24, layers: [{ d: 'M3 3v16a2 2 0 0 0 2 2h16M18 17V9M13 17V5M8 17v-3', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI actions/checked_dark.svg. Copyright 2000-2024 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuCheck. */
  check: { box: 16, layers: [{ d: 'M2.5 8.25L6 11.75 13.5 4.25', stroke: 'ink', width: 1.5, cap: 'round', join: 'round' }] },
  /* Lucide check-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCheckCheck. */
  'check-check': { box: 24, layers: [{ d: 'M18 6 7 17l-5-5M22 10l-7.5 7.5L13 16', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/chevronDown_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuChevronDown. */
  'chevron-down': { box: 16, layers: [{ d: 'M11.5 6.25L8 9.75 4.5 6.25', stroke: 'chevron', cap: 'round' }] },
  /* Int UI general/chevronRight_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuChevronRight. */
  'chevron-right': { box: 16, layers: [{ d: 'M6 11.5L9.5 8 6 4.5', stroke: 'chevron', cap: 'round' }] },
  /* Int UI general/chevronUp_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuChevronUp. */
  'chevron-up': { box: 16, layers: [{ d: 'M4.5 9.75L8 6.25 11.5 9.75', stroke: 'chevron', cap: 'round' }] },
  /* Lucide circle (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCircle. */
  circle: { box: 24, layers: [{ d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide circle-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCircleCheck. */
  'circle-check': { box: 24, layers: [{ d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM9 12l2 2 4-4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide circle-dashed (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). A ring drawn in eight dashes: what is named and not recorded. */
  'circle-dashed': { box: 24, layers: [{ d: 'M10.1 2.182a10 10 0 0 1 3.8 0M13.9 21.818a10 10 0 0 1-3.8 0M17.609 3.721a10 10 0 0 1 2.69 2.7M2.182 13.9a10 10 0 0 1 0-3.8M20.279 17.609a10 10 0 0 1-2.7 2.69M21.818 10.1a10 10 0 0 1 0 3.8M3.721 6.391a10 10 0 0 1 2.7-2.69M6.391 20.279a10 10 0 0 1-2.69-2.7', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  'circle-dashed-check': { box: 24, layers: [{ d: 'M9 3a10 10 0 0 1 6 0M19 5a10 10 0 0 1 3 6M21 15a10 10 0 0 1-5 6M12 22a10 10 0 0 1-7-3M3 15a10 10 0 0 1 0-6M5 6l1-1M7.5 12l3 3 6-6', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide circle-dot (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCircleDot. */
  'circle-dot': { box: 24, layers: [{ d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM11 12A1 1 0 1 0 13 12A1 1 0 1 0 11 12Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide contrast (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE), drawn with its right half filled: a record that is partly there. */
  'circle-half': { box: 24, layers: [{ d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }, { d: 'M12 18a6 6 0 0 0 0-12z', fill: 'ink', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/questionMark_dark.svg. Copyright 2000-2024 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuCircleHelp. The artwork's one grey (#6F737A) is ink. Its ring, a stroke of 1, is drawn as its outline (radius 6 to 7), so the glyph is one even-odd fill; the mark is in relative coordinates rounded to two decimals, 719 bytes of path data where three decimals in absolute ones are 1,142. */
  'circle-help': { box: 16, layers: [{ d: 'M1 8A7 7 0 1 0 15 8A7 7 0 1 0 1 8ZM2 8A6 6 0 1 0 14 8A6 6 0 1 0 2 8ZM7.59 8.52c.08-.18.18-.34.3-.47.12-.13.27-.29.47-.47.19-.18.34-.33.45-.45.12-.13.21-.27.29-.43.08-.17.11-.36.11-.57 0-.23-.04-.43-.14-.61-.1-.18-.23-.32-.41-.42-.18-.1-.38-.15-.61-.15-.25 0-.47.06-.67.17-.19.11-.34.26-.45.46-.02.05-.05.1-.07.15-.1.28-.33.53-.63.53-.3 0-.55-.24-.49-.54.05-.23.13-.45.25-.65.19-.34.47-.6.83-.79.36-.19.78-.28 1.25-.28.44 0 .84.09 1.18.26.34.17.6.41.79.73.19.31.28.67.27 1.08 0 .31-.04.59-.14.83-.1.24-.22.44-.37.6-.14.16-.32.35-.55.55-.17.15-.3.27-.4.38-.09.1-.17.22-.24.34-.02.04-.03.08-.04.11-.09.28-.29.52-.58.52-.28 0-.54-.23-.5-.52.02-.12.05-.24.1-.36ZM7.25 10.75A.75 .75 0 1 0 8.75 10.75A.75 .75 0 1 0 7.25 10.75Z', fill: 'ink', evenodd: true }] },
  /* Lucide circle-minus (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCircleMinus. */
  'circle-minus': { box: 24, layers: [{ d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM8 12h8', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide clipboard-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuClipboardCheck. */
  'clipboard-check': { box: 24, layers: [{ d: 'M9 2H15A1 1 0 0 1 16 3V5A1 1 0 0 1 15 6H9A1 1 0 0 1 8 5V3A1 1 0 0 1 9 2ZM16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2M9 14l2 2 4-4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/history_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuClock, LuHistory. */
  clock: { box: 16, layers: [{ d: 'M1.5 8A6.5 6.5 0 1 0 14.5 8A6.5 6.5 0 1 0 1.5 8ZM8 5V8L10.5 9.5', stroke: 'ink', cap: 'round', join: 'round' }] },
  /* Int UI general/close_dark.svg. Copyright 2000-2025 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuX. */
  close: { box: 16, layers: [{ d: 'M3.5 12.5L12.5 3.5M12.5 12.5L3.5 3.5', stroke: 'ink', cap: 'round' }] },
  /* Lucide cloud (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Added for the Credentials page: the glyph of a cloud provider's credentials and the one a plugin names as `cloud`. */
  cloud: { box: 24, layers: [{ d: 'M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide cloud-download (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCloudDownload. */
  'cloud-download': { box: 24, layers: [{ d: 'M12 13v8l-4-4M12 21l4-4M4.393 15.269A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 2.436 8.284', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide cloud-lightning (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCloudLightning. */
  'cloud-lightning': { box: 24, layers: [{ d: 'M6 16.326A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 .5 8.973M13 12l-3 5h4l-3 5', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide cloud-off (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCloudOff. */
  'cloud-off': { box: 24, layers: [{ d: 'M2 2l20 20M5.782 5.782A7 7 0 0 0 9 19h8.5a4.5 4.5 0 0 0 1.307-.193M21.532 16.5A4.5 4.5 0 0 0 17.5 10h-1.79A7.008 7.008 0 0 0 10 5.07', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide code (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCode. */
  code: { box: 24, layers: [{ d: 'M16 18L22 12L16 6M8 6L2 12L8 18', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide columns-3 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuColumns3. */
  columns: { box: 24, layers: [{ d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM9 3v18M15 3v18', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide compass (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCompass. */
  compass: { box: 24, layers: [{ d: 'M16.24 7.76l-1.804 5.411a2 2 0 0 1-1.265 1.265L7.76 16.24l1.804-5.411a2 2 0 0 1 1.265-1.265zM2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide container (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuContainer. */
  container: { box: 24, layers: [{ d: 'M22 7.7c0-.6-.4-1.2-.8-1.5l-6.3-3.9a1.72 1.72 0 0 0-1.7 0l-10.3 6c-.5.2-.9.8-.9 1.4v6.6c0 .5.4 1.2.8 1.5l6.3 3.9a1.72 1.72 0 0 0 1.7 0l10.3-6c.5-.3.9-1 .9-1.5ZM10 21.9V14L2.1 9.1M10 14l11.9-6.9M14 19.8v-8.1M18 17.5V9.4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/copy_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuCopy. */
  copy: { box: 16, layers: [{ d: 'M4 3H10A2 2 0 0 1 12 5V12A2 2 0 0 1 10 14H4A2 2 0 0 1 2 12V5A2 2 0 0 1 4 3ZM4 4H10A1 1 0 0 1 11 5V12A1 1 0 0 1 10 13H4A1 1 0 0 1 3 12V5A1 1 0 0 1 4 4ZM5.5 6H8.5A.5 .5 0 0 1 9 6.5V6.5A.5 .5 0 0 1 8.5 7H5.5A.5 .5 0 0 1 5 6.5V6.5A.5 .5 0 0 1 5.5 6ZM5.5 8H8.5A.5 .5 0 0 1 9 8.5V8.5A.5 .5 0 0 1 8.5 9H5.5A.5 .5 0 0 1 5 8.5V8.5A.5 .5 0 0 1 5.5 8ZM5.5 10H8.5A.5 .5 0 0 1 9 10.5V10.5A.5 .5 0 0 1 8.5 11H5.5A.5 .5 0 0 1 5 10.5V10.5A.5 .5 0 0 1 5.5 10ZM11.002 2H11.6C12.373 2 13 2.627 13 3.4V3.911C13.001 3.94 13.002 3.97 13.002 4V11.548C13.606 11.112 14 10.402 14 9.6V3.4C14 2.075 12.925 1 11.6 1H6.4C5.597 1 4.886 1.394 4.45 2H6.4 11.002Z', fill: 'ink', evenodd: true }] },
  /* Lucide corner-up-right (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCornerUpRight. */
  'corner-up-right': { box: 24, layers: [{ d: 'M15 14L20 9L15 4M4 20v-7a4 4 0 0 1 4-4h12', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide cpu (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCpu. */
  cpu: { box: 24, layers: [{ d: 'M6 4H18A2 2 0 0 1 20 6V18A2 2 0 0 1 18 20H6A2 2 0 0 1 4 18V6A2 2 0 0 1 6 4ZM10 9H14A1 1 0 0 1 15 10V14A1 1 0 0 1 14 15H10A1 1 0 0 1 9 14V10A1 1 0 0 1 10 9ZM15 2v2M15 20v2M2 15h2M2 9h2M20 15h2M20 9h2M9 2v2M9 20v2', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide database (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuDatabase. */
  database: { box: 24, layers: [{ d: 'M3 5A9 3 0 1 0 21 5A9 3 0 1 0 3 5ZM3 5V19A9 3 0 0 0 21 19V5M3 12A9 3 0 0 0 21 12', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* A filled dot, drawn for the kit: the live mark. The paint is the text colour of its context, so a tone gives it a colour. */
  dot: { box: 24, layers: [{ d: 'M7 12A5 5 0 1 0 17 12A5 5 0 1 0 7 12Z', fill: 'ink' }] },
  /* Int UI general/moreHorizontal_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuEllipsis. */
  ellipsis: { box: 16, layers: [{ d: 'M2 8A1 1 0 1 0 4 8A1 1 0 1 0 2 8ZM7 8A1 1 0 1 0 9 8A1 1 0 1 0 7 8ZM12 8A1 1 0 1 0 14 8A1 1 0 1 0 12 8Z', fill: 'ink' }] },
  /* Lucide eraser (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuEraser. */
  eraser: { box: 24, layers: [{ d: 'M7 21l-4.3-4.3c-1-1-1-2.5 0-3.4l9.6-9.6c1-1 2.5-1 3.4 0l5.6 5.6c1 1 1 2.5 0 3.4L13 21M22 21H7M5 11l9 9', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide ethernet-port (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuEthernetPort. */
  'ethernet-port': { box: 24, layers: [{ d: 'M15 20l3-3h2a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h2l3 3zM6 8v1M10 8v1M14 8v1M18 8v1', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI ide/externalLink.svg. Copyright 2000-2026 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuExternalLink. */
  'external-link': { box: 16, layers: [{ d: 'M5 5.5C5 5.224 5.224 5 5.5 5H11V10.5C11 10.776 10.776 11 10.5 11C10.224 11 10 10.776 10 10.5V6.707L4.854 11.854C4.658 12.049 4.342 12.049 4.146 11.854C3.951 11.658 3.951 11.342 4.146 11.146L9.293 6H5.5C5.224 6 5 5.776 5 5.5Z', fill: 'ink', evenodd: true }] },
  /* Int UI general/show_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuEye. */
  eye: { box: 16, layers: [{ d: 'M5.5 8A2.5 2.5 0 1 0 10.5 8A2.5 2.5 0 1 0 5.5 8ZM3.348 11.464C2.033 10.55 1.014 9.319 .53 8C1.014 6.681 2.033 5.45 3.348 4.535C4.714 3.585 6.366 3 8 3C9.634 3 11.286 3.585 12.652 4.535C13.967 5.45 14.986 6.681 15.47 8C14.986 9.319 13.967 10.55 12.652 11.464C11.286 12.415 9.634 13 8 13C6.366 13 4.714 12.415 3.348 11.464Z', stroke: 'ink' }] },
  /* Lucide eye-off (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuEyeOff (the Int UI set has no closed eye). */
  'eye-off': { box: 24, layers: [{ d: 'M10.733 5.076a10.744 10.744 0 0 1 11.205 6.575 1 1 0 0 1 0 .696 10.747 10.747 0 0 1-1.444 2.49M14.084 14.158a3 3 0 0 1-4.242-4.242M17.479 17.499a10.75 10.75 0 0 1-15.417-5.151 1 1 0 0 1 0-.696 10.75 10.75 0 0 1 4.446-5.143M2 2l20 20', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide file-code (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFileCode. */
  'file-code': { box: 24, layers: [{ d: 'M10 12.5L8 15l2 2.5M14 12.5l2 2.5-2 2.5M14 2v4a2 2 0 0 0 2 2h4M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide file-cog (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFileCog. */
  'file-cog': { box: 24, layers: [{ d: 'M14 2v4a2 2 0 0 0 2 2h4M3.2 12.9l-.9-.4M3.2 15.1l-.9.4M4.677 21.5a2 2 0 0 0 1.313.5H18a2 2 0 0 0 2-2V7l-5-5H6a2 2 0 0 0-2 2v2.5M4.9 11.2l-.4-.9M4.9 16.8l-.4.9M7.5 10.3l-.4.9M7.5 17.7l-.4-.9M9.7 12.5l-.9.4M9.7 15.5l-.9-.4M3 14A3 3 0 1 0 9 14A3 3 0 1 0 3 14Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide file-diff (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFileDiff. */
  'file-diff': { box: 24, layers: [{ d: 'M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7ZM9 10h6M12 13V7M9 17h6', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide file-json (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFileJson. */
  'file-json': { box: 24, layers: [{ d: 'M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7ZM14 2v4a2 2 0 0 0 2 2h4M10 12a1 1 0 0 0-1 1v1a1 1 0 0 1-1 1 1 1 0 0 1 1 1v1a1 1 0 0 0 1 1M14 18a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1 1 1 0 0 1-1-1v-1a1 1 0 0 0-1-1', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI fileTypes/text_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuFileText. */
  'file-text': { box: 16, layers: [{ d: 'M2.5 12H9.5A.5 .5 0 0 1 10 12.5V12.5A.5 .5 0 0 1 9.5 13H2.5A.5 .5 0 0 1 2 12.5V12.5A.5 .5 0 0 1 2.5 12ZM2.5 6H9.5A.5 .5 0 0 1 10 6.5V6.5A.5 .5 0 0 1 9.5 7H2.5A.5 .5 0 0 1 2 6.5V6.5A.5 .5 0 0 1 2.5 6ZM2.5 9H13.5A.5 .5 0 0 1 14 9.5V9.5A.5 .5 0 0 1 13.5 10H2.5A.5 .5 0 0 1 2 9.5V9.5A.5 .5 0 0 1 2.5 9ZM2.5 3H13.5A.5 .5 0 0 1 14 3.5V3.5A.5 .5 0 0 1 13.5 4H2.5A.5 .5 0 0 1 2 3.5V3.5A.5 .5 0 0 1 2.5 3Z', fill: 'ink' }] },
  /* Lucide filter-x (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFilterX. */
  'filter-x': { box: 24, layers: [{ d: 'M13.013 3H2l8 9.46V19l4 2v-8.54l.9-1.055M22 3l-5 5M17 3l5 5', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide fingerprint (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFingerprint. */
  fingerprint: { box: 24, layers: [{ d: 'M12 10a2 2 0 0 0-2 2c0 1.02-.1 2.51-.26 4M14 13.12c0 2.38 0 6.38-1 8.88M17.29 21.02c.12-.6.43-2.3.5-3.02M2 12a10 10 0 0 1 18-6M2 16h.01M21.8 16c.2-2 .131-5.354 0-6M5 19.5C5.5 18 6 15 6 12a6 6 0 0 1 .34-2M8.65 22c.21-.66.45-1.32.57-2M9 6.8a6 6 0 0 1 9 5.2v2', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide flask-conical (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFlaskConical. */
  'flask-conical': { box: 24, layers: [{ d: 'M10 2v7.527a2 2 0 0 1-.211 .896L4.72 20.55a1 1 0 0 0 .9 1.45h12.76a1 1 0 0 0 .9-1.45l-5.069-10.127A2 2 0 0 1 14 9.527V2M8.5 2h7M7 16h10', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI nodes/folder_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuFolder. Drawn as an outline in the ink colour: the artwork's body fill is the literal #43454A of a dark theme, which is a solid dark shape on a light one. */
  folder: { box: 16, layers: [{ d: 'M8.106 4.346L8.253 4.5H8.467H13C13.828 4.5 14.5 5.172 14.5 6V12.133C14.5 12.953 13.932 13.5 13.367 13.5H2.633C2.068 13.5 1.5 12.953 1.5 12.133V3.867C1.5 3.047 2.068 2.5 2.633 2.5H6.122C6.258 2.5 6.388 2.556 6.483 2.654L8.106 4.346Z', stroke: 'ink' }] },
  /* Int UI actions/newFolder_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuFolderPlus. The plus (the info blue of the mock, a role here) is redrawn with arcs for its quarter circles, 130 bytes where the mock's cubic curves are 370; the body's fill is a literal of the artwork. */
  'folder-plus': {
    box: 16,
    layers: [
      { d: 'M12.5 9a.5.5 0 0 1 .5.5V12h2.5a.5.5 0 0 1 0 1H13v2.5a.5.5 0 0 1-1 0V13H9.5a.5.5 0 0 1 0-1H12V9.5a.5.5 0 0 1 .5-.5Z', fill: 'info', evenodd: true },
      { d: 'M2.633 2C1.731 2 1 2.836 1 3.867V12.133C1 13.164 1.731 14 2.633 14H8V12.5C8 11.672 8.672 11 9.5 11H11V9.5C11 8.672 11.672 8 12.5 8H15V6C15 4.895 14.105 4 13 4L8.467 4L6.843 2.308C6.655 2.111 6.394 2 6.122 2H2.633Z', fill: '#43454A' },
      { d: 'M6.122 3L2.633 3C2.405 3 2 3.258 2 3.867V12.133C2 12.742 2.405 13 2.633 13H8V14H2.633C1.731 14 1 13.164 1 12.133V3.867C1 2.836 1.731 2 2.633 2H6.122C6.394 2 6.655 2.111 6.843 2.308L8.467 4L13 4C14.105 4 15 4.895 15 6V8H14V6C14 5.448 13.552 5 13 5H8.04L6.122 3Z', fill: 'ink' },
    ],
  },
  /* Lucide folder-tree (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFolderTree. */
  'folder-tree': { box: 24, layers: [{ d: 'M20 10a1 1 0 0 0 1-1V6a1 1 0 0 0-1-1h-2.5a1 1 0 0 1-.8-.4l-.9-1.2A1 1 0 0 0 15 3h-2a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1ZM20 21a1 1 0 0 0 1-1v-3a1 1 0 0 0-1-1h-2.9a1 1 0 0 1-.88-.55l-.42-.85a1 1 0 0 0-.92-.6H13a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1ZM3 5a2 2 0 0 0 2 2h3M3 3v13a2 2 0 0 0 2 2h3', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide gauge (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuGauge. */
  gauge: { box: 24, layers: [{ d: 'M12 14l4-4M3.34 19a10 10 0 1 1 17.32 0', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide git-branch (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Added for the Credentials page: the glyph of source control. The line and the two circles are merged into one path, as the other glyphs' shapes are. */
  'git-branch': { box: 24, layers: [{ d: 'M6 3v12M15 6A3 3 0 1 0 21 6A3 3 0 1 0 15 6ZM3 18A3 3 0 1 0 9 18A3 3 0 1 0 3 18ZM18 9a9 9 0 0 1-9 9', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide git-compare (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuGitCompare. */
  'git-compare': { box: 24, layers: [{ d: 'M15 18A3 3 0 1 0 21 18A3 3 0 1 0 15 18ZM3 6A3 3 0 1 0 9 6A3 3 0 1 0 3 6ZM13 6h3a2 2 0 0 1 2 2v7M11 18H8a2 2 0 0 1-2-2V9', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide globe (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuGlobe. */
  globe: { box: 24, layers: [{ d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20M2 12h20', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide grid-2x2 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuGrid2X2. */
  'grid-2x2': { box: 24, layers: [{ d: 'M12 3v18M3 12h18M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide grip-vertical (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuGripVertical. */
  'grip-vertical': { box: 24, layers: [{ d: 'M8 12A1 1 0 1 0 10 12A1 1 0 1 0 8 12ZM8 5A1 1 0 1 0 10 5A1 1 0 1 0 8 5ZM8 19A1 1 0 1 0 10 19A1 1 0 1 0 8 19ZM14 12A1 1 0 1 0 16 12A1 1 0 1 0 14 12ZM14 5A1 1 0 1 0 16 5A1 1 0 1 0 14 5ZM14 19A1 1 0 1 0 16 19A1 1 0 1 0 14 19Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide hard-drive (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHardDrive. */
  'hard-drive': { box: 24, layers: [{ d: 'M22 12L2 12M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11zM6 16L6.01 16M10 16L10.01 16', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide hard-drive-download (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHardDriveDownload. */
  'hard-drive-download': { box: 24, layers: [{ d: 'M12 2v8M16 6l-4 4-4-4M4 14H20A2 2 0 0 1 22 16V20A2 2 0 0 1 20 22H4A2 2 0 0 1 2 20V16A2 2 0 0 1 4 14ZM6 18h.01M10 18h.01', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide heading (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHeading. */
  heading: { box: 24, layers: [{ d: 'M6 12h12M6 20V4M18 20V4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide heart-pulse (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHeartPulse. */
  'heart-pulse': { box: 24, layers: [{ d: 'M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7ZM3.22 12H9.5l.5-1 2 4.5 2-7 1.5 3.5h5.27', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/history_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuHistory. The same artwork as `clock`, under the name of what it means. */
  history: { box: 16, layers: [{ d: 'M1.5 8A6.5 6.5 0 1 0 14.5 8A6.5 6.5 0 1 0 1.5 8ZM8 5V8L10.5 9.5', stroke: 'ink', cap: 'round', join: 'round' }] },
  /* Lucide hourglass (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHourglass. */
  hourglass: { box: 24, layers: [{ d: 'M5 22h14M5 2h14M17 22v-4.172a2 2 0 0 0-.586-1.414L12 12l-4.414 4.414A2 2 0 0 0 7 17.828V22M7 2v4.172a2 2 0 0 0 .586 1.414L12 12l4.414-4.414A2 2 0 0 0 17 6.172V2', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide house (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHouse. */
  house: { box: 24, layers: [{ d: 'M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide inbox (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuInbox. */
  inbox: { box: 24, layers: [{ d: 'M22 12L16 12L14 15L10 15L8 12L2 12M5.45 5.11L2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide info (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). The small i of a details popover. */
  info: { box: 24, layers: [{ d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM12 16v-4M12 8h.01', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide key-round (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuKeyRound. */
  'key-round': { box: 24, layers: [{ d: 'M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }, { d: 'M16 7.5A.5 .5 0 1 0 17 7.5A.5 .5 0 1 0 16 7.5Z', fill: 'ink', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide layers (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLayers. */
  layers: { box: 24, layers: [{ d: 'M12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83ZM22 17.65l-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65M22 12.65l-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide layout-dashboard (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLayoutDashboard. */
  'layout-dashboard': { box: 24, layers: [{ d: 'M4 3H9A1 1 0 0 1 10 4V11A1 1 0 0 1 9 12H4A1 1 0 0 1 3 11V4A1 1 0 0 1 4 3ZM15 3H20A1 1 0 0 1 21 4V7A1 1 0 0 1 20 8H15A1 1 0 0 1 14 7V4A1 1 0 0 1 15 3ZM15 12H20A1 1 0 0 1 21 13V20A1 1 0 0 1 20 21H15A1 1 0 0 1 14 20V13A1 1 0 0 1 15 12ZM4 16H9A1 1 0 0 1 10 17V20A1 1 0 0 1 9 21H4A1 1 0 0 1 3 20V17A1 1 0 0 1 4 16Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide layout-grid (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLayoutGrid. */
  'layout-grid': { box: 24, layers: [{ d: 'M4 3H9A1 1 0 0 1 10 4V9A1 1 0 0 1 9 10H4A1 1 0 0 1 3 9V4A1 1 0 0 1 4 3ZM15 3H20A1 1 0 0 1 21 4V9A1 1 0 0 1 20 10H15A1 1 0 0 1 14 9V4A1 1 0 0 1 15 3ZM15 14H20A1 1 0 0 1 21 15V20A1 1 0 0 1 20 21H15A1 1 0 0 1 14 20V15A1 1 0 0 1 15 14ZM4 14H9A1 1 0 0 1 10 15V20A1 1 0 0 1 9 21H4A1 1 0 0 1 3 20V15A1 1 0 0 1 4 14Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide layout-list (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLayoutList. */
  'layout-list': { box: 24, layers: [{ d: 'M4 3H9A1 1 0 0 1 10 4V9A1 1 0 0 1 9 10H4A1 1 0 0 1 3 9V4A1 1 0 0 1 4 3ZM4 14H9A1 1 0 0 1 10 15V20A1 1 0 0 1 9 21H4A1 1 0 0 1 3 20V15A1 1 0 0 1 4 14ZM14 4h7M14 9h7M14 15h7M14 20h7', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide layout-template (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLayoutTemplate. */
  'layout-template': { box: 24, layers: [{ d: 'M4 3H20A1 1 0 0 1 21 4V9A1 1 0 0 1 20 10H4A1 1 0 0 1 3 9V4A1 1 0 0 1 4 3ZM4 14H11A1 1 0 0 1 12 15V20A1 1 0 0 1 11 21H4A1 1 0 0 1 3 20V15A1 1 0 0 1 4 14ZM17 14H20A1 1 0 0 1 21 15V20A1 1 0 0 1 20 21H17A1 1 0 0 1 16 20V15A1 1 0 0 1 17 14Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide lightbulb (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLightbulb. */
  lightbulb: { box: 24, layers: [{ d: 'M15 14c.2-1 .7-1.7 1.5-2.5 1-.9 1.5-2.2 1.5-3.5A6 6 0 0 0 6 8c0 1 .2 2.2 1.5 3.5.7.7 1.3 1.5 1.5 2.5M9 18h6M10 22h4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide link (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLink. */
  link: { box: 24, layers: [{ d: 'M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/listFiles_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuList. Its frame, a stroke of 1, is drawn as its outline, as `copy`'s is, so the glyph is one even-odd fill. */
  list: { box: 16, layers: [{ d: 'M4 1H12A2 2 0 0 1 14 3V13A2 2 0 0 1 12 15H4A2 2 0 0 1 2 13V3A2 2 0 0 1 4 1ZM4 2H12A1 1 0 0 1 13 3V13A1 1 0 0 1 12 14H4A1 1 0 0 1 3 13V3A1 1 0 0 1 4 2ZM5.5 5H10.5A.5 .5 0 0 1 11 5.5V5.5A.5 .5 0 0 1 10.5 6H5.5A.5 .5 0 0 1 5 5.5V5.5A.5 .5 0 0 1 5.5 5ZM5.5 7.5H10.5A.5 .5 0 0 1 11 8V8A.5 .5 0 0 1 10.5 8.5H5.5A.5 .5 0 0 1 5 8V8A.5 .5 0 0 1 5.5 7.5ZM5.5 10H10.5A.5 .5 0 0 1 11 10.5V10.5A.5 .5 0 0 1 10.5 11H5.5A.5 .5 0 0 1 5 10.5V10.5A.5 .5 0 0 1 5.5 10Z', fill: 'ink', evenodd: true }] },
  /* Lucide list-checks (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuListChecks. */
  'list-checks': { box: 24, layers: [{ d: 'M3 17l2 2 4-4M3 7l2 2 4-4M13 6h8M13 12h8M13 18h8', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide list-filter (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuListFilter. */
  'list-filter': { box: 24, layers: [{ d: 'M3 6h18M7 12h10M10 18h4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide list-ordered (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuListOrdered. */
  'list-ordered': { box: 24, layers: [{ d: 'M10 12h11M10 18h11M10 6h11M4 10h2M4 6h1v4M6 18H4c0-1 2-2 2-3s-1-1.5-2-1', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide loader (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLoader. */
  loader: { box: 24, layers: [{ d: 'M12 2v4M16.2 7.8l2.9-2.9M18 12h4M16.2 16.2l2.9 2.9M12 18v4M4.9 19.1l2.9-2.9M2 12h4M4.9 4.9l2.9 2.9', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide loader-circle (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLoaderCircle. */
  'loader-circle': { box: 24, layers: [{ d: 'M21 12a9 9 0 1 1-6.219-8.56', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/locked_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuLock. */
  lock: { box: 16, layers: [{ d: 'M5 5C5 3.343 6.343 2 8 2C9.657 2 11 3.343 11 5V6C12.105 6 13 6.895 13 8V12C13 13.105 12.105 14 11 14H5C3.895 14 3 13.105 3 12V8C3 6.895 3.895 6 5 6V5ZM10 5V6H6V5C6 3.895 6.895 3 8 3C9.105 3 10 3.895 10 5ZM5 7C4.448 7 4 7.448 4 8V12C4 12.552 4.448 13 5 13H11C11.552 13 12 12.552 12 12V8C12 7.448 11.552 7 11 7H5ZM8 8.5C7.724 8.5 7.5 8.724 7.5 9V11C7.5 11.276 7.724 11.5 8 11.5C8.276 11.5 8.5 11.276 8.5 11V9C8.5 8.724 8.276 8.5 8 8.5Z', fill: 'ink', evenodd: true }] },
  /* Lucide log-in (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLogIn. */
  'log-in': { box: 24, layers: [{ d: 'M15 3h4a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-4M10 17L15 12 10 7M15 12H3', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide map-pin (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMapPin. */
  'map-pin': { box: 24, layers: [{ d: 'M20 10c0 4.993-5.539 10.193-7.399 11.799a1 1 0 0 1-1.202 0C9.539 20.193 4 14.993 4 10a8 8 0 0 1 16 0M9 10A3 3 0 1 0 15 10A3 3 0 1 0 9 10Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide map-pinned (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMapPinned. */
  'map-pinned': { box: 24, layers: [{ d: 'M18 8c0 3.613-3.869 7.429-5.393 8.795a1 1 0 0 1-1.214 0C9.87 15.429 6 11.613 6 8a6 6 0 0 1 12 0M10 8A2 2 0 1 0 14 8A2 2 0 1 0 10 8ZM8.714 14h-3.71a1 1 0 0 0-.948.683l-2.004 6A1 1 0 0 0 3 22h18a1 1 0 0 0 .948-1.316l-2-6a1 1 0 0 0-.949-.684h-3.712', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide memory-stick (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMemoryStick. */
  'memory-stick': { box: 24, layers: [{ d: 'M6 19v-3M10 19v-3M14 19v-3M18 19v-3M8 11V9M16 11V9M12 11V9M2 15h20M2 7a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v1.1a2 2 0 0 0 0 3.837V17a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-5.1a2 2 0 0 0 0-3.837Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide message-square (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMessageSquare. */
  'message-square': { box: 24, layers: [{ d: 'M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/remove_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuMinus. */
  minus: { box: 16, layers: [{ d: 'M1 7.5C1 7.776 1.224 8 1.5 8L13.5 8C13.776 8 14 7.776 14 7.5C14 7.224 13.776 7 13.5 7L1.5 7C1.224 7 1 7.224 1 7.5Z', fill: 'ink', evenodd: true }] },
  /* Lucide mouse-pointer-click (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMousePointerClick. */
  'mouse-pointer-click': { box: 24, layers: [{ d: 'M14 4.1L12 6M5.1 8l-2.9-.8M6 12l-1.9 2M7.2 2.2L8 5.1M9.037 9.69a.498.498 0 0 1 .653-.653l11 4.5a.5.5 0 0 1-.074.949l-4.349 1.041a1 1 0 0 0-.74.739l-1.04 4.35a.5.5 0 0 1-.95.074z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide network (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuNetwork. */
  network: { box: 24, layers: [{ d: 'M17 16H21A1 1 0 0 1 22 17V21A1 1 0 0 1 21 22H17A1 1 0 0 1 16 21V17A1 1 0 0 1 17 16ZM3 16H7A1 1 0 0 1 8 17V21A1 1 0 0 1 7 22H3A1 1 0 0 1 2 21V17A1 1 0 0 1 3 16ZM10 2H14A1 1 0 0 1 15 3V7A1 1 0 0 1 14 8H10A1 1 0 0 1 9 7V3A1 1 0 0 1 10 2ZM5 16v-3a1 1 0 0 1 1-1h12a1 1 0 0 1 1 1v3M12 12V8', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide octagon-x (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuOctagonX. */
  'octagon-x': { box: 24, layers: [{ d: 'M15 9l-6 6M2.586 16.726A2 2 0 0 1 2 15.312V8.688a2 2 0 0 1 .586-1.414l4.688-4.688A2 2 0 0 1 8.688 2h6.624a2 2 0 0 1 1.414.586l4.688 4.688A2 2 0 0 1 22 8.688v6.624a2 2 0 0 1-.586 1.414l-4.688 4.688a2 2 0 0 1-1.414.586H8.688a2 2 0 0 1-1.414-.586zM9 9l6 6', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide package (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPackage. */
  package: { box: 24, layers: [{ d: 'M11 21.73a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73zM12 22V12M3.3 7l7.703 4.734a2 2 0 0 0 1.994 0L20.7 7M7.5 4.27l9 5.15', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide paintbrush (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPaintbrush. */
  paintbrush: { box: 24, layers: [{ d: 'M14.622 17.897l-10.68-2.913M18.376 2.622a1 1 0 1 1 3.002 3.002L17.36 9.643a.5.5 0 0 0 0 .707l.944.944a2.41 2.41 0 0 1 0 3.408l-.944.944a.5.5 0 0 1-.707 0L8.354 7.348a.5.5 0 0 1 0-.707l.944-.944a2.41 2.41 0 0 1 3.408 0l.944.944a.5.5 0 0 0 .707 0zM9 8c-1.804 2.71-3.97 3.46-6.583 3.948a.507.507 0 0 0-.302.819l7.32 8.883a1 1 0 0 0 1.185.204C12.735 20.405 16 16.792 16 15', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide panel-bottom (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPanelBottom. */
  'panel-bottom': { box: 24, layers: [{ d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM3 15h18', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide panel-left (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE): the sidebar's toggle. */
  'panel-left': { box: 24, layers: [{ d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM9 3v18', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide panel-right-open (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPanelRightOpen. */
  'panel-right-open': { box: 24, layers: [{ d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM15 3v18M10 15l-3-3 3-3', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/paste_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuClipboardPaste. */
  paste: { box: 16, layers: [{ d: 'M5.5 6c-.276 0-.5.224-.5.5c0 .276.224.5.5.5h5c.276 0 .5-.224.5-.5c0-.276-.224-.5-.5-.5h-5zM5 8.5c0-.276.224-.5.5-.5h5c.276 0 .5.224.5.5c0 .276-.224.5-.5.5h-5c-.276 0-.5-.224-.5-.5zM5.5 10c-.276 0-.5.224-.5.5c0 .276.224.5.5.5h5c.276 0 .5-.224.5-.5c0-.276-.224-.5-.5-.5h-5zM12 2h-1.085c-.206-.583-.762-1-1.415-1h-3c-.653 0-1.209.417-1.415 1h-1.085c-1.105 0-2 .895-2 2v9c0 1.105.895 2 2 2h8c1.105 0 2-.895 2-2v-9c0-1.105-.895-2-2-2zM4 3h1.085c.206.583.762 1 1.415 1h3c.653 0 1.209-.417 1.415-1h1.085c.552 0 1 .448 1 1v9c0 .552-.448 1-1 1h-8c-.552 0-1-.448-1-1v-9c0-.552.448-1 1-1zM6.5 2c-.276 0-.5.224-.5.5c0 .276.224.5.5.5h3c.276 0 .5-.224.5-.5c0-.276-.224-.5-.5-.5h-3z', fill: 'ink', evenodd: true }] },
  /* Int UI run/pause_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuPause. */
  pause: { box: 16, layers: [{ d: 'M4 2.5H6A.5 .5 0 0 1 6.5 3V13A.5 .5 0 0 1 6 13.5H4A.5 .5 0 0 1 3.5 13V3A.5 .5 0 0 1 4 2.5ZM10 2.5H12A.5 .5 0 0 1 12.5 3V13A.5 .5 0 0 1 12 13.5H10A.5 .5 0 0 1 9.5 13V3A.5 .5 0 0 1 10 2.5Z', stroke: 'ink' }] },
  /* Int UI general/edit_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuPencil. */
  pencil: { box: 16, layers: [{ d: 'M11.597 7.655L13.688 5.56C14.105 5.154 14.1 4.496 13.695 4.086L12.027 2.314L12.022 2.309C11.612 1.9 10.942 1.893 10.533 2.311L8.387 4.444M11.597 7.655L8.387 4.444M11.597 7.655L5.74 13.5H2.5L2.5 10.32L8.387 4.444', stroke: 'ink' }] },
  /* Int UI general/pin_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuPin. The needle is a second subpath of the head's even-odd fill: they do not overlap. */
  pin: { box: 16, layers: [{ d: 'M6.481 5.707L6.267 7.2C6.198 7.688 5.901 8.072 5.536 8.293C4.785 8.748 4.398 9.414 4.199 10H11.802C11.602 9.414 11.215 8.747 10.464 8.293C10.099 8.072 9.802 7.688 9.733 7.2L9.519 5.707C9.391 4.806 10.09 4 11 4V3L5 3V4C5.91 4 6.609 4.806 6.481 5.707ZM5.277 7.059C5.255 7.218 5.156 7.354 5.019 7.437C3.85 8.145 3.358 9.228 3.151 10.014C3.01 10.548 3.448 11 4 11H12C12.552 11 12.99 10.548 12.85 10.014C12.642 9.228 12.15 8.145 10.981 7.437C10.844 7.354 10.745 7.218 10.723 7.059L10.509 5.566C10.467 5.267 10.698 5 11 5C11.552 5 12 4.552 12 4V3C12 2.448 11.552 2 11 2H5C4.448 2 4 2.448 4 3V4C4 4.552 4.448 5 5 5C5.302 5 5.533 5.267 5.491 5.566L5.277 7.059ZM7.5 11H8.5V14.5C8.5 14.776 8.276 15 8 15V15C7.724 15 7.5 14.776 7.5 14.5V11Z', fill: 'ink', evenodd: true }] },
  /* Int UI run/run_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuPlay. */
  play: { box: 16, layers: [{ d: 'M13.5 7.134C14.167 7.519 14.167 8.481 13.5 8.866L4.5 14.062C3.833 14.447 3 13.966 3 13.196L3 2.804C3 2.034 3.833 1.553 4.5 1.938L13.5 7.134Z', fill: '#253627', stroke: 'success' }] },
  /* Lucide plug (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPlug. */
  plug: { box: 24, layers: [{ d: 'M12 22v-5M9 8V2M15 8V2M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/add_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuPlus. */
  plus: { box: 16, layers: [{ d: 'M7.5 1C7.776 1 8 1.224 8 1.5V7H13.5C13.776 7 14 7.224 14 7.5C14 7.776 13.776 8 13.5 8H8V13.5C8 13.776 7.776 14 7.5 14C7.224 14 7 13.776 7 13.5V8H1.5C1.224 8 1 7.776 1 7.5C1 7.224 1.224 7 1.5 7H7V1.5C7 1.224 7.224 1 7.5 1Z', fill: 'ink', evenodd: true }] },
  /* Lucide power (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPower. */
  power: { box: 24, layers: [{ d: 'M12 2v10M18.4 6.6a9 9 0 1 1-12.77.04', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide power-off (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPowerOff. */
  'power-off': { box: 24, layers: [{ d: 'M18.36 6.64A9 9 0 0 1 20.77 15M6.16 6.16a9 9 0 1 0 12.68 12.68M12 2v4M2 2l20 20', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide puzzle (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPuzzle. */
  puzzle: { box: 24, layers: [{ d: 'M15.39 4.39a1 1 0 0 0 1.68-.474 2.5 2.5 0 1 1 3.014 3.015 1 1 0 0 0-.474 1.68l1.683 1.682a2.414 2.414 0 0 1 0 3.414L19.61 15.39a1 1 0 0 1-1.68-.474 2.5 2.5 0 1 0-3.014 3.015 1 1 0 0 1 .474 1.68l-1.683 1.682a2.414 2.414 0 0 1-3.414 0L8.61 19.61a1 1 0 0 0-1.68.474 2.5 2.5 0 1 1-3.014-3.015 1 1 0 0 0 .474-1.68l-1.683-1.682a2.414 2.414 0 0 1 0-3.414L4.39 8.61a1 1 0 0 1 1.68.474 2.5 2.5 0 1 0 3.014-3.015 1 1 0 0 1-.474-1.68l1.683-1.682a2.414 2.414 0 0 1 3.414 0z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide radar (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRadar. */
  radar: { box: 24, layers: [{ d: 'M19.07 4.93A10 10 0 0 0 6.99 3.34M4 6h.01M2.29 9.62A10 10 0 1 0 21.31 8.35M16.24 7.76A6 6 0 1 0 8.23 16.67M12 18h.01M17.99 11.66A6 6 0 0 1 15.77 16.67M10 12A2 2 0 1 0 14 12A2 2 0 1 0 10 12ZM13.41 10.59l5.66-5.66', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/refresh_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuRefreshCw, LuRefreshCcw. */
  refresh: { box: 16, layers: [{ d: 'M2.5 9V8C2.5 4.962 4.962 2.5 8 2.5 9.107 2.5 10.137 2.827 11 3.389M5 12.611C5.863 13.173 6.893 13.5 8 13.5 11.038 13.5 13.5 11.038 13.5 8V7M.5 7.5L2.5 9.5 4.5 7.5M11.5 8.5L13.5 6.5 15.5 8.5', stroke: 'ink', cap: 'round' }] },
  /* Lucide regex (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRegex. */
  regex: { box: 24, layers: [{ d: 'M17 3v10M12.67 5.5l8.66 5M12.67 10.5l8.66-5M9 17a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v2a2 2 0 0 0 2 2h2a2 2 0 0 0 2-2v-2Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide repeat (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRepeat. */
  repeat: { box: 24, layers: [{ d: 'M17 2l4 4-4 4M3 11v-1a4 4 0 0 1 4-4h14M7 22l-4-4 4-4M21 13v1a4 4 0 0 1-4 4H3', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide replace (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuReplace. */
  replace: { box: 24, layers: [{ d: 'M14 4a2 2 0 0 1 2-2M16 10a2 2 0 0 1-2-2M20 2a2 2 0 0 1 2 2M22 8a2 2 0 0 1-2 2M3 7l3 3 3-3M6 10V5a3 3 0 0 1 3-3h1M4 14H8A2 2 0 0 1 10 16V20A2 2 0 0 1 8 22H4A2 2 0 0 1 2 20V16A2 2 0 0 1 4 14Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide rocket (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRocket. */
  rocket: { box: 24, layers: [{ d: 'M4.5 16.5c-1.5 1.26-2 5-2 5s3.74-.5 5-2c.71-.84.7-2.13-.09-2.91a2.18 2.18 0 0 0-2.91-.09zM12 15l-3-3a22 22 0 0 1 2-3.95A12.88 12.88 0 0 1 22 2c0 2.72-.78 7.5-6 11a22.35 22.35 0 0 1-4 2zM9 12H4s.55-3.03 2-4c1.62-1.08 5 0 5 0M12 15v5s3.03-.55 4-2c1.08-1.62 0-5 0-5', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide rotate-ccw (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRotateCcw. */
  'rotate-ccw': { box: 24, layers: [{ d: 'M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8M3 3v5h5', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide rotate-cw (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRotateCw. */
  'rotate-cw': { box: 24, layers: [{ d: 'M21 12a9 9 0 1 1-9-9c2.52 0 4.93 1 6.74 2.74L21 8M21 3v5h-5', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide route (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRoute. */
  route: { box: 24, layers: [{ d: 'M3 19A3 3 0 1 0 9 19A3 3 0 1 0 3 19ZM9 19h8.5a3.5 3.5 0 0 0 0-7h-11a3.5 3.5 0 0 1 0-7H15M15 5A3 3 0 1 0 21 5A3 3 0 1 0 15 5Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide ruler (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRuler. */
  ruler: { box: 24, layers: [{ d: 'M21.3 15.3a2.4 2.4 0 0 1 0 3.4l-2.6 2.6a2.4 2.4 0 0 1-3.4 0L2.7 8.7a2.41 2.41 0 0 1 0-3.4l2.6-2.6a2.41 2.41 0 0 1 3.4 0ZM14.5 12.5l2-2M11.5 9.5l2-2M8.5 6.5l2-2M17.5 15.5l2-2', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide scale (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuScale. */
  scale: { box: 24, layers: [{ d: 'M16 16l3-8 3 8c-.87.65-1.92 1-3 1s-2.13-.35-3-1ZM2 16l3-8 3 8c-.87.65-1.92 1-3 1s-2.13-.35-3-1ZM7 21h10M12 3v18M3 7h2c2 0 5-1 7-2 2 1 5 2 7 2h2', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide scaling (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuScaling. */
  scaling: { box: 24, layers: [{ d: 'M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7M14 15H9v-5M16 3h5v5M21 3 9 15', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide scroll-text (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuScrollText. */
  'scroll-text': { box: 24, layers: [{ d: 'M15 12h-5M15 8h-5M19 17V5a2 2 0 0 0-2-2H4M8 21h12a2 2 0 0 0 2-2v-1a1 1 0 0 0-1-1H11a1 1 0 0 0-1 1v1a2 2 0 1 1-4 0V5a2 2 0 1 0-4 0v2a1 1 0 0 0 1 1h3', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/search_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuSearch. */
  search: { box: 16, layers: [{ d: 'M2.5 7A4.5 4.5 0 1 0 11.5 7A4.5 4.5 0 1 0 2.5 7ZM10.199 10.2L13.499 13.496', stroke: 'ink', cap: 'round' }] },
  /* Lucide search-x (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSearchX. */
  'search-x': { box: 24, layers: [{ d: 'M13.5 8.5l-5 5M8.5 8.5l5 5M3 11A8 8 0 1 0 19 11A8 8 0 1 0 3 11ZM21 21l-4.3-4.3', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide text-select, named select-all for what it is used for (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTextSelect (the mock has no select-all glyph). */
  'select-all': { box: 24, layers: [{ d: 'M5 3a2 2 0 0 0-2 2M19 3a2 2 0 0 1 2 2M21 19a2 2 0 0 1-2 2M5 21a2 2 0 0 1-2-2M9 3h1M9 21h1M14 3h1M14 21h1M3 9v1M21 9v1M3 14v1M21 14v1M7 8L15 8M7 12L17 12M7 16L13 16', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide server (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuServer. */
  server: { box: 24, layers: [{ d: 'M4 2H20A2 2 0 0 1 22 4V8A2 2 0 0 1 20 10H4A2 2 0 0 1 2 8V4A2 2 0 0 1 4 2ZM4 14H20A2 2 0 0 1 22 16V20A2 2 0 0 1 20 22H4A2 2 0 0 1 2 20V16A2 2 0 0 1 4 14ZM6 6L6.01 6M6 18L6.01 18', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide server-cog (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuServerCog. */
  'server-cog': { box: 24, layers: [{ d: 'M9 12A3 3 0 1 0 15 12A3 3 0 1 0 9 12ZM4.5 10H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-.5M4.5 14H4a2 2 0 0 0-2 2v4a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-4a2 2 0 0 0-2-2h-.5M6 6h.01M6 18h.01M15.7 13.4l-.9-.3M9.2 10.9l-.9-.3M10.6 15.7l.3-.9M13.6 15.7l-.4-1M10.8 9.3l-.4-1M8.3 13.6l1-.4M14.7 10.8l1-.4M13.4 8.3l-.3.9', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/settings_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuSettings. Written with relative coordinates (the mock's 2,616 bytes of absolute path data are 1,677 here). */
  settings: { box: 16, layers: [{ d: 'M3.227 4.37c-.305.399-.56.838-.757 1.306l.84 1.418c.331.559.331 1.253 0 1.812l-.84 1.418c.197.468.452.907.757 1.306l1.646-.018c.649-.007 1.25.34 1.568.906l.808 1.435c.247.031.499.047.755.047c.256 0 .508-.016.755-.047l.808-1.435c.318-.566.919-.913 1.568-.906l1.647.018c.304-.399.559-.838.756-1.306l-.84-1.418c-.331-.559-.331-1.253 0-1.812l.84-1.418c-.197-.468-.452-.907-.756-1.306l-1.647.018c-.649.007-1.25-.34-1.568-.906l-.808-1.435c-.247-.031-.499-.047-.755-.047c-.256 0-.508.016-.755.047l-.808 1.435c-.318.566-.919.913-1.568.906l-1.646-.018zM10.655 8c0 1.464-1.187 2.651-2.651 2.651c-1.464 0-2.651-1.187-2.651-2.651c0-1.464 1.187-2.651 2.651-2.651c1.464 0 2.651 1.187 2.651 2.651zM4.884 3.388c.284.003.547-.149.686-.397l.868-1.542c.111-.197.302-.339.526-.372c.339-.051.687-.077 1.04-.077c.354 0 .701.026 1.04.077c.224.033.415.175.526.372l.868 1.542c.139.248.403.4.687.397l1.769-.02c.226-.002.443.092.584.269c.432.541.785 1.147 1.043 1.802c.082.21.055.446-.06.64l-.902 1.525c-.145.244-.145.548 0 .792l.902 1.525c.115.194.142.43.06.64c-.258.655-.611 1.261-1.043 1.802c-.141.177-.358.271-.584.269l-1.769-.02c-.284-.003-.548.149-.687.397l-.868 1.542c-.111.197-.302.339-.526.372c-.339.051-.686.077-1.04.077c-.353 0-.701-.026-1.04-.077c-.224-.033-.415-.175-.526-.372l-.868-1.542c-.139-.248-.402-.4-.686-.397l-1.77.02c-.225.002-.443-.092-.584-.269c-.432-.541-.785-1.147-1.043-1.802c-.082-.21-.055-.446.06-.64l.902-1.525c.145-.244.145-.548 0-.792l-.902-1.525c-.115-.194-.142-.43-.06-.64c.258-.655.611-1.261 1.043-1.802c.141-.177.359-.271.584-.269l1.77.02zM9.655 8c0 .912-.739 1.651-1.651 1.651c-.912 0-1.651-.739-1.651-1.651c0-.912.739-1.651 1.651-1.651c.912 0 1.651.739 1.651 1.651z', fill: 'ink', evenodd: true }] },
  /* Lucide settings-2 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSettings2. */
  'settings-2': { box: 24, layers: [{ d: 'M20 7h-9M14 17H5M14 17A3 3 0 1 0 20 17A3 3 0 1 0 14 17ZM4 7A3 3 0 1 0 10 7A3 3 0 1 0 4 7Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide share-2 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShare2. */
  'share-2': { box: 24, layers: [{ d: 'M15 5A3 3 0 1 0 21 5A3 3 0 1 0 15 5ZM3 12A3 3 0 1 0 9 12A3 3 0 1 0 3 12ZM15 19A3 3 0 1 0 21 19A3 3 0 1 0 15 19ZM8.59 13.51L15.42 17.49M15.41 6.51L8.59 10.49', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide shield (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShield. */
  shield: { box: 24, layers: [{ d: 'M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide shield-alert (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShieldAlert. */
  'shield-alert': { box: 24, layers: [{ d: 'M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1zM12 8v4M12 16h.01', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide shield-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShieldCheck. */
  'shield-check': { box: 24, layers: [{ d: 'M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1zM9 12l2 2 4-4', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide shield-half (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShieldHalf. */
  'shield-half': { box: 24, layers: [{ d: 'M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1zM12 22V2', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide shield-off (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShieldOff. */
  'shield-off': { box: 24, layers: [{ d: 'M2 2l20 20M5 5a1 1 0 0 0-1 1v7c0 5 3.5 7.5 7.67 8.94a1 1 0 0 0 .67.01c2.35-.82 4.48-1.97 5.9-3.71M9.309 3.652A12.252 12.252 0 0 0 11.24 2.28a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1v7a9.784 9.784 0 0 1-.08 1.264', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide ship (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShip. */
  ship: { box: 24, layers: [{ d: 'M12 10.189V14M12 2v3M19 13V7a2 2 0 0 0-2-2H7a2 2 0 0 0-2 2v6M19.38 20A11.6 11.6 0 0 0 21 14l-8.188-3.639a2 2 0 0 0-1.624 0L3 14a11.6 11.6 0 0 0 2.81 7.76M2 21c.6 .5 1.2 1 2.5 1 2.5 0 2.5-2 5-2 1.3 0 1.9 .5 2.5 1s1.2 1 2.5 1c2.5 0 2.5-2 5-2 1.3 0 1.9 .5 2.5 1', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide sliders-horizontal (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSlidersHorizontal. */
  'sliders-horizontal': { box: 24, layers: [{ d: 'M21 4H14M10 4H3M21 12H12M8 12H3M21 20H16M12 20H3M14 2V6M8 10V14M16 18V22', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide split (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSplit. */
  split: { box: 24, layers: [{ d: 'M16 3h5v5M8 3H3v5M12 22v-8.3a4 4 0 0 0-1.172-2.872L3 3M15 9l6-6', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide square (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSquare. */
  square: { box: 24, layers: [{ d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide square-stack (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSquareStack. */
  'square-stack': { box: 24, layers: [{ d: 'M4 10c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h4c1.1 0 2 .9 2 2M10 16c-1.1 0-2-.9-2-2v-4c0-1.1.9-2 2-2h4c1.1 0 2 .9 2 2M16 14H20A2 2 0 0 1 22 16V20A2 2 0 0 1 20 22H16A2 2 0 0 1 14 20V16A2 2 0 0 1 16 14Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI fileTypes/shell_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuSquareTerminal, LuTerminal. The screen's fill is a literal of the artwork. */
  'square-terminal': {
    box: 16,
    layers: [
      { d: 'M3 2.5H13A1.5 1.5 0 0 1 14.5 4V12A1.5 1.5 0 0 1 13 13.5H3A1.5 1.5 0 0 1 1.5 12V4A1.5 1.5 0 0 1 3 2.5Z', fill: '#43454A', stroke: 'ink' },
      { d: 'M4 6L6 8L4 10M7.5 10.5H11.5', stroke: 'ink', width: 1.2 },
    ],
  },
  /* Lucide star (ISC; see NOTICE). The mock uses this outline for LuStar and paints the same path solid for LuStarFilled. */
  star: { box: 24, layers: [{ d: STAR_PATH, stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  'star-filled': { box: 24, layers: [{ d: STAR_PATH, fill: 'ink', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI status/error_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: IntUiError. */
  'status-error': {
    box: 16,
    layers: [
      { d: 'M1 8A7 7 0 1 0 15 8A7 7 0 1 0 1 8Z', fill: 'error' },
      { d: 'M9 5C9 4.448 8.552 4 8 4 7.448 4 7 4.448 7 5V7.5C7 8.052 7.448 8.5 8 8.5 8.552 8.5 9 8.052 9 7.5L9 5ZM8 12C8.552 12 9 11.552 9 11 9 10.448 8.552 10 8 10 7.448 10 7 10.448 7 11 7 11.552 7.448 12 8 12Z', fill: '#FFFFFF' },
    ],
  },
  /* Int UI status/info_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: IntUiInfo. */
  'status-info': {
    box: 16,
    layers: [
      { d: 'M1 8A7 7 0 1 0 15 8A7 7 0 1 0 1 8Z', fill: 'info' },
      { d: 'M7 11C7 11.552 7.448 12 8 12 8.552 12 9 11.552 9 11L9 8.5C9 7.948 8.552 7.5 8 7.5 7.448 7.5 7 7.948 7 8.5L7 11ZM8 4C7.448 4 7 4.448 7 5 7 5.552 7.448 6 8 6 8.552 6 9 5.552 9 5 9 4.448 8.552 4 8 4Z', fill: '#FFFFFF' },
    ],
  },
  /* Int UI status/success_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: IntUiSuccess. */
  'status-success': {
    box: 16,
    layers: [
      { d: 'M1 8A7 7 0 1 0 15 8A7 7 0 1 0 1 8Z', fill: 'success' },
      { d: 'M4.5 8L7 10.5 11.5 6', stroke: '#FFFFFF', width: 2, cap: 'round', join: 'round' },
    ],
  },
  /* Int UI status/warning_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: IntUiWarning. */
  'status-warning': {
    box: 16,
    layers: [
      { d: 'M1.276 10.863L6.303 1.989C7.05 .67 8.949 .67 9.696 1.989L14.723 10.863C15.516 12.264 14.505 14 12.896 14H3.103C1.494 14 .483 12.264 1.276 10.863Z', fill: 'warning', evenodd: true },
      { d: 'M9 5C9 4.448 8.552 4 8 4 7.448 4 7 4.448 7 5V7.5C7 8.052 7.448 8.5 8 8.5 8.552 8.5 9 8.052 9 7.5L9 5ZM8 12C8.552 12 9 11.552 9 11 9 10.448 8.552 10 8 10 7.448 10 7 10.448 7 11 7 11.552 7.448 12 8 12Z', fill: 'warning-mark' },
    ],
  },
  /* Int UI nodes/dataTables_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuTable. The frame's fill is a literal of the artwork. */
  table: {
    box: 16,
    layers: [
      { d: 'M3 2.5H13C13.828 2.5 14.5 3.172 14.5 4V12C14.5 12.828 13.828 13.5 13 13.5H3C2.172 13.5 1.5 12.828 1.5 12V4C1.5 3.172 2.172 2.5 3 2.5Z', fill: '#43454A', stroke: 'ink' },
      { d: 'M5.5 3V13M10.5 3V13M2 5.5H14', stroke: 'ink' },
    ],
  },
  /* Lucide tag (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTag. Its dot is filled as well as stroked, as the key's pin is: a paint of its own, so a second layer. */
  tag: { box: 24, layers: [{ d: 'M12.586 2.586A2 2 0 0 0 11.172 2H4a2 2 0 0 0-2 2v7.172a2 2 0 0 0 .586 1.414l8.704 8.704a2.426 2.426 0 0 0 3.42 0l6.58-6.58a2.426 2.426 0 0 0 0-3.42z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }, { d: 'M7 7.5A.5 .5 0 1 0 8 7.5A.5 .5 0 1 0 7 7.5Z', fill: 'ink', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide tags (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTags. Its dot is filled as well as stroked, as the key's pin is: a paint of its own, so a second layer. */
  tags: { box: 24, layers: [{ d: 'M15 5l6.3 6.3a2.4 2.4 0 0 1 0 3.4L17 19M9.586 5.586A2 2 0 0 0 8.172 5H3a1 1 0 0 0-1 1v5.172a2 2 0 0 0 .586 1.414L8.29 18.29a2.426 2.426 0 0 0 3.42 0l3.58-3.58a2.426 2.426 0 0 0 0-3.42z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }, { d: 'M6 9.5A.5 .5 0 1 0 7 9.5A.5 .5 0 1 0 6 9.5Z', fill: 'ink', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide target (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTarget. */
  target: { box: 24, layers: [{ d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM6 12A6 6 0 1 0 18 12A6 6 0 1 0 6 12ZM10 12A2 2 0 1 0 14 12A2 2 0 1 0 10 12Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/delete_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuTrash2. */
  trash: { box: 16, layers: [{ d: 'M7 2H9C9.552 2 10 2.448 10 3H6C6 2.448 6.448 2 7 2ZM5 3C5 1.895 5.895 1 7 1H9C10.105 1 11 1.895 11 3H13C13.552 3 14 3.448 14 4V5V6H13V13C13 14.105 12.105 15 11 15H5C3.895 15 3 14.105 3 13V6H2V5V4C2 3.448 2.448 3 3 3H5ZM11 4H10H6H5H3V5H4H12H13V4H11ZM4 6H12V13C12 13.552 11.552 14 11 14H5C4.448 14 4 13.552 4 13V6ZM6.5 7C6.224 7 6 7.224 6 7.5V11.5C6 11.776 6.224 12 6.5 12C6.776 12 7 11.776 7 11.5V7.5C7 7.224 6.776 7 6.5 7ZM9 7.5C9 7.224 9.224 7 9.5 7C9.776 7 10 7.224 10 7.5V11.5C10 11.776 9.776 12 9.5 12C9.224 12 9 11.776 9 11.5V7.5Z', fill: 'ink', evenodd: true }] },
  /* Int UI status/warningOutline_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuTriangleAlert. */
  'triangle-alert': { box: 16, layers: [{ d: 'M7.173 2.482L2.146 11.357C1.731 12.09 2.26 13 3.103 13H12.896C13.739 13 14.268 12.09 13.853 11.357L8.826 2.482C8.462 1.84 7.537 1.84 7.173 2.482ZM1.276 10.863L6.303 1.989C7.05 .67 8.949 .67 9.696 1.989L14.723 10.863C15.516 12.264 14.505 14 12.896 14H3.103C1.494 14 .483 12.264 1.276 10.863ZM9 5C9 4.448 8.552 4 8 4C7.448 4 7 4.448 7 5V8C7 8.552 7.448 9 8 9C8.552 9 9 8.552 9 8L9 5ZM8 12C8.552 12 9 11.552 9 11C9 10.448 8.552 10 8 10C7.448 10 7 10.448 7 11C7 11.552 7.448 12 8 12Z', fill: 'ink', evenodd: true }] },
  /* Lucide umbrella (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuUmbrella. */
  umbrella: { box: 24, layers: [{ d: 'M22 12a10.06 10.06 1 0 0-20 0ZM12 12v8a2 2 0 0 0 4 0M12 2v1', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/undo_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuUndo2. */
  undo: { box: 16, layers: [{ d: 'M1.5 7.5V10.5H4.5M1.963 10.004C3.433 8.483 6.62 5.488 9.519 5.497C12.452 5.457 14.415 7.529 14.486 10.502', stroke: 'ink', cap: 'round' }] },
  /* Lucide unplug (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuUnplug. */
  unplug: { box: 24, layers: [{ d: 'M19 5l3-3M2 22l3-3M6.3 20.3a2.4 2.4 0 0 0 3.4 0L12 18l-6-6-2.3 2.3a2.4 2.4 0 0 0 0 3.4ZM7.5 13.5L10 11M10.5 16.5L13 14M12 6l6 6 2.3-2.3a2.4 2.4 0 0 0 0-3.4l-2.6-2.6a2.4 2.4 0 0 0-3.4 0Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/user_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock keys: LuUser, LuUserRound. Drawn as its outline in the ink colour, as `folder` is: the artwork's head and body fills are the literal #43454A of a dark theme, which is a solid dark shape on a light one. */
  user: { box: 16, layers: [{ d: 'M10.999 4C10.999 5.657 9.656 7 8 7C6.343 7 5 5.657 5 4C5 2.343 6.343 1 8 1C9.656 1 10.999 2.343 10.999 4ZM10 4C10 5.105 9.104 6 8 6C6.895 6 6 5.105 6 4C6 2.895 6.895 2 8 2C9.104 2 10 2.895 10 4ZM8 8C3.548 8 2.399 11.303 2.103 13.008C2.008 13.552 2.447 14 3 14H13C13.552 14 13.991 13.552 13.897 13.008C13.6 11.303 12.452 8 8 8ZM11.744 10.511C12.408 11.295 12.728 12.255 12.878 13H3.122C3.271 12.255 3.591 11.295 4.256 10.511C4.94 9.704 6.058 9 8 9C9.941 9 11.059 9.704 11.744 10.511Z', fill: 'ink', evenodd: true }] },
  /* Lucide users (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuUsers. */
  users: { box: 24, layers: [{ d: 'M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2M5 7A4 4 0 1 0 13 7A4 4 0 1 0 5 7ZM22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide waypoints (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWaypoints. */
  waypoints: { box: 24, layers: [{ d: 'M9.5 4.5A2.5 2.5 0 1 0 14.5 4.5A2.5 2.5 0 1 0 9.5 4.5ZM10.2 6.3l-3.9 3.9M2 12A2.5 2.5 0 1 0 7 12A2.5 2.5 0 1 0 2 12ZM7 12h10M17 12A2.5 2.5 0 1 0 22 12A2.5 2.5 0 1 0 17 12ZM13.8 17.7l3.9-3.9M9.5 19.5A2.5 2.5 0 1 0 14.5 19.5A2.5 2.5 0 1 0 9.5 19.5Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide webhook (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWebhook. */
  webhook: { box: 24, layers: [{ d: 'M18 16.98h-5.99c-1.1 0-1.95.94-2.48 1.9A4 4 0 0 1 2 17c.01-.7.2-1.4.57-2M6 17l3.13-5.78c.53-.97.1-2.18-.5-3.1a4 4 0 1 1 6.89-4.06M12 6l3.13 5.73C15.66 12.7 16.9 13 18 13a4 4 0 0 1 0 8', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide whole-word (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWholeWord. */
  'whole-word': { box: 24, layers: [{ d: 'M4 12A3 3 0 1 0 10 12A3 3 0 1 0 4 12ZM10 9v6M14 12A3 3 0 1 0 20 12A3 3 0 1 0 14 12ZM14 7v8M22 17v1c0 .5-.5 1-1 1H3c-.5 0-1-.5-1-1v-1', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Lucide wrench (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWrench. */
  wrench: { box: 24, layers: [{ d: 'M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/download_dark.svg. Copyright 2000-2023 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuDownload. Drawn as the strokes the artwork was cut from, as `undo` is: the arrow (a shaft and a head that meets it in a round join) over a tray (two sides and a bottom), each 1 wide with round caps and joins. */
  download: { box: 16, layers: [{ d: 'M8 2.5V10M5.5 8L8 10.5L10.5 8M2.5 10.5V13.5H13.5V10.5', stroke: 'ink', cap: 'round', join: 'round' }] },
  /* Lucide workflow (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWorkflow. */
  workflow: { box: 24, layers: [{ d: 'M5 3H9A2 2 0 0 1 11 5V9A2 2 0 0 1 9 11H5A2 2 0 0 1 3 9V5A2 2 0 0 1 5 3ZM7 11v4a2 2 0 0 0 2 2h4M15 13H19A2 2 0 0 1 21 15V19A2 2 0 0 1 19 21H15A2 2 0 0 1 13 19V15A2 2 0 0 1 15 13Z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
  /* Int UI general/softWrap_dark.svg. Copyright 2000-2022 JetBrains s.r.o. and contributors. Use of this source code is governed by the Apache 2.0 license. Mock key: LuWrapText. Drawn as the strokes the artwork was cut from, as `undo` is: three lines, the second of which turns back on itself in two quarter circles of 2.25 and ends in an arrowhead with a mitered point, each 1 wide with round caps. The strokes sit one pixel higher than the artwork's, which is one pixel low on the 16 artboard, so that the ink is centred as the parts probe asks of every glyph. */
  'wrap-text': { box: 16, layers: [{ d: 'M1.5 2.5H14.5M1.5 7H12.25A2.25 2.25 0 0 1 14.5 9.25A2.25 2.25 0 0 1 12.25 11.5H8.5M10.5 9.5L8.5 11.5L10.5 13.5M1.5 11.5H5.5', stroke: 'ink', cap: 'round' }] },
  /* Lucide zap (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuZap. */
  zap: { box: 24, layers: [{ d: 'M4 14a1 1 0 0 1-.78-1.63l9.9-10.2a.5.5 0 0 1 .86.46l-1.92 6.02A1 1 0 0 0 13 10h7a1 1 0 0 1 .78 1.63l-9.9 10.2a.5.5 0 0 1-.86-.46l1.92-6.02A1 1 0 0 0 11 14z', stroke: 'ink', width: 2, cap: 'round', join: 'round' }] },
};

/** Whether a string is a glyph of the registry: a name that came from outside (a plugin's contribution) is checked with it before it is drawn. */
export const isIconName = (name: string): name is IconName => Object.hasOwn(GLYPHS, name);
