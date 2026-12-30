declare module 'virtual:releases' {
  import type { Release } from './core/types';

  /** The releases this build knows, the oldest first; what waits for one is `next`, the last. */
  export const releases: readonly Release[];
}
