import type { TileVisual, VisualSource } from '@omniviewdev/kit';
import { act } from '@testing-library/react';
import { vi, type Mock } from 'vitest';
import { addListener } from '../listen';

// Test support: the window's visual store as a test drives it, for the kit's `VisualSourceProvider`. The store of the product is fed by the backend and read by key; this one holds what the test says, answers the same object for a key
// until it is set again, and counts who listens to which key, so a test can say what a surface draws for a resource and which glyphs a change of one key reaches. Nothing in the product imports this file.

export type FakeVisuals = {
  readonly source: VisualSource;
  /** Every subscription made through the source, in order: the key it was for. */
  readonly subscribed: Mock<(key: string, listener: () => void) => () => void>;
  /** Gives `key` this visual and tells the glyphs that listen to it, as the store does when the host says a visual changed. */
  readonly set: (key: string, visual: TileVisual) => void;
  /** How many glyphs listen to `key` now. */
  readonly listeners: (key: string) => number;
};

export function fakeVisuals(initial: Readonly<Record<string, TileVisual>> = {}): FakeVisuals {
  const held = new Map<string, TileVisual>(Object.entries(initial));
  const listening = new Map<string, Set<() => void>>();
  const subscribed = vi.fn((key: string, listener: () => void) => {
    const own = listening.get(key) ?? new Set<() => void>();
    listening.set(key, own);
    return addListener(own, listener);
  });
  return {
    source: { get: (key) => held.get(key), subscribe: subscribed },
    subscribed,
    set: (key, visual) => {
      held.set(key, visual);
      act(() => {
        listening.get(key)?.forEach((listener) => {
          listener();
        });
      });
    },
    listeners: (key) => listening.get(key)?.size ?? 0,
  };
}
