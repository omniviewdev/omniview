import type { IconName } from '@omniviewdev/kit';
import type { Platform } from '../core/chords';
import { shortcutText } from '../core/keymap/shortcuts';
import { defaultKeymap, type Keymap } from '../core/keymap/keymap';
import {
  type CloseResult,
  type CloseScope,
  type TabId,
  type TabResult,
  type TabsStore,
} from '../core/tabs';

// The commands of one tab, defined once: the tab's context menu (S55) and the palette list the same rows, with the same words, reasons and chord. Every row runs the tab model's own operation;
// the reasons are the mock's (`shell-tabs.js` `menuItems`), and a reason is only said when the model would do nothing.

type Answer = CloseResult | TabResult | { readonly status: 'done' };

export type TabCommand = {
  readonly title: string;
  readonly icon: IconName;
  /** The chord the shell binds to it, written for the platform. Absent: none is bound. */
  readonly shortcut?: string | undefined;
  /** Why it cannot run now. Absent: it can. */
  readonly unavailable?: string;
  /** What it runs on: the row picked from `choices`, when it has them. */
  readonly run: (choice?: string) => Answer;
  /** The rows of a command that picks one (the window to move to): it is a submenu. */
  readonly choices?: ReadonlyArray<{ readonly id: string; readonly title: string }>;
};

type Deps = {
  readonly tabs: TabsStore;
  readonly platform: Platform;
  /** The app's own window, where Command W is the shell's; a browser tab keeps that for itself. */
  readonly native: boolean;
  /** What the person's chords are. Absent: the defaults. */
  readonly keymap?: Keymap | undefined;
  /** Opens a new tab right of the one named. Absent: the window has no new-tab control. */
  readonly onNewTab?: ((after?: TabId) => void) | undefined;
};

const NO_TAB = 'There is no tab';

/** Why Back and Forward do nothing. */
export const NOWHERE = {
  back: 'There is no earlier page in this tab',
  forward: 'There is no later page in this tab',
} as const;

/** The words of the ways to close many (S42), which take tabs of one connection alone (`areaFace`): the title, and the reason when nothing is left to close because there is no such tab, or because every such tab is pinned. */
const CLOSING = {
  others: {
    title: 'Close other tabs',
    bare: 'There are no other tabs',
    pinned: 'The other tabs are pinned',
  },
  right: {
    title: 'Close tabs to the right',
    bare: 'There are no tabs to the right',
    pinned: 'The tabs to the right are pinned',
  },
  left: {
    title: 'Close tabs to the left',
    bare: 'There are no tabs to the left',
    pinned: 'The tabs to the left are pinned',
  },
  unpinned: {
    title: 'Close all but pinned',
    bare: 'There are no unpinned tabs',
    pinned: 'There are no unpinned tabs',
  },
  area: { title: 'Close all', bare: '', pinned: '' },
} as const;

/** The windows' rows: only an app with more than one window has them. */
export const WINDOW_GROUP = ['move-new', 'move-to'] as const;

/** The menu's groups, in the mock's order (S55); there is no split view. */
export const TAB_MENU_GROUPS = [
  ['new-right', 'duplicate', 'pin', 'reload'],
  WINDOW_GROUP,
  ['close', 'close-others', 'close-right', 'close-left', 'close-unpinned', 'close-area'],
  ['reopen'],
] as const;

/** What the palette lists, in order: the same rows, the two that move the focus between tabs, and the two that walk the history of the one on screen. */
export const TAB_PALETTE_COMMANDS = [
  'new',
  'close',
  'close-others',
  'close-right',
  'close-left',
  'close-unpinned',
  'close-area',
  'duplicate',
  'pin',
  'reload',
  'reopen',
  'next',
  'previous',
  'back',
  'forward',
] as const;

export type TabCommandId =
  | 'new'
  | 'new-right'
  | 'duplicate'
  | 'pin'
  | 'reload'
  | 'close'
  | 'close-others'
  | 'close-right'
  | 'close-left'
  | 'close-unpinned'
  | 'close-area'
  | 'move-new'
  | 'move-to'
  | 'reopen'
  | 'next'
  | 'previous'
  | 'back'
  | 'forward';

/** The commands of the tab `id` (the menu's tab, or the one on screen for the palette), made from what is true now. */
export function tabCommands(
  { tabs, platform, native, onNewTab, keymap = defaultKeymap(platform, native) }: Deps,
  id: TabId | null,
): Record<TabCommandId, TabCommand> {
  const shortcutOf = (
    command: 'new' | 'close' | 'reopen' | 'next' | 'previous' | 'back' | 'forward',
  ): string | undefined => shortcutText(keymap, `host.tab.${command}`, platform, native);

  const state = tabs.getSnapshot();
  const tab = id === null ? undefined : state.tabs[id];
  const none = tab === undefined ? NO_TAB : undefined;
  const area = tab === undefined ? [] : tabs.inArea(tab.id);
  const at = tab === undefined ? -1 : area.indexOf(tab.id);
  const nothingBetween = {
    others: area.length === 1,
    right: at === area.length - 1,
    left: at === 0,
    unpinned: true,
    area: true,
  };
  const name = tab === undefined ? '' : ` in ${tabs.areaFace(tab.id).name}`;
  // The strip shows every connection: where there are several, the words say which one a close stays in.
  const where = area.length < state.order.length ? name : '';
  const closing = (scope: CloseScope): TabCommand => {
    const words = CLOSING[scope];
    return {
      title: `${words.title}${scope === 'area' ? name : where}`,
      icon: 'close',
      unavailable:
        tab === undefined
          ? NO_TAB
          : tabs.closing(scope, tab.id).length > 0
            ? undefined
            : `${words[nothingBetween[scope] ? 'bare' : 'pinned']}${where}`,
      run: () => tabs.closeMany(scope, id ?? undefined),
    };
  };
  const reopen = tabs.canReopen();
  const others = state.order.length > 1 ? undefined : 'There is no other tab.';
  const noNew = onNewTab === undefined ? 'This window has no new tab' : undefined;
  const { windows } = tabs;
  const elsewhere = windows?.others() ?? [];
  const moveUnavailable = tab === undefined ? NO_TAB : windows?.moveUnavailable(tab.id);
  return {
    new: {
      title: 'New tab',
      icon: 'plus',
      shortcut: shortcutOf('new'),
      unavailable: noNew,
      run: () => {
        onNewTab?.();
        return { status: 'done' };
      },
    },
    'new-right': {
      title: 'New tab to the right',
      icon: 'plus',
      unavailable: none ?? noNew,
      run: () => {
        onNewTab?.(id ?? undefined);
        return { status: 'done' };
      },
    },
    duplicate: {
      title: 'Duplicate tab',
      icon: 'copy',
      unavailable:
        none ?? (tab?.face.singleton ? `Only one ${tab.face.title} tab can exist` : undefined),
      run: () => tabs.duplicate(id ?? undefined),
    },
    pin: {
      title: tab?.flags.pinned ? 'Unpin tab' : 'Pin tab',
      icon: 'pin',
      unavailable: none,
      run: () => tabs.pin(id ?? undefined),
    },
    reload: {
      title: 'Reload tab',
      icon: 'refresh',
      unavailable: none,
      run: () => tabs.reload(id ?? undefined),
    },
    close: {
      title: 'Close tab',
      icon: 'close',
      shortcut: shortcutOf('close'),
      unavailable: none,
      run: () => tabs.close(id ?? undefined),
    },
    'close-others': closing('others'),
    'close-right': closing('right'),
    'close-left': closing('left'),
    'close-unpinned': closing('unpinned'),
    'close-area': closing('area'),
    'move-new': {
      title: 'Move to new window',
      icon: 'external-link',
      unavailable: moveUnavailable,
      run: () =>
        windows === undefined || tab === undefined ? { status: 'noop' } : windows.moveToNew(tab.id),
    },
    'move-to': {
      title: 'Move to window',
      icon: 'external-link',
      unavailable:
        moveUnavailable ?? (elsewhere.length === 0 ? 'There is no other window' : undefined),
      choices: elsewhere.map(({ name, label }) => ({ id: name, title: label })),
      run: (name) =>
        windows === undefined || tab === undefined || name === undefined
          ? { status: 'noop' }
          : windows.moveTo(name, tab.id),
    },
    reopen: {
      title: 'Reopen closed tab',
      icon: 'undo',
      shortcut: shortcutOf('reopen'),
      unavailable: reopen.ok ? undefined : reopen.message,
      run: () => tabs.reopen(),
    },
    next: {
      title: 'Next tab',
      icon: 'arrow-right',
      shortcut: shortcutOf('next'),
      unavailable: others,
      run: () => tabs.next(),
    },
    previous: {
      title: 'Previous tab',
      icon: 'arrow-left',
      shortcut: shortcutOf('previous'),
      unavailable: others,
      run: () => tabs.previous(),
    },
    back: {
      title: 'Back',
      icon: 'arrow-left',
      shortcut: shortcutOf('back'),
      unavailable: none ?? (tabs.canBack(id ?? undefined) ? undefined : NOWHERE.back),
      run: () => tabs.back(id ?? undefined),
    },
    forward: {
      title: 'Forward',
      icon: 'arrow-right',
      shortcut: shortcutOf('forward'),
      unavailable: none ?? (tabs.canForward(id ?? undefined) ? undefined : NOWHERE.forward),
      run: () => tabs.forward(id ?? undefined),
    },
  };
}
