/*
 * The glyph registry: every icon the kit can draw, as data. There is no icon library, no wildcard import and no lookup by an
 * arbitrary string: `IconName` is a closed union and a new glyph is a reviewed change to this file (its bytes are budgeted in
 * glyphs.test.ts).
 *
 * One family and one line weight: every glyph is Lucide artwork on its 24 artboard, stroked `STROKE` wide with round caps and joins.
 * A layer carries no width of its own; glyphs.test.ts holds the rule, and names the few layers that are filled.
 *
 * A glyph is an artboard and layers. A layer is one <path>: every shape of one paint is merged into it, so a glyph costs one <svg>
 * and one <path> per paint. A paint is `ink` (currentColor: the glyph follows the text colour of its context), a role pinned to a
 * theme token (the chevron grey, the status colours, the mark of the warning and the green of `play`, resolved in Icon.module.css),
 * or the white of the other status marks. A status glyph is a solid disc or triangle with a contrasting mark, both Lucide shapes.
 *
 * Provenance and licences. Lucide (https://github.com/lucide-icons/lucide), ISC License; the glyphs Lucide derives from Feather carry
 * Feather's MIT notice. The full texts are in packages/kit/NOTICE. A new glyph is taken from the raw SVG of release 1.95.0 (commit
 * b13ca521ef61ef05e1ec08b9535d45e082168c6d), never redrawn: shapes become path data, merged into one path per paint, and a relative
 * moveto becomes absolute. Where the release renamed an icon, the registry keeps its own name and the entry names the source file.
 * The other entries were converted from the design lab's copy of Lucide (mock `icons.js`, tree c8e44a445bdbec07ad81d5ec036dd26cc0a8bef0).
 * Three entries are not an upstream file as it is: `dot` is drawn for the kit, `circle-half` is Lucide contrast with its half filled
 * and `star-filled` is Lucide star painted solid.
 */

/** The name of a glyph in the registry: the only icons the kit draws. A new glyph is a new line here and in `GLYPHS`. */
export type IconName =
  | 'activity'
  | 'archive'
  | 'arrow-down'
  | 'arrow-down-to-line'
  | 'arrow-left'
  | 'arrow-left-right'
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
  | 'image'
  | 'inbox'
  | 'info'
  | 'key-round'
  | 'landmark'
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
  | 'signature'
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
  | 'timer'
  | 'trash'
  | 'triangle-alert'
  | 'type'
  | 'umbrella'
  | 'undo'
  | 'unlink'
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

/** The width of every line of every glyph, in artboard units: 0.75 px at 12, 1 at 16, 1.25 at 20, 1.5 at 24. The only stroke width of the registry. */
export const STROKE = 1.5;

/** What a layer is painted with: `ink` (the text colour of the context), a role pinned to a theme token, or the white of a status mark. */
export type GlyphPaint =
  | 'ink'
  | 'chevron'
  | 'run'
  | 'success'
  | 'error'
  | 'info'
  | 'warning'
  | 'warning-mark'
  | '#FFFFFF';

/** One <path>: the merged shapes of one paint, stroked `STROKE` wide. */
export type GlyphLayer = {
  /** Path data, in the units of the artboard. */
  readonly d: string;
  /** The fill; absent means no fill. Only a solid mark and a status disc are filled (glyphs.test.ts names each). */
  readonly fill?: 'ink' | 'success' | 'error' | 'info' | 'warning';
  /** The stroke; absent means no stroke. */
  readonly stroke?: GlyphPaint;
  readonly cap?: 'round';
  readonly join?: 'round';
};

/** An artboard (its viewBox is `0 0 box box`) and the layers drawn on it, in order. */
export type Glyph = { readonly box: 24; readonly layers: readonly [GlyphLayer, ...GlyphLayer[]] };

const STAR_PATH =
  'M11.525 2.295a.53.53 0 0 1 .95 0l2.31 4.679a2.123 2.123 0 0 0 1.595 1.16l5.166.756a.53.53 0 0 1 .294.904l-3.736 3.638a2.123 2.123 0 0 0-.611 1.878l.882 5.14a.53.53 0 0 1-.771.56l-4.618-2.428a2.122 2.122 0 0 0-1.973 0L6.396 21.01a.53.53 0 0 1-.77-.56l.881-5.139a2.122 2.122 0 0 0-.611-1.879L2.16 9.795a.53.53 0 0 1 .294-.906l5.165-.755a2.122 2.122 0 0 0 1.597-1.16z';

export const GLYPHS: Readonly<Record<IconName, Glyph>> = {
  /* Lucide activity (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuActivity. */
  activity: {
    box: 24,
    layers: [
      {
        d: 'M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide archive (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArchive. */
  archive: {
    box: 24,
    layers: [
      {
        d: 'M3 3H21A1 1 0 0 1 22 4V7A1 1 0 0 1 21 8H3A1 1 0 0 1 2 7V4A1 1 0 0 1 3 3ZM4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8M10 12h4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide arrow-down (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowDown. */
  'arrow-down': {
    box: 24,
    layers: [{ d: 'M12 5v14M19 12l-7 7-7-7', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide arrow-down-to-line (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowDownToLine. */
  'arrow-down-to-line': {
    box: 24,
    layers: [{ d: 'M12 17V3M6 11l6 6 6-6M19 21H5', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide arrow-left (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowLeft. */
  'arrow-left': {
    box: 24,
    layers: [{ d: 'M12 19l-7-7 7-7M19 12H5', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide arrow-left-right (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowLeftRight. */
  'arrow-left-right': {
    box: 24,
    layers: [
      {
        d: 'M8 3 4 7l4 4M4 7h16M16 21l4-4-4-4M20 17H4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide arrow-right (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowRight. */
  'arrow-right': {
    box: 24,
    layers: [{ d: 'M5 12h14M12 5l7 7-7 7', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide arrow-up (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowUp. */
  'arrow-up': {
    box: 24,
    layers: [{ d: 'M5 12l7-7 7 7M12 19V5', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide arrow-up-from-line (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowUpFromLine. */
  'arrow-up-from-line': {
    box: 24,
    layers: [{ d: 'M18 9l-6-6-6 6M12 3v14M5 21h14', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide arrow-up-wide-narrow (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuArrowUpWideNarrow. */
  'arrow-up-wide-narrow': {
    box: 24,
    layers: [
      {
        d: 'M3 8l4-4 4 4M7 4v16M11 12h10M11 16h7M11 20h4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide badge-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBadgeCheck. */
  'badge-check': {
    box: 24,
    layers: [
      {
        d: 'M3.85 8.62a4 4 0 0 1 4.78-4.77 4 4 0 0 1 6.74 0 4 4 0 0 1 4.78 4.78 4 4 0 0 1 0 6.74 4 4 0 0 1-4.77 4.78 4 4 0 0 1-6.75 0 4 4 0 0 1-4.78-4.77 4 4 0 0 1 0-6.76ZM9 12l2 2 4-4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide ban (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBan. */
  ban: {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM4.9 4.9l14.2 14.2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide beaker (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBeaker. */
  beaker: {
    box: 24,
    layers: [
      {
        d: 'M4.5 3h15M6 3v16a2 2 0 0 0 2 2h8a2 2 0 0 0 2-2V3M6 14h12',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide bell (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBell. */
  bell: {
    box: 24,
    layers: [
      {
        d: 'M10.268 21a2 2 0 0 0 3.464 0M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide bell-off (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBellOff. */
  'bell-off': {
    box: 24,
    layers: [
      {
        d: 'M8.7 3A6 6 0 0 1 18 8a21.3 21.3 0 0 0 .6 5M17 17H3s3-2 3-9a4.67 4.67 0 0 1 .3-1.7M10.3 21a1.94 1.94 0 0 0 3.4 0M2 2l20 20',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide blocks (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBlocks. */
  blocks: {
    box: 24,
    layers: [
      {
        d: 'M15 3H20A1 1 0 0 1 21 4V9A1 1 0 0 1 20 10H15A1 1 0 0 1 14 9V4A1 1 0 0 1 15 3ZM10 21V8a1 1 0 0 0-1-1H4a1 1 0 0 0-1 1v12a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-5a1 1 0 0 0-1-1H3',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide bookmark (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBookmark. */
  bookmark: {
    box: 24,
    layers: [
      {
        d: 'M19 21l-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v16Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide box (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBox. */
  box: {
    box: 24,
    layers: [
      {
        d: 'M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16ZM3.3 7l8.7 5 8.7-5M12 22V12',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide boxes (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBoxes. */
  boxes: {
    box: 24,
    layers: [
      {
        d: 'M2.97 12.92A2 2 0 0 0 2 14.63v3.24a2 2 0 0 0 .97 1.71l3 1.8a2 2 0 0 0 2.06 0L12 19v-5.5l-5-3-4.03 2.42ZM7 16.5l-4.74-2.85M7 16.5l5-3M7 16.5v5.17M12 13.5V19l3.97 2.38a2 2 0 0 0 2.06 0l3-1.8a2 2 0 0 0 .97-1.71v-3.24a2 2 0 0 0-.97-1.71L17 10.5l-5 3ZM17 16.5l-5-3M17 16.5l4.74-2.85M17 16.5v5.17M7.97 4.42A2 2 0 0 0 7 6.13v4.37l5 3 5-3V6.13a2 2 0 0 0-.97-1.71l-3-1.8a2 2 0 0 0-2.06 0l-3 1.8ZM12 8L7.26 5.15M12 8l4.74-2.85M12 13.5V8',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide braces (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBraces. */
  braces: {
    box: 24,
    layers: [
      {
        d: 'M8 3H7a2 2 0 0 0-2 2v5a2 2 0 0 1-2 2 2 2 0 0 1 2 2v5c0 1.1.9 2 2 2h1M16 21h1a2 2 0 0 0 2-2v-5c0-1.1.9-2 2-2a2 2 0 0 1-2-2V5a2 2 0 0 0-2-2h-1',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide brick-wall (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBrickWall. */
  'brick-wall': {
    box: 24,
    layers: [
      {
        d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM12 9v6M16 15v6M16 3v6M3 15h18M3 9h18M8 15v6M8 3v6',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide bug (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBug. */
  bug: {
    box: 24,
    layers: [
      {
        d: 'M8 2l1.88 1.88M14.12 3.88L16 2M9 7.13v-1a3.003 3.003 0 1 1 6 0v1M12 20c-3.3 0-6-2.7-6-6v-3a4 4 0 0 1 4-4h4a4 4 0 0 1 4 4v3c0 3.3-2.7 6-6 6M12 20v-9M6.53 9C4.6 8.8 3 7.1 3 5M6 13H2M3 21c0-2.1 1.7-3.9 3.8-4M20.97 5c0 2.1-1.6 3.8-3.5 4M22 13h-4M17.2 17c2.1.1 3.8 1.9 3.8 4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide building-2 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuBuilding2. */
  'building-2': {
    box: 24,
    layers: [
      {
        d: 'M6 22V4a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v18ZM6 12H4a2 2 0 0 0-2 2v6a2 2 0 0 0 2 2h2M18 9h2a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2h-2M10 6h4M10 10h4M10 14h4M10 18h4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide cable (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCable. */
  cable: {
    box: 24,
    layers: [
      {
        d: 'M17 21v-2a1 1 0 0 1-1-1v-1a2 2 0 0 1 2-2h2a2 2 0 0 1 2 2v1a1 1 0 0 1-1 1M19 15V6.5a1 1 0 0 0-7 0v11a1 1 0 0 1-7 0V9M21 21v-2h-4M3 5h4V3M7 5a1 1 0 0 1 1 1v1a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a1 1 0 0 1 1-1V3',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide calendar-clock (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCalendarClock. */
  'calendar-clock': {
    box: 24,
    layers: [
      {
        d: 'M21 7.5V6a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h3.5M16 2v4M8 2v4M3 10h5M17.5 17.5 16 16.3V14M10 16A6 6 0 1 0 22 16A6 6 0 1 0 10 16Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide camera (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCamera. */
  camera: {
    box: 24,
    layers: [
      {
        d: 'M14.5 4h-5L7 7H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2h-3l-2.5-3zM9 13A3 3 0 1 0 15 13A3 3 0 1 0 9 13Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide case-sensitive (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCaseSensitive. */
  'case-sensitive': {
    box: 24,
    layers: [
      {
        d: 'M3 15l4-8 4 8M4 13h6M15 12A3 3 0 1 0 21 12A3 3 0 1 0 15 12ZM21 9v6',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide chart-column (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuChartColumn. */
  'chart-column': {
    box: 24,
    layers: [
      {
        d: 'M3 3v16a2 2 0 0 0 2 2h16M18 17V9M13 17V5M8 17v-3',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCheck. */
  check: {
    box: 24,
    layers: [{ d: 'M20 6 9 17l-5-5', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide check-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCheckCheck. */
  'check-check': {
    box: 24,
    layers: [
      { d: 'M18 6 7 17l-5-5M22 10l-7.5 7.5L13 16', stroke: 'ink', cap: 'round', join: 'round' },
    ],
  },
  /* Lucide chevron-down (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuChevronDown. */
  'chevron-down': {
    box: 24,
    layers: [{ d: 'M6 9l6 6 6-6', stroke: 'chevron', cap: 'round', join: 'round' }],
  },
  /* Lucide chevron-right (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuChevronRight. */
  'chevron-right': {
    box: 24,
    layers: [{ d: 'M9 18l6-6-6-6', stroke: 'chevron', cap: 'round', join: 'round' }],
  },
  /* Lucide chevron-up (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuChevronUp. */
  'chevron-up': {
    box: 24,
    layers: [{ d: 'M18 15l-6-6-6 6', stroke: 'chevron', cap: 'round', join: 'round' }],
  },
  /* Lucide circle (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCircle. */
  circle: {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide circle-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCircleCheck. */
  'circle-check': {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM9 12l2 2 4-4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide circle-dashed (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). A ring drawn in eight dashes: what is named and not recorded. */
  'circle-dashed': {
    box: 24,
    layers: [
      {
        d: 'M10.1 2.182a10 10 0 0 1 3.8 0M13.9 21.818a10 10 0 0 1-3.8 0M17.609 3.721a10 10 0 0 1 2.69 2.7M2.182 13.9a10 10 0 0 1 0-3.8M20.279 17.609a10 10 0 0 1-2.7 2.69M21.818 10.1a10 10 0 0 1 0 3.8M3.721 6.391a10 10 0 0 1 2.7-2.69M6.391 20.279a10 10 0 0 1-2.69-2.7',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide circle-dashed-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). */
  'circle-dashed-check': {
    box: 24,
    layers: [
      {
        d: 'M10.1 2.182a10 10 0 0 1 3.8 0M13.9 21.818a10 10 0 0 1-3.8 0M16 9l-5.5 5.5L8 12M17.609 3.721a10 10 0 0 1 2.69 2.7M2.182 13.9a10 10 0 0 1 0-3.8M20.279 17.609a10 10 0 0 1-2.7 2.69M21.818 10.1a10 10 0 0 1 0 3.8M3.721 6.391a10 10 0 0 1 2.7-2.69M6.391 20.279a10 10 0 0 1-2.69-2.7',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide circle-dot (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCircleDot. */
  'circle-dot': {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM11 12A1 1 0 1 0 13 12A1 1 0 1 0 11 12Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide contrast (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE), drawn with its right half filled: a record that is partly there. */
  'circle-half': {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
      { d: 'M12 18a6 6 0 0 0 0-12z', fill: 'ink', stroke: 'ink', cap: 'round', join: 'round' },
    ],
  },
  /* Lucide circle-question-mark (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCircleHelp. */
  'circle-help': {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM9 9.5a3 2.5 0 0 1 6 0c0 2-2 2-3 3.5M12 17h.01',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide circle-minus (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCircleMinus. */
  'circle-minus': {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM8 12h8',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide clipboard-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuClipboardCheck. */
  'clipboard-check': {
    box: 24,
    layers: [
      {
        d: 'M9 2H15A1 1 0 0 1 16 3V5A1 1 0 0 1 15 6H9A1 1 0 0 1 8 5V3A1 1 0 0 1 9 2ZM16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2M9 14l2 2 4-4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide clock (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuClock, LuHistory. */
  clock: {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM12 6v6l4 2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide x (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuX. */
  close: {
    box: 24,
    layers: [{ d: 'M18 6 6 18M6 6l12 12', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide cloud (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Added for the Credentials page: the glyph of a cloud provider's credentials and the one a plugin names as `cloud`. */
  cloud: {
    box: 24,
    layers: [
      {
        d: 'M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide cloud-download (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCloudDownload. */
  'cloud-download': {
    box: 24,
    layers: [
      {
        d: 'M12 13v8l-4-4M12 21l4-4M4.393 15.269A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 2.436 8.284',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide cloud-lightning (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCloudLightning. */
  'cloud-lightning': {
    box: 24,
    layers: [
      {
        d: 'M6 16.326A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 .5 8.973M13 12l-3 5h4l-3 5',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide cloud-off (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCloudOff. */
  'cloud-off': {
    box: 24,
    layers: [
      {
        d: 'M2 2l20 20M5.782 5.782A7 7 0 0 0 9 19h8.5a4.5 4.5 0 0 0 1.307-.193M21.532 16.5A4.5 4.5 0 0 0 17.5 10h-1.79A7.008 7.008 0 0 0 10 5.07',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide code (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCode. */
  code: {
    box: 24,
    layers: [{ d: 'M16 18L22 12L16 6M8 6L2 12L8 18', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide columns-3 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuColumns3. */
  columns: {
    box: 24,
    layers: [
      {
        d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM9 3v18M15 3v18',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide compass (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCompass. */
  compass: {
    box: 24,
    layers: [
      {
        d: 'M16.24 7.76l-1.804 5.411a2 2 0 0 1-1.265 1.265L7.76 16.24l1.804-5.411a2 2 0 0 1 1.265-1.265zM2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide container (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuContainer. */
  container: {
    box: 24,
    layers: [
      {
        d: 'M22 7.7c0-.6-.4-1.2-.8-1.5l-6.3-3.9a1.72 1.72 0 0 0-1.7 0l-10.3 6c-.5.2-.9.8-.9 1.4v6.6c0 .5.4 1.2.8 1.5l6.3 3.9a1.72 1.72 0 0 0 1.7 0l10.3-6c.5-.3.9-1 .9-1.5ZM10 21.9V14L2.1 9.1M10 14l11.9-6.9M14 19.8v-8.1M18 17.5V9.4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide copy (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCopy. */
  copy: {
    box: 24,
    layers: [
      {
        d: 'M10 8H20A2 2 0 0 1 22 10V20A2 2 0 0 1 20 22H10A2 2 0 0 1 8 20V10A2 2 0 0 1 10 8ZM4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide corner-up-right (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCornerUpRight. */
  'corner-up-right': {
    box: 24,
    layers: [
      {
        d: 'M15 14L20 9L15 4M4 20v-7a4 4 0 0 1 4-4h12',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide cpu (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuCpu. */
  cpu: {
    box: 24,
    layers: [
      {
        d: 'M6 4H18A2 2 0 0 1 20 6V18A2 2 0 0 1 18 20H6A2 2 0 0 1 4 18V6A2 2 0 0 1 6 4ZM10 9H14A1 1 0 0 1 15 10V14A1 1 0 0 1 14 15H10A1 1 0 0 1 9 14V10A1 1 0 0 1 10 9ZM15 2v2M15 20v2M2 15h2M2 9h2M20 15h2M20 9h2M9 2v2M9 20v2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide database (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuDatabase. */
  database: {
    box: 24,
    layers: [
      {
        d: 'M3 5A9 3 0 1 0 21 5A9 3 0 1 0 3 5ZM3 5V19A9 3 0 0 0 21 19V5M3 12A9 3 0 0 0 21 12',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* A filled dot, drawn for the kit: the live mark. The paint is the text colour of its context, so a tone gives it a colour. */
  dot: { box: 24, layers: [{ d: 'M7 12A5 5 0 1 0 17 12A5 5 0 1 0 7 12Z', fill: 'ink' }] },
  /* Lucide ellipsis (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuEllipsis. */
  ellipsis: {
    box: 24,
    layers: [
      {
        d: 'M11 12A1 1 0 1 0 13 12A1 1 0 1 0 11 12ZM18 12A1 1 0 1 0 20 12A1 1 0 1 0 18 12ZM4 12A1 1 0 1 0 6 12A1 1 0 1 0 4 12Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide eraser (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuEraser. */
  eraser: {
    box: 24,
    layers: [
      {
        d: 'M7 21l-4.3-4.3c-1-1-1-2.5 0-3.4l9.6-9.6c1-1 2.5-1 3.4 0l5.6 5.6c1 1 1 2.5 0 3.4L13 21M22 21H7M5 11l9 9',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide ethernet-port (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuEthernetPort. */
  'ethernet-port': {
    box: 24,
    layers: [
      {
        d: 'M15 20l3-3h2a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h2l3 3zM6 8v1M10 8v1M14 8v1M18 8v1',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide external-link (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuExternalLink. */
  'external-link': {
    box: 24,
    layers: [
      {
        d: 'M15 3h6v6M10 14 21 3M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide eye (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuEye. */
  eye: {
    box: 24,
    layers: [
      {
        d: 'M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0M9 12A3 3 0 1 0 15 12A3 3 0 1 0 9 12Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide eye-off (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuEyeOff. */
  'eye-off': {
    box: 24,
    layers: [
      {
        d: 'M10.733 5.076a10.744 10.744 0 0 1 11.205 6.575 1 1 0 0 1 0 .696 10.747 10.747 0 0 1-1.444 2.49M14.084 14.158a3 3 0 0 1-4.242-4.242M17.479 17.499a10.75 10.75 0 0 1-15.417-5.151 1 1 0 0 1 0-.696 10.75 10.75 0 0 1 4.446-5.143M2 2l20 20',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide file-code (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFileCode. */
  'file-code': {
    box: 24,
    layers: [
      {
        d: 'M10 12.5L8 15l2 2.5M14 12.5l2 2.5-2 2.5M14 2v4a2 2 0 0 0 2 2h4M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide file-cog (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFileCog. */
  'file-cog': {
    box: 24,
    layers: [
      {
        d: 'M14 2v4a2 2 0 0 0 2 2h4M3.2 12.9l-.9-.4M3.2 15.1l-.9.4M4.677 21.5a2 2 0 0 0 1.313.5H18a2 2 0 0 0 2-2V7l-5-5H6a2 2 0 0 0-2 2v2.5M4.9 11.2l-.4-.9M4.9 16.8l-.4.9M7.5 10.3l-.4.9M7.5 17.7l-.4-.9M9.7 12.5l-.9.4M9.7 15.5l-.9-.4M3 14A3 3 0 1 0 9 14A3 3 0 1 0 3 14Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide file-diff (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFileDiff. */
  'file-diff': {
    box: 24,
    layers: [
      {
        d: 'M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7ZM9 10h6M12 13V7M9 17h6',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide file-json (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFileJson. */
  'file-json': {
    box: 24,
    layers: [
      {
        d: 'M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7ZM14 2v4a2 2 0 0 0 2 2h4M10 12a1 1 0 0 0-1 1v1a1 1 0 0 1-1 1 1 1 0 0 1 1 1v1a1 1 0 0 0 1 1M14 18a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1 1 1 0 0 1-1-1v-1a1 1 0 0 0-1-1',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide file-text (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFileText. */
  'file-text': {
    box: 24,
    layers: [
      {
        d: 'M6 22a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h8a2.4 2.4 0 0 1 1.704.706l3.588 3.588A2.4 2.4 0 0 1 20 8v12a2 2 0 0 1-2 2zM14 2v5a1 1 0 0 0 1 1h5M10 9H8M16 13H8M16 17H8',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide filter-x (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFilterX. */
  'filter-x': {
    box: 24,
    layers: [
      {
        d: 'M13.013 3H2l8 9.46V19l4 2v-8.54l.9-1.055M22 3l-5 5M17 3l5 5',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide fingerprint (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFingerprint. */
  fingerprint: {
    box: 24,
    layers: [
      {
        d: 'M12 10a2 2 0 0 0-2 2c0 1.02-.1 2.51-.26 4M14 13.12c0 2.38 0 6.38-1 8.88M17.29 21.02c.12-.6.43-2.3.5-3.02M2 12a10 10 0 0 1 18-6M2 16h.01M21.8 16c.2-2 .131-5.354 0-6M5 19.5C5.5 18 6 15 6 12a6 6 0 0 1 .34-2M8.65 22c.21-.66.45-1.32.57-2M9 6.8a6 6 0 0 1 9 5.2v2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide flask-conical (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFlaskConical. */
  'flask-conical': {
    box: 24,
    layers: [
      {
        d: 'M10 2v7.527a2 2 0 0 1-.211 .896L4.72 20.55a1 1 0 0 0 .9 1.45h12.76a1 1 0 0 0 .9-1.45l-5.069-10.127A2 2 0 0 1 14 9.527V2M8.5 2h7M7 16h10',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide folder (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFolder. */
  folder: {
    box: 24,
    layers: [
      {
        d: 'M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide folder-plus (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFolderPlus. */
  'folder-plus': {
    box: 24,
    layers: [
      {
        d: 'M12 10v6M9 13h6M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide folder-tree (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuFolderTree. */
  'folder-tree': {
    box: 24,
    layers: [
      {
        d: 'M20 10a1 1 0 0 0 1-1V6a1 1 0 0 0-1-1h-2.5a1 1 0 0 1-.8-.4l-.9-1.2A1 1 0 0 0 15 3h-2a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1ZM20 21a1 1 0 0 0 1-1v-3a1 1 0 0 0-1-1h-2.9a1 1 0 0 1-.88-.55l-.42-.85a1 1 0 0 0-.92-.6H13a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1ZM3 5a2 2 0 0 0 2 2h3M3 3v13a2 2 0 0 0 2 2h3',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide gauge (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuGauge. */
  gauge: {
    box: 24,
    layers: [
      { d: 'M12 14l4-4M3.34 19a10 10 0 1 1 17.32 0', stroke: 'ink', cap: 'round', join: 'round' },
    ],
  },
  /* Lucide git-branch (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Added for the Credentials page: the glyph of source control. The line and the two circles are merged into one path, as the other glyphs' shapes are. */
  'git-branch': {
    box: 24,
    layers: [
      {
        d: 'M6 3v12M15 6A3 3 0 1 0 21 6A3 3 0 1 0 15 6ZM3 18A3 3 0 1 0 9 18A3 3 0 1 0 3 18ZM18 9a9 9 0 0 1-9 9',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide git-compare (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuGitCompare. */
  'git-compare': {
    box: 24,
    layers: [
      {
        d: 'M15 18A3 3 0 1 0 21 18A3 3 0 1 0 15 18ZM3 6A3 3 0 1 0 9 6A3 3 0 1 0 3 6ZM13 6h3a2 2 0 0 1 2 2v7M11 18H8a2 2 0 0 1-2-2V9',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide globe (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuGlobe. */
  globe: {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20M2 12h20',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide grid-2x2 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuGrid2X2. */
  'grid-2x2': {
    box: 24,
    layers: [
      {
        d: 'M12 3v18M3 12h18M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide grip-vertical (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuGripVertical. */
  'grip-vertical': {
    box: 24,
    layers: [
      {
        d: 'M8 12A1 1 0 1 0 10 12A1 1 0 1 0 8 12ZM8 5A1 1 0 1 0 10 5A1 1 0 1 0 8 5ZM8 19A1 1 0 1 0 10 19A1 1 0 1 0 8 19ZM14 12A1 1 0 1 0 16 12A1 1 0 1 0 14 12ZM14 5A1 1 0 1 0 16 5A1 1 0 1 0 14 5ZM14 19A1 1 0 1 0 16 19A1 1 0 1 0 14 19Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide hard-drive (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHardDrive. */
  'hard-drive': {
    box: 24,
    layers: [
      {
        d: 'M22 12L2 12M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11zM6 16L6.01 16M10 16L10.01 16',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide hard-drive-download (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHardDriveDownload. */
  'hard-drive-download': {
    box: 24,
    layers: [
      {
        d: 'M12 2v8M16 6l-4 4-4-4M4 14H20A2 2 0 0 1 22 16V20A2 2 0 0 1 20 22H4A2 2 0 0 1 2 20V16A2 2 0 0 1 4 14ZM6 18h.01M10 18h.01',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide heading (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHeading. */
  heading: {
    box: 24,
    layers: [{ d: 'M6 12h12M6 20V4M18 20V4', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide heart-pulse (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHeartPulse. */
  'heart-pulse': {
    box: 24,
    layers: [
      {
        d: 'M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7ZM3.22 12H9.5l.5-1 2 4.5 2-7 1.5 3.5h5.27',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide rotate-ccw-clock (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHistory. */
  history: {
    box: 24,
    layers: [
      {
        d: 'M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8M3 3v5h5M12 7v5l4 2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide hourglass (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHourglass. */
  hourglass: {
    box: 24,
    layers: [
      {
        d: 'M5 22h14M5 2h14M17 22v-4.172a2 2 0 0 0-.586-1.414L12 12l-4.414 4.414A2 2 0 0 0 7 17.828V22M7 2v4.172a2 2 0 0 0 .586 1.414L12 12l4.414-4.414A2 2 0 0 0 17 6.172V2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide house (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuHouse. */
  house: {
    box: 24,
    layers: [
      {
        d: 'M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide inbox (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuInbox. */
  image: {
    box: 24,
    layers: [
      {
        d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM7 9A2 2 0 1 0 11 9A2 2 0 1 0 7 9ZM21 15L17.914 11.914a2 2 0 0 0-2.828 0L6 21',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  inbox: {
    box: 24,
    layers: [
      {
        d: 'M22 12L16 12L14 15L10 15L8 12L2 12M5.45 5.11L2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide info (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). The small i of a details popover. */
  info: {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM12 16v-4M12 8h.01',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide key-round (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuKeyRound. */
  'key-round': {
    box: 24,
    layers: [
      {
        d: 'M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
      {
        d: 'M16 7.5A.5 .5 0 1 0 17 7.5A.5 .5 0 1 0 16 7.5Z',
        fill: 'ink',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide landmark (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLandmark. */
  landmark: {
    box: 24,
    layers: [
      {
        d: 'M3 22h18M6 18v-7M10 18v-7M14 18v-7M18 18v-7M12 2l8 5H4Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide layers (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLayers. */
  layers: {
    box: 24,
    layers: [
      {
        d: 'M12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83ZM22 17.65l-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65M22 12.65l-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide layout-dashboard (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLayoutDashboard. */
  'layout-dashboard': {
    box: 24,
    layers: [
      {
        d: 'M4 3H9A1 1 0 0 1 10 4V11A1 1 0 0 1 9 12H4A1 1 0 0 1 3 11V4A1 1 0 0 1 4 3ZM15 3H20A1 1 0 0 1 21 4V7A1 1 0 0 1 20 8H15A1 1 0 0 1 14 7V4A1 1 0 0 1 15 3ZM15 12H20A1 1 0 0 1 21 13V20A1 1 0 0 1 20 21H15A1 1 0 0 1 14 20V13A1 1 0 0 1 15 12ZM4 16H9A1 1 0 0 1 10 17V20A1 1 0 0 1 9 21H4A1 1 0 0 1 3 20V17A1 1 0 0 1 4 16Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide layout-grid (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLayoutGrid. */
  'layout-grid': {
    box: 24,
    layers: [
      {
        d: 'M4 3H9A1 1 0 0 1 10 4V9A1 1 0 0 1 9 10H4A1 1 0 0 1 3 9V4A1 1 0 0 1 4 3ZM15 3H20A1 1 0 0 1 21 4V9A1 1 0 0 1 20 10H15A1 1 0 0 1 14 9V4A1 1 0 0 1 15 3ZM15 14H20A1 1 0 0 1 21 15V20A1 1 0 0 1 20 21H15A1 1 0 0 1 14 20V15A1 1 0 0 1 15 14ZM4 14H9A1 1 0 0 1 10 15V20A1 1 0 0 1 9 21H4A1 1 0 0 1 3 20V15A1 1 0 0 1 4 14Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide layout-list (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLayoutList. */
  'layout-list': {
    box: 24,
    layers: [
      {
        d: 'M4 3H9A1 1 0 0 1 10 4V9A1 1 0 0 1 9 10H4A1 1 0 0 1 3 9V4A1 1 0 0 1 4 3ZM4 14H9A1 1 0 0 1 10 15V20A1 1 0 0 1 9 21H4A1 1 0 0 1 3 20V15A1 1 0 0 1 4 14ZM14 4h7M14 9h7M14 15h7M14 20h7',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide layout-template (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLayoutTemplate. */
  'layout-template': {
    box: 24,
    layers: [
      {
        d: 'M4 3H20A1 1 0 0 1 21 4V9A1 1 0 0 1 20 10H4A1 1 0 0 1 3 9V4A1 1 0 0 1 4 3ZM4 14H11A1 1 0 0 1 12 15V20A1 1 0 0 1 11 21H4A1 1 0 0 1 3 20V15A1 1 0 0 1 4 14ZM17 14H20A1 1 0 0 1 21 15V20A1 1 0 0 1 20 21H17A1 1 0 0 1 16 20V15A1 1 0 0 1 17 14Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide lightbulb (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLightbulb. */
  lightbulb: {
    box: 24,
    layers: [
      {
        d: 'M15 14c.2-1 .7-1.7 1.5-2.5 1-.9 1.5-2.2 1.5-3.5A6 6 0 0 0 6 8c0 1 .2 2.2 1.5 3.5.7.7 1.3 1.5 1.5 2.5M9 18h6M10 22h4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide link (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLink. */
  link: {
    box: 24,
    layers: [
      {
        d: 'M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide list (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuList. */
  list: {
    box: 24,
    layers: [
      {
        d: 'M3 5h.01M3 12h.01M3 19h.01M8 5h13M8 12h13M8 19h13',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide list-checks (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuListChecks. */
  'list-checks': {
    box: 24,
    layers: [
      {
        d: 'M3 17l2 2 4-4M3 7l2 2 4-4M13 6h8M13 12h8M13 18h8',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide list-filter (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuListFilter. */
  'list-filter': {
    box: 24,
    layers: [{ d: 'M3 6h18M7 12h10M10 18h4', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide list-ordered (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuListOrdered. */
  'list-ordered': {
    box: 24,
    layers: [
      {
        d: 'M10 12h11M10 18h11M10 6h11M4 10h2M4 6h1v4M6 18H4c0-1 2-2 2-3s-1-1.5-2-1',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide loader (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLoader. */
  loader: {
    box: 24,
    layers: [
      {
        d: 'M12 2v4M16.2 7.8l2.9-2.9M18 12h4M16.2 16.2l2.9 2.9M12 18v4M4.9 19.1l2.9-2.9M2 12h4M4.9 4.9l2.9 2.9',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide loader-circle (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLoaderCircle. */
  'loader-circle': {
    box: 24,
    layers: [{ d: 'M21 12a9 9 0 1 1-6.219-8.56', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide lock (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLock. */
  lock: {
    box: 24,
    layers: [
      {
        d: 'M5 11H19A2 2 0 0 1 21 13V20A2 2 0 0 1 19 22H5A2 2 0 0 1 3 20V13A2 2 0 0 1 5 11ZM7 11V7a5 5 0 0 1 10 0v4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide log-in (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuLogIn. */
  'log-in': {
    box: 24,
    layers: [
      {
        d: 'M15 3h4a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-4M10 17L15 12 10 7M15 12H3',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide map-pin (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMapPin. */
  'map-pin': {
    box: 24,
    layers: [
      {
        d: 'M20 10c0 4.993-5.539 10.193-7.399 11.799a1 1 0 0 1-1.202 0C9.539 20.193 4 14.993 4 10a8 8 0 0 1 16 0M9 10A3 3 0 1 0 15 10A3 3 0 1 0 9 10Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide map-pinned (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMapPinned. */
  'map-pinned': {
    box: 24,
    layers: [
      {
        d: 'M18 8c0 3.613-3.869 7.429-5.393 8.795a1 1 0 0 1-1.214 0C9.87 15.429 6 11.613 6 8a6 6 0 0 1 12 0M10 8A2 2 0 1 0 14 8A2 2 0 1 0 10 8ZM8.714 14h-3.71a1 1 0 0 0-.948.683l-2.004 6A1 1 0 0 0 3 22h18a1 1 0 0 0 .948-1.316l-2-6a1 1 0 0 0-.949-.684h-3.712',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide memory-stick (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMemoryStick. */
  'memory-stick': {
    box: 24,
    layers: [
      {
        d: 'M6 19v-3M10 19v-3M14 19v-3M18 19v-3M8 11V9M16 11V9M12 11V9M2 15h20M2 7a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v1.1a2 2 0 0 0 0 3.837V17a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-5.1a2 2 0 0 0 0-3.837Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide message-square (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMessageSquare. */
  'message-square': {
    box: 24,
    layers: [
      {
        d: 'M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide minus (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMinus. */
  minus: { box: 24, layers: [{ d: 'M5 12h14', stroke: 'ink', cap: 'round', join: 'round' }] },
  /* Lucide mouse-pointer-click (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuMousePointerClick. */
  'mouse-pointer-click': {
    box: 24,
    layers: [
      {
        d: 'M14 4.1L12 6M5.1 8l-2.9-.8M6 12l-1.9 2M7.2 2.2L8 5.1M9.037 9.69a.498.498 0 0 1 .653-.653l11 4.5a.5.5 0 0 1-.074.949l-4.349 1.041a1 1 0 0 0-.74.739l-1.04 4.35a.5.5 0 0 1-.95.074z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide network (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuNetwork. */
  network: {
    box: 24,
    layers: [
      {
        d: 'M17 16H21A1 1 0 0 1 22 17V21A1 1 0 0 1 21 22H17A1 1 0 0 1 16 21V17A1 1 0 0 1 17 16ZM3 16H7A1 1 0 0 1 8 17V21A1 1 0 0 1 7 22H3A1 1 0 0 1 2 21V17A1 1 0 0 1 3 16ZM10 2H14A1 1 0 0 1 15 3V7A1 1 0 0 1 14 8H10A1 1 0 0 1 9 7V3A1 1 0 0 1 10 2ZM5 16v-3a1 1 0 0 1 1-1h12a1 1 0 0 1 1 1v3M12 12V8',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide octagon-x (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuOctagonX. */
  'octagon-x': {
    box: 24,
    layers: [
      {
        d: 'M15 9l-6 6M2.586 16.726A2 2 0 0 1 2 15.312V8.688a2 2 0 0 1 .586-1.414l4.688-4.688A2 2 0 0 1 8.688 2h6.624a2 2 0 0 1 1.414.586l4.688 4.688A2 2 0 0 1 22 8.688v6.624a2 2 0 0 1-.586 1.414l-4.688 4.688a2 2 0 0 1-1.414.586H8.688a2 2 0 0 1-1.414-.586zM9 9l6 6',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide package (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPackage. */
  package: {
    box: 24,
    layers: [
      {
        d: 'M11 21.73a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73zM12 22V12M3.3 7l7.703 4.734a2 2 0 0 0 1.994 0L20.7 7M7.5 4.27l9 5.15',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide paintbrush (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPaintbrush. */
  paintbrush: {
    box: 24,
    layers: [
      {
        d: 'M14.622 17.897l-10.68-2.913M18.376 2.622a1 1 0 1 1 3.002 3.002L17.36 9.643a.5.5 0 0 0 0 .707l.944.944a2.41 2.41 0 0 1 0 3.408l-.944.944a.5.5 0 0 1-.707 0L8.354 7.348a.5.5 0 0 1 0-.707l.944-.944a2.41 2.41 0 0 1 3.408 0l.944.944a.5.5 0 0 0 .707 0zM9 8c-1.804 2.71-3.97 3.46-6.583 3.948a.507.507 0 0 0-.302.819l7.32 8.883a1 1 0 0 0 1.185.204C12.735 20.405 16 16.792 16 15',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide panel-bottom (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPanelBottom. */
  'panel-bottom': {
    box: 24,
    layers: [
      {
        d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM3 15h18',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide panel-left (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE): the sidebar's toggle. */
  'panel-left': {
    box: 24,
    layers: [
      {
        d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM9 3v18',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide panel-right-open (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPanelRightOpen. */
  'panel-right-open': {
    box: 24,
    layers: [
      {
        d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM15 3v18M10 15l-3-3 3-3',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide clipboard-paste (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuClipboardPaste. */
  paste: {
    box: 24,
    layers: [
      {
        d: 'M12 14h8M16 4h2a2 2 0 0 1 2 2v2.37M17 17l3-3-3-3M8 4H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-.37M9 2H15A1 1 0 0 1 16 3V5A1 1 0 0 1 15 6H9A1 1 0 0 1 8 5V3A1 1 0 0 1 9 2Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide pause (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPause. */
  pause: {
    box: 24,
    layers: [
      {
        d: 'M15 3H18A1 1 0 0 1 19 4V20A1 1 0 0 1 18 21H15A1 1 0 0 1 14 20V4A1 1 0 0 1 15 3ZM6 3H9A1 1 0 0 1 10 4V20A1 1 0 0 1 9 21H6A1 1 0 0 1 5 20V4A1 1 0 0 1 6 3Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide pencil (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPencil. */
  pencil: {
    box: 24,
    layers: [
      {
        d: 'M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497zM15 5l4 4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide pin (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPin. */
  pin: {
    box: 24,
    layers: [
      {
        d: 'M12 17v5M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide play (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPlay. */
  play: {
    box: 24,
    layers: [
      {
        d: 'M5 5a2 2 0 0 1 3.008-1.728l11.997 6.998a2 2 0 0 1 .003 3.458l-12 7A2 2 0 0 1 5 19z',
        stroke: 'run',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide plug (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPlug. */
  plug: {
    box: 24,
    layers: [
      {
        d: 'M12 22v-5M9 8V2M15 8V2M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide plus (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPlus. */
  plus: {
    box: 24,
    layers: [{ d: 'M5 12h14M12 5v14', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide power (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPower. */
  power: {
    box: 24,
    layers: [
      { d: 'M12 2v10M18.4 6.6a9 9 0 1 1-12.77.04', stroke: 'ink', cap: 'round', join: 'round' },
    ],
  },
  /* Lucide power-off (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPowerOff. */
  'power-off': {
    box: 24,
    layers: [
      {
        d: 'M18.36 6.64A9 9 0 0 1 20.77 15M6.16 6.16a9 9 0 1 0 12.68 12.68M12 2v4M2 2l20 20',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide puzzle (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuPuzzle. */
  puzzle: {
    box: 24,
    layers: [
      {
        d: 'M15.39 4.39a1 1 0 0 0 1.68-.474 2.5 2.5 0 1 1 3.014 3.015 1 1 0 0 0-.474 1.68l1.683 1.682a2.414 2.414 0 0 1 0 3.414L19.61 15.39a1 1 0 0 1-1.68-.474 2.5 2.5 0 1 0-3.014 3.015 1 1 0 0 1 .474 1.68l-1.683 1.682a2.414 2.414 0 0 1-3.414 0L8.61 19.61a1 1 0 0 0-1.68.474 2.5 2.5 0 1 1-3.014-3.015 1 1 0 0 0 .474-1.68l-1.683-1.682a2.414 2.414 0 0 1 0-3.414L4.39 8.61a1 1 0 0 1 1.68.474 2.5 2.5 0 1 0 3.014-3.015 1 1 0 0 1-.474-1.68l1.683-1.682a2.414 2.414 0 0 1 3.414 0z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide radar (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRadar. */
  radar: {
    box: 24,
    layers: [
      {
        d: 'M19.07 4.93A10 10 0 0 0 6.99 3.34M4 6h.01M2.29 9.62A10 10 0 1 0 21.31 8.35M16.24 7.76A6 6 0 1 0 8.23 16.67M12 18h.01M17.99 11.66A6 6 0 0 1 15.77 16.67M10 12A2 2 0 1 0 14 12A2 2 0 1 0 10 12ZM13.41 10.59l5.66-5.66',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide refresh-cw (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRefreshCw, LuRefreshCcw. */
  refresh: {
    box: 24,
    layers: [
      {
        d: 'M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8M21 3v5h-5M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16M8 16H3v5',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide regex (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRegex. */
  regex: {
    box: 24,
    layers: [
      {
        d: 'M17 3v10M12.67 5.5l8.66 5M12.67 10.5l8.66-5M9 17a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v2a2 2 0 0 0 2 2h2a2 2 0 0 0 2-2v-2Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide repeat (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRepeat. */
  repeat: {
    box: 24,
    layers: [
      {
        d: 'M17 2l4 4-4 4M3 11v-1a4 4 0 0 1 4-4h14M7 22l-4-4 4-4M21 13v1a4 4 0 0 1-4 4H3',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide replace (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuReplace. */
  replace: {
    box: 24,
    layers: [
      {
        d: 'M14 4a2 2 0 0 1 2-2M16 10a2 2 0 0 1-2-2M20 2a2 2 0 0 1 2 2M22 8a2 2 0 0 1-2 2M3 7l3 3 3-3M6 10V5a3 3 0 0 1 3-3h1M4 14H8A2 2 0 0 1 10 16V20A2 2 0 0 1 8 22H4A2 2 0 0 1 2 20V16A2 2 0 0 1 4 14Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide rocket (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRocket. */
  rocket: {
    box: 24,
    layers: [
      {
        d: 'M4.5 16.5c-1.5 1.26-2 5-2 5s3.74-.5 5-2c.71-.84.7-2.13-.09-2.91a2.18 2.18 0 0 0-2.91-.09zM12 15l-3-3a22 22 0 0 1 2-3.95A12.88 12.88 0 0 1 22 2c0 2.72-.78 7.5-6 11a22.35 22.35 0 0 1-4 2zM9 12H4s.55-3.03 2-4c1.62-1.08 5 0 5 0M12 15v5s3.03-.55 4-2c1.08-1.62 0-5 0-5',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide rotate-ccw (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRotateCcw. */
  'rotate-ccw': {
    box: 24,
    layers: [
      {
        d: 'M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8M3 3v5h5',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide rotate-cw (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRotateCw. */
  'rotate-cw': {
    box: 24,
    layers: [
      {
        d: 'M21 12a9 9 0 1 1-9-9c2.52 0 4.93 1 6.74 2.74L21 8M21 3v5h-5',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide route (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRoute. */
  route: {
    box: 24,
    layers: [
      {
        d: 'M3 19A3 3 0 1 0 9 19A3 3 0 1 0 3 19ZM9 19h8.5a3.5 3.5 0 0 0 0-7h-11a3.5 3.5 0 0 1 0-7H15M15 5A3 3 0 1 0 21 5A3 3 0 1 0 15 5Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide ruler (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuRuler. */
  ruler: {
    box: 24,
    layers: [
      {
        d: 'M21.3 15.3a2.4 2.4 0 0 1 0 3.4l-2.6 2.6a2.4 2.4 0 0 1-3.4 0L2.7 8.7a2.41 2.41 0 0 1 0-3.4l2.6-2.6a2.41 2.41 0 0 1 3.4 0ZM14.5 12.5l2-2M11.5 9.5l2-2M8.5 6.5l2-2M17.5 15.5l2-2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide scale (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuScale. */
  scale: {
    box: 24,
    layers: [
      {
        d: 'M16 16l3-8 3 8c-.87.65-1.92 1-3 1s-2.13-.35-3-1ZM2 16l3-8 3 8c-.87.65-1.92 1-3 1s-2.13-.35-3-1ZM7 21h10M12 3v18M3 7h2c2 0 5-1 7-2 2 1 5 2 7 2h2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide scaling (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuScaling. */
  scaling: {
    box: 24,
    layers: [
      {
        d: 'M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7M14 15H9v-5M16 3h5v5M21 3 9 15',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide scroll-text (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuScrollText. */
  'scroll-text': {
    box: 24,
    layers: [
      {
        d: 'M15 12h-5M15 8h-5M19 17V5a2 2 0 0 0-2-2H4M8 21h12a2 2 0 0 0 2-2v-1a1 1 0 0 0-1-1H11a1 1 0 0 0-1 1v1a2 2 0 1 1-4 0V5a2 2 0 1 0-4 0v2a1 1 0 0 0 1 1h3',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide search (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSearch. */
  search: {
    box: 24,
    layers: [
      {
        d: 'M21 21l-4.34-4.34M3 11A8 8 0 1 0 19 11A8 8 0 1 0 3 11Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide search-x (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSearchX. */
  'search-x': {
    box: 24,
    layers: [
      {
        d: 'M13.5 8.5l-5 5M8.5 8.5l5 5M3 11A8 8 0 1 0 19 11A8 8 0 1 0 3 11ZM21 21l-4.3-4.3',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide text-select, named select-all for what it is used for (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTextSelect (the mock has no select-all glyph). */
  'select-all': {
    box: 24,
    layers: [
      {
        d: 'M5 3a2 2 0 0 0-2 2M19 3a2 2 0 0 1 2 2M21 19a2 2 0 0 1-2 2M5 21a2 2 0 0 1-2-2M9 3h1M9 21h1M14 3h1M14 21h1M3 9v1M21 9v1M3 14v1M21 14v1M7 8L15 8M7 12L17 12M7 16L13 16',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide server (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuServer. */
  server: {
    box: 24,
    layers: [
      {
        d: 'M4 2H20A2 2 0 0 1 22 4V8A2 2 0 0 1 20 10H4A2 2 0 0 1 2 8V4A2 2 0 0 1 4 2ZM4 14H20A2 2 0 0 1 22 16V20A2 2 0 0 1 20 22H4A2 2 0 0 1 2 20V16A2 2 0 0 1 4 14ZM6 6L6.01 6M6 18L6.01 18',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide server-cog (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuServerCog. */
  'server-cog': {
    box: 24,
    layers: [
      {
        d: 'M9 12A3 3 0 1 0 15 12A3 3 0 1 0 9 12ZM4.5 10H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-.5M4.5 14H4a2 2 0 0 0-2 2v4a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-4a2 2 0 0 0-2-2h-.5M6 6h.01M6 18h.01M15.7 13.4l-.9-.3M9.2 10.9l-.9-.3M10.6 15.7l.3-.9M13.6 15.7l-.4-1M10.8 9.3l-.4-1M8.3 13.6l1-.4M14.7 10.8l1-.4M13.4 8.3l-.3.9',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide settings (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSettings. */
  settings: {
    box: 24,
    layers: [
      {
        d: 'M9.671 4.136a2.34 2.34 0 0 1 4.659 0 2.34 2.34 0 0 0 3.319 1.915 2.34 2.34 0 0 1 2.33 4.033 2.34 2.34 0 0 0 0 3.831 2.34 2.34 0 0 1-2.33 4.033 2.34 2.34 0 0 0-3.319 1.915 2.34 2.34 0 0 1-4.659 0 2.34 2.34 0 0 0-3.32-1.915 2.34 2.34 0 0 1-2.33-4.033 2.34 2.34 0 0 0 0-3.831A2.34 2.34 0 0 1 6.35 6.051a2.34 2.34 0 0 0 3.319-1.915M9 12A3 3 0 1 0 15 12A3 3 0 1 0 9 12Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide settings-2 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSettings2. */
  'settings-2': {
    box: 24,
    layers: [
      {
        d: 'M20 7h-9M14 17H5M14 17A3 3 0 1 0 20 17A3 3 0 1 0 14 17ZM4 7A3 3 0 1 0 10 7A3 3 0 1 0 4 7Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide share-2 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShare2. */
  'share-2': {
    box: 24,
    layers: [
      {
        d: 'M15 5A3 3 0 1 0 21 5A3 3 0 1 0 15 5ZM3 12A3 3 0 1 0 9 12A3 3 0 1 0 3 12ZM15 19A3 3 0 1 0 21 19A3 3 0 1 0 15 19ZM8.59 13.51L15.42 17.49M15.41 6.51L8.59 10.49',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide shield (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShield. */
  shield: {
    box: 24,
    layers: [
      {
        d: 'M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide shield-alert (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShieldAlert. */
  'shield-alert': {
    box: 24,
    layers: [
      {
        d: 'M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1zM12 8v4M12 16h.01',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide shield-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShieldCheck. */
  'shield-check': {
    box: 24,
    layers: [
      {
        d: 'M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1zM9 12l2 2 4-4',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide shield-half (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShieldHalf. */
  'shield-half': {
    box: 24,
    layers: [
      {
        d: 'M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1zM12 22V2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide shield-off (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShieldOff. */
  'shield-off': {
    box: 24,
    layers: [
      {
        d: 'M2 2l20 20M5 5a1 1 0 0 0-1 1v7c0 5 3.5 7.5 7.67 8.94a1 1 0 0 0 .67.01c2.35-.82 4.48-1.97 5.9-3.71M9.309 3.652A12.252 12.252 0 0 0 11.24 2.28a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1v7a9.784 9.784 0 0 1-.08 1.264',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide ship (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuShip. */
  ship: {
    box: 24,
    layers: [
      {
        d: 'M12 10.189V14M12 2v3M19 13V7a2 2 0 0 0-2-2H7a2 2 0 0 0-2 2v6M19.38 20A11.6 11.6 0 0 0 21 14l-8.188-3.639a2 2 0 0 0-1.624 0L3 14a11.6 11.6 0 0 0 2.81 7.76M2 21c.6 .5 1.2 1 2.5 1 2.5 0 2.5-2 5-2 1.3 0 1.9 .5 2.5 1s1.2 1 2.5 1c2.5 0 2.5-2 5-2 1.3 0 1.9 .5 2.5 1',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide signature (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSignature. */
  signature: {
    box: 24,
    layers: [
      {
        d: 'M21 17l-2.156-1.868A.5.5 0 0 0 18 15.5v.5a1 1 0 0 1-1 1h-2a1 1 0 0 1-1-1c0-2.545-3.991-3.97-8.5-4a1 1 0 0 0 0 5c4.153 0 4.745-11.295 5.708-13.5a2.5 2.5 0 1 1 3.31 3.284M3 21h18',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide sliders-horizontal (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSlidersHorizontal. */
  'sliders-horizontal': {
    box: 24,
    layers: [
      {
        d: 'M21 4H14M10 4H3M21 12H12M8 12H3M21 20H16M12 20H3M14 2V6M8 10V14M16 18V22',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide split (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSplit. */
  split: {
    box: 24,
    layers: [
      {
        d: 'M16 3h5v5M8 3H3v5M12 22v-8.3a4 4 0 0 0-1.172-2.872L3 3M15 9l6-6',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide square (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSquare. */
  square: {
    box: 24,
    layers: [
      {
        d: 'M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide square-stack (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSquareStack. */
  'square-stack': {
    box: 24,
    layers: [
      {
        d: 'M4 10c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h4c1.1 0 2 .9 2 2M10 16c-1.1 0-2-.9-2-2v-4c0-1.1.9-2 2-2h4c1.1 0 2 .9 2 2M16 14H20A2 2 0 0 1 22 16V20A2 2 0 0 1 20 22H16A2 2 0 0 1 14 20V16A2 2 0 0 1 16 14Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide square-terminal (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuSquareTerminal, LuTerminal. */
  'square-terminal': {
    box: 24,
    layers: [
      {
        d: 'M7 11l2-2-2-2M11 13h4M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide star (ISC; see NOTICE). The mock uses this outline for LuStar and paints the same path solid for LuStarFilled. */
  star: { box: 24, layers: [{ d: STAR_PATH, stroke: 'ink', cap: 'round', join: 'round' }] },
  'star-filled': {
    box: 24,
    layers: [{ d: STAR_PATH, fill: 'ink', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide circle-exclamation-point (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: IntUiError. */
  'status-error': {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12Z',
        fill: 'error',
        stroke: 'error',
        cap: 'round',
        join: 'round',
      },
      { d: 'M12 8L12 12M12 16L12.01 16', stroke: '#FFFFFF', cap: 'round', join: 'round' },
    ],
  },
  /* Lucide info (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: IntUiInfo. */
  'status-info': {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12Z',
        fill: 'info',
        stroke: 'info',
        cap: 'round',
        join: 'round',
      },
      { d: 'M12 16v-4M12 8h.01', stroke: '#FFFFFF', cap: 'round', join: 'round' },
    ],
  },
  /* Lucide circle-check (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: IntUiSuccess. */
  'status-success': {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12Z',
        fill: 'success',
        stroke: 'success',
        cap: 'round',
        join: 'round',
      },
      { d: 'M16 9l-5.5 5.5L8 12', stroke: '#FFFFFF', cap: 'round', join: 'round' },
    ],
  },
  /* Lucide triangle-exclamation-point (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: IntUiWarning. */
  'status-warning': {
    box: 24,
    layers: [
      {
        d: 'M21.73 18l-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3',
        fill: 'warning',
        stroke: 'warning',
        cap: 'round',
        join: 'round',
      },
      { d: 'M12 9v4M12 17h.01', stroke: 'warning-mark', cap: 'round', join: 'round' },
    ],
  },
  /* Lucide table (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTable. */
  table: {
    box: 24,
    layers: [
      {
        d: 'M12 3v18M5 3H19A2 2 0 0 1 21 5V19A2 2 0 0 1 19 21H5A2 2 0 0 1 3 19V5A2 2 0 0 1 5 3ZM3 9h18M3 15h18',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide tag (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTag. Its dot is filled as well as stroked, as the key's pin is: a paint of its own, so a second layer. */
  tag: {
    box: 24,
    layers: [
      {
        d: 'M12.586 2.586A2 2 0 0 0 11.172 2H4a2 2 0 0 0-2 2v7.172a2 2 0 0 0 .586 1.414l8.704 8.704a2.426 2.426 0 0 0 3.42 0l6.58-6.58a2.426 2.426 0 0 0 0-3.42z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
      {
        d: 'M7 7.5A.5 .5 0 1 0 8 7.5A.5 .5 0 1 0 7 7.5Z',
        fill: 'ink',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide tags (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTags. Its dot is filled as well as stroked, as the key's pin is: a paint of its own, so a second layer. */
  tags: {
    box: 24,
    layers: [
      {
        d: 'M15 5l6.3 6.3a2.4 2.4 0 0 1 0 3.4L17 19M9.586 5.586A2 2 0 0 0 8.172 5H3a1 1 0 0 0-1 1v5.172a2 2 0 0 0 .586 1.414L8.29 18.29a2.426 2.426 0 0 0 3.42 0l3.58-3.58a2.426 2.426 0 0 0 0-3.42z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
      {
        d: 'M6 9.5A.5 .5 0 1 0 7 9.5A.5 .5 0 1 0 6 9.5Z',
        fill: 'ink',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide target (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTarget. */
  target: {
    box: 24,
    layers: [
      {
        d: 'M2 12A10 10 0 1 0 22 12A10 10 0 1 0 2 12ZM6 12A6 6 0 1 0 18 12A6 6 0 1 0 6 12ZM10 12A2 2 0 1 0 14 12A2 2 0 1 0 10 12Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide timer (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTimer. */
  timer: {
    box: 24,
    layers: [
      {
        d: 'M10 2h4M12 14l3-3M20 14a8 8 0 1 1-16 0 8 8 0 0 1 16 0Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide trash (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTrash2. */
  trash: {
    box: 24,
    layers: [
      {
        d: 'M10 11v6M14 11v6M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6M3 6h18M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide triangle-exclamation-point (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuTriangleAlert. */
  'triangle-alert': {
    box: 24,
    layers: [
      {
        d: 'M21.73 18l-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3M12 9v4M12 17h.01',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide type (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuType. */
  type: {
    box: 24,
    layers: [{ d: 'M4 7V4h16v3M9 20h6M12 4v16', stroke: 'ink', cap: 'round', join: 'round' }],
  },
  /* Lucide umbrella (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuUmbrella. */
  umbrella: {
    box: 24,
    layers: [
      {
        d: 'M22 12a10.06 10.06 1 0 0-20 0ZM12 12v8a2 2 0 0 0 4 0M12 2v1',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide undo-2 (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuUndo2. */
  undo: {
    box: 24,
    layers: [
      {
        d: 'M9 14 4 9l5-5M4 9h10.5a5.5 5.5 0 0 1 5.5 5.5 5.5 5.5 0 0 1-5.5 5.5H11',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide unlink (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuUnlink. */
  unlink: {
    box: 24,
    layers: [
      {
        d: 'M18.84 12.25l1.72-1.71h-.02a5.004 5.004 0 0 0-.12-7.07 5.006 5.006 0 0 0-6.95 0l-1.72 1.71M5.17 11.75l-1.71 1.71a5.004 5.004 0 0 0 .12 7.07 5.006 5.006 0 0 0 6.95 0l1.71-1.71M8 2v3M2 8h3M16 19v3M19 16h3',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide unplug (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuUnplug. */
  unplug: {
    box: 24,
    layers: [
      {
        d: 'M19 5l3-3M2 22l3-3M6.3 20.3a2.4 2.4 0 0 0 3.4 0L12 18l-6-6-2.3 2.3a2.4 2.4 0 0 0 0 3.4ZM7.5 13.5L10 11M10.5 16.5L13 14M12 6l6 6 2.3-2.3a2.4 2.4 0 0 0 0-3.4l-2.6-2.6a2.4 2.4 0 0 0-3.4 0Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide user (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuUser, LuUserRound. */
  user: {
    box: 24,
    layers: [
      {
        d: 'M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2M8 7A4 4 0 1 0 16 7A4 4 0 1 0 8 7Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide users (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuUsers. */
  users: {
    box: 24,
    layers: [
      {
        d: 'M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2M5 7A4 4 0 1 0 13 7A4 4 0 1 0 5 7ZM22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide waypoints (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWaypoints. */
  waypoints: {
    box: 24,
    layers: [
      {
        d: 'M9.5 4.5A2.5 2.5 0 1 0 14.5 4.5A2.5 2.5 0 1 0 9.5 4.5ZM10.2 6.3l-3.9 3.9M2 12A2.5 2.5 0 1 0 7 12A2.5 2.5 0 1 0 2 12ZM7 12h10M17 12A2.5 2.5 0 1 0 22 12A2.5 2.5 0 1 0 17 12ZM13.8 17.7l3.9-3.9M9.5 19.5A2.5 2.5 0 1 0 14.5 19.5A2.5 2.5 0 1 0 9.5 19.5Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide webhook (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWebhook. */
  webhook: {
    box: 24,
    layers: [
      {
        d: 'M18 16.98h-5.99c-1.1 0-1.95.94-2.48 1.9A4 4 0 0 1 2 17c.01-.7.2-1.4.57-2M6 17l3.13-5.78c.53-.97.1-2.18-.5-3.1a4 4 0 1 1 6.89-4.06M12 6l3.13 5.73C15.66 12.7 16.9 13 18 13a4 4 0 0 1 0 8',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide whole-word (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWholeWord. */
  'whole-word': {
    box: 24,
    layers: [
      {
        d: 'M4 12A3 3 0 1 0 10 12A3 3 0 1 0 4 12ZM10 9v6M14 12A3 3 0 1 0 20 12A3 3 0 1 0 14 12ZM14 7v8M22 17v1c0 .5-.5 1-1 1H3c-.5 0-1-.5-1-1v-1',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide wrench (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWrench. */
  wrench: {
    box: 24,
    layers: [
      {
        d: 'M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide download (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuDownload. */
  download: {
    box: 24,
    layers: [
      {
        d: 'M12 15V3M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M7 10l5 5 5-5',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide workflow (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWorkflow. */
  workflow: {
    box: 24,
    layers: [
      {
        d: 'M5 3H9A2 2 0 0 1 11 5V9A2 2 0 0 1 9 11H5A2 2 0 0 1 3 9V5A2 2 0 0 1 5 3ZM7 11v4a2 2 0 0 0 2 2h4M15 13H19A2 2 0 0 1 21 15V19A2 2 0 0 1 19 21H15A2 2 0 0 1 13 19V15A2 2 0 0 1 15 13Z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide text-wrap (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuWrapText. */
  'wrap-text': {
    box: 24,
    layers: [
      {
        d: 'M16 16l-3 3 3 3M3 12h14.5a1 1 0 0 1 0 7H13M3 19h6M3 5h18',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
  /* Lucide zap (ISC; the glyphs Lucide derives from Feather carry Feather's MIT notice, see NOTICE). Mock key: LuZap. */
  zap: {
    box: 24,
    layers: [
      {
        d: 'M4 14a1 1 0 0 1-.78-1.63l9.9-10.2a.5.5 0 0 1 .86.46l-1.92 6.02A1 1 0 0 0 13 10h7a1 1 0 0 1 .78 1.63l-9.9 10.2a.5.5 0 0 1-.86-.46l1.92-6.02A1 1 0 0 0 11 14z',
        stroke: 'ink',
        cap: 'round',
        join: 'round',
      },
    ],
  },
};

/** Whether a string is a glyph of the registry: a name that came from outside (a plugin's contribution) is checked with it before it is drawn. */
export const isIconName = (name: string): name is IconName => Object.hasOwn(GLYPHS, name);
