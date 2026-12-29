import { createContext, useContext } from 'react';
import type { PluginExtensions } from './extensionTypes';

/** What the Plugins page reads of the extensions the window knows. The plugin host gives it: its extension authority is one. */
export type ExtensionFacts = {
  /** Calls `listener` when the answers below may be others. Answers the function that stops it. */
  readonly subscribeCatalogue: (listener: () => void) => () => void;
  /** What an installed plugin lets others add to and what it adds to others, from its manifest alone. */
  readonly extensions: (id: string) => PluginExtensions | undefined;
  /** Why the window cannot say it, in a sentence. */
  readonly absence: (id: string) => string | undefined;
};

/** `null` is a mount that has no extension authority (a probe or a test of the page without the plugin host), and says so. */
export const ExtensionFactsContext = createContext<ExtensionFacts | null | undefined>(undefined);

/** The window's extension facts, or `null` where the mount said it has none. */
export function useExtensionFacts(): ExtensionFacts | null {
  const facts = useContext(ExtensionFactsContext);
  if (facts === undefined) {
    throw new Error(
      'ExtensionFactsContext.Provider is missing: give it the extension authority, or null where the window has none.',
    );
  }

  return facts;
}
