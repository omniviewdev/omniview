import { placeIn } from '../../../shell/core/keptDrafts';
import type { PageTab } from '../../../shell';
import { drawnConnectionOf, placeKeyOf } from '../connections/naming';
import { pageOf } from '../context/contributions';
import { detailResourceParams } from '../detail/detailScope';
import type { PluginEntry } from '../../loader/pluginStore';

/** What a kept draft of a tab's page is about: the object of a detail page and the connection of an overview, whatever section they show, and for any other page its key, which its own changes of parameters keep (`setParams`). It stays as it is when the window writes the only connection into the route (`nameTabs`). */
export function draftPageOf(entries: readonly PluginEntry[], tab: PageTab): string {
  const { route } = tab.location;
  if (route.kind !== 'extension-view') {
    const entry = entries.find((each) => each.id === route.plugin);
    const page =
      entry?.phase === 'ready'
        ? entry.contribution.pages[pageOf(entry.contribution, route)]
        : undefined;
    if (page?.kind === 'detail' && page.definition.identity) {
      return JSON.stringify([
        route.plugin,
        route.contribution,
        drawnConnectionOf(tab.id, route),
        detailResourceParams(page.definition.identity, route.params) ?? route.params,
      ]);
    }

    if (page?.kind === 'overview') {
      return JSON.stringify([route.plugin, route.contribution, drawnConnectionOf(tab.id, route)]);
    }
  }

  return placeIn(route, placeKeyOf(tab));
}
