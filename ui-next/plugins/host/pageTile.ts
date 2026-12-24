import { isIconName, type PageHeaderProps } from '@omniviewdev/kit';
import type { PluginEntry } from './pluginStore';
import type { Route } from '../../shell';
import type { Face } from '../../shell/core/tabs';

/**
 * The tile of the header of a tab's page that names none: the glyph and visual its tab draws, in its plugin's accent (neutral without one, as in the sidebar). A glyph the kit does not have is the generic one, never an empty tile.
 * A plugin that does not run keeps what its tab draws, and a page of the host's own has the glyph of its registration, which is its tab's.
 */
export function pageTile(entries: readonly PluginEntry[], route: Route, face: Face | undefined): NonNullable<PageHeaderProps['tile']> {
  const entry = entries.find((candidate) => candidate.id === route.plugin);
  const subject = face?.subject;
  const icon = subject?.fallback ?? face?.icon ?? '';
  return { icon: isIconName(icon) ? icon : 'box', tone: entry?.phase === 'ready' ? entry.contribution.plugin.accent : undefined, visual: subject?.visual, type: subject?.type };
}
