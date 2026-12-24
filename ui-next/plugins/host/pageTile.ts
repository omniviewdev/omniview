import { isIconName, type PageHeaderProps } from '@omniviewdev/kit';
import { pageOf, tabGlyph } from './contributions';
import { failureWords } from '../loader/failure';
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
  const hosted = hostPageOf(route);
  if (hosted !== undefined) {
    return { icon: hosted.icon };
  }

  const entry = entries.find((candidate) => candidate.id === route.plugin);
  if (entry?.phase !== 'ready') {
    return { icon: entry?.phase === 'failed' && failureWords(entry.failure).faulted ? 'status-error' : 'box' };
  }

  const { contribution } = entry;
  const page = pageOf(contribution, route);
  const found = contribution.pages[page];
  if (found?.kind === 'detail' || found?.kind === 'overview') {
    return found.definition.tile;
  }

  if (found?.kind === 'custom') {
    return found.definition?.tile ?? pageTile(found);
  }

  return pageTile(tabGlyph(contribution, page), found?.resourceType);
}
