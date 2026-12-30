import { focusShownPage } from '../tabs/pageFocus';
import { askBodyFocus, askShownBodyFocus, clearBodyFocus } from './bodyFocus';
import { extentOf } from './panes/geometry';
import {
  paneToward,
  type PaneStep,
  type PanelStore,
  type ShowOptions,
  type ToolId,
} from '../core/panel';

// Where the focus goes when the panel opens and closes (ch16 S105, S116; the mock's `focusPanel` and `focusPage`). The regions say where their focus goes (`data-shell-region`,
// `data-shell-focus`, as ../useRegionKeys.ts reads them): opening the panel asks for the body of the session on screen (./bodyFocus.ts) and puts the focus on its tool on screen when no body
// takes it, and closing it from inside returns the focus to the page, so an action never leaves the focus on <body>.

const PANEL = '[data-shell-region="panel"]';
const HANDLE = '[data-shell-part="panelHandle"]';

const target = (region: string): HTMLElement | null =>
  document.querySelector<HTMLElement>(`${region} [data-shell-focus], ${region}[data-shell-focus]`);

/** Whether an element is inside the panel. */
export const inPanel = (node: EventTarget | null): boolean =>
  node instanceof Element && node.closest(PANEL) !== null;

/** Whether an element is the panel's resize separator. It is a sibling of the region, not inside it, so `inPanel` does not take it for part of the panel; it goes when the panel does, and so does the focus on it. */
const onHandle = (node: EventTarget | null): boolean =>
  node instanceof Element && node.matches(HANDLE);

/** Puts the focus on the panel's one stop: its tool on screen. False when the panel is not drawn. */
export function focusPanel(): boolean {
  const element = target(`${PANEL}:not([hidden])`);
  element?.focus();
  return element !== null && document.activeElement === element;
}

/** Return to the current page's keyboard entry, not the page that opened the panel. */
export function focusPage(): boolean {
  return focusShownPage();
}

function returnToPage(owner: Element | null): void {
  queueMicrotask(() => {
    if (document.activeElement === owner || document.activeElement === document.body) {
      focusPage();
    }
  });
}

/** Opens the panel and moves the keyboard into the body of the session it opens on, once React has drawn it (the region is hidden until then, and a hidden element takes no focus). */
export function showPanel(store: PanelStore, options?: ShowOptions): void {
  store.show(options);
  focusAfterOpen(store);
}

// A body that cannot take the keys yet (an emulator still loading, a stream not made yet) keeps its ask and takes the keyboard the moment it can; the panel's own stop takes them meanwhile, so opening the panel never leaves the window without a keyboard.
function focusAfterOpen(store: PanelStore): void {
  askShownBodyFocus(store, focusPanel);
}

/** Hides the panel. A focus that was inside it, or on its separator, goes to the page: the element it was on is about to stop being drawn. */
export function hidePanel(store: PanelStore): void {
  const owner = document.activeElement;
  const inside = inPanel(owner) || onHandle(owner);
  store.hide();
  // The bodies go with the panel: an ask that waited for one is not a keyboard the panel may take when it opens again.
  clearBodyFocus(store);
  if (inside) {
    returnToPage(owner);
  }
}

/**
 * A drag released below the threshold hides the panel, the splitter's own way of hiding it: the separator it pressed on had the focus and goes with the panel, so the focus goes to the page, as it
 * does when the panel is hidden any other way. Called by the splitter once the release has hidden the panel, while the separator is still there.
 */
export function leaveHandle(): void {
  if (onHandle(document.activeElement)) {
    returnToPage(document.activeElement);
  }
}

export function togglePanelMaximized(store: PanelStore): void {
  store.toggleMaximized();
  if (store.getSnapshot().maximized && !inPanel(document.activeElement)) {
    focusAfterOpen(store);
  }
}

/** The toggle: open and focus, or hide. */
export function togglePanel(store: PanelStore): void {
  if (store.getSnapshot().open) {
    hidePanel(store);
  } else {
    showPanel(store);
  }
}

/** Puts the focus on a tab of one of the panel's strips by its id, once React has drawn the strip without the tab that closed. */
export function focusTab(strip: 'sessionTabs' | 'panelTools', id: string): void {
  queueMicrotask(() => {
    const tabs = document.querySelectorAll<HTMLElement>(
      `${PANEL} [data-shell-part="${strip}"] [role="tab"]`,
    );
    [...tabs].find((tab) => tab.dataset.tabId === id)?.focus();
  });
}

/**
 * The pane chords (the `host.panel.pane.*` commands of the keymap): moves the keyboard from the active pane of the tool on screen to the pane `step` asks for, and makes that pane the active one. False when there is nowhere to go (one pane, the end of a row), so that the key is
 * left alone.
 */
export function moveToPane(store: PanelStore, step: PaneStep, tool?: ToolId): boolean {
  const shown = tool === undefined ? store.selectors.shown(store.getSnapshot()) : { tool };
  const layout =
    shown === null ? null : store.selectors.paneLayout(store.getSnapshot(), shown.tool);
  const target = layout === null ? undefined : paneToward(layout, step);
  const pane = layout?.panes.find((one) => one.id === target);
  if (shown === null || pane === undefined || target === undefined) {
    return false;
  }

  store.focusPane(shown.tool, target);
  askBodyFocus(store, pane.session);
  return true;
}

/** The layout of a tool when it has panes to move between. */
const panesOf = (store: PanelStore, tool: ToolId) => {
  const layout = store.selectors.paneLayout(store.getSnapshot(), tool);
  return layout !== null && layout.panes.length > 1 ? layout : undefined;
};

/** Puts the keyboard on the sash after the active pane of a tool (before it, for the last pane), so that its arrow keys, Home, End and Enter work: the way to a sash for a person who cannot point and cannot use the pane chords. False when the tool has one pane or no sash is drawn. */
export function focusSashOfActivePane(store: PanelStore, tool: ToolId): boolean {
  const layout = panesOf(store, tool);
  if (layout === undefined) {
    return false;
  }

  const at = layout.panes.findIndex((pane) => pane.id === layout.active);
  const boundary = String(at < layout.panes.length - 1 ? at : at - 1);
  const sash = [...document.querySelectorAll<HTMLElement>('[data-shell-part="paneSash"]')].find(
    (one) => one.getAttribute('data-boundary') === boundary,
  );
  sash?.focus();
  return sash !== undefined && document.activeElement === sash;
}

/** Every pane of the tool the same share, against the length of the deck now (what a double click on a sash does). False when the tool has one pane or no deck is drawn. */
export function equaliseTool(store: PanelStore, tool: ToolId): boolean {
  const layout = panesOf(store, tool);
  const deck = document.querySelector<HTMLElement>('[data-shell-part="panelDeck"]');
  const extent =
    layout === undefined || deck === null ? 0 : extentOf(deck, layout.axis, layout.panes.length);
  return extent > 0 && store.equalisePanes(tool, extent).status !== 'refused';
}

const rests = new WeakMap<PanelStore['getSnapshot'], () => void>();
const closing = new WeakSet<Event>();

/**
 * The session beside another closed: the one that stays has the panel, and its tab has the keyboard, not what runs in it: a person who goes on to type meant the one that went. So the key that closes a session closes none until it was released, or they pressed something else (`closeKeyRests`): one that is held, or pressed again under a held Command,
 * must not end a shell.
 */
export function focusWhatStays(store: PanelStore): void {
  rests.get(store.getSnapshot)?.();
  const wake = () => {
    rests.delete(store.getSnapshot);
    globalThis.removeEventListener('pointerdown', wake, true);
    globalThis.removeEventListener('keydown', onKey, true);
    globalThis.removeEventListener('keyup', wake, true);
  };

  const onKey = (event: KeyboardEvent) => {
    if (['Meta', 'Control', 'Alt', 'Shift'].includes(event.key)) {
      return;
    }

    if (!event.metaKey && !event.ctrlKey && !event.altKey) {
      wake();
      return;
    }

    // Whether a chord is the one that closes is known once it was routed.
    setTimeout(() => {
      if (!closing.has(event)) {
        wake();
      }
    });
  };

  rests.set(store.getSnapshot, wake);
  globalThis.addEventListener('pointerdown', wake, true);
  globalThis.addEventListener('keydown', onKey, true);
  // A Mac says nothing of a letter that is released under Command, and says it of Command.
  globalThis.addEventListener('keyup', wake, true);
  focusOnTab(store);
}

/** The keyboard goes to the tab on screen of the tool on screen, or to the tool where it has none. */
export function focusOnTab(store: PanelStore): void {
  const state = store.getSnapshot();
  const tool = store.selectors.activeTool(state);
  const stays = tool === null ? null : store.selectors.activeSession(state, tool);
  if (stays !== null) {
    focusTab('sessionTabs', stays);
  } else if (tool !== null) {
    focusTab('panelTools', tool);
  }
}

/** Whether the key that closes a session closes none now. `event` is that key. */
export function closeKeyRests(store: PanelStore, event: Event): boolean {
  closing.add(event);
  return rests.has(store.getSnapshot);
}
