import type { Operation } from '../panel/operations/types';

/** Whose turn it is where what needs a look is listed, in the bell and in the tool: an open question, then what the person started, then what an agent did, then what a plugin did, and then what one told. */
export const rankOf = ({ asks, actorLabel, told }: Pick<Operation, 'asks' | 'actorLabel' | 'told'>): 0 | 1 | 2 | 3 | 4 =>
  told !== undefined ? 4 : asks === true ? 0 : actorLabel === 'You' ? 1 : actorLabel?.startsWith('Agent') === true ? 2 : 3;
