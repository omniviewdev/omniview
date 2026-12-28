import type { LinkActivation, LinkedResource } from '@omniviewdev/kit';

// Opening the page that shows a resource, from code that has no link to put it behind: a press on a menu item, a row of the palette, a canvas node. A link names the same resource (`LinkTarget`'s `resource` variant) and the window opens it the same way, so what
// finds the page is one thing in the host (`ui-next/plugins/host/resources.ts`): the plugin's own mapping of an address to its page, from the contributions the window has admitted. This module is only the door: the window says how it opens a resource, once, and a caller
// anywhere asks for it. Opening navigates and reads nothing: the page it opens reads the resource under the same reach as any page does. Only the kit's TYPES are named here, as the graph helpers do (the kit carries a stylesheet).

/**
 * What `openResource` came to: `opened` (the window went to the page that shows the resource, in the tab the activation chose), or `unavailable` (it did not: the plugin that serves the resource is not loaded, or has no page that shows its kind, or this window has no way
 * to open a resource). A caller that wants to say so draws a mark, and never a sentence, as a link does.
 */
export type OpenedResource = 'opened' | 'unavailable';

/** How a window opens a resource: the host's. It finds the page from the plugins that are loaded now, and asks the window's tabs to open it. */
export type ResourceOpener = (
  resource: LinkedResource,
  activation: LinkActivation | undefined,
) => OpenedResource;

let opener: ResourceOpener | undefined;

/**
 * The window says how it opens a resource: the host calls it once when the window has its plugins and its tabs, and holds the function it answers to withdraw the opener when the window goes. A later call replaces the opener, and the function of an opener that was
 * replaced withdraws nothing. Not in the plugin entry: a plugin asks, and the window answers.
 */
export function provideResourceOpener(next: ResourceOpener): () => void {
  opener = next;
  return () => {
    if (opener === next) {
      opener = undefined;
    }
  };
}

/**
 * Opens the page that shows a resource: the plugin that serves it, in the connection it is in, found as the window's own links find it. `activation` is what the person did (the modifiers of a click or a key, as a `Link` reports them) and chooses the tab it opens in; none
 * is a plain open. It answers at once and reads nothing of the resource.
 */
export function openResource(
  resource: LinkedResource,
  activation?: LinkActivation,
): OpenedResource {
  return opener === undefined ? 'unavailable' : opener(resource, activation);
}
