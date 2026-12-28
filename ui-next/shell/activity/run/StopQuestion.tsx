import { ConfirmDialog } from '@omniviewdev/kit';
import { useEffect, useEffectEvent, useState } from 'react';
import type { Operation, Operations } from '../../panel/operations/types';
import { stopLabel } from '../../panel/operations/words';
import { nameOf } from '../model';

export const placeOf = ({ target, scope }: Operation): string =>
  [target, scope].filter((part) => part !== undefined).join(' / ');

/** Whether the attempt that the question is about goes on no more: it ended, or another one took its place. */
export const hasEnded = (of: Operation, rows: readonly Operation[]): boolean =>
  rows.find((row) => row.id === of.id && (row.attempt?.id ?? row.id) === (of.attempt?.id ?? of.id))
    ?.active !== true;

/** Stop is the one thing a person decides here, so it asks. It is drawn once the host has said that it does not ask in a window of its own, nor finds that there is nothing to ask: one stop has one question at most. */
export function StopQuestion({
  row,
  ended,
  operations,
  onClose,
}: {
  readonly row: Operation;
  /** It ended while the question was open: there is nothing to stop. */ readonly ended: boolean;
  readonly operations: Pick<Operations, 'askStop' | 'cancel'>;
  readonly onClose: () => void;
}) {
  const attempt = row.attempt?.id ?? row.id;
  const stop = () => {
    onClose();
    void operations.cancel(row.id, attempt);
  };

  const [isHere, setHere] = useState(false);
  const heard = useEffectEvent((isSettled: boolean) => {
    if (isSettled) {
      stop();
    } else {
      setHere(true);
    }
  });
  useEffect(() => {
    let isOpen = true;
    void operations.askStop(row.id, attempt).then((isSettled) => {
      if (isOpen) {
        heard(isSettled);
      }
    });
    return () => {
      isOpen = false;
    };
  }, [operations, row.id, attempt]);
  const label = stopLabel(row);
  const effect = row.leavesWork === true ? 'What has begun goes on.' : 'What is done stays.';
  return !isHere ? null : (
    <ConfirmDialog
      title={`${label} “${nameOf(row)}”?`}
      icon="octagon-x"
      tone="danger"
      subject={{ name: row.object ?? row.title, meta: placeOf(row) }}
      message={ended ? 'It has ended.' : effect}
      phase={ended ? 'result' : undefined}
      confirmLabel={label}
      onCancel={onClose}
      onConfirm={stop}
    />
  );
}
