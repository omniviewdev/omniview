import { useEffect, useState } from 'react';
import type { HostConnection } from '../../plugins/host/connections';
import { addressOf, keyOf, type Product, type Source } from './model';
import { DELAYS, patient } from './patient';
import type { DatasourcesClient, FoundAnswer, FoundSource, Target } from './types';

/** Something a connection holds that looks like a source a person can add: `about` is that connection and `product` what it would be added as. */
export type Found = FoundSource & { readonly key: string; readonly about: HostConnection; readonly product: Product };

const targetOf = (about: HostConnection): Target => ({ plugin: about.plugin, connection: about.key });

/** What an answer is kept by: the connection, and the last move of it, so that what one system said is never shown of another. */
const stampOf = (about: HostConnection): string => `${keyOf(targetOf(about))}\n${about.latest ?? ''}`;

const connected = (readers: readonly HostConnection[]): readonly HostConnection[] => readers.filter((each) => each.state === 'connected');

const placeOf = (address: string): string => (URL.canParse(address) ? new URL(address).href : address).replace(/\/+$/, '');

type Answers = ReadonlyMap<string, FoundAnswer>;

/**
 * What each connection said it holds, and what a person hides of it. Only a connected one is asked, and what it said goes when it is no longer connected or has
 * moved. One that cannot say keeps what it said before: not known is not none.
 */
export function useAnswers(client: DatasourcesClient, readers: readonly HostConnection[], turn: number) {
  const [answers, setAnswers] = useState<Answers>(new Map());
  const [again, setAgain] = useState(0);
  const shape = JSON.stringify(connected(readers).map((each) => [stampOf(each), targetOf(each)]));
  const [seen, setSeen] = useState(shape);
  // What a connection said goes with it, before anything is drawn again: one that comes back is asked anew.
  if (seen !== shape) {
    const stamps = new Set((JSON.parse(shape) as ReadonlyArray<readonly [string, Target]>).map(([stamp]) => stamp));
    setSeen(shape);
    setAnswers((held) => new Map([...held].filter(([stamp]) => stamps.has(stamp))));
  }

  useEffect(() => {
    let current = true;
    const asked = JSON.parse(shape) as ReadonlyArray<readonly [string, Target]>;
    const ask = async (stamp: string, target: Target): Promise<void> => {
      try {
        const answer = await patient(DELAYS, async () => client.found(target));
        if (current) {
          setAnswers((held) => new Map(held).set(stamp, answer));
        }
      } catch (error) {
        console.warn('[data-sources] what a connection holds is not known', error);
      }
    };

    for (const [stamp, target] of asked) {
      void ask(stamp, target);
    }

    return () => {
      current = false;
    };
  }, [client, shape, turn, again]);

  /** Hides one, with its own connection, and takes it from what is shown once the host has it. */
  const hide = async (found: Found): Promise<void> => {
    await client.hideFound(targetOf(found.about), [{ type: found.type, where: found.where }]);
    setAnswers((held) => {
      const answer = held.get(stampOf(found.about));
      return answer === undefined ? held : new Map(held).set(stampOf(found.about), {
        ...answer, hidden: answer.hidden + 1, sources: answer.sources.filter((each) => each.type !== found.type || each.where !== found.where),
      });
    });
  };

  /** Brings back what was hidden of every connection that says it holds some, and asks them again. */
  const show = async (): Promise<void> => {
    for (const about of connected(readers).filter((each) => (answers.get(stampOf(each))?.hidden ?? 0) > 0)) {
      await client.showFound(targetOf(about));
    }

    setAgain((count) => count + 1);
  };

  return { answers, hide, show };
}

/** What can be offered of the answers: of a type that a plugin can add, and not an address that a source has already. */
export function offered(answers: Answers, readers: readonly HostConnection[], products: readonly Product[], sources: readonly Source[]) {
  const saved = new Set(sources.map((source) => placeOf(addressOf(source.form, source.datasource))));
  const said = connected(readers).flatMap((about) => {
    const answer = answers.get(stampOf(about));
    return answer === undefined ? [] : [{ about, answer }];
  });
  const found = said.flatMap(({ about, answer }) => answer.sources.flatMap((each): Found[] => {
    const product = products.find((one) => one.type?.id === each.type);
    return product === undefined || each.address !== '' && saved.has(placeOf(each.address)) ? [] : [{ ...each, key: `${keyOf(targetOf(about))}\n${each.type}\n${each.where}`, about, product }];
  }));
  return { found, more: said.some(({ answer }) => answer.more), hidden: said.reduce((sum, { answer }) => sum + answer.hidden, 0) };
}
