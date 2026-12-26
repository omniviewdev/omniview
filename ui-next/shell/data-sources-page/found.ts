import { useEffect, useState, useSyncExternalStore } from 'react';
import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import type { HostConnection } from '../../plugins/host/connections';
import { addressOf, keyOf, nameOf, type Product, type Source } from './model';
import { DELAYS, patient } from './patient';
import type { DatasourcesClient, FoundAnswer, FoundSource, Target } from './types';

/** Something a connection holds that looks like a source a person can add: `about` is that connection, `called` what it is told from others by, `product` what it would be added as. */
export type Found = FoundSource & { readonly key: string; readonly about: HostConnection; readonly called: string; readonly product: Product };

const targetOf = (about: HostConnection): Target => ({ plugin: about.plugin, connection: about.key });

/** What an answer is kept by: the connection, and the last move of it, so that what one system said is never shown of another. */
const stampOf = (about: HostConnection): string => `${keyOf(targetOf(about))}\n${about.latest ?? ''}`;

const connected = (readers: readonly HostConnection[]): readonly HostConnection[] => readers.filter((each) => each.state === 'connected');

const placeOf = (address: string): string => (URL.canParse(address) ? new URL(address).href : address).replace(/\/+$/, '');

/** What the connections said, and those of them that could not say: the window's, so that it is there when the page is shown again. */
type Said = { readonly answers: ReadonlyMap<string, FoundAnswer>; readonly unread: ReadonlySet<string> };

export type Kept = ReturnType<typeof createKept>;

export function createKept() {
  let said: Said = { answers: new Map(), unread: new Set() };
  const listeners = new Set<() => void>();
  return {
    get: (): Said => said,
    set: (next: (held: Said) => Said): void => {
      said = next(said);
      for (const listener of [...listeners]) {
        listener();
      }
    },
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

/**
 * Asks each connected one of `readers` what it holds, and hides what a person hides of it. What a connection said stays until it is no longer connected or has
 * moved (`listed` are all of the window's, once `loaded`), or until it says otherwise: one that cannot say again keeps it, as not known is not none.
 */
export function useAnswers(client: DatasourcesClient, kept: Kept, listed: readonly HostConnection[], loaded: boolean, readers: readonly HostConnection[], turn: number) {
  const said = useSyncExternalStore(kept.subscribe, kept.get);
  const [again, setAgain] = useState(0);
  const stamps = JSON.stringify(connected(listed).map(stampOf));
  useEffect(() => {
    if (!loaded) {
      return;
    }

    const here = new Set(JSON.parse(stamps) as readonly string[]);
    kept.set(({ answers, unread }) => ({ answers: new Map([...answers].filter(([stamp]) => here.has(stamp))), unread: new Set([...unread].filter((stamp) => here.has(stamp))) }));
  }, [kept, loaded, stamps]);

  const shape = JSON.stringify(connected(readers).map((each) => [stampOf(each), targetOf(each)]));
  useEffect(() => {
    let current = true;
    const ask = async (stamp: string, target: Target): Promise<void> => {
      try {
        const answer = await patient(DELAYS, async () => client.found(target));
        if (current) {
          kept.set(({ answers, unread }) => ({ answers: new Map(answers).set(stamp, answer), unread: new Set([...unread].filter((each) => each !== stamp)) }));
        }
      } catch (error) {
        // A plugin that finds nothing of its kind cannot say, ever: nothing is said of it.
        if (current && parseAppError(error).code !== 'UNSUPPORTED') {
          console.warn('[data-sources] what a connection holds is not known', error);
          kept.set(({ answers, unread }) => ({ answers, unread: new Set(unread).add(stamp) }));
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
    await client.hideFound(targetOf(found.about), [{ type: found.type, where: found.where }]);
    const stamp = stampOf(found.about);
    kept.set(({ answers, unread }) => {
      const answer = answers.get(stamp);
      return {
        unread,
        answers: answer === undefined ? answers : new Map(answers).set(stamp, {
          ...answer, hidden: answer.hidden + 1, sources: answer.sources.filter((each) => each.type !== found.type || each.where !== found.where),
        }),
      };
    });
  };

  /** Brings back what was hidden of every connection that says it holds some, and asks them again. */
  const show = async (): Promise<void> => {
    for (const about of connected(readers).filter((each) => (kept.get().answers.get(stampOf(each))?.hidden ?? 0) > 0)) {
      await client.showFound(targetOf(about));
    }

    setAgain((count) => count + 1);
  };

  return { said, hide, show };
}

/** What can be offered of the answers: of a type that a plugin can add, and not an address that a source has already. */
export function offered({ answers, unread }: Said, readers: readonly HostConnection[], products: readonly Product[], sources: readonly Source[]) {
  const saved = new Set(sources.map((source) => placeOf(addressOf(source.form, source.datasource))));
  const asked = connected(readers);
  // Two connections of one name are told apart by what the plugin says beside it.
  const called = (about: HostConnection): string => (about.detail !== undefined && asked.some((other) => other !== about && other.name === about.name)
    ? `${nameOf(about.name)} (${nameOf(about.detail)})`
    : nameOf(about.name));
  const said = asked.flatMap((about) => {
    const answer = answers.get(stampOf(about));
    return answer === undefined ? [] : [{ about, answer }];
  });
  const found = said.flatMap(({ about, answer }) => answer.sources.flatMap((each): Found[] => {
    const product = products.find((one) => one.type?.id === each.type);
    return product === undefined || each.address !== '' && saved.has(placeOf(each.address)) ? [] : [{ ...each, key: `${keyOf(targetOf(about))}\n${each.type}\n${each.where}`, about, called: called(about), product }];
  }));
  return {
    found,
    more: said.some(({ answer }) => answer.more),
    hidden: said.reduce((sum, { answer }) => sum + answer.hidden, 0),
    notLookedAt: asked.filter((about) => unread.has(stampOf(about)) && !answers.has(stampOf(about))).map(called),
  };
}
