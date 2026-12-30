import { useChordRoute } from '../chords/router';
import type { PanelStore } from '../core/panel';
import { focusTab, inPanel, moveToPane, togglePanel, togglePanelMaximized } from './focus';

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
        if (shown?.session === null || shown?.session === undefined) {
          return;
        }

        const closed = store.closeSession(shown.session);
        if (closed.status !== 'done') {
          return;
        }

        if (closed.active === null) {
          focusTab('panelTools', shown.tool);
        } else {
          focusTab('sessionTabs', closed.active);
        }
      }
    },
    { enabled: store !== undefined },
  );
}
