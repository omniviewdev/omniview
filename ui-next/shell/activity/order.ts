import type { Operation } from '../panel/operations/types';

/** Whose turn it is where what needs a look is listed, in the bell and in the tool: an open question, then what the person started, then what an agent did, then what a plugin did. What was only told stands after them, with 4. */
export const rankOf = ({ asks, actorLabel }: Pick<Operation, 'asks' | 'actorLabel'>): 0 | 1 | 2 | 3 =>
  asks === true ? 0 : actorLabel === 'You' ? 1 : actorLabel?.startsWith('Agent') === true ? 2 : 3;
