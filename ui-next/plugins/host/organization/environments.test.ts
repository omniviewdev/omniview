import { describe, expect, it, vi } from 'vitest';
import type { OrganizationStore } from '../../../shell/organization/contracts';
import type { SaidCard } from '../../../shell/organization/types';
import { card } from './cardTesting';
import { shownOf, UNKNOWN } from '../../../shell/doubt';
import { createEnvironments } from './environments';

const WORDS = [
  { id: 'w1', label: 'Live', production: true },
  { id: 'w2', label: 'Staging', production: false },
];
const marked = (value: string, more: Partial<SaidCard> = {}): SaidCard =>
  card({ words: WORDS, environment: { revision: 1, set: true, value }, ...more });

function made() {
  const told = new Map<string, (answer: SaidCard | undefined) => void>();
  const stopped = vi.fn();
  const followCard = vi.fn<OrganizationStore['followCard']>((plugin, key, tell) => {
    told.set(`${plugin}/${key}`, tell);
    return stopped;
  });
  return {
    source: createEnvironments({ followCard }),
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

  it('keeps the word when the host cannot say it any more, and says that it is from before, until it can', () => {
    const { source, tell } = made();
    source.follow('acme', 'north', () => undefined);
    tell('acme/north', marked('w1'));
    tell('acme/north', undefined);
    expect(source.of('acme', 'north')).toMatchObject({ production: true, doubt: 'unread' });
    tell('acme/north', marked('w1'));
    expect(source.of('acme', 'north')?.doubt).toBeUndefined();
  });

  it.each([true, false, undefined])(
    'has what the plugin that keeps the card says: production %s',
    (production) => {
      const { source, tell } = made();
      source.follow('acme', 'north', () => undefined);
      tell('acme/north', card({ kept: true, says: { word: 'Production', production } }));
      expect(source.of('acme', 'north')).toEqual({ word: 'Production', production });
      tell(
        'acme/north',
        card({ kept: true, says: { word: 'Production', production, unread: true } }),
      );
      expect(source.of('acme', 'north')).toMatchObject({ production, doubt: 'unread' });
      tell('acme/north', card({ kept: true, says: {} }));
      expect(source.of('acme', 'north')).toBeUndefined();
    },
  );

  it('says that it is not known from the first moment, and never that nothing is marked, until somebody read it', () => {
    const { source, tell } = made();
    const heard = vi.fn();
    expect(source.of('acme', 'north')).toEqual(UNKNOWN);
    source.follow('acme', 'north', heard);
    expect(source.of('acme', 'north')).toEqual(UNKNOWN);
    tell('acme/north', undefined);
    expect(source.of('acme', 'north')).toEqual(UNKNOWN);
    tell('acme/north', marked('w2'));
    expect(source.of('acme', 'north')?.word).toBe('Staging');
    tell('acme/north', card());
    expect(source.of('acme', 'north')).toBeUndefined();
    // It was not marked then: nobody can say that it is not now.
    tell('acme/north', undefined);
    expect(source.of('acme', 'north')).toEqual(UNKNOWN);

    source.follow('acme', 'south', () => undefined);
    tell('acme/south', card({ kept: true, says: { unread: true } }));
    expect(source.of('acme', 'south')).toEqual(UNKNOWN);
  });

  it('has nothing to show until the first answer, or for a second without one, while a question says that it is not known', () => {
    vi.useFakeTimers();
    try {
      const { source, tell } = made();
      const heard = vi.fn();
      const shown = (key: string) => shownOf(source.of('acme', key));
      source.follow('acme', 'north', heard);
      expect(shown('north')).toBeUndefined();
      vi.advanceTimersByTime(999);
      expect(shown('north')).toBeUndefined();
      expect(heard).not.toHaveBeenCalled();
      vi.advanceTimersByTime(1);
      expect(shown('north')).toEqual(UNKNOWN);
      expect(heard).toHaveBeenCalledOnce();
      tell('acme/north', card());
      expect(shown('north')).toBeUndefined();

      // An answer that says that it cannot be read is one, and an answer ends the wait.
      source.follow('acme', 'south', heard);
      tell('acme/south', card({ kept: true, says: { unread: true } }));
      expect(shown('south')).toEqual(UNKNOWN);
      source.follow('acme', 'east', heard);
      tell('acme/east', card());
      expect(source.of('acme', 'east')).toBeUndefined();
      vi.advanceTimersByTime(5000);
      expect(source.of('acme', 'east')).toBeUndefined();
    } finally {
      vi.useRealTimers();
    }
  });

  it('says that a word which is not there is not known, as Home does', () => {
    const { source, tell } = made();
    source.follow('acme', 'north', () => undefined);
    tell('acme/north', marked('gone'));
    expect(source.of('acme', 'north')).toMatchObject({ word: UNKNOWN.word, production: undefined });
  });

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
