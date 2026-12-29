import type { TileVisual } from '@omniviewdev/kit';
import { createContext } from 'react';
import type { Draft } from './draft';
import { seenOf, type Item } from './items';
import { followed, UNSEEN, type Seen, type VisualDocument } from './rules';

// What the person is changing, by entry: each entry keeps its own draft while another is shown. A draft is of the entry as the person saw it when they began (`Draft.seen`), and lives until they save it or cancel it, whatever becomes of the
// entry. The list reads what a draft would draw from here, a cell at a time, so that a key typed in the form draws no row.

export type Drafting = {
  readonly item: Item;
  readonly draft: Draft;
  readonly tile: TileVisual;
  /** The person changed something: there is text to lose. */
  readonly touched: boolean;
  /** Being written, when nothing of it changes, or waiting for an image. */
  readonly busy?: 'saving' | 'uploading' | undefined;
  /** Why it could not be saved, or an image could not be added. */
  readonly problem?: string | undefined;
};

/** What became of an entry since its draft began. `gone`: a rule of the person's that was deleted, `lost`: a rule or type that its pack no longer has. */
export type Standing = 'same' | 'changed' | 'gone' | 'lost';

const textOf = ({ rules, changes, type }: Seen): string =>
  JSON.stringify(
    [rules, changes, type === undefined ? [] : [type]].map((list) => list.map(({ text }) => text)),
  );

/** How a draft stands to `now`, the entry as it is, or undefined where there is none. While it is written the two differ for a moment. */
export function standingOf({ item, draft, busy }: Drafting, now: Item | undefined): Standing {
  if (busy === 'saving') {
    return 'same';
  }

  if (now === undefined) {
    return item.kind !== 'own' ? 'lost' : draft.seen.rules.length === 0 ? 'same' : 'gone';
  }

  return textOf(seenOf(now)) === textOf(draft.seen) ? 'same' : 'changed';
}

export type Drafts = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => ReadonlyMap<string, Drafting>;
  /** What the draft of an entry would draw, the same object until that changes. */
  readonly tileOf: (key: string) => TileVisual | undefined;
  /** What the draft of a rule of the person's calls it. */
  readonly nameOf: (key: string) => string | undefined;
  readonly begin: (key: string, drafting: Drafting) => void;
  /** Changes a draft that is there. */
  readonly update: (key: string, change: (drafting: Drafting) => Drafting) => void;
  readonly end: (key: string) => void;
  readonly clear: () => void;
  /** This window made `after` of `before`: its drafts stand on what it made. */
  readonly follow: (before: VisualDocument, after: VisualDocument) => void;
};

/** The draft on the entry as it is now: what the person saw is that, and their word stands over it. */
export const kept = (drafting: Drafting, now: Item | undefined): Drafting => ({
  ...drafting,
  item: now ?? drafting.item,
  draft: { ...drafting.draft, seen: now === undefined ? UNSEEN : seenOf(now) },
  problem: undefined,
  touched: true,
});

export function createDrafts(): Drafts {
  const listeners = new Set<() => void>();
  let held: ReadonlyMap<string, Drafting> = new Map();
  const publish = (next: ReadonlyMap<string, Drafting>): void => {
    held = next;
    for (const listener of listeners) {
      listener();
    }
  };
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
    begin: (key, drafting) => {
      publish(new Map(held).set(key, drafting));
    },
    update: (key, change) => {
      const before = held.get(key);
      if (before === undefined) {
        return;
      }

      const next = change(before);
      if (next !== before) {
        publish(
          new Map(held).set(
            key,
            JSON.stringify(before.tile) === JSON.stringify(next.tile)
              ? { ...next, tile: before.tile }
              : next,
          ),
        );
      }
    },
    end: (key) => {
      const next = new Map(held);
      if (next.delete(key)) {
        publish(next);
      }
    },
    clear: () => {
      publish(new Map());
    },
    follow: (before, after) => {
      if (held.size > 0) {
        publish(
          new Map(
            [...held].map(([key, drafting]) => [
              key,
              {
                ...drafting,
                draft: { ...drafting.draft, seen: followed(drafting.draft.seen, before, after) },
              },
            ]),
          ),
        );
      }
    },
  };
}

export const DraftsContext = createContext<Drafts>(createDrafts());
