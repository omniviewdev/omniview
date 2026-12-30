import { useEffect, useRef, useState } from 'react';
import type { Operation, Operations } from '../../panel/operations/types';
import type { RunDetail } from './types';

/** How a run stands, read again with each new revision of it. The last answer stays while the next is read. */
export function useRun(
  { readRun }: Pick<Operations, 'readRun'>,
  row: Operation | undefined,
): RunDetail | undefined {
  const id = row === undefined ? undefined : (row.attempt?.id ?? row.id);
  const revision = row?.run?.revision;
  const wanted = useRef<string>(undefined);
  const [told, setTold] = useState<{
    readonly id: string;
    readonly revision: number;
    readonly run: RunDetail | undefined;
  }>();
  useEffect(() => {
    wanted.current = id;
    return () => {
      wanted.current = undefined;
    };
  }, [id]);
  useEffect(() => {
    if (id === undefined || revision === undefined) {
      return;
    }

    // Reads may overlap while the run moves fast: the newest answer wins, whenever it comes.
    void readRun(id).then((answer) => {
      if (answer !== undefined && wanted.current === id) {
        setTold((before) =>
          before?.id === id && before.revision >= answer.revision
            ? before
            : { id, revision: answer.revision, run: answer.run ?? undefined },
        );
      }
    });
  }, [readRun, id, revision]);
  return told !== undefined && told.id === id && revision !== undefined ? told.run : undefined;
}
