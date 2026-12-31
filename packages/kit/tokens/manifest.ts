/**
 * The token vocabulary: the one source every token artefact is generated from (`scripts/generate.ts` writes
 * `src/generated/tokens.css` and `src/generated/tokenNames.ts` from this file and `themes.ts`).
 *
 * The names are the design lab's roles (mock `frontend/mock/base.css`, research chapters 01, 02, 04 section 9, 13 section 7,
 * 14 section 1). A colour role keeps the mock's name with its `--int-` prefix swapped for `--ov-`: `--int-bg-island` is
 * `--ov-bg-island`. The one group the mock does not name is `tint` (below): values the mock computes in CSS, written out here.
 * There is ONE scale per kind of value and no alias for any of them; a role that changes meaning is renamed
 * and the old name is deleted in the same commit (strategy R6).
 *
 * Scale steps are named by their pixel value and the roles the mock gives them stay documentation: `spacing` 4 is the
 * icon/text gap, 6 the label/control gap, 8 the related gap, 12 the pane inset and row gap, 16 the gap between independent
 * controls, 20 the gap between unrelated groups; 2 is a hairline adjustment inside a component, 24 the largest step.
 *
 * Not carried yet, because no part reads them: z-index, icon sizes, the control insets and the shell geometry, and the shadows
 * other than the tooltip's and the popup's. Each arrives with the first screen that needs it.
 */

import type { ColorDerivation } from '../src/theme/deriveColors.ts';

/** The CSS custom property prefix. Every generated token starts with it. */
export const TOKEN_PREFIX = '--ov-';

export const CONTRACT_VERSION = 3;

const coreColorRoleGroups = {
  /** Planes. The window plane around the work is lighter than the island that holds it. */
  surface: [
    'bg-window',
    'bg-island',
    'bg-editor',
    'bg-dialog',
    'bg-inline',
    'bg-popup',
    'bg-feedback',
  ],
  /** Text. `fg-secondary` is for nonessential text only; `fg-on-data` is the text on a solid data fill. */
  text: [
    'fg',
    'fg-muted',
    'fg-secondary',
    'fg-disabled',
    'fg-editor',
    'fg-over-accent',
    'fg-on-data',
  ],
  icon: ['icon', 'icon-disabled', 'icon-active'],
  border: ['border-subtle', 'border-popup', 'border-control', 'border-disabled', 'border-raised'],
  /** Primary action and link. */
  accent: ['accent', 'link'],
  selection: ['selection-active', 'selection-inactive'],
  tab: ['tab-bg', 'tab-border', 'tab-inactive-bg', 'tab-inactive-border'],
  segment: ['segment-bg', 'segment-border', 'segment-focused-bg'],
  /** Overlays (8-digit hex): row hover, toolbar hover, pressed. */
  state: ['hover-row', 'hover-toolbar', 'pressed'],
  /** Severity text and opaque feedback fills, borders and solid control fills, plus the progress track. */
  severity: [
    'success-fg',
    'warning-fg',
    'error-fg',
    'info-bg',
    'info-border',
    'warning-bg',
    'warning-border',
    'error-bg',
    'error-border',
    'success-bg',
    'success-border',
    'error-control',
    'error-control-inactive',
    'warning-control',
    'warning-control-inactive',
    'progress-track',
  ],
  syntax: [
    'syntax-keyword',
    'syntax-string',
    'syntax-number',
    'syntax-comment',
    'syntax-function',
    'syntax-key',
    'syntax-type',
    'syntax-variable',
    'syntax-annotation',
    'syntax-operator',
  ],
  /** The paint the shipped glyph artwork carries. */
  glyph: [
    'icon-info',
    'icon-success',
    'icon-warning',
    'icon-warning-mark',
    'icon-error',
    'icon-chevron',
    'icon-help',
  ],
  /** Brand identity hues, for provider tiles. */
  brand: [
    'brand-orange',
    'brand-green',
    'brand-blue',
    'brand-purple',
    'brand-pink',
    'brand-red',
    'brand-teal',
  ],
  /**
   * The tints of the data palette, one per hue: the hue mixed over `bg-island` (24%, the mock's share; 18% in `solarized-dark` and 22% in
   * `solarized-light`, so that the foreground reads at 4.5:1 on every tint), the fill under a tinted avatar and under an unavailable swatch.
   * The mock mixes in CSS with `color-mix` (the avatar `base.css` 1576, the unavailable swatch 2058, at 30%); the kit
   * writes no colour function, so a theme carries each mix as a literal, and `tint.test.ts` holds every literal to the mix of its own
   * theme.
   */
  tint: [
    'tint-blue',
    'tint-green',
    'tint-amber',
    'tint-red',
    'tint-purple',
    'tint-cyan',
    'tint-gray',
  ],
} as const;

const colorSources = {
  /** The outer focus ring and its inner separation from the control. */
  focus: { 'focus-ring': 'accent', 'focus-ring-inner': 'bg-island' },
  /** The screen and ANSI palette, following the original terminal swatches. */
  terminal: {
    'terminal-bg': 'bg-editor',
    'terminal-fg': 'fg-editor',
    'terminal-cursor': 'fg-editor',
    'terminal-cursor-accent': 'bg-editor',
    'terminal-selection': 'selection-active',
    'terminal-selection-inactive': 'selection-inactive',
    'ansi-black': 'fg-disabled',
    'ansi-red': 'error-fg',
    'ansi-green': 'success-fg',
    'ansi-yellow': 'warning-fg',
    'ansi-blue': 'link',
    'ansi-magenta': 'data-purple',
    'ansi-cyan': 'data-cyan',
    'ansi-white': 'fg-editor',
    'ansi-bright-black': 'fg-muted',
    'ansi-bright-red': 'error-fg',
    'ansi-bright-green': 'success-fg',
    'ansi-bright-yellow': 'warning-fg',
    'ansi-bright-blue': 'link',
    'ansi-bright-magenta': 'data-purple',
    'ansi-bright-cyan': 'data-cyan',
    'ansi-bright-white': 'fg',
  },
  /** Glyph ink and background tint for the seven status roles. Running uses the play glyph's stroke. */
  status: {
    'status-healthy': 'icon-success',
    'status-healthy-tint': 'tint-green',
    'status-running': 'icon-success',
    'status-running-tint': 'tint-green',
    'status-progress': 'icon',
    'status-progress-tint': 'tint-gray',
    'status-attention': 'icon-warning',
    'status-attention-tint': 'tint-amber',
    'status-error': 'icon-error',
    'status-error-tint': 'tint-red',
    'status-stopped': 'icon',
    'status-stopped-tint': 'tint-gray',
    'status-info': 'icon-info',
    'status-info-tint': 'tint-blue',
  },
  /** Data series hues, chart grid and axis. Purple and cyan have no derivation. */
  data: {
    'data-blue': 'link',
    'data-green': 'success-fg',
    'data-amber': 'warning-fg',
    'data-red': 'error-fg',
    'data-purple': null,
    'data-cyan': null,
    'data-gray': 'fg-muted',
    'chart-grid': 'border-subtle',
    'chart-axis': 'fg-muted',
  },
  /** Graph surfaces, edges, node outlines and selection. */
  graph: {
    'graph-canvas': 'bg-island',
    'graph-canvas-past': 'bg-inline',
    'graph-edge': 'fg-secondary',
    'graph-edge-weak': 'border-raised',
    'graph-ring': 'border-control',
    'graph-selected': 'accent',
  },
  /** Fill and text for added and removed lines. */
  diff: {
    'diff-added-bg': 'success-bg',
    'diff-removed-bg': 'error-bg',
    'diff-added-fg': 'success-fg',
    'diff-removed-fg': 'error-fg',
  },
} as const;

const roleKeys = <Role extends string>(sources: Record<Role, unknown>): readonly Role[] =>
  Object.keys(sources) as Role[];

/**
 * The fills of an identity tile (`Avatar`), one for each visual tone, and the ink on them. They are of one luminance, 4.8:1 with the ink and 3:1 or more on every
 * island, so a connection has one colour in every theme; the two high-contrast themes set their own, at 7:1. `identity.test.ts` holds both.
 */
const identityDefaults = {
  'identity-ink': '#FFFFFF',
  'identity-blue': '#3670CF',
  'identity-purple': '#845BCD',
  'identity-teal': '#0F7F7C',
  'identity-pink': '#BE4487',
  'identity-neutral': '#6D727D',
  'identity-orange': '#AE5D17',
  'identity-green': '#398041',
  'identity-red': '#C94348',
} as const;

const elevationDefaults = { 'shadow-color': '#000000' } as const;

/** These roles can be omitted even in a parentless variant. */
export const COLOR_ROLE_DEFAULTS = { ...identityDefaults, ...elevationDefaults } as const;

/** Canonical roles by group, in the order the generated CSS declares them. Every palette defines every role. */
export const COLOR_ROLE_GROUPS = {
  ...coreColorRoleGroups,
  focus: roleKeys(colorSources.focus),
  terminal: roleKeys(colorSources.terminal),
  status: roleKeys(colorSources.status),
  data: roleKeys(colorSources.data),
  graph: roleKeys(colorSources.graph),
  diff: roleKeys(colorSources.diff),
  identity: roleKeys(identityDefaults),
  elevation: roleKeys(elevationDefaults),
} as const;

export type ColorRoleGroup = keyof typeof COLOR_ROLE_GROUPS;
export type ColorRole = (typeof COLOR_ROLE_GROUPS)[ColorRoleGroup][number];

export const COLOR_ROLES: readonly ColorRole[] = Object.values(COLOR_ROLE_GROUPS).flat();
const hostRoles: ReadonlySet<string> = new Set(COLOR_ROLE_GROUPS.identity);

/** Whether a theme family may set the role. The identity fills are the kit's in every theme: a connection keeps its colour, and the fills their contrast, whatever theme a person installs. */
export const isThemeColorRole = (role: ColorRole): boolean => !hostRoles.has(role);

/** What a theme family may set, and all that the plugin SDK knows. */
export const THEME_COLOR_ROLES: readonly ColorRole[] = COLOR_ROLES.filter(isThemeColorRole);
export const REQUIRED_COLOR_ROLES = COLOR_ROLES.filter(
  (role) => !Object.hasOwn(COLOR_ROLE_DEFAULTS, role),
);

const tintSources = {
  'tint-blue': 'data-blue',
  'tint-green': 'data-green',
  'tint-amber': 'data-amber',
  'tint-red': 'data-red',
  'tint-purple': 'data-purple',
  'tint-cyan': 'data-cyan',
  'tint-gray': 'data-gray',
} as const satisfies Record<(typeof coreColorRoleGroups.tint)[number], ColorRole>;

const copyRules = (
  sources: Readonly<Record<string, ColorRole | null>>,
): Array<ColorDerivation<ColorRole>> =>
  Object.entries(sources).flatMap(([role, from]) =>
    from === null ? [] : [[role as ColorRole, from]],
  );

const { data: dataSources, ...dependentSources } = colorSources;

/** Evaluate hues before tints and tints before status fills. */
export const COLOR_DERIVATIONS: ReadonlyArray<ColorDerivation<ColorRole>> = [
  ...copyRules(dataSources),
  ...coreColorRoleGroups.tint.map((role) => [role, tintSources[role], 'tint'] as const),
  ...Object.values(dependentSources).flatMap(copyRules),
];

/** Names that installed plugins still read, each with what stands in its place. No style of the kit or the host reads one; they go when the plugins have. */
export const LEAVING = {
  'bg-window': '--ov-fill',
  'bg-island': '--ov-fill',
  'bg-editor': '--ov-fill',
  'bg-dialog': '--ov-fill',
  'bg-popup': '--ov-fill',
  'bg-inline': '--ov-fill-quiet',
  'surface-backdrop': '--ov-fill',
  'surface-chrome': '--ov-fill',
  'surface-chrome-cover': '--ov-fill',
  'surface-content': '--ov-fill',
  'surface-content-cover': '--ov-fill',
  'surface-menu': '--ov-fill',
  'surface-menu-cover': '--ov-fill',
  'surface-sheet': '--ov-fill',
  'surface-sheet-cover': '--ov-fill',
  'surface-sheet-raised': '--ov-fill',
  'surface-sheet-raised-cover': '--ov-fill',
  'border-rest': '--ov-edge',
  'hover-row': '--ov-hover',
  'hover-toolbar': '--ov-hover',
  'selection-active': '--ov-selection',
  'selection-inactive': '--ov-selection-quiet',
  'fg-secondary': '--ov-fg-faint',
  'radius-tab': '--ov-radius-control',
  'radius-popup': '--ov-radius-floating',
  'radius-island': '--ov-radius-sheet',
} as const;

/** The names of planes that installed plugins still read, each the ground it was. No style of the kit or the host reads one. */
export const LEAVING_FILLS = {
  'surface-backdrop': 'frame',
  'surface-chrome': 'frame',
  'surface-chrome-cover': 'frame',
  'surface-content': 'sheet',
  'surface-content-cover': 'sheet',
  'surface-menu': 'float',
  'surface-menu-cover': 'float',
  'surface-sheet': 'float',
  'surface-sheet-cover': 'float',
  'surface-sheet-raised': 'float',
  'surface-sheet-raised-cover': 'float',
} as const satisfies Record<string, 'frame' | 'sheet' | 'float'>;

/**
 * What an element of a window is (`data-ov-area`). It says what it is and never how it looks: the generated rules give it a ground, text levels and an icon
 * colour, and `styles/base.css` paints them. A bar has no name: it paints nothing and stands on the area it is in.
 *
 * - `window`: the ground of a window, which the system's material can show through.
 * - `sidebar`: it stands on the window and paints nothing of its own.
 * - `content`: a page, a panel, an inspector. Always solid.
 * - `group`: a card or a section inside another area.
 * - `floating`: a menu, a popover, a dialog, a tip. It has the text of a sheet wherever it opens.
 * - `list`: rows of a table, a list or a tree. It has no ground; its names are plain text in the interface face.
 */
export const AREAS = ['window', 'sidebar', 'content', 'group', 'floating', 'list'] as const;

/**
 * The names whose value follows the ground a part stands on, beside `fg`, `fg-muted` and `icon`. `src/theme/grounds.ts` derives them.
 *
 * - `accent-fill`: the accent under words (a primary command). `accent` is the one of marks, which goes further where it stands on what floats.
 * - `fill`: the ground itself, opaque but in a sidebar; a sticky part paints it.
 * - `fill-quiet`: a field, a button, a count, a well at rest. `fill-raised`: the chosen part of a well, a knob.
 * - `link`: the colour of a link, by the ground, and of marks that say information. `link-text`: the same for a name, which a list draws as plain text.
 * - `row-alternate`: every second row of a table on a sheet; nothing in a sidebar, a group and what floats.
 * - `hover`: under the pointer, laid over what is there.
 * - `selection` with `selection-fg`: chosen, in the list the keyboard is in. `selection-quiet`: chosen anywhere else.
 * - `chosen-fill`: what an element with `data-ov-chosen` paints; the rules choose between the two.
 * - `tile-edge`: the line of an identity's tile, which has a color of its own: seen in a row chosen in full, whose fill can be that color.
 * - `scrim`: over the window behind a dialog.
 * - `icon-mark`: the sign that a filled status disc carries, as a check or an `i`. In a row chosen in full the disc takes the ink and its sign the fill.
 * - `edge`: the line of a part that its fill tells apart: seen in high contrast only.
 */
export const GROUND_TOKENS = [
  'accent-fill',
  'fill',
  'fill-quiet',
  'fill-raised',
  'fg-faint',
  'link-text',
  'row-alternate',
  'hover',
  'selection',
  'selection-fg',
  'selection-quiet',
  'chosen-fill',
  'tile-edge',
  'icon-mark',
  'edge',
  'scrim',
  'focus-ring-width',
] as const;

/** Inks that take the selection's own on a chosen row, so that no mark is lost on the fill. */
export const CHOSEN_INKS: readonly ColorRole[] = [
  'fg',
  'fg-muted',
  'icon',
  'link',
  'accent',
  'border-subtle',
  'border-control',
  'success-fg',
  'warning-fg',
  'error-fg',
  ...coreColorRoleGroups.glyph.filter((role) => role !== 'icon-warning-mark'),
  ...roleKeys(colorSources.status).filter((role) => !role.endsWith('-tint')),
  ...roleKeys(dataSources),
  ...coreColorRoleGroups.brand,
];

/** What lies under a state's glyph, and what is written on the accent, take the row's own fill there, as the glyph and the accent take its ink. */
export const CHOSEN_GROUNDS: readonly ColorRole[] = [
  'fg-over-accent',
  ...roleKeys(colorSources.status).filter((role) => role.endsWith('-tint')),
];

/**
 * Font families. On a Mac the system's own, which only WebKit there knows by these names; elsewhere the faces that the kit ships under its aliases (`Int UI Inter` 400
 * and 600, `Int UI Mono` 400), so that a name has the same shape on every other system.
 * `calt` stays off for every text: Inter's contextual alternates draw the `x` of `7x5nx` as a
 * multiplication sign and turn `->` into an arrow, and a name must read as it is stored.
 */
export const FONTS = {
  ui: "-apple-system, 'Int UI Inter', 'Segoe UI', sans-serif",
  code: "ui-monospace, 'Int UI Mono', monospace",
  features: "'calt' 0",
} as const;

/**
 * The closed type scale, in pixels at text size 100. Weights are 400 and 600 and are literals in CSS, not tokens.
 * `fs-N` is N px times the text scale; `lh-N` is the same rounded to whole pixels.
 */
export const FONT_SIZES = [12, 13, 16, 18] as const;
export const LINE_HEIGHTS = [16, 18, 20, 24] as const;

/** The text-size axis (`data-ov-text-size`): one number scales the whole closed type scale. Absent means 100. */
export const TEXT_SIZES = { '80': 0.8, '90': 0.9, '100': 1, '110': 1.1, '125': 1.25 } as const;
export type TextSize = keyof typeof TEXT_SIZES;
export const DEFAULT_TEXT_SIZE: TextSize = '100';

/** The closed spacing scale in pixels (`--ov-spacing-N`). `10` exists only as a table cell's interior inset and is not a step. */
export const SPACING = [2, 4, 6, 8, 12, 16, 20, 24] as const;

/** The room between the edge of a window and its sheets, in pixels. */
export const FRAME_GAP = 5;

/**
 * Radii by what the corner belongs to (`--ov-radius-<role>`), in every shape that a theme can choose: pixels, but for `tile`. `50%` (dots, rings) is a keyword,
 * not a token. Each shape is a list and not a factor, so that a card never gets rounder than the page it lies on, and a square never a circle.
 *
 * - `mark`: a bar, a swatch or a cell up to 12 px. `small`: a box of 13 to 20 px, as a check box, a chip, a badge or a key cap.
 * - `control`: 24 to 32 px, what is pressed or typed in. `group`: a card on a sheet. `floating`: a menu, a popup, a dialog.
 * - `sheet`: a page, a panel or an inspector. Its corner runs along the window's: the window's less the gap between them, which no shape changes.
 * - `window`: the system's own corner of a window. `pill`: round ends at any height. `tile`: the picture of a thing, a share of its size.
 *
 * Two are not here because they follow from where an element stands (`areaRules`): `row`, a highlight that lies in its area near the edge, and `inner`,
 * what fills a bordered box to its line. Inner is outer less the distance. An element that is round and no area must not use them.
 */
const WINDOW_RADIUS = 17;
const SHEET_RADIUS = WINDOW_RADIUS - FRAME_GAP;
export const RADII = {
  sharp: {
    mark: 1,
    small: 2,
    control: 3,
    group: 5,
    floating: 6,
    sheet: SHEET_RADIUS,
    window: WINDOW_RADIUS,
    pill: 999,
    tile: '11%',
  },
  default: {
    mark: 2,
    small: 4,
    control: 6,
    group: 10,
    floating: 12,
    sheet: SHEET_RADIUS,
    window: WINDOW_RADIUS,
    pill: 999,
    tile: '22%',
  },
  round: {
    mark: 2,
    small: 5,
    control: 8,
    group: 12,
    floating: 14,
    sheet: SHEET_RADIUS,
    window: WINDOW_RADIUS,
    pill: 999,
    tile: '30%',
  },
} as const;
export type RadiusShape = keyof typeof RADII;
export type RadiusRole = keyof typeof RADII.default;
/** The distance of a highlight from the outer edge of the area it lies in: a line of 1 px and a step of 4. */
export const ROW_INSET = 5;
/** Radii that follow from the area (`--ov-radius-row`, `--ov-radius-inner`). */
export const NESTED_RADII = ['row', 'inner'] as const;
/** The names of radii that installed plugins still read, each the role it was. */
export const LEAVING_RADII = {
  tab: 'control',
  popup: 'floating',
  island: 'sheet',
} as const satisfies Record<string, RadiusRole>;

/** Every radius of one shape by name, as CSS writes it; those that leave last. */
export function radiiOf(shape: RadiusShape): ReadonlyMap<string, string> {
  const radii: Record<RadiusRole, number | string> = RADII[shape];
  const css = (role: RadiusRole): string =>
    typeof radii[role] === 'number' ? `${radii[role]}px` : radii[role];
  const roles = Object.keys(radii) as RadiusRole[];
  return new Map([
    ...roles.map((role): [string, string] => [role, css(role)]),
    ...Object.entries(LEAVING_RADII).map(([former, role]): [string, string] => [former, css(role)]),
  ]);
}

/** The one scale of heights for controls and bars, in pixels (`--ov-height-N`): a control in a row, a control, a bar, the row over a window. */
export const HEIGHTS = [24, 28, 32, 40] as const;

/** The height of a standard control, in pixels (`--ov-control-height`). */
export const CONTROL_HEIGHT = 28;

/**
 * The widths of a field, in pixels (`--ov-field-width-<role>`): the mock's three widths of a field of a settings row
 * (`shell-page-settings.css` 45 to 47). A part declares one for its WHOLE box, the buttons that belong to it inside, so that two fields of
 * one width are one width wherever they stand and the fields of a column line up on both edges without a view counting anything.
 * `fill` is not a step of this scale: it is the width of the place.
 */
export const FIELD_WIDTHS = { short: 112, normal: 280, wide: 320 } as const;

/**
 * The one indentation scale and the settings page measures, in pixels (`--ov-<name>`). `view-inset` is what stands between the edge of a view and its content, the same on the left and on the right; the lane of its scrollbar lies within
 * the right one (`SCROLL_LANES`). A row of a hierarchical list starts at
 * `row-inset + depth * indent-step`; `indent-step` is the disclosure slot plus `indent-gap`, so a child's chevron sits under its parent's
 * glyph and a leaf's label aligns with its siblings' (kit README, "Indentation"). Nothing writes depth math with a literal: the
 * stylelint config refuses it.
 */
export const LAYOUT_TOKENS = {
  'indent-step': 20,
  'disclosure-size': 16,
  'indent-gap': 4,
  'row-inset': 8,
  'glyph-size': 16,
  'settings-label-col': 200,
  'settings-control-max': 420,
  'page-pad': 24,
  'view-inset': 12,
} as const;

/**
 * The lane of a scrollbar (`--ov-<name>`), which lies within the inset of what it scrolls, so that content ends as far from the right as it begins from the left, whether it scrolls or not. `scroll-lane` is that of a view: `view-inset-end` is
 * what it leaves of the inset, the 4 px in which a focus ring is drawn. A table that fills a view draws its rings inside its rows and takes the whole inset (`scroll-lane-wide`), and a list whose rows stand 6 px off its edges takes those
 * (`scroll-lane-narrow`). Where the system draws its bars over the content (`data-ov-scrollbars='over'` on the root) a lane is nothing.
 */
export const SCROLL_LANES = {
  'scroll-lane': 'spacing-8',
  'scroll-lane-wide': 'view-inset',
  'scroll-lane-narrow': 'spacing-6',
} as const;

/**
 * Motion: how long a part takes to move (`--ov-duration-<role>`, milliseconds) and how it eases (`--ov-easing-<role>`). These are kit
 * constants, never theme roles: a theme cannot set motion. `short` is a part following the pointer inside itself (a tab strip's thumb)
 * and, in `GraphCanvas`, the entry of a card or line and the cross-fade of a status. `exit`, `move` (the reference time of a move, before
 * its distance is taken into account) and `pulse` are used only by `GraphCanvas`.
 *
 * Either reduced-motion gate makes every duration 0 ms, so a transition written with these tokens does not run at all: no part needs a
 * reduced-motion rule of its own. The gates are the app's motion setting (`data-ov-motion` on the root: `reduced` stops, `normal`
 * overrides the system) and the system's `prefers-reduced-motion`. A script that plays a sequence with these numbers reads the same two gates.
 */
export const DURATIONS = { short: 150, exit: 120, move: 240, pulse: 600 } as const;
export const EASINGS = { standard: 'cubic-bezier(0.2, 0, 0, 1)' } as const;

/** Shadows keep the kit's geometry and original opacity multipliers. Only their ink is a theme role. */
export const SHADOWS = {
  tooltip: `0 2px 8px color-mix(in srgb, var(${TOKEN_PREFIX}shadow-color) 40%, transparent)`,
  popup: `0 8px 24px color-mix(in srgb, var(${TOKEN_PREFIX}shadow-color) 25.098039215686274%, transparent)`,
} as const;

/**
 * The density axis (`data-ov-density`) changes the rows of lists and tables only; controls, icons, chrome and type keep
 * their sizes. `comfortable` is the design and the default.
 */
export const DENSITIES = ['comfortable', 'compact'] as const;
export type Density = (typeof DENSITIES)[number];
export const DEFAULT_DENSITY: Density = 'comfortable';

/** The height of a sidebar's row, in pixels per density: what `--ov-row-height` is in one. */
export const SIDEBAR_ROW = { comfortable: 26, compact: 24 } as const satisfies Record<
  Density,
  number
>;

/** Row tokens in pixels per density (`--ov-<name>`). */
export const DENSITY_TOKENS = {
  'row-height': { comfortable: 24, compact: 22 },
  'row-pad': { comfortable: 4, compact: 3 },
  'row-target': { comfortable: 24, compact: 22 },
  'table-metadata-height': { comfortable: 40, compact: 38 },
  'table-header-height': { comfortable: 25, compact: 23 },
} as const satisfies Record<string, Record<Density, number>>;
