import { isIconName } from '@omniviewdev/kit';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import type { TabContext } from '../../../shell/core/tabs';
import type { RailV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { ConnectionNames } from '../../../shell/connections/connectionName';
import type { PluginSource } from '../../loader/pluginSource';
import type { PluginEntry } from '../../loader/pluginStore';
import { fallbackGlyphOf } from '../../../shell/pluginRail';
import { entryOf } from '../../loader/pluginSource';

// The ONE place a tab's context is made (`TabContext`, shell/core/tabs/types.ts): the host's registration says which plugin a page belongs to, with the icon the rail draws it by, which connection it is read in, by the NAME the window holds
// for it (`connectionName.ts`: the key is carried for telling connections apart and is never drawn), and which resource it is about, from the plugin's own definition. The tabs of the strip are described with it (`contributions.ts`), and so are the
// sessions of the bottom panel (`panelHost.ts`, `resourceShells.ts`), so what a tab's card says of where it belongs is the same wherever the tab is. Nothing here is drawn and nothing knows a plugin: the plugin is an id, a name and an icon.

/** What a context is made from: the plugin's entry in the window's store, the connection (its key and the name the window holds, when it holds one) and the resource, when the tab is about one. */
export type ContextSources = {
  readonly entry: PluginEntry;
  readonly connection?: string | undefined;
  readonly connectionName?: string | undefined;
  readonly resource?: { readonly kind: string; readonly name: string } | undefined;
  /** What the page says it is about, from the view its hook answered (`PageAbout`): the key of its resource type, and of its resource on a detail page. */
  readonly about?: PageAbout | undefined;
};

/** What a page tells the tab about the resource it is about, read by the host off the page's own view: a list's `typeTarget` gives the type, a detail page's `record` the type and the resource. */
export type PageAbout = {
  readonly resourceType?: string | undefined;
  readonly resourceKey?: string | undefined;
  /** The connection the page was read in when it said this (a detail page's): what a route that names no connection is bound to, since the connection it is read in can change while its frame stays. The tab's context does not carry it. */
  readonly connection?: string | undefined;
};

/**
 * The context of a tab: the plugin (its id, its name as its contribution says it and its manifest before that, and the glyph and hue the rail draws it in: a plugin that has not loaded says no icon, and the card draws the generic one),
 * the connection when the page is read in one, and the resource when it is about one.
 */
export function tabContextOf({
  entry,
  connection,
  connectionName,
  resource,
  about,
}: ContextSources): TabContext {
  const loaded = entry.phase === 'ready' ? entry.contribution : undefined;
  const rail: RailV1 | undefined =
    loaded !== undefined && typeof loaded.rail === 'object' ? loaded.rail : undefined;
  const glyph =
    loaded === undefined
      ? undefined
      : rail !== undefined && isIconName(rail.icon)
        ? rail.icon
        : fallbackGlyphOf(entry);
  const tone = loaded?.plugin.accent;
  const { brand } = entry;
  return {
    plugin: {
      id: entry.id,
      name: appNameOf(entry),
      ...(glyph === undefined
        ? {}
        : {
            icon: {
              glyph,
              ...(tone === undefined ? {} : { tone }),
              ...(brand === undefined ? {} : { brand }),
            },
          }),
    },
    ...(connection === undefined
      ? {}
      : {
          connection: {
            id: connection,
            ...connectionIdentity({
              plugin: entry.id,
              key: connection,
              name: connectionName ?? '',
            }),
          },
        }),
    ...(resource === undefined ? {} : { resource }),
    ...(about?.resourceType === undefined ? {} : { resourceType: about.resourceType }),
    ...(about?.resourceKey === undefined ? {} : { resourceKey: about.resourceKey }),
  };
}

/** What a person knows a plugin by: its contribution's name, and its manifest's before that. */
export const appNameOf = (entry: PluginEntry): string =>
  entry.phase === 'ready' ? entry.contribution.plugin.name : entry.name;

/** Makes the context of a session of the bottom panel for the plugin that opens it: `connection` is the key of the connection its resource is in, if any. `undefined` for a plugin the window does not hold. */
export type ContextOf = (
  plugin: string,
  connection: string | undefined,
  resource?: ContextSources['resource'],
) => TabContext | undefined;

/** The window's way to make a context for a session: from its plugins and the names it holds for their connections, as `describe` makes a tab's (`contributions.ts`), so the two say one thing; the panel is the window's, so a session says its app too where another has a connection of that name. */
export function contextResolver(plugins: PluginSource, names: ConnectionNames): ContextOf {
  return (plugin, connection, resource) => {
    const entry = entryOf(plugins, plugin);
    return entry === undefined
      ? undefined
      : tabContextOf({
          entry,
          connection,
          connectionName:
            connection === undefined
              ? undefined
              : names.amongApps(plugin, connection, appNameOf(entry)),
          resource,
        });
  };
}
