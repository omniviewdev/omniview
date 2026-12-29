import type { TabsStore } from '../../../shell';
import { sameRoute, type TabId, type TabResult } from '../../../shell/core/tabs';
import type { PluginSource } from '../../loader/pluginSource';
import { areaConnectionOf } from '../context/contributions';
import { newTabPlace, newTabRoute } from './newTabRoute';

/** Opens an empty tab in the place of the tab it is asked for on (`after`), else of the page on screen: the one that is open there, or a new one. */
export function openNewTab(tabs: TabsStore, plugins: PluginSource, after?: TabId): TabResult {
  const state = tabs.getSnapshot();
  const asked = after ?? state.active;
  const from = (asked === null ? undefined : state.tabs[asked]?.location.route) ?? state.left;
  const entries = plugins.getSnapshot();
  const at = from && areaConnectionOf(entries, from);
  const owner = at?.plugin ?? newTabPlace(from)?.plugin ?? from?.plugin;
  const app = entries.find((entry) => entry.id === owner && entry.phase !== 'failed')?.id;
  const route = newTabRoute(app === undefined ? {} : { plugin: app, connection: at?.key });
  const empty = state.order.find((id) => {
    const shown = state.tabs[id]?.location.route;
    return shown !== undefined && sameRoute(shown, route);
  });
  if (empty !== undefined) {
    return tabs.activate(empty);
  }

  const opened = tabs.open({ route }, { how: 'new', after, source: 'new-tab' });
  return opened.status === 'window' ? { status: 'noop' } : opened;
}
