import { DATA_COLORS } from '../src/theme/dataColor.ts';
import type { ContrastPair } from './contrast.ts';
import { COLOR_ROLE_GROUPS, type ColorRole } from './manifest.ts';

type ContrastPairGroup =
  | 'body-text'
  | 'secondary-text'
  | 'disabled-text'
  | 'fill-text'
  | 'non-text'
  | 'selection'
  | 'status'
  | 'terminal'
  | 'syntax'
  | 'data-separation'
  | 'status-separation'
  | 'level-separation';
type Policy = Pick<ContrastPair, 'normal' | 'high'>;
type PaintContext = Pick<ContrastPair, 'backdrop' | 'foregroundBackdrop' | 'excludeScheme'>;

const error = (min: number) => ({ level: 'error', min }) as const;
const warning = (min: number) => ({ level: 'warning', min }) as const;
const text = { normal: error(4.5), high: error(7) };
const advisoryText = { normal: warning(4.5), high: error(7) };
const mark = { normal: error(3), high: error(4.5) };
const exempt = { normal: { level: 'info' }, high: warning(4.5) } as const;

function pairFields(
  group: ContrastPairGroup,
  policy: Policy,
  foreground: ColorRole,
  background: ColorRole,
  context?: PaintContext,
) {
  const backing = context?.backdrop === undefined ? '' : `@${context.backdrop.join('>')}`;
  const foregroundBacking =
    context?.foregroundBackdrop === undefined ? '' : `~${context.foregroundBackdrop.join('>')}`;
  return {
    id: `${group}:${foreground}/${background}${backing}${foregroundBacking}`,
    foreground,
    background,
    ...policy,
  };
}

function pair(group: ContrastPairGroup, policy: Policy) {
  return (foreground: ColorRole, background: ColorRole, context?: PaintContext): ContrastPair => ({
    ...pairFields(group, policy, foreground, background, context),
    kind: 'ratio',
    ...context,
  });
}

function distance(group: ContrastPairGroup, policy: Policy) {
  return (
    foreground: ColorRole,
    background: ColorRole,
    context: Pick<PaintContext, 'backdrop'>,
  ): ContrastPair => ({
    ...pairFields(group, policy, foreground, background, context),
    kind: 'distance',
    ...context,
  });
}

const bodyText = pair('body-text', text);
const secondaryText = pair('secondary-text', advisoryText);
const disabledText = pair('disabled-text', exempt);
const fillText = pair('fill-text', text);
const nonText = pair('non-text', mark);
// A mark that is new to the inventory: advisory, so that a theme that was admitted before the pair existed is told about it and not refused.
const advisoryMark = pair('non-text', { normal: warning(3), high: warning(4.5) });
// As advisoryMark, for the ink of an identity tile.
const advisoryFillText = pair('fill-text', { normal: warning(4.5), high: warning(7) });
const selectionText = pair('selection', advisoryText);
const selectionEdge = pair('selection', { normal: warning(1.5), high: error(3) });
const status = pair('status', mark);
const terminalText = pair('terminal', advisoryText);
const terminalAnsi = pair('terminal', { normal: warning(3), high: error(4.5) });
const syntax = pair('syntax', advisoryText);
// As advisoryMark, for the syntax colours of a log line. The tint under the pointer takes a little from every ink: its floor holds what the built-in themes give, so that a hover cannot cost more.
const logSyntax = pair('syntax', { normal: warning(4.5), high: warning(7) });
const hoveredSyntax = pair('syntax', { normal: warning(3.8), high: warning(6) });
const dataDistance = distance('data-separation', { normal: warning(15), high: warning(20) });
const statusDistance = distance('status-separation', { normal: warning(10), high: warning(10) });
const levelDistance = distance('level-separation', { normal: warning(10), high: warning(10) });

// The opaque audit starts at the window plane. Layers are listed nearest-first, not averaged or compared against white.
const overWindow = { backdrop: ['bg-window'] } as const;
const overIsland = { backdrop: ['bg-island', 'bg-window'] } as const;
const overPopup = { backdrop: ['bg-popup', 'bg-window'] } as const;
const overDialog = { backdrop: ['bg-dialog', 'bg-window'] } as const;
const overEditor = { backdrop: ['bg-editor', 'bg-window'] } as const;
const overTrack = { backdrop: ['progress-track', ...overIsland.backdrop] } as const;
const majorSurfaces = ['bg-island', 'bg-window', 'bg-popup', 'bg-dialog'] as const;
const onMajorSurface = (surface: (typeof majorSurfaces)[number]) =>
  surface === 'bg-window' ? undefined : overWindow;

const severityFills = [
  ['success-fg', 'success-bg'],
  ['warning-fg', 'warning-bg'],
  ['error-fg', 'error-bg'],
] as const;
const diffFills = [
  ['diff-added-fg', 'diff-added-bg'],
  ['diff-removed-fg', 'diff-removed-bg'],
] as const;
type StatusInk = Exclude<(typeof COLOR_ROLE_GROUPS.status)[number], `${string}-tint`>;
const statusInks = COLOR_ROLE_GROUPS.status.filter(
  (role): role is StatusInk => !role.endsWith('-tint'),
);
const identityFills = COLOR_ROLE_GROUPS.identity.filter((role) => role !== 'identity-ink');

// The classes of a log line's text (LogView.module.css). A selected and a fatal row, and a word that a search found, draw the row's own ink instead: see `fg` on their fills.
const logInks = [
  'syntax-key',
  'syntax-string',
  'syntax-number',
  'syntax-keyword',
  'syntax-variable',
  'syntax-comment',
  'syntax-operator',
] as const;
const dataInks = DATA_COLORS.map((hue): `data-${typeof hue}` => `data-${hue}`);

// Compare neighboring hues in the categorical order, not brand colors or the chart's grid/axis guides.
const dataSeparations: ContrastPair[] = [];
let priorInk: (typeof dataInks)[number] | undefined;
for (const ink of dataInks) {
  if (priorInk !== undefined) {
    dataSeparations.push(dataDistance(priorInk, ink, overIsland));
  }

  priorInk = ink;
}

const quietLevelInks = ['fg-secondary', 'data-cyan'] as const;
const levelStatusInks = ['status-info', 'status-attention', 'status-error'] as const;

const allStatusDistances = (inks: readonly ColorRole[]) =>
  inks.flatMap((foreground, i) =>
    inks.slice(i + 1).map((background) => statusDistance(foreground, background, overIsland)),
  );

const groups = {
  'body-text': [
    ...majorSurfaces.map((surface) => bodyText('fg', surface, onMajorSurface(surface))),
    // Monaco uses its own ink; the editor workspace around it also draws the ordinary foreground.
    bodyText('fg-editor', 'bg-editor', overWindow),
    bodyText('fg', 'bg-editor', overWindow),
    bodyText('fg', 'bg-inline', overIsland),
    bodyText('fg', 'bg-feedback', overIsland), // TooltipHost
    bodyText('fg-muted', 'bg-feedback', overIsland), // a toast's message
    bodyText('fg', 'error-bg', overIsland), // DataView failure
    bodyText('fg', 'warning-bg', overIsland), // LogView found text
    ...diffFills.flatMap(([, fill]) => [
      bodyText('fg', fill, overIsland), // DiffView values
      bodyText('fg-editor', fill, { ...overEditor, foregroundBackdrop: overEditor.backdrop }), // Monaco inline changes
    ]),
    ...DATA_COLORS.map((hue) => bodyText('fg', `tint-${hue}`, overIsland)),
  ],
  'secondary-text': [
    ...majorSurfaces.flatMap((surface) => [
      secondaryText('fg-muted', surface, onMajorSurface(surface)),
      secondaryText('fg-secondary', surface, onMajorSurface(surface)),
    ]),
    secondaryText('fg-muted', 'bg-editor', overWindow),
    secondaryText('fg-muted', 'bg-inline', overIsland),
    ...diffFills.map(([, fill]) => secondaryText('fg-muted', fill, overIsland)), // DiffView truncation indicator
  ],
  'disabled-text': [
    disabledText('fg-disabled', 'bg-inline', overIsland), // NumberInput
    disabledText('fg-disabled', 'bg-island', overWindow), // FormControl
    disabledText('fg-disabled', 'bg-popup', overWindow), // Menu
  ],
  'fill-text': [
    fillText('fg-over-accent', 'accent', overIsland),
    fillText('fg-over-accent', 'error-control', overIsland), // primary danger Button
    // Avatar
    ...identityFills.map((fill) => advisoryFillText('identity-ink', fill, overIsland)),
    // KindTile and PluginIcon use brand hues as ink, not as text fills.
    ...dataInks.map((ink) => fillText('fg-on-data', ink, overIsland)),
    // The solid Meter segment paints over the track; its other tones can carry a label too.
    ...dataInks.map((ink) => fillText('fg-on-data', ink, overTrack)),
    ...(['success-fg', 'warning-fg', 'error-fg', 'link', 'fg-secondary', 'fg-muted'] as const).map(
      (ink) => fillText('fg-on-data', ink, overTrack),
    ),
  ],
  'non-text': [
    ...majorSurfaces.map((surface) => nonText('icon', surface, onMajorSurface(surface))),
    nonText('fg-over-accent', 'accent', overWindow), // RailItem
    nonText('icon-active', 'selection-inactive', overIsland), // pinned ListFilterBar item
    nonText('border-control', 'bg-island', overWindow),
    nonText('border-control', 'bg-inline', overIsland), // neutral Badge and Chip
    nonText('border-control', 'bg-popup', overWindow), // palette filter chip
    nonText('focus-ring', 'bg-island', overWindow),
    nonText('focus-ring', 'bg-dialog', overWindow),
    // FormControl's outer outline paints on the surrounding plane. Its inner border paints on the field face.
    // Compare adjacent inks, not an outer ink layered on top of the inner. The inner need not stand out from its own face.
    nonText('focus-ring', 'focus-ring-inner', {
      ...overIsland,
      foregroundBackdrop: overIsland.backdrop,
    }),
    nonText('focus-ring', 'focus-ring-inner', {
      backdrop: ['bg-island', ...overDialog.backdrop],
      foregroundBackdrop: overDialog.backdrop,
    }),
    ...diffFills.flatMap(([ink, fill]) => [
      nonText(ink, fill, overIsland),
      nonText(ink, 'bg-island', overWindow),
    ]),
    ...DATA_COLORS.map((hue) => nonText(`data-${hue}`, `tint-${hue}`, overIsland)),
    // The severity scale (`SEVERITY_PRESENTATION`): debug's glyph on a plain surface, and the solid fill of a fatal badge.
    advisoryMark('data-cyan', 'bg-island', overWindow),
    advisoryMark('error-control', 'bg-island', overWindow),
    ...identityFills.map((fill) => advisoryMark(fill, 'bg-island', overWindow)), // Avatar
  ],
  selection: [
    ...COLOR_ROLE_GROUPS.selection.flatMap((fill) => [
      selectionText('fg', fill, overIsland), // DataTable and LogView rows
      selectionText('fg', fill, overPopup), // Menu items
      // Monaco flattens plain editor ink against the editor plane before drawing the selection.
      selectionText('fg-editor', fill, { ...overEditor, foregroundBackdrop: overEditor.backdrop }),
    ]),
    selectionText('fg-editor', 'selection-active', overPopup), // focused Menu metadata
    { ...selectionEdge('selection-active', 'bg-island', overWindow), onlyContrast: 'normal' },
    // Menus, the editor, Settings and table rows paint the stripe on the selected fill, not directly
    // on the surrounding plane. Translucent strokes and fills must clear both edges on each plane.
    ...[overWindow, overIsland, overPopup, overDialog, overEditor].flatMap((context) => [
      {
        ...selectionEdge('border-control', 'selection-active', context),
        onlyContrast: 'high' as const,
      },
      {
        ...selectionEdge('border-control', context.backdrop[0], {
          ...(context.backdrop[0] === 'bg-window' ? {} : overWindow),
          foregroundBackdrop: ['selection-active', ...context.backdrop],
        }),
        onlyContrast: 'high' as const,
      },
    ]),
  ],
  status: [
    ...severityFills.flatMap(([ink, fill]) => [
      status(ink, fill, overIsland),
      status(ink, 'bg-island', overWindow),
    ]),
    ...statusInks.flatMap((ink) => [
      status(ink, `${ink}-tint`, overIsland),
      status(ink, 'bg-island', overWindow),
    ]),
  ],
  terminal: [
    terminalText('terminal-fg', 'terminal-bg', overIsland),
    ...COLOR_ROLE_GROUPS.terminal
      .filter((role) => role.startsWith('ansi-'))
      .map((ink) =>
        terminalAnsi(ink, 'terminal-bg', {
          ...overIsland,
          ...(ink === 'ansi-black'
            ? { excludeScheme: 'dark' }
            : ink === 'ansi-white'
              ? { excludeScheme: 'light' }
              : {}),
        }),
      ),
  ],
  syntax: [
    ...COLOR_ROLE_GROUPS.syntax.map((ink) => syntax(ink, 'bg-editor', overWindow)),
    ...logInks.flatMap((ink) => [
      logSyntax(ink, 'bg-island', overWindow),
      hoveredSyntax(ink, 'hover-row', overIsland),
    ]),
  ],
  'data-separation': dataSeparations,
  // Status meaning still comes from the glyph or label. Compare hues within each status vocabulary, not across aliases.
  'status-separation': [
    ...allStatusDistances(statusInks),
    ...allStatusDistances(severityFills.map(([ink]) => ink)),
  ],
  // The two quiet steps of the severity scale against the three status inks the scale shares (info, warning, error). Trace and debug are not compared with each other: they are told apart by their glyph and their container, and their inks are
  // too near for a reader who sees no red or green.
  'level-separation': quietLevelInks.flatMap((quiet) =>
    levelStatusInks.map((loud) => levelDistance(quiet, loud, overIsland)),
  ),
} satisfies Record<ContrastPairGroup, readonly ContrastPair[]>;

/** Reviewed pair inventory for kit components and host terminal paint on opaque surfaces. */
export const contrastPairs: readonly ContrastPair[] = Object.values(groups).flat();
