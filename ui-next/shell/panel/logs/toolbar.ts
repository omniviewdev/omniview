import type { IconName, LogTimestamps, LogViewRoom, LogViewState } from '@omniviewdev/kit';
import { EXPORT_FORMATS, type ExportFormat } from './export';

// The tools of a log, at the end of its one row: Follow, Pause, Wrap lines and Clear as buttons, and the rest behind More actions. A toggle has one fixed name and its state in `aria-pressed` (ch16 S117), and a button that cannot apply says why.
// Pure: the component draws what this says.

/** The toolbar's accessible name: the tool, then `tools` (the mock's `aria-label="${title} tools"`). */
export const LOG_TOOLS_LABEL = 'Logs tools';
/** The button that holds what does not fit, and the menu it opens (the mock's `More actions`, shell-regions.js 318, and its menu `Logs actions`). */
export const MORE_LABEL = 'More actions';
export const MORE_MENU_LABEL = 'Logs actions';
/** Why Export cannot be pressed while a file is being written. */
export const EXPORT_BUSY = 'An export is already running';

export type LogToolId =
  | 'previous-match'
  | 'next-match'
  | 'follow'
  | 'pause'
  | 'wrap'
  | 'clear'
  | 'timestamps'
  | 'histogram'
  | 'copy'
  | 'export'
  | 'beside';

/** One entry of the menu a button opens. */
export type LogToolChoice = { readonly id: ExportFormat; readonly label: string };

/** One button: its name (fixed), its glyph, whether it is a toggle and in what state, and why it cannot be pressed now. */
export type LogTool = {
  readonly id: LogToolId;
  readonly label: string;
  readonly icon: IconName;
  /** A toggle says its state; undefined: a plain command, with no `aria-pressed` at all. */
  readonly pressed?: boolean | undefined;
  /** Why the button does nothing now. It stays focusable and says so (the kit's reasoned disable). */
  readonly disabledReason?: string | undefined;
  /** What the button does is in progress (`aria-busy`, and the kit's loader after a second). */
  readonly busy?: boolean | undefined;
  /** The button opens a menu of these instead of acting by itself; a choice is what is pressed. */
  readonly choices?: readonly LogToolChoice[] | undefined;
};

export type LogToolsInput = {
  /** What the view says of itself (the kit's `LogViewControls.getSnapshot`). */
  readonly state: LogViewState;
  /** The clock the rows show. */
  readonly timestamps: LogTimestamps;
  /** The list wraps its long lines (the session's choice, `LogView`'s `wrap`). */
  readonly wrap: boolean;
  /** The lines over time stand over the list (the session's choice, `LogView`'s `histogram`). Absent: the log cannot count its lines. */
  readonly histogram?: boolean | undefined;
  /** The row has no room for the buttons of the previous and the next match: they are behind More actions. */
  readonly steps?: boolean | undefined;
  /** An export is being written. */
  readonly exporting: boolean;
  /** The shell that can stand beside the log. Absent: there is no panel to stand in. */
  readonly beside?: { readonly label: string; readonly reason: string | undefined } | undefined;
};

const NO_LINES = 'There are no lines yet';

const EXPORT_CHOICES: readonly LogToolChoice[] = [
  { id: 'text', label: EXPORT_FORMATS.text.label },
  { id: 'json', label: EXPORT_FORMATS.json.label },
];

/**
 * The tools in their order: what a person reaches for while a log runs comes first and stands in the row; what is done once in a while comes after. Copy and Export write the same rows, so
 * they cannot apply for the same reasons.
 */
export function logToolsOf({
  state,
  timestamps,
  wrap,
  histogram,
  steps = false,
  exporting,
  beside,
}: LogToolsInput): readonly LogTool[] {
  const copyReason = state.drawn ? undefined : state.held ? 'No lines match the filters' : NO_LINES;
  return [
    { id: 'follow', label: 'Follow', icon: 'arrow-down-to-line', pressed: state.following },
    {
      id: 'pause',
      label: 'Pause log updates',
      icon: 'pause',
      pressed: state.paused,
      // The mock disables it for a stream that has ended ('The stream has ended'); one that failed is as over, and a pause on it holds nothing.
      disabledReason:
        state.feed === 'ended'
          ? 'The stream has ended'
          : state.feed === 'failed'
            ? 'The stream has failed'
            : undefined,
    },
    { id: 'wrap', label: 'Wrap lines', icon: 'wrap-text', pressed: wrap },
    {
      id: 'clear',
      label: 'Clear',
      icon: 'eraser',
      disabledReason: state.held ? undefined : NO_LINES,
    },
    ...(steps
      ? ([
          { id: 'previous-match', label: 'Previous match', icon: 'chevron-up' },
          { id: 'next-match', label: 'Next match', icon: 'chevron-down' },
        ] as const)
      : []),
    {
      id: 'timestamps',
      label: 'Show timestamps in UTC',
      icon: 'globe',
      pressed: timestamps === 'utc',
    },
    ...(histogram === undefined
      ? []
      : [
          {
            id: 'histogram',
            label: 'Show lines over time',
            icon: 'chart-column',
            pressed: histogram,
          } as const,
        ]),
    { id: 'copy', label: 'Copy', icon: 'copy', disabledReason: copyReason },
    {
      id: 'export',
      label: 'Export',
      icon: 'download',
      busy: exporting,
      choices: EXPORT_CHOICES,
      disabledReason: exporting ? EXPORT_BUSY : copyReason,
    },
    ...(beside === undefined
      ? []
      : [
          {
            id: 'beside',
            label: beside.label,
            icon: 'columns',
            disabledReason: beside.reason,
          } as const,
        ]),
  ];
}

/**
 * The tooltip of a button: its name, and under it the reason when it cannot apply (the mock's `H.tip({ label, keys, reason })`: the reason is a second muted line). No key hint: the mock gives these four commands
 * no chord (shell-panel.js 2815-2844 binds only Find and Close session in the panel) and its toolbar buttons pass none (shell-regions.js 312).
 */
export const tipOf = (tool: LogTool): string =>
  tool.disabledReason === undefined ? tool.label : `${tool.label}\n${tool.disabledReason}`;

/** What a person who cannot see the toolbar is told: a copy that was made, and one that was not. */
export type LogAnnouncement =
  | { readonly kind: 'copied'; readonly lines: number }
  | { readonly kind: 'copy-failed' };

const plural = (count: number, word: string): string =>
  `${count.toLocaleString('en-US')} ${word}${count === 1 ? '' : 's'}`;

/** The polite announcement: the mock's `N lines copied` (shell-panel.js 1450), and its failure in the words of its toast (1452), which the host has no toast layer for yet. */
export function announcementOf(announcement: LogAnnouncement): string {
  if (announcement.kind === 'copy-failed') {
    return "Couldn't copy. The clipboard isn't available here. Select the lines and copy them with the keyboard.";
  }

  // The mock says `N lines copied` with the count of all its lines, also when a level filter wrote fewer (shell-panel.js 2067: `rt.lineCount`); this says how many were written.
  return `${plural(announcement.lines, 'line')} copied`;
}

/** How many tools stand in the row: Clear gives way where it is narrow, and Wrap lines too where the sources need their room there or it is tight. The rest are behind More actions. */
export const toolsInRow = (room: LogViewRoom): number =>
  room === 'wide' ? 4 : room === 'narrow' ? 2 : room === 'last' || room === 'bare' ? 0 : 1;

/**
 * What an overflow entry says for a button. A toggle in the row keeps one name and says its state in `aria-pressed`; the overflow uses command labels that say what pressing the entry does.
 */
export function menuLabelOf(tool: LogTool): string {
  const name = nameInMenu(tool);
  // A menu item has no second line for a reason (the button's tooltip has): the reason follows the name, in brackets, so that the text and the name of the item say it.
  return tool.disabledReason === undefined ? name : `${name} (${tool.disabledReason})`;
}

function nameInMenu(tool: LogTool): string {
  switch (tool.id) {
    case 'follow':
      return tool.pressed === true ? 'Stop following' : 'Follow';
    case 'pause':
      return tool.pressed === true ? 'Resume log updates' : tool.label;
    case 'wrap':
      return tool.pressed === true ? 'Stop wrapping lines' : tool.label;
    case 'timestamps':
      return tool.pressed === true ? 'Show timestamps in local time' : tool.label;
    case 'histogram':
      return tool.pressed === true ? 'Hide lines over time' : tool.label;
    case 'previous-match':
    case 'next-match':
    case 'clear':
    case 'copy':
    case 'export':
    case 'beside':
      return tool.label;
  }
}
