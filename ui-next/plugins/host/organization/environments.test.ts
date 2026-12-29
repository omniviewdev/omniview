import { describe, expect, it, vi } from 'vitest';
import type { OrganizationStore } from '../../../shell/organization/contracts';
import type { OrganizationState, SaidCard, SaidRow } from '../../../shell/organization/types';
import { card } from './cardTesting';
import { createEnvironments } from './environments';

const WORDS = [
  { id: 'w1', label: 'Live', production: true },
  { id: 'w2', label: 'Staging', production: false },
];
const marked = (value: string, more: Partial<SaidCard> = {}): SaidCard =>
  card({ words: WORDS, environment: { revision: 1, set: true, value }, ...more });

function made(rows: readonly SaidRow[] = []) {
  const told = new Map<string, (answer: SaidCard | undefined) => void>();
  const stopped = vi.fn();
  const state = { phase: 'ready', home: { rows } } as unknown as OrganizationState;
  const followCard = vi.fn<OrganizationStore['followCard']>((plugin, key, tell) => {
    told.set(`${plugin}/${key}`, tell);
    return stopped;
  });
  const source = createEnvironments({
    followCard,
    getSnapshot: () => state,
    subscribe: () => () => undefined,
  });
  return {
    source,
    followCard,
    stopped,
    tell: (at: string, answer?: SaidCard) => told.get(at)?.(answer),
  };
}

describe('the environments of the connections on screen', () => {
  it('takes production from the flag of the word, whatever the word is', () => {
    const { source, tell } = made();
    const heard = vi.fn();
    source.follow('acme', 'north', heard);
    expect(source.of('acme', 'north')).toBeUndefined();
    tell('acme/north', marked('w1'));
    expect(source.of('acme', 'north')).toMatchObject({ word: 'Live', production: true });
    tell('acme/north', marked('w2'));
    expect(source.of('acme', 'north')).toMatchObject({ word: 'Staging', production: false });
    expect(heard).toHaveBeenCalledTimes(2);
  });

  it('answers the same object, and says nothing, while a change of the card is about something else', () => {
    const { source, tell } = made();
    const heard = vi.fn();
    source.follow('acme', 'north', heard);
    tell('acme/north', marked('w1'));
    const first = source.of('acme', 'north');
    tell('acme/north', marked('w1', { revision: 9 }));
    expect(source.of('acme', 'north')).toBe(first);
    expect(heard).toHaveBeenCalledOnce();
  });

  it('keeps the word when the host cannot say it any more', () => {
    const { source, tell } = made();
    source.follow('acme', 'north', () => undefined);
    tell('acme/north', marked('w1'));
    tell('acme/north', undefined);
    expect(source.of('acme', 'north')?.production).toBe(true);
  });

  it.each([true, false, undefined])(
    'has what Home says of a card its plugin keeps: production %s',
    (production) => {
      const { source, tell } = made([
        {
          plugin: 'acme',
          key: 'north',
          name: 'north',
          place: 'listed',
          word: 'Production',
          production,
        },
      ]);
      source.follow('acme', 'north', () => undefined);
      tell('acme/north', card({ kept: true }));
      expect(source.of('acme', 'north')).toEqual({
        word: 'Production',
        production,
        doubt: undefined,
      });
    },
  );

  it('follows a connection once for all who draw it, and until the last of them goes', () => {
    const { source, followCard, stopped } = made();
    const one = source.follow('acme', 'north', () => undefined);
    const two = source.follow('acme', 'north', () => undefined);
    expect(followCard).toHaveBeenCalledOnce();
    one();
    one();
    expect(stopped).not.toHaveBeenCalled();
    two();
    expect(stopped).toHaveBeenCalledOnce();
  });
});
