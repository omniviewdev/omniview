import { createContext, useSyncExternalStore } from 'react';

// Where the stems of a column can be judged from the data (a table that says every row's text, a timeline that has every label), the
// part that holds the column decides once for all of it, and the names are drawn as decided: none is judged by what happens to be in view.
// Kit-internal.

/** The column a name stands in: its key among the decisions, and the stem its names share, if the column says one. */
export type StemColumn = { readonly id: string; readonly stem?: string | undefined };

export const NameStem = createContext<StemColumn | undefined>(undefined);

/** By column: whether its stems give way. A column without an entry is judged name by name, by what is drawn. */
export type StemCuts = ReadonlyMap<string, boolean>;

export const NO_CUTS: StemCuts = new Map();

export const StemDecisions = createContext<StemCuts>(NO_CUTS);

let arrived = 0;

const subscribe = (listener: () => void) => {
  const heard = () => {
    arrived += 1;
    listener();
  };

  document.fonts?.addEventListener('loadingdone', heard);
  // WebKit says nothing of a face a page's text asked for: that the faces are there is asked too.
  void document.fonts?.ready.then(heard);
  return () => {
    document.fonts?.removeEventListener('loadingdone', heard);
  };
};

/** Changes when a face arrives, after which a text is another width. */
export const useFontsArrived = () => useSyncExternalStore(subscribe, () => arrived);
