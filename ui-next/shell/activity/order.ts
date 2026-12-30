import type { Operation } from '../panel/operations/types';

/** Whose turn it is where what needs a look is listed, in the bell and in the tool, the lowest first: an open question has the turn that the host gave it, and stands among questions only. Of the rest what the person started, then what an agent did, then what a plugin did, and then what one told. */
export const rankOf = ({
  asks,
  turn,
  actorLabel,
  told,
}: Pick<Operation, 'asks' | 'turn' | 'actorLabel' | 'told'>): number =>
  told !== undefined
    ? 4
    : asks === true
      ? (turn ?? 0)
      : actorLabel === 'You'
        ? 1
        : actorLabel?.startsWith('Agent') === true
          ? 2
          : 3;
