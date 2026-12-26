import { ConfirmDialog } from '@omniviewdev/kit';
import { useEffect, useEffectEvent } from 'react';
import type { Operation, Operations } from '../../panel/operations/types';
import { nameOf } from '../model';

export const placeOf = ({ target, scope }: Operation): string => [target, scope].filter((part) => part !== undefined).join(' / ');

/** Stop is the one thing a person decides here, so it asks. Where the host asks in a window of its own, this one goes. */
export function StopQuestion({ row, ended, operations, onClose }: { readonly row: Operation; /** It ended while the question was open: there is nothing to stop. */ readonly ended: boolean; readonly operations: Pick<Operations, 'askStop' | 'cancel'>; readonly onClose: () => void }) {
  const attempt = row.attempt?.id ?? row.id;
  const stop = () => {
    onClose();
    void operations.cancel(row.id, attempt);
  };

  const leave = useEffectEvent(stop);
  useEffect(() => {
    let isOpen = true;
    void operations.askStop(row.id, attempt).then((isApart) => {
      if (isOpen && isApart) {
        leave();
      }
    });
    return () => {
      isOpen = false;
    };
  }, [operations, row.id, attempt]);
  return <ConfirmDialog title={`Stop ${nameOf(row)}?`} icon="octagon-x" tone="danger" subject={{ name: row.object ?? row.title, meta: placeOf(row) }} message={ended ? 'It has ended.' : 'What is done stays.'} phase={ended ? 'result' : undefined} confirmLabel="Stop" onCancel={onClose} onConfirm={stop} />;
}
