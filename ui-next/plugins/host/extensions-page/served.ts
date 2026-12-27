import { answerOf, type Served } from '../../../../packages/omniviewdev-runtime/src/ui/extensions/outletTests';
import type { Selector } from '../extensionAuthority';
import { selectorKey } from './model';

// What the open connections say of the types that a plugin in development names in its conditions. A type that nobody serves is either misspelled or not there yet: only its author can tell, so it is said to them and is no fault.

/**
 * What each selector comes to over the open connections, by `selectorKey`. A connection with no `catalog` is one whose catalog is on its way or could not be read. Nothing is
 * `none` while one may serve the type: one of the provider's own plugin, or any at all where no catalog of the provider was read. `listed` is false while the connections themselves are not known.
 */
export function servedWords(selectors: readonly Selector[], connections: ReadonlyArray<{ readonly plugin: string; readonly catalog: Served | undefined }>, listed: boolean): ReadonlyMap<string, { readonly none: boolean; readonly words: string }> {
  const said = new Map<string, { readonly none: boolean; readonly words: string }>();
  for (const selector of selectors) {
    const of = connections.filter(({ catalog }) => catalog?.provider === selector.provider);
    const answers = of.map(({ catalog }) => answerOf({ serves: [selector] }, undefined, catalog));
    const plugins = new Set([selector.provider, ...of.map(({ plugin }) => plugin)]);
    const unread = connections.some(({ plugin, catalog }) => catalog === undefined && (of.length === 0 || plugins.has(plugin)));
    const certain = listed && connections.length > 0 && !unread && !answers.includes(undefined);
    const there = answers.filter(Boolean).length;
    let words = `In ${there === 0 ? 'none' : String(there)} of ${String(of.length)} open connection${of.length === 1 ? '' : 's'}`;
    if (listed && connections.length === 0) {
      words = 'No connection is open';
    } else if (!certain) {
      words = 'Not known';
    } else if (of.length === 0) {
      words = `No open connection of ${selector.provider}`;
    }

    said.set(selectorKey(selector), { none: certain && there === 0, words: `${words}: ${selector.type}` });
  }

  return said;
}
