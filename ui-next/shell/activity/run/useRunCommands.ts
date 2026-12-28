import { useMemo } from 'react';
import type { Operation, Operations } from '../../panel/operations/types';
import type { OpenSubject } from '../../panel/subject';
import { OPERATIONS_PAGE } from '../page/route';
import type { RunCommands } from './RunView';

/** What a run offers, over the window's own ways. `ask` puts the question of Stop. */
export function useRunCommands(
  operations: Pick<Operations, 'answer' | 'retry' | 'shows'>,
  open: OpenSubject,
  ask: (row: Operation) => void,
  finding: RunCommands['finding'],
): RunCommands {
  return useMemo(
    () => ({
      stop: ask,
      finding,
      answer: (row) => {
        void operations.answer(row.id);
      },
      retry: (row) => {
        void operations.retry(row.id, row.attempt?.id ?? row.id);
      },
      open: (row, event) => {
        if (row.subject !== undefined) {
          open(row.subject, event);
        }
      },
      page: (row, event) => {
        open({ kind: 'host', page: OPERATIONS_PAGE, params: { id: row.id } }, event);
      },
      link: ({ subject }, { address }) => {
        if (
          (subject?.kind !== 'resource' && subject?.kind !== 'connection') ||
          !operations.shows(subject.plugin, subject.connection, address)
        ) {
          return undefined;
        }

        const { plugin, connection } = subject;
        const { provider, type, id, scope } = address;
        return (event) => {
          open(
            { kind: 'resource', plugin, connection, address: { provider, type, id, scope } },
            event,
          );
        };
      },
    }),
    [operations, open, ask, finding],
  );
}
