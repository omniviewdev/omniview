import type { TileVisual } from '@omniviewdev/kit';
import { createContext } from 'react';
import { draftOf, joined, type Draft } from './draft';
import { itemsOf, seenOf, type Item, type RuleItem } from './items';
import { followed, UNSEEN, type Seen, type VisualCatalog, type VisualDocument } from './rules';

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
  /** The upload it waits for: the answer of another is not for it. */
  readonly upload?: number | undefined;
  /** What the last save made of the entry, as text, whether or not its answer came. `edited`: the draft was changed since. */
  readonly sent?: { readonly text: string; readonly edited: boolean } | undefined;
  /** The keys it had while its parts were an entry of their own. */
  readonly from?: readonly string[] | undefined;
  /** Its parts are one entry with others again, and the person has not said yet that the draft is for all of them. */
  readonly joined?: boolean | undefined;
  /** Why it could not be saved, or an image could not be added. */
  readonly problem?: string | undefined;
};

/** What became of an entry since its draft began. `gone`: a rule of the person's that was deleted, `lost`: a rule or type that its pack no longer has, `joined`: some parts of a rule that are one entry with the others again. */
export type Standing = 'same' | 'changed' | 'gone' | 'lost' | 'joined';

export const textOf = ({ rules, changes, type }: Seen): string =>
  JSON.stringify(
    [rules, changes, type === undefined ? [] : [type]].map((list) =>
      list.map(({ text }) => text).toSorted(),
    ),
  );

/** How a draft stands to `now`, the entry as it is, or undefined where there is none. While it is written the two differ for a moment. */
export function standingOf(
  { item, draft, busy, joined: isJoined }: Drafting,
  now: Item | undefined,
): Standing {
  if (busy === 'saving') {
    return 'same';
  }

  if (isJoined === true) {
    return 'joined';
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
  /** Brings the drafts to the entries as they are: one whose save is there ends, and one whose parts are of another entry now goes there. Answers the keys that ended. */
  readonly settle: (known: ReadonlyMap<string, Item>) => readonly string[];
  /** Remembers what a change of this window's makes of the entries, until it is told that the change was answered in time. One that was not may be stored later, and is this window's own then. */
  readonly wrote: (
    catalog: VisualCatalog,
    before: VisualDocument,
    after: VisualDocument,
  ) => (inTime: boolean) => void;
};

/** The draft on the entry as it is now: what the person saw is that, and their word stands over it. */
export const kept = (drafting: Drafting, now: Item | undefined): Drafting => ({
  ...drafting,
  item: now ?? drafting.item,
  draft: { ...drafting.draft, seen: now === undefined ? UNSEEN : seenOf(now) },
  problem: undefined,
  joined: undefined,
  touched: true,
});

const EARLIER = 'Your earlier save came first. Save again.';

/** What a change made of the entries that it changed, as text, by their keys. */
type Written = { readonly made: () => ReadonlyMap<string, string>; late: boolean };

const textNow = (now: Item | undefined): string => textOf(now === undefined ? UNSEEN : seenOf(now));

function madeBy(
  catalog: VisualCatalog,
  before: VisualDocument,
  after: VisualDocument,
): ReadonlyMap<string, string> {
  const were = new Map(itemsOf(catalog, before).map((item) => [item.key, item]));
  const are = new Map(itemsOf(catalog, after).map((item) => [item.key, item]));
  return new Map(
    [...new Set([...were.keys(), ...are.keys()])].flatMap((key) => {
      const text = textNow(are.get(key));
      return text === textNow(were.get(key)) ? [] : [[key, text] as const];
    }),
  );
}

/** The entry that has the parts of a rule now. */
const homeOf = (item: RuleItem, known: ReadonlyMap<string, Item>): RuleItem | undefined => {
  const [{ id }] = item.rules;
  for (const each of known.values()) {
    if (each.kind === 'rule' && each.rules.some((rule) => rule.id === id)) {
      return each;
    }
  }

  return undefined;
};

/** A draft where its entry is now, or undefined where it is over. The same draft where nothing changed for it. */
function settled(
  key: string,
  drafting: Drafting,
  known: ReadonlyMap<string, Item>,
  taken: ReadonlyMap<string, Drafting>,
  isOurs: (key: string, text: string) => boolean,
): readonly [string, Drafting] | undefined {
  const { item, sent, busy } = drafting;
  if (busy === 'saving') {
    return [key, drafting];
  }

  const now = known.get(key);
  if (now !== undefined || item.kind === 'own') {
    const text = textNow(now);
    const isSent = text === sent?.text;
    if (now !== undefined && isSent && !sent.edited && busy === undefined) {
      return undefined;
    }

    if (text === textOf(drafting.draft.seen) || !(isSent || isOurs(key, text))) {
      return [key, drafting];
    }

    // It is what this window wrote: the draft stands on it, and one that nothing was typed in shows it.
    const seen = now === undefined ? UNSEEN : seenOf(now);
    const isFresh = now !== undefined && !drafting.touched && busy === undefined;
    return [
      key,
      {
        ...drafting,
        item: now ?? item,
        draft: isFresh ? draftOf(now) : { ...drafting.draft, seen },
        tile: (isFresh ? now.shown : undefined) ?? drafting.tile,
        sent: isSent ? undefined : sent,
        problem: sent === undefined || isSent || sent.edited ? undefined : EARLIER,
      },
    ];
  }

  const home = item.kind === 'rule' ? homeOf(item, known) : undefined;
  if (item.kind !== 'rule' || home === undefined) {
    return [key, drafting];
  }

  // That entry has a draft of its own: this one waits for it to end.
  if (taken.has(home.key)) {
    return [key, drafting.joined === true ? drafting : { ...drafting, joined: true }];
  }

  return [
    home.key,
    {
      ...drafting,
      item: home,
      draft: joined(item, drafting.draft, home),
      from: [...(drafting.from ?? []), key],
      joined: true,
    },
  ];
}

export function createDrafts(): Drafts {
  const listeners = new Set<() => void>();
  let held: ReadonlyMap<string, Drafting> = new Map();
  let writes: readonly Written[] = [];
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
    settle: (known) => {
      const isOurs = (key: string, text: string): boolean =>
        writes.some(({ made }) => made().get(key) === text);
      const next = new Map(held);
      const ended: string[] = [];
      let changed = false;
      for (const [key, drafting] of held) {
        const now = settled(key, drafting, known, next, isOurs);
        if (now === undefined) {
          next.delete(key);
          ended.push(key);
        } else if (now[1] !== drafting) {
          next.delete(key);
          next.set(...now);
        }

        changed ||= now?.[1] !== drafting;
      }

      // One that is there now is told to every draft, and what another window writes after it is that window's. A draft that is being written is told later.
      if (![...held.values()].some(({ busy }) => busy === 'saving')) {
        writes = writes.filter(
          ({ late, made }) =>
            !late || [...made()].some(([key, text]) => textNow(known.get(key)) !== text),
        );
      }

      if (changed) {
        publish(next);
      }

      return ended;
    },
    wrote: (catalog, before, after) => {
      let made: ReadonlyMap<string, string> | undefined;
      const write: Written = { made: () => (made ??= madeBy(catalog, before, after)), late: false };
      writes = [...writes, write];
      return (inTime) => {
        write.late = true;
        if (inTime) {
          writes = writes.filter((each) => each !== write);
        }
      };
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
