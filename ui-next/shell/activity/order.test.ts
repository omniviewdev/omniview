import { expect, it } from 'vitest';
import { rankOf } from './order';

it('has the question on the screen first, then what the person started, then what an agent did, then what a plugin did, then what one told', () => {
  expect([{ asks: true, front: true, actorLabel: 'Agent' }, { asks: true, actorLabel: 'You' }, { asks: true, actorLabel: 'Agent' }, { actorLabel: 'You' }, { actorLabel: 'Agent · Claude' }, { actorLabel: undefined }, { actorLabel: undefined, told: { severity: 'error', times: 1, isNew: true } } as const].map(rankOf)).toEqual([0, 1, 2, 1, 2, 3, 4]);
});
