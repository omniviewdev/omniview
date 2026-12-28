import type { TileVisual } from '@omniviewdev/kit';
import { createContext } from 'react';
import type { Draft } from './draft';
import type { Item } from './items';

// What the person is changing, by entry: each entry keeps its own draft while another is shown. The list reads what a draft would draw from here, a cell at a time, so that a key typed in the form draws no row.

export type Drafting = { readonly item: Item; readonly draft: Draft; readonly tile: TileVisual };

export type Drafts = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => ReadonlyMap<string, Drafting>;
  /** What the draft of an entry would draw, the same object until that changes. */
  readonly tileOf: (key: string) => TileVisual | undefined;
  /** What the draft of a rule of the person's calls it. */
  readonly nameOf: (key: string) => string | undefined;
  readonly set: (key: string, drafting: Drafting | undefined) => void;
};

export function createDrafts(): Drafts {
  const listeners = new Set<() => void>();
  let held: ReadonlyMap<string, Drafting> = new Map();
  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => held,
    tileOf: (key) => held.get(key)?.tile,
    nameOf: (key) => {
      const drafting = held.get(key);
      return drafting?.item.kind === 'own' ? drafting.draft.name.trim() : undefined;
    },
    set: (key, drafting) => {
      const next = new Map(held);
      if (drafting === undefined) {
        next.delete(key);
      } else {
        const before = held.get(key)?.tile;
        next.set(
          key,
          before !== undefined && JSON.stringify(before) === JSON.stringify(drafting.tile)
            ? { ...drafting, tile: before }
            : drafting,
        );
      }

      held = next;
      for (const listener of listeners) {
        listener();
      }
    },
  };
}

export const DraftsContext = createContext<Drafts>(createDrafts());
