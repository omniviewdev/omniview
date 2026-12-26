import { useEffect, useState } from 'react';
import type { HostConnection } from '../../plugins/host/connections';
import { addressOf, keyOf, type Product, type Source } from './model';
import { DELAYS, patient } from './patient';
import type { DatasourcesClient, FoundSource, Target } from './types';

/** Something a connection holds that looks like a source a person can add: `about` is that connection and `product` what it would be added as. */
export type Found = FoundSource & { readonly key: string; readonly about: HostConnection; readonly product: Product };

const targetOf = (about: HostConnection): Target => ({ plugin: about.plugin, connection: about.key });

const placeOf = (address: string): string => (URL.canParse(address) ? new URL(address).href : address).replace(/\/+$/, '');

/**
 * What each connection said it holds, by the connection, and what a person hides of it. Only a connected one is asked. One that cannot say keeps what it said before:
 * not known is not none.
 */
export function useAnswers(client: DatasourcesClient, readers: readonly HostConnection[], turn: number) {
  const [answers, setAnswers] = useState<ReadonlyMap<string, readonly FoundSource[]>>(new Map());
  const asked = readers.filter((each) => each.state === 'connected').map(targetOf);
  const shape = JSON.stringify(asked);
  useEffect(() => {
    let current = true;
    const ask = async (target: Target): Promise<void> => {
      try {
        const sources = await patient(DELAYS, async () => client.found(target));
        if (current) {
          setAnswers((held) => new Map(held).set(keyOf(target), sources));
        }
      } catch (error) {
        console.warn('[data-sources] what a connection holds is not known', error);
      }
    };

    for (const target of JSON.parse(shape) as readonly Target[]) {
      void ask(target);
    }

    return () => {
      current = false;
    };
  }, [client, shape, turn]);

  /** Hides them, each with its own connection, and takes them from what is shown once the host has it. */
  const hide = async (list: readonly Found[]): Promise<void> => {
    const byConnection = new Map<string, Found[]>();
    for (const each of list) {
      const key = keyOf(targetOf(each.about));
      byConnection.set(key, [...byConnection.get(key) ?? [], each]);
    }

    for (const [key, hidden] of byConnection) {
      await client.hideFound(targetOf(hidden[0].about), hidden.map(({ type, where }) => ({ type, where })));
      setAnswers((held) => new Map(held).set(key, (held.get(key) ?? []).filter((each) => !hidden.some((one) => one.type === each.type && one.where === each.where))));
    }
  };

  return { answers, hide };
}

/** What can be offered of the answers: of a type that a plugin can add, and not an address that a source has already. */
export function offered(answers: ReadonlyMap<string, readonly FoundSource[]>, readers: readonly HostConnection[], products: readonly Product[], sources: readonly Source[]): readonly Found[] {
  const saved = new Set(sources.map((source) => placeOf(addressOf(source.form, source.datasource))));
  return readers.filter((about) => about.state === 'connected').flatMap((about) => (answers.get(keyOf(targetOf(about))) ?? []).flatMap((each): Found[] => {
    const product = products.find((one) => one.type?.id === each.type);
    return product === undefined || each.address !== '' && saved.has(placeOf(each.address)) ? [] : [{ ...each, key: `${keyOf(targetOf(about))}\n${each.type}\n${each.where}`, about, product }];
  }));
}
