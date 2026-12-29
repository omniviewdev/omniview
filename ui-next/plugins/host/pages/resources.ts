import type { LinkActivation, LinkedResource, ResourceLinkHandler } from '@omniviewdev/kit';
import type { OpenedResource } from '@omniviewdev/runtime/api';
import { dispositionOf, type Route, type TabsStore } from '../../../shell';
import { textParamsOf } from '../context/contributions';
import { type PluginSource } from '../../loader/pluginSource';
import { detailRoute } from '../palette/resourceSearch';
import { addressOf } from './route';

// Opening a resource, as the window does it for a link to one (the kit's `LinkTarget` with a `resource`), for a row of the palette, and for the runtime's `openResource`: the page that shows it is the one detail page (or connection-scoped custom page) that its plugin's own
// mapping of an address to a page names (`palette.resourceTarget`), found from the contributions the window has admitted and no other source (`detailRoute`, which the palette finds the page of a resource it lists by too). That is all the host does: it reads nothing of the
// resource, so what the page it opens may show is the page's own read, under the same reach as any page. A resource whose plugin is not loaded, or whose kind no page shows, opens nothing and has no address: the caller draws a mark, and never a sentence.

/** How the window opens a resource: the address of its page and the opening, for the kit's links, and the same opening for code that has no link. */
export type ResourceLinks = ResourceLinkHandler & {
  /** Opens the page that shows the resource in the tab the activation chooses (a plain open when there is none), as a link to a page does. `unavailable` when there is no page to open. */
  readonly open: (
    resource: LinkedResource,
    activation: LinkActivation | undefined,
  ) => OpenedResource;
};

export type ResourceLinksHost = {
  readonly tabs: TabsStore;
  readonly plugins: PluginSource;
  /** Which key opens in the background: Command on a Mac, Control elsewhere (`platformOf`). */
  readonly platform: 'mac' | 'other';
};

/**
 * The route of the page that shows a resource, bound to the connection the resource is in, or `undefined` when the window has none: the plugin is not loaded, it maps the address to no page, or the page it names is not one that shows a resource. The plugin's mapping
 * is given the address as the palette gives it (`provider`, `type`, `id`, `scope`): an address that a link names carries no authority, and the mapping needs none.
 */
export function resourceRoute(
  plugins: PluginSource,
  { plugin, connection, reference: { address } }: LinkedResource,
): Route | undefined {
  const owner = plugins.getSnapshot().find((entry) => entry.id === plugin);
  return detailRoute(plugins, owner, {
    connection,
    address: {
      provider: address.provider,
      type: address.type,
      id: address.id,
      scope: address.scope,
    },
  });
}

export function createResourceLinks({ tabs, plugins, platform }: ResourceLinksHost): ResourceLinks {
  const open = (
    resource: LinkedResource,
    activation: LinkActivation | undefined,
  ): OpenedResource => {
    const route = resourceRoute(plugins, resource);
    if (route === undefined) {
      return 'unavailable';
    }

    // The tab model's answer is not the link's to report: a refusal (the plugin cannot serve it) or a window (there is none) changes nothing, and the page stays where it is.
    tabs.open({ route }, { how: dispositionOf(activation, { platform }), source: 'link' });
    return 'opened';
  };

  return {
    hrefOf: (resource) => {
      const route = resourceRoute(plugins, resource);
      return route === undefined
        ? undefined
        : addressOf({
            plugin: route.plugin,
            page: route.contribution,
            params: { ...textParamsOf(route), connection: resource.connection },
          });
    },
    onOpen: (resource, activation) => {
      open(resource, activation);
    },
    open,
  };
}
