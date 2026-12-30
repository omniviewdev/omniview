import type { LinkHandler, PageLinkTarget, ResourceLinkHandler } from '@omniviewdev/kit';
import { dispositionOf, normaliseRoute, type TabsStore } from '../../../shell';
import { routeKeyOf, type Prefetcher } from './prefetch';
import { addressOf } from './route';

// What a link inside a plugin's page does (the kit's `Link`, which asks its `LinkProvider`): the address it shows, and where it opens. A link names a page of the plugin it is in and that page's
// parameters; the connection the page is read in goes with it unless the link names another, so an object opens in the connection of the page that links to it. The tab model decides where
// it lands (design 16 S26, S64): a plain click or Enter goes there in this tab, or beside it where the tab is pinned or edited, and shows or opens a tab for a page of another connection. Command or Control, or a middle click,
// opens a background tab, Command and Shift together a new tab, Shift a window (which the model has none of, and says so). A link to a RESOURCE (the kit's `resource` target) names the plugin and the connection itself, and the window finds the page that shows it
// (`resources.ts`), so it goes to a page of any plugin, in the connection the resource is in.

export type LinkHost = {
  readonly tabs: TabsStore;
  /** Which key opens in the background: Command on a Mac, Control elsewhere (`platformOf`). */
  readonly platform: 'mac' | 'other';
  /** The plugin the page is in. */
  readonly plugin: string;
  /** The connection the page is read in, when it has one. */
  readonly connection: string | undefined;
  /** How the window opens a link to a resource. Absent: such a link is drawn as text, which is what a page that opens nothing does. */
  readonly resources?: ResourceLinkHandler | undefined;
  /** Where a person's intent to open a link goes (the window's prefetcher). Absent: the link reports none. */
  readonly intent?: Prefetcher['intent'] | undefined;
  /** Opens an address outside the app. Absent: an external link is text. */
  readonly external?: LinkHandler['external'];
};

/** The parameters a target opens with: the page's connection first, and the target's own after it, so a target can name another connection. */
export const paramsOfTarget = (
  target: PageLinkTarget,
  connection: string | undefined,
): Readonly<Record<string, string>> => ({
  ...(connection === undefined ? {} : { connection }),
  ...target.params,
});

/** The handler a page's links are given. It holds the page's plugin and connection, not the tab model's state, so it changes only when the page moves. */
export function createLinkHandler({
  tabs,
  platform,
  plugin,
  connection,
  resources,
  intent,
  external,
}: LinkHost): LinkHandler {
  return {
    resources,
    external,
    hrefOf: (target) =>
      addressOf({ plugin, page: target.page, params: paramsOfTarget(target, connection) }),
    onOpen: (target, activation) => {
      // The model's answer is not the link's to report: a refusal (the plugin cannot serve it) or a window (there is none) changes nothing, and the page stays where it is.
      tabs.open(
        {
          route: { plugin, contribution: target.page, params: paramsOfTarget(target, connection) },
        },
        { how: dispositionOf(activation, { platform }), source: 'link' },
      );
    },
    // The route a click would open, in the tab model's canonical form: one key for one route, whatever order its parameters were written in. The pointer and the focus hold the route apart, so that the pointer that leaves does not end the intent of the focus that stays, and the focus waits longer.
    onIntent:
      intent === undefined
        ? undefined
        : (target, phase, how) => {
            const route = normaliseRoute({
              plugin,
              contribution: target.page,
              params: paramsOfTarget(target, connection),
            });
            if (route !== undefined) {
              intent(
                `link:${routeKeyOf(route)}:${how}`,
                route,
                how === 'focus' ? 'link-focus' : 'link',
                phase,
              );
            }
          },
  };
}
