import { useChordRoute } from '../chords/router';
import type { PanelStore } from '../core/panel';
import {
  closeKeyRests,
  focusTab,
  focusWhatStays,
  inPanel,
  moveToPane,
  togglePanel,
  togglePanelMaximized,
} from './focus';

/** The panel owns Close Session even when no session is shown, not Close Tab. */
export function usePanelChords(store: PanelStore | undefined, newTerminal?: () => void): void {
  useChordRoute(
    'panel',
    (event, { keymap }) => {
      if (store === undefined) {
        return;
      }

      const hit = keymap.route('panel', event, { inPanel: inPanel(event.target) });
      if (hit === undefined || (hit.command === 'host.terminal.new' && newTerminal === undefined)) {
        return;
      }

      const pane = hit.command.startsWith('host.panel.pane.')
        ? hit.command.slice('host.panel.pane.'.length)
        : undefined;
      if (
        pane === 'next' ||
        pane === 'previous' ||
        pane === 'left' ||
        pane === 'right' ||
        pane === 'up' ||
        pane === 'down'
      ) {
        if (moveToPane(store, pane)) {
          event.preventDefault();
        }

        return;
      }

      event.preventDefault();
      if (hit.command === 'host.terminal.new') {
        if (!event.repeat) {
          newTerminal?.();
        }
      } else if (hit.command === 'host.panel.maximize') {
        if (!event.repeat) {
          togglePanelMaximized(store);
        }
      } else if (hit.command === 'host.panel.toggle') {
        togglePanel(store);
      } else if (hit.command === 'host.sidebar.toggle') {
        // The window's layout model holds the sidebar's collapse with the panel's size (`PanelState.sidebar`).
        store.toggleSidebar();
      } else {
        const shown = store.selectors.shown(store.getSnapshot());
        // On a tab of a session the key is for that session, also where another is shown. A key that is held closes one.
        const on =
          event.target instanceof Element
            ? event.target
                .closest('[data-shell-part="sessionTabs"] [role="tab"]')
                ?.getAttribute('data-tab-id')
            : undefined;
        const session = on ?? shown?.session;
        if (
          closeKeyRests(store, event) ||
          shown === null ||
          session === null ||
          session === undefined ||
          event.repeat
        ) {
          return;
        }

        const strip = store.selectors.sessionIds(store.getSnapshot(), shown.tool);
        const at = strip.indexOf(session);
        const { pair } = store.getSnapshot();
        const closed = store.closeSession(session);
        if (closed.status !== 'done') {
          return;
        }

        if (pair !== null && store.getSnapshot().pair === null) {
          focusWhatStays(store);
        } else if (closed.active === null) {
          focusTab('panelTools', shown.tool);
        } else {
          focusTab(
            'sessionTabs',
            on === undefined || on === null
              ? closed.active
              : (strip[at + 1] ?? strip[at - 1] ?? closed.active),
          );
        }
      }
    },
    { enabled: store !== undefined },
  );
}
