import type { PanelStore, SessionId, ToolId } from '../core/panel';
import { focusOnTab, focusTab } from './focus';

/** Where the focus goes once a session of `tool` closed that had it: to what stood beside it, to its neighbour, or to the tool when it was the last. */
export function focusAfterClose(store: PanelStore, tool: ToolId, active: string | null): void {
  if (store.selectors.activeTool(store.getSnapshot()) !== tool) {
    // No key is held that closed it: the next one that closes is a press of its own.
    focusOnTab(store);
  } else if (active === null) {
    focusTab('panelTools', tool);
  } else {
    focusTab('sessionTabs', active);
  }
}

/** Closes sessions of `tool` with a control that goes with them, or that no keyboard was on: the keyboard that this would leave nowhere goes where it goes after any close. Answers whether the last of them is closed. */
export function closeSessions(store: PanelStore, tool: ToolId, ids: readonly SessionId[]): boolean {
  const closed = ids.map((id) => store.closeSession(id).status === 'done');
  // After the frame: a list that closes gives the keyboard back to its button, which may be gone as well.
  requestAnimationFrame(() => {
    if (document.activeElement === null || document.activeElement === document.body) {
      const state = store.getSnapshot();
      focusAfterClose(store, tool, store.selectors.activeSession(state, tool));
    }
  });
  return closed.at(-1) ?? false;
}
