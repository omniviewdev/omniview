import type { ScopeDimensionV1 } from '@omniviewdev/runtime/ui/pages/v1';

// Test support only: no code of the app imports this file. The tests of this directory do, and so do the tests of the window that wires it (`windowScopes.test.ts`, `PluginHost.scopes.test.tsx`). Two dimensions in neutral words (one that takes several values, one that takes one) and a promise a test settles itself.

export const zones: ScopeDimensionV1 = {
  dimension: 'zone',
  label: 'Zones',
  icon: 'layers',
  words: { all: 'All zones', other: 'zones', search: 'Search zones', empty: 'No zones' },
};

export const tiers: ScopeDimensionV1 = {
  dimension: 'tier',
  label: 'Tiers',
  icon: 'layers',
  words: { all: 'All tiers', other: 'tiers', search: 'Search tiers', empty: 'No tiers' },
  select: 'one',
};

export type Deferred<T> = {
  readonly promise: Promise<T>;
  readonly resolve: (value: T) => void;
  readonly reject: (reason: unknown) => void;
};

export function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((done, fail) => {
    resolve = done;
    reject = fail;
  });
  return { promise, resolve, reject };
}
