import { waitFor as waitForReact } from '@testing-library/react';

// Hook updates do not mutate the DOM, so MutationObserver never wakes waitFor.
// Poll sooner than its default 50 ms without changing its timeout or diagnostics.
export const waitFor: typeof waitForReact = (callback, options) =>
  waitForReact(callback, { interval: 5, ...options });
