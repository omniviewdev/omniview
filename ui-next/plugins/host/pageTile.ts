import { isIconName, type PageHeaderProps } from '@omniviewdev/kit';
import { pageOf, tabGlyph } from './contributions';
import type { PluginEntry } from './pluginStore';
import type { Route } from '../../shell';
import type { Face } from '../../shell/core/tabs';

type PageTile = NonNullable<PageHeaderProps['tile']>;

/** The tile of a page that names none, from the glyph and visual its tab draws, in its plugin's accent (neutral without one, as in the sidebar). A glyph the kit does not have is the generic one, never an empty tile. */
export function pageTile({ icon, visual }: { readonly icon: string; readonly visual?: string | undefined }, tone?: PageTile['tone'], type?: string): PageTile {
  return { icon: isIconName(icon) ? icon : 'box', tone, visual, type };
}

/** The tile of the header of a tab's page that names none: what its tab draws before the page has said anything of its own. */
export function routeTile(entries: readonly PluginEntry[], route: Route, face: Face | undefined): PageTile {
  const entry = entries.find((candidate) => candidate.id === route.plugin);
  if (entry?.phase !== 'ready') {
    // A page of the host's own, and one of a plugin that does not run: what the tab draws, which keeps the glyph it had when its plugin is stopped.
    const subject = face?.subject;
    return pageTile({ icon: subject?.fallback ?? face?.icon ?? '', visual: subject?.visual }, undefined, subject?.type);
  }

  const { contribution } = entry;
  const page = pageOf(contribution, route);
  const found = contribution.pages[page];
  return found?.definition?.tile ?? pageTile(found?.kind === 'custom' ? found : tabGlyph(contribution, page), contribution.plugin.accent, found?.kind === 'list' || found?.kind === 'filter-list' ? found.resourceType : undefined);
}
