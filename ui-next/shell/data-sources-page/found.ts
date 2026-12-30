import { useEffect, useState, useSyncExternalStore } from 'react';
import type { HostConnection } from '../connections/types';
import { addressOf, keyOf, nameOf, type Product, type Source } from './model';
import { DELAYS, patient } from './patient';
import { readUsed, writeUsed } from './used';
import type { DatasourcesClient, FoundAnswer, FoundSource, Target } from './types';
import { addListener, tellAll } from '../../listen';

/** Something a connection holds that looks like a source a person can add: `about` is that connection, `called` what it is told from others by, `product` what it would be added as, `keys` what a source that is made of it is kept by. */
export type Found = FoundSource & {
  readonly key: string;
  readonly keys: readonly string[];
  readonly about: HostConnection;
  readonly called: string;
  readonly product: Product;
};

const targetOf = (about: HostConnection): Target => ({
  plugin: about.plugin,
  connection: about.key,
});

/** What a source made of `each` is kept by: where it was found, and its ID, by which every connection to the same system says it. */
const keysOf = (about: HostConnection, each: FoundSource): readonly [string, ...string[]] => [
  `${keyOf(targetOf(about))}\n${each.type}\n${each.where}`,
  ...(each.id === undefined ? [] : [`${about.plugin}\n\n${each.type}\n${each.id}`]),
];

/** Whether a key is by an ID and not by a place: no connection has an empty name. */
const isOfID = (key: string): boolean => key.split('\n', 2)[1] === '';

/** What an answer is kept by: the connection, and the last move of it, so that what one system said is never shown of another. */
const stampOf = (about: HostConnection): string =>
  `${keyOf(targetOf(about))}\n${about.latest ?? ''}`;

const connected = (readers: readonly HostConnection[]): readonly HostConnection[] =>
  readers.filter((each) => each.state === 'connected');

/** One object said twice: by its ID where both have one, else by where it is. */
const same = (one: FoundSource, other: FoundSource): boolean =>
  one.type === other.type &&
  (one.id !== undefined && other.id !== undefined
    ? one.id === other.id
    : one.where === other.where);

/** How many of what one connection holds are offered: the SDK's `signals.MaxFoundSources`. */
const SHOWN = 64;

/** The most that is kept of one connection across its answers, as the SDK bounds one answer: `signals.MaxFoundKinds` and `signals.MaxFoundSourcesSent`. */
const KINDS = 16;
const ROWS = 256;

/** `next` with what `before` said of the kinds of object that were not read for `next`: what was not read is not gone, nor is what was hidden or left out of it. */
function merged(before: FoundAnswer | undefined, next: FoundAnswer): FoundAnswer {
  if (before === undefined) {
    return next;
  }

  // An answer that names none has read no kind whole: what was said of a kind stays. Where none was ever named, no source says one and `next` is all.
  const read = next.readKinds ?? [];

  // The counts are of no kind, so what was counted of a kind that is missing now is kept whole, and the kind with it for the next answer.
  const missed = (before.readKinds ?? []).filter((kind) => !read.includes(kind));
  const held =
    missed.length === 0
      ? next
      : {
          ...next,
          hidden: Math.max(next.hidden, before.hidden),
          more: next.more || before.more,
          readKinds: [...read, ...missed].slice(0, KINDS),
        };
  const unread = before.sources
    .filter(
      (each) =>
        (each.objectKind ?? '') !== '' &&
        !read.includes(each.objectKind!) &&
        !next.sources.some((one) => same(one, each)),
    )
    .slice(0, Math.max(0, ROWS - next.sources.length));
  return unread.length === 0 ? held : { ...held, sources: [...next.sources, ...unread] };
}

const placeOf = (address: string): string =>
  (URL.canParse(address) ? new URL(address).href : address).replace(/\/+$/, '');

/** Whether two addresses are one, however each is written. */
export const samePlace = (one: string, other: string): boolean => placeOf(one) === placeOf(other);

/** A row that was hidden here, and where it stood. */
type Gone = { readonly at: number; readonly row: FoundSource };

/** What the connections said, those of them that could not say, what was hidden here of what they said, and what sources were made of it (`used.ts`): the window's, so that it is there when the page is shown again. */
type Said = {
  readonly answers: ReadonlyMap<string, FoundAnswer>;
  readonly unread: ReadonlySet<string>;
  readonly gone: ReadonlyMap<string, readonly Gone[]>;
  readonly used: ReadonlyMap<string, string>;
};

export type Kept = ReturnType<typeof createKept>;

export function createKept() {
  let said: Said = { answers: new Map(), unread: new Set(), gone: new Map(), used: new Map() };
  const listeners = new Set<() => void>();
  return {
    get: (): Said => said,
    set: (next: (held: Said) => Said): void => {
      said = next(said);
      tellAll(listeners);
    },
    subscribe: (listener: () => void) => addListener(listeners, listener),
  };
}

/** `held` with what was hidden here back where it stood, the last hidden first. */
function restored(held: Said): Said {
  const answers = new Map(held.answers);
  for (const [stamp, gone] of held.gone) {
    const answer = answers.get(stamp);
    if (answer === undefined) {
      continue;
    }

    const sources = [...answer.sources];
    for (const { at, row } of gone.toReversed()) {
      if (!sources.some((each) => same(each, row))) {
        sources.splice(at, 0, row);
      }
    }

    answers.set(stamp, { ...answer, sources });
  }

  return { ...held, answers };
}

/** `held` once the host brought back all that one connection had hidden. */
function shown(held: Said, stamp: string): Said {
  const answer = held.answers.get(stamp);
  const gone = new Map(held.gone);
  gone.delete(stamp);
  return {
    ...held,
    answers:
      answer === undefined
        ? held.answers
        : new Map(held.answers).set(stamp, { ...answer, hidden: 0 }),
    gone,
  };
}

/**
 * Asks each connected one of `readers` what it holds, and hides what a person hides of it. What a connection said stays until it is no longer connected or has
 * moved (`listed` are all of the window's, once `loaded`), or until it says otherwise: one that cannot say again keeps it, as not known is not none.
 */
export function useAnswers(
  client: DatasourcesClient,
  kept: Kept,
  listed: readonly HostConnection[],
  loaded: boolean,
  readers: readonly HostConnection[],
  turn: number,
) {
  const said = useSyncExternalStore(kept.subscribe, kept.get);
  const [again, setAgain] = useState(0);
  const stamps = JSON.stringify(connected(listed).map(stampOf));
  useEffect(() => {
    if (!loaded) {
      return;
    }

    const here = new Set(JSON.parse(stamps) as readonly string[]);
    kept.set(({ answers, unread, gone, used }) => ({
      used,
      answers: new Map([...answers].filter(([stamp]) => here.has(stamp))),
      unread: new Set([...unread].filter((stamp) => here.has(stamp))),
      gone: new Map([...gone].filter(([stamp]) => here.has(stamp))),
    }));
  }, [kept, loaded, stamps]);

  // Another window may have made a source of one.
  useEffect(() => {
    const look = (): void => {
      kept.set((held) => ({ ...held, used: new Map([...held.used, ...readUsed()]) }));
    };

    look();
    window.addEventListener('storage', look);
    return () => {
      window.removeEventListener('storage', look);
    };
  }, [kept]);

  const shape = JSON.stringify(connected(readers).map((each) => [stampOf(each), targetOf(each)]));
  useEffect(() => {
    let current = true;
    const ask = async (stamp: string, target: Target): Promise<void> => {
      const unread = (): void => {
        kept.set((held) => ({ ...held, unread: new Set(held.unread).add(stamp) }));
      };

      try {
        const answer = await patient(
          DELAYS,
          async () => client.found(target),
          (said) => said !== 'unknown',
        );
        // Of a plugin that looks for no sources nothing is said.
        if (!current || answer === 'unserved') {
          return;
        }

        if (answer === 'unknown') {
          unread();
          return;
        }

        kept.set((held) => ({
          ...held,
          answers: new Map(held.answers).set(stamp, merged(held.answers.get(stamp), answer)),
          unread: new Set([...held.unread].filter((each) => each !== stamp)),
        }));
      } catch (error) {
        if (current) {
          console.warn('[data-sources] what a connection holds is not known', error);
          unread();
        }
      }
    };

    for (const [stamp, target] of JSON.parse(shape) as ReadonlyArray<readonly [string, Target]>) {
      void ask(stamp, target);
    }

    return () => {
      current = false;
    };
  }, [client, kept, shape, turn, again]);

  /** Hides one, with its own connection, and takes it from what is shown once the host has it. */
  const hide = async (found: Found): Promise<void> => {
    await client.hideFound(targetOf(found.about), [
      { type: found.type, where: found.where, ...(found.id === undefined ? {} : { id: found.id }) },
    ]);
    const stamp = stampOf(found.about);
    // What was left out may now have room, and only the host has it.
    const behind = kept.get().answers.get(stamp)?.more === true;
    kept.set((held) => {
      const answer = held.answers.get(stamp);
      const at = answer?.sources.findIndex((each) => same(each, found)) ?? -1;
      if (answer === undefined || at < 0) {
        return held;
      }

      // One that the host would not bring back is on screen again, and still among what is counted and kept.
      const again = held.gone.get(stamp)?.some(({ row }) => same(row, found)) === true;
      return {
        ...held,
        answers: new Map(held.answers).set(stamp, {
          ...answer,
          hidden: answer.hidden + (again ? 0 : 1),
          sources: answer.sources.toSpliced(at, 1),
        }),
        gone: again
          ? held.gone
          : new Map(held.gone).set(stamp, [
              ...(held.gone.get(stamp) ?? []),
              { at, row: answer.sources[at] },
            ]),
      };
    });
    if (behind) {
      setAgain((count) => count + 1);
    }
  };

  /** Brings back what was hidden: what was hidden here at once, and the rest of every connection that says it holds some when it is asked again. */
  const show = async (): Promise<void> => {
    const behind = connected(readers).filter(
      (each) => (kept.get().answers.get(stampOf(each))?.hidden ?? 0) > 0,
    );
    kept.set(restored);
    // Each is counted as hidden until the host has brought it back: what it could not, or was not asked, is tried by the next press.
    for (const about of behind) {
      await client.showFound(targetOf(about));
      kept.set((held) => shown(held, stampOf(about)));
    }

    setAgain((count) => count + 1);
  };

  /** The source was made of what was found: that is not offered while there is the source. */
  const take = (found: readonly string[], source: string): void => {
    for (const key of found) {
      writeUsed(key, source);
    }

    kept.set((held) => ({
      ...held,
      used: new Map([...held.used, ...found.map((key) => [key, source] as const)]),
    }));
  };

  /** The source is gone, and what it was made of is as it was. */
  const release = (source: string): void => {
    const { used } = kept.get();
    for (const [found, by] of used) {
      if (by === source) {
        writeUsed(found, undefined);
      }
    }

    kept.set((held) => ({
      ...held,
      used: new Map([...held.used].filter(([, by]) => by !== source)),
    }));
  };

  return { said, hide, show, take, release };
}

/** What can be offered of the answers: of a type that a plugin can add, and neither an address that a source has already nor what a source was made of. */
export function offered(
  { answers, unread, used }: Said,
  readers: readonly HostConnection[],
  products: readonly Product[],
  sources: readonly Source[],
) {
  const saved = new Set(
    sources.map((source) => placeOf(addressOf(source.form, source.datasource))),
  );
  const made = new Set(sources.map((source) => source.key));
  const asked = connected(readers);
  // Two connections of one name are told apart by what the plugin says beside it.
  const called = (about: HostConnection): string =>
    about.detail !== undefined &&
    asked.some((other) => other !== about && other.name === about.name)
      ? `${nameOf(about.name)} (${nameOf(about.detail)})`
      : nameOf(about.name);
  const said = asked.flatMap((about) => {
    const answer = answers.get(stampOf(about));
    return answer === undefined ? [] : [{ about, answer }];
  });
  const keeps = (key: string): boolean => made.has(used.get(key) ?? '');
  // 0.37.0 kept a source by its place alone, so what is there now is taken for it. One that is kept by an ID says it: another object may have its place since.
  const identified = new Set([...used].flatMap(([key, by]) => (isOfID(key) ? [by] : [])));
  const inferred = new Set(
    said.flatMap(({ about, answer }) =>
      answer.sources.flatMap((each) => {
        const [place, ...ids] = keysOf(about, each);
        return keeps(place) && !identified.has(used.get(place)!) ? ids : [];
      }),
    ),
  );
  const offerable = said.map(({ about, answer }) => ({
    answer,
    rows: answer.sources.flatMap((each): Found[] => {
      const product = products.find((one) => one.type?.id === each.type);
      const keys = keysOf(about, each);
      return product === undefined ||
        (each.address !== '' && saved.has(placeOf(each.address))) ||
        keys.some((key) => keeps(key) || inferred.has(key))
        ? []
        : [{ ...each, key: keys[0], keys, about, called: called(about), product }];
    }),
  }));
  // The cut comes last: what cannot be offered takes no place from what can. Each connection then gives one in turn, so that the first few shown are not all of one.
  const cut = offerable.map(({ rows }) => rows.slice(0, SHOWN));
  const found: Found[] = [];
  for (let at = 0; cut.some((rows) => at < rows.length); at += 1) {
    found.push(...cut.flatMap((rows) => rows.slice(at, at + 1)));
  }

  return {
    found,
    more: offerable.some(({ answer, rows }) => answer.more || rows.length > SHOWN),
    hidden: said.reduce((sum, { answer }) => sum + answer.hidden, 0),
    notLookedAt: asked
      .filter((about) => unread.has(stampOf(about)) && !answers.has(stampOf(about)))
      .map(called),
  };
}
