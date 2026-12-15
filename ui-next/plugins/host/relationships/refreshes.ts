// What the page's Refresh tells the Relationships section. It is kept apart from the section's port, which the window reads after the page's first paint: the page needs this from its first render, to ask before the section's code has come.

/** The page's Refresh, told to the section it holds: the page asks, and the section, when it is drawn, reads again. A section that is not drawn hears nothing, and reads when it is. */
export type Refreshes = {
  readonly ask: () => void;
  readonly subscribe: (listener: () => void) => () => void;
};

export function createRefreshes(): Refreshes {
  const listeners = new Set<() => void>();
  return {
    ask: () => {
      for (const listener of [...listeners]) {
        listener();
      }
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}
