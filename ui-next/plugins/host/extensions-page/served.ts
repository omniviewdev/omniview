import { answerOf, type Served } from '../../../../packages/omniviewdev-runtime/src/ui/extensions/outletTests';
import type { Selector } from '../extensionAuthority';
import { selectorKey } from './model';

// What the open connections say of the types that a plugin in development names in its conditions. A type that nobody serves is either misspelled or not there yet: only its author can tell, so it is said to them and is no fault.

/** What each selector comes to over the open connections, by `selectorKey`. `undefined` in `catalogs` is a connection whose catalog is on its way or could not be read: it may serve anything, so nothing is `none` while there is one. */
export function servedWords(selectors: readonly Selector[], catalogs: ReadonlyArray<Served | undefined>): ReadonlyMap<string, { readonly none: boolean; readonly words: string }> {
  const said = new Map<string, { readonly none: boolean; readonly words: string }>();
  const known = catalogs.filter(catalog => catalog !== undefined);
  for (const selector of selectors) {
    const of = known.filter(catalog => catalog.provider === selector.provider);
    const answers = of.map(catalog => answerOf({ serves: [selector] }, undefined, catalog));
    const certain = known.length > 0 && known.length === catalogs.length && !answers.includes(undefined);
    const there = answers.filter(Boolean).length;
    let words = `In ${there === 0 ? 'none' : String(there)} of ${String(of.length)} open connection${of.length === 1 ? '' : 's'}`;
    if (catalogs.length === 0) {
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
