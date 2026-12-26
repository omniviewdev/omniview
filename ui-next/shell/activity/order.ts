import type { Operation } from '../panel/operations/types';

/** Whose turn it is where what needs a look is listed, in the bell and in the tool: the question that is on the screen, then what the person started, then what an agent did, then what a plugin did, and then what one told. */
export const rankOf = ({ asks, front, actorLabel, told }: Pick<Operation, 'asks' | 'front' | 'actorLabel' | 'told'>): 0 | 1 | 2 | 3 | 4 =>
  told !== undefined ? 4 : asks === true && front === true ? 0 : actorLabel === 'You' ? 1 : actorLabel?.startsWith('Agent') === true ? 2 : 3;
