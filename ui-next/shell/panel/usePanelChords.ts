import { useChordRoute } from '../chords/router';
import { paneChordOf, panelChordOf } from '../core/chords';
import type { PanelStore } from '../core/panel';
import { focusTab, inPanel, moveToPane, togglePanel, togglePanelMaximized } from './focus';

/** The panel owns Close Session even when no session is shown, not Close Tab. */
export function usePanelChords(store: PanelStore | undefined): void {
  useChordRoute('panel', (event, { platform }) => {
    if (store === undefined) {
      return;
    }

    const inside = inPanel(event.target);
    const pane = paneChordOf(event, platform, inside);
    if (pane !== undefined) {
      if (moveToPane(store, pane.action)) {
        event.preventDefault();
      }

      return;
    }

    const chord = panelChordOf(event, platform, inside);
    if (chord === undefined) {
      return;
    }

    event.preventDefault();
    if (chord.action === 'maximize') {
      if (!event.repeat) {
        togglePanelMaximized(store);
      }
    } else if (chord.action === 'toggle') {
      togglePanel(store);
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
  }, { enabled: store !== undefined });
}
