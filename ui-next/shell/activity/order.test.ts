import { expect, it } from 'vitest';
import { rankOf } from './order';

it('has a question where the host has it, then what the person started, then what an agent did, then what a plugin did, then what one told', () => {
  expect(
    [
      { asks: true, turn: 12, actorLabel: 'Agent' },
      { asks: true, turn: 7, actorLabel: 'You' },
      { actorLabel: 'You' },
      { actorLabel: 'Agent · Claude' },
      { actorLabel: undefined },
      { actorLabel: undefined, told: { severity: 'error', times: 1, isNew: true } } as const,
    ].map(rankOf),
  ).toEqual([12, 7, 1, 2, 3, 4]);
});
