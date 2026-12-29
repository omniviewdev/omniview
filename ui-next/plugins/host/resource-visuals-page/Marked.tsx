import { createMatcher, Highlight, type Matcher } from '@omniviewdev/kit';
import { createContext, useContext, useSyncExternalStore } from 'react';

// The marks of a search in a cell. A cell reads the search from a store and not from its row: a text whose marks stay where they are is not drawn again, and neither is its row.

export type Search = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly get: () => Matcher | undefined;
  readonly set: (query: string) => void;
};

export function createSearch(): Search {
  const listeners = new Set<() => void>();
  let query = '';
  let matcher: Matcher | undefined;
  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    get: () => matcher,
    set: (next) => {
      if (next === query) {
        return;
      }

      query = next;
      const made = next === '' ? undefined : createMatcher(next);
      matcher = made === undefined || 'error' in made ? undefined : made;
      for (const listener of listeners) {
        listener();
      }
    },
  };
}

const NO_SEARCH = createSearch();
export const SearchContext = createContext<Search>(NO_SEARCH);

/** What finds the marks that `ranges` says, and nothing else. */
const matcherOf = (ranges: string): Matcher => ({
  test: () => true,
  ranges: () =>
    ranges.split(' ').map((range): [number, number] => {
      const [start = 0, end = 0] = range.split(',').map(Number);
      return [start, end];
    }),
});

export function Marked({ text }: { readonly text: string }) {
  const search = useContext(SearchContext);
  // Where the marks are, as text: the same marks are the same snapshot.
  const ranges = useSyncExternalStore(
    search.subscribe,
    () => search.get()?.ranges(text).join(' ') ?? '',
  );
  return <Highlight text={text} matcher={ranges === '' ? undefined : matcherOf(ranges)} />;
}
