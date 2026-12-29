import { createContext } from 'react';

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
