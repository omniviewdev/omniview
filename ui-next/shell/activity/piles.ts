import { pilesOf, type Folds } from '../core/notices';
import type { Operation } from '../panel/operations/types';

const CLOSED: ReadonlySet<string> = new Set();

/** The rows with one line for each pile of `folds` (`foldsOf`), where its newest message stands. `scope` tells the piles of two parts of a list apart; one that is `open` has its messages after it. */
export function piled(
  rows: readonly Operation[],
  folds: Folds,
  scope: string,
  open: ReadonlySet<string> = CLOSED,
): readonly Operation[] {
  if (folds.size === 0) {
    return rows;
  }

  const piles = pilesOf(rows, ({ id }) => folds.get(id)?.line);
  return rows.flatMap((row) => {
    const messages = piles.get(folds.get(row.id)?.line ?? '') ?? [];
    if (messages.length === 0) {
      return [row];
    }

    const id = `pile:${scope}:${folds.get(row.id)?.line ?? ''}`;
    const isOpen = open.has(id);
    // A line about many leads to them, and not to where one of them does.
    return messages[0] !== row
      ? []
      : [
          {
            ...row,
            id,
            pile: { count: messages.length, isOpen },
            subject: undefined,
            connection: undefined,
          },
          ...(isOpen ? messages : []),
        ];
  });
}
