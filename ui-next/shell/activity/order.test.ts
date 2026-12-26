import { expect, it } from 'vitest';
import { rankOf } from './order';

it('has questions first, then what the person started, then what an agent did, then the rest', () => {
  expect([{ asks: true, actorLabel: 'Agent' }, { actorLabel: 'You' }, { actorLabel: 'Agent · Claude' }, { actorLabel: undefined }].map(rankOf)).toEqual([0, 1, 2, 3]);
});
