import type { LinkedResource } from '@omniviewdev/kit';
import type { Contributions, ExtensionViewRoute, ViewWords } from '../../shell/core/tabs';
import { line } from '../../shell/core/notices/text';
import type { PluginSource } from './contributions';
import { resourceRoute } from './resources';

/** The most of a view's words that a title holds. */
const TITLE = 80;

const clean = (value: unknown): string => (typeof value === 'string' ? line(value, TITLE) : '');

/**
 * What a tab is to say of what a view said (`useViewTitle`). An object is named as the window names it: the words of the page that shows it, with the kind that page is of, never the view's. Anything else is its words. `null`: the view has nothing of its own to
 * say any more. `undefined`: what it said names nothing here (an object of another connection, or one that no page shows), and the tab keeps what it says.
 */
export function viewWords(title: unknown, view: ExtensionViewRoute, plugins: PluginSource, describe: Contributions['describe']): ViewWords | null | undefined {
  if (title === null) {
    return null;
  }

  const said = title as { readonly words?: unknown; readonly resource?: LinkedResource };
  if (said.resource === undefined) {
    const name = clean(said.words);
    return name === '' ? undefined : { name };
  }

  if (said.resource.connection !== view.connection) {
    return undefined;
  }

  const route = resourceRoute(plugins, said.resource);
  const described = route && describe(route);
  const resource = described?.context?.resource;
  const name = clean(resource?.name ?? described?.title);
  const kind = clean(resource?.kind);
  return name === '' ? undefined : { name, ...(kind === '' ? {} : { kind }) };
}
