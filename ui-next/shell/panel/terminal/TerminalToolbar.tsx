import { IconButton, RovingGroup, tip } from '@omniviewdev/kit';
import type { Platform } from '../../core/chords';
import { pressRepeats } from '../../doublePress';
import { chordGlyphs } from '@omniviewdev/kit';
import type { TerminalMenu } from './menu/useTerminalMenu';

// The tools at the end of a terminal's row: `role="toolbar"` with its name, 28 px ghost icon buttons 4 px apart, one Tab stop with the arrows of a row, Home and End. Find, Clear, Copy selection, Rename session (the tab's own name field), Split terminal (a new
// terminal where this one is, in a pane beside it), and More actions, which opens the terminal's own menu: what the buttons do, Paste, and what the plugins add. A button that cannot apply stays focusable and says why, in its description and the second line of
// its tooltip (S117, ch14 P2). Where the row has no room for them Copy, Rename and Split are in the menu alone, and then Find and Clear too.

export const TERMINAL_TOOLS_LABEL = 'Terminal tools';
export const NO_SELECTION = 'Select text in the terminal first';
export const NO_TAB = "The session's tab is not on screen";
/** Why Split terminal cannot apply: no other pane fits (each needs 80 px), the body is not in a deck of panes, or the terminal cannot say where it is (the split starts where the host says the terminal is, never in a guess). */
export const NO_ROOM = 'No room for another pane';
export const NO_PANES = 'Panes are not available here';
export const NO_DIRECTORY = 'This terminal cannot say where it is, so a split cannot start there';
/** The words of the tab menu's Rename session… for a session its plugin left behind. */
export const HELD_RENAME =
  'The plugin was unloaded: this session stays as it is until it is closed.';

export type TerminalToolbarProps = {
  /** Some of the output is selected: Copy has something to copy. */
  readonly selected: boolean;
  /** A copy was just made: the Copy button confirms itself with a check (the mock's `confirmCopy`). */
  readonly copied: boolean;
  /** The find bar is open: the Find button is pressed, and a press closes it. */
  readonly finding: boolean;
  /** Writes the find chord in the Find button's tip: Command F on a Mac, Control F elsewhere. */
  readonly platform: Platform;
  readonly onFind: () => void;
  readonly onClear: () => void;
  readonly onCopy: () => void;
  /** Starts the rename of this session's tab (the strip draws the field); absent where there is no strip to draw it in. */
  readonly onRename: (() => void) | undefined;
  /** Why Rename cannot apply, when it is not for want of a strip (`NO_TAB`): the words of the tab's own menu. */
  readonly renameReason?: string | undefined;
  /** Splits the terminal into a new pane (a NEW terminal where this one is); absent where it cannot apply (`splitReason` says why). */
  readonly onSplit?: (() => void) | undefined;
  /** Why Split terminal cannot apply; with no `splitReason` too, the toolbar has no Split at all (a window that gives no way to split). */
  readonly splitReason?: string | undefined;
  /** The pane has little room: Copy, Rename and Split are in the menu alone. */
  readonly room?: 'wide' | 'narrow' | 'tight' | undefined;
  /** What opens the terminal's menu from the last button. */
  readonly menu: TerminalMenu['button'];
};

export function TerminalToolbar({
  selected,
  copied,
  finding,
  platform,
  onFind,
  onClear,
  onCopy,
  onRename,
  renameReason,
  onSplit,
  splitReason,
  room = 'wide',
  menu,
}: TerminalToolbarProps) {
  return (
    <RovingGroup label={TERMINAL_TOOLS_LABEL} kind="row" role="toolbar" gap={4} align="center">
      {room === 'tight' ? null : (
        <>
          <IconButton
            icon="search"
            label="Find"
            variant="ghost"
            pressed={finding}
            data-terminal-tool="find"
            {...tip(`Find\n${chordGlyphs('Mod+F', platform)}`)}
            onClick={onFind}
          />
          <IconButton
            icon="eraser"
            label="Clear"
            variant="ghost"
            data-terminal-tool="clear"
            {...tip('Clear')}
            onClick={onClear}
          />
        </>
      )}
      {room !== 'wide' ? null : (
        <>
          <IconButton
            icon={copied ? 'check' : 'copy'}
            label="Copy selection"
            variant="ghost"
            disabledReason={selected ? undefined : NO_SELECTION}
            data-terminal-tool="copy"
            {...tip(selected ? 'Copy selection' : `Copy selection\n${NO_SELECTION}`)}
            onClick={onCopy}
          />
          <IconButton
            icon="pencil"
            label="Rename session"
            variant="ghost"
            disabledReason={onRename === undefined ? (renameReason ?? NO_TAB) : undefined}
            data-terminal-tool="rename"
            {...tip(
              onRename === undefined
                ? `Rename session\n${renameReason ?? NO_TAB}`
                : 'Rename session',
            )}
            onClick={onRename}
          />
          {onSplit === undefined && splitReason === undefined ? null : (
            <IconButton
              icon="columns"
              label="Split terminal"
              variant="ghost"
              disabledReason={onSplit === undefined ? splitReason : undefined}
              data-terminal-tool="split"
              {...pressRepeats('split')}
              {...tip(
                onSplit === undefined
                  ? `Split terminal\n${splitReason ?? NO_PANES}`
                  : 'Split terminal',
              )}
              onClick={onSplit}
            />
          )}
        </>
      )}
      <IconButton
        icon="ellipsis"
        label="More actions"
        variant="ghost"
        data-terminal-tool="more"
        {...tip('More actions')}
        {...menu}
      />
    </RovingGroup>
  );
}
