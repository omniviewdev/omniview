import { createContext } from 'react';
import type { PluginExtensions } from './extensionTypes';

/** What the Plugins page reads of the extensions the window knows. The plugin host gives it: its extension authority is one. Absent: the window has none. */
export type ExtensionFacts = {
  /** Calls `listener` when the answers below may be others. Answers the function that stops it. */
  readonly subscribeCatalogue: (listener: () => void) => () => void;
  /** What an installed plugin lets others add to and what it adds to others, from its manifest alone. */
  readonly extensions: (id: string) => PluginExtensions | undefined;
  /** Why the window cannot say it, in a sentence. */
  readonly absence: (id: string) => string | undefined;
};

export const ExtensionFactsContext = createContext<ExtensionFacts | null>(null);
