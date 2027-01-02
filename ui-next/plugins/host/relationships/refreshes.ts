// What the page's Refresh tells the Relationships section. It is kept apart from the section's port, which the window reads after the page's first paint: the page needs this from its first render, to ask before the section's code has come.

import { addListener, tellAll } from '../../../listen';

/** The page's Refresh, told to the section it holds: the page asks, and the section, when it is drawn, reads again. A section that is not drawn hears nothing, and reads when it is. */
export type Refreshes = {
  /** The person pressed Refresh, and did not just come back to the page: beside the read that has begun, what only a list brings is to be listed again. */
  readonly press: () => void;
  readonly onPress: (listener: () => void) => () => void;
  readonly ask: () => void;
  readonly subscribe: (listener: () => void) => () => void;
};

export function createRefreshes(): Refreshes {
  const listeners = new Set<() => void>();
  const pressed = new Set<() => void>();
  return {
    press: () => {
      tellAll(pressed);
    },
    onPress: (listener) => addListener(pressed, listener),
    ask: () => {
      tellAll(listeners);
    },
    subscribe: (listener) => addListener(listeners, listener),
  };
}
