import type { StatusRole, TabTooltipStatus } from '@omniviewdev/kit';
import type { Platform } from '../core/chords';
import type { StripItem, TabId } from '../core/tabs';

// The words a tab is read and described with. The model's identity is the one answer for what a tab is called (core/tabs/identity.ts: label, accessible name, the tooltip's breadcrumb); what the strip
// adds are the words of the flags (ch16 S17 to S25), so a state is never only a colour or a glyph.

type Flag = { readonly word: string; readonly role: StatusRole };

/** The flags a tab is in, in the order the mock says them, each with the word it is said by and the role of the glyph that stands beside the word in the tooltip. */
function flagsOf(item: StripItem): readonly Flag[] {
  return [
    ...(item.attention === false ? [] : [{ word: 'needs attention', role: item.attention === 'error' ? ('error' as const) : ('attention' as const) }]),
    ...(item.unsaved ? [{ word: 'unsaved changes', role: 'attention' as const }] : []),
    ...(item.pinned ? [{ word: 'pinned', role: 'info' as const }] : []),
    ...(item.preview ? [{ word: 'preview', role: 'info' as const }] : []),
  ];
}

/** The tab's accessible name: the identity's name (title, then scope and qualifier), then the flags. It contains the text the tab draws (WCAG 2.5.3). */
export function tabName(item: StripItem): string {
  return [item.identity.name, ...flagsOf(item).map(({ word }) => word)].join(', ');
}

/** The flags of a tab as the rich tooltip draws them (the kit's `TabTooltip`): one line each, capitalised, with the glyph of its role (ch16 S17). */
export function tabStates(item: StripItem): readonly TabTooltipStatus[] {
  return flagsOf(item).map(({ word, role }) => ({ role, label: `${word.charAt(0).toUpperCase()}${word.slice(1)}` }));
}

/** The id of a tab's DOM element: the strip, the panel's label and the focus all name a tab by it. `prefix` is the shell's own (`useId`). */
export function tabDomId(prefix: string, id: TabId): string {
  return `${prefix}-${id}`;
}

/** The key of the card a tab opens: the window's one hover host asks for the content of a card by the key its trigger carries, and a tab's is its id after a prefix no session's id has. */
export const TAB_CARD_PREFIX = 'tab:';

export const tabCardKey = (id: TabId): string => `${TAB_CARD_PREFIX}${id}`;

const CHORDS = {
  close: { native: { mac: '⌘W', other: 'Ctrl+W' }, web: { mac: '⌃⌥W', other: 'Ctrl+Alt+W' } },
  reopen: { native: { mac: '⌘⇧T', other: 'Ctrl+Alt+Shift+T' }, web: { mac: '⌃⌥⇧T', other: 'Ctrl+Alt+Shift+T' } },
  next: { native: { mac: '⌃Tab', other: 'Ctrl+Tab' }, web: { mac: '⌃⌥→', other: 'Ctrl+Alt+→' } },
  previous: { native: { mac: '⌃⇧Tab', other: 'Ctrl+Shift+Tab' }, web: { mac: '⌃⌥←', other: 'Ctrl+Alt+←' } },
} as const;

/** The chord of a tab command as it is said: the one of the app's own window, or, in a browser tab, which keeps those for itself, the shell's Control Option (Control Alt) one. Reopen is that one in the app's own window on Windows and Linux too: its menu owns Control Shift T. */
export const tabChordText = (command: keyof typeof CHORDS, platform: Platform, native: boolean): string => CHORDS[command][native ? 'native' : 'web'][platform];
