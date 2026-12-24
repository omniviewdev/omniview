import { isIconName, type PageHeaderProps } from '@omniviewdev/kit';
import { pageOf, tabGlyph } from './contributions';
import { hostPageOf } from './hostPages';
import type { PluginEntry } from './pluginStore';
import type { Route } from '../../shell';

type PageTile = NonNullable<PageHeaderProps['tile']>;

/** The tile of a plugin's page that names none, from the glyph and visual its tab draws. A glyph the kit does not have is the generic one, never an empty tile. */
export function pageTile({ icon, visual }: { readonly icon: string; readonly visual?: string | undefined }, type?: string): PageTile {
  return { icon: isIconName(icon) ? icon : 'box', tone: 'blue', visual, type };
}

/** The tile of the header of a tab's page that names none: what its tab draws before the page has said anything of its own. */
export function routeTile(entries: readonly PluginEntry[], route: Route): PageTile {
  const entry = entries.find((candidate) => candidate.id === route.plugin);
  if (entry?.phase !== 'ready') {
    // A page of the host's own, which is no plugin's, has the glyph of its registration; a plugin that is not there, the generic one.
    return { icon: hostPageOf(route)?.icon ?? 'box' };
  }

  const { contribution } = entry;
  const page = pageOf(contribution, route);
  const found = contribution.pages[page];
  return found?.definition?.tile ?? pageTile(found?.kind === 'custom' ? found : tabGlyph(contribution, page), found?.kind === 'list' || found?.kind === 'filter-list' ? found.resourceType : undefined);
}
