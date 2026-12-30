import type { IconName } from '../components/Icon';
import type { StatusRole } from '../components/Status';
import type { TokenName } from '../generated/tokenNames';
import { tokenVar } from '../theme/tokenVar';
import { SEVERITIES, type Severity } from './vocabulary';

/**
 * How one step of the severity scale is drawn and said. The scale itself (`SEVERITIES`: trace, debug, info, warning, error, fatal, quietest to loudest) is the SDK's; this is
 * the Kit's one answer to what each step looks like, so that a log row, a problem, a badge on a graph and any surface of a plugin agree. Every step has a glyph, a word and
 * an ink of its own, and a surface says the word as well as drawing the glyph: a colour is never the only cue.
 */
export type SeverityPresentation = {
  /** The one glyph of the step, from the registry. No other step draws it. */
  readonly glyph: IconName;
  /** The step in a word, as a person and assistive technology say it (`Warning`). A log's level column abbreviates it to five letters of its own. */
  readonly word: string;
  /**
   * The status role of the design that reports the same thing, for a surface that can draw the seven roles and nothing else (a status cell): `info`, `attention` for a warning, `error`. A fatal failure is an error
   * there, with a glyph of its own where the surface can draw one. Trace and debug have none: they say how much a source tells, which is no state a thing can be in.
   */
  readonly role: StatusRole | undefined;
  /** The colour of the step's mark on a plain surface: its glyph, the edge of its row. A surface that paints with canvas reads it with `getComputedStyle`; a stylesheet names the token itself. */
  readonly ink: `var(${TokenName})`;
  /** The colour behind the mark when the step is drawn as a badge, soft for every step but `fatal`, which is solid. Absent: the step draws no container (trace, the quietest). */
  readonly fill: `var(${TokenName})` | undefined;
  /** The colour of the mark on `fill`: its ink on a soft fill, the colour of text over an accent on the solid one. */
  readonly onFill: `var(${TokenName})`;
};

/**
 * The glyph, the word and the colours of every step of the scale. Color starts at a warning. The quiet steps are drawn in outline glyphs and the inks of text and icons (trace the faintest,
 * no container; debug muted; info as any glyph), the two that ask for attention in the filled status glyphs (warning amber, error red), and fatal in the one octagon, solid on a badge and tinted across a row, so that it
 * stands over an error.
 */
export const SEVERITY_PRESENTATION = {
  trace: {
    glyph: 'activity',
    word: 'Trace',
    role: undefined,
    ink: tokenVar('--ov-fg-faint'),
    fill: undefined,
    onFill: tokenVar('--ov-fg-faint'),
  },
  debug: {
    glyph: 'bug',
    word: 'Debug',
    role: undefined,
    ink: tokenVar('--ov-fg-muted'),
    fill: tokenVar('--ov-fill-quiet'),
    onFill: tokenVar('--ov-fg-muted'),
  },
  info: {
    glyph: 'info',
    word: 'Info',
    role: 'info',
    ink: tokenVar('--ov-icon'),
    fill: tokenVar('--ov-fill-quiet'),
    onFill: tokenVar('--ov-icon'),
  },
  warning: {
    glyph: 'status-warning',
    word: 'Warning',
    role: 'attention',
    ink: tokenVar('--ov-status-attention'),
    fill: tokenVar('--ov-status-attention-tint'),
    onFill: tokenVar('--ov-status-attention'),
  },
  error: {
    glyph: 'status-error',
    word: 'Error',
    role: 'error',
    ink: tokenVar('--ov-status-error'),
    fill: tokenVar('--ov-status-error-tint'),
    onFill: tokenVar('--ov-status-error'),
  },
  fatal: {
    glyph: 'octagon-x',
    word: 'Fatal',
    role: 'error',
    ink: tokenVar('--ov-error-fg'),
    fill: tokenVar('--ov-error-control'),
    onFill: tokenVar('--ov-fg-over-accent'),
  },
} as const satisfies Readonly<Record<Severity, SeverityPresentation>>;

/** Whether a name is a step of the severity scale. A guard for what a host or a plugin sends as text. */
export const isSeverity = (name: string): name is Severity =>
  (SEVERITIES as readonly string[]).includes(name);

/** The place of a step on the scale: 1 for trace up to 6 for fatal, the SDK's own ranks and the numbers a frame's severity column carries. A higher rank is more severe. */
export const SEVERITY_RANK: Readonly<Record<Severity, number>> = {
  trace: 1,
  debug: 2,
  info: 3,
  warning: 4,
  error: 5,
  fatal: 6,
};

/** A step in a word: `Warning`. The same words every surface says it in. */
export function formatSeverity(severity: Severity): string {
  return SEVERITY_PRESENTATION[severity].word;
}
