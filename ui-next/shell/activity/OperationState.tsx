import { Status, tip } from '@omniviewdev/kit';
import type { Operation } from '../panel/operations/types';
import { CANCELING_FACE, STOP_ASKED_FACE, type StateFace } from '../panel/operations/words';
import { faceOf } from './model';

/** The state of a run in its one word. */
export const stateOf = (row: Operation): StateFace =>
  row.active && row.cancel === 'requested'
    ? row.stopPending
      ? STOP_ASKED_FACE
      : CANCELING_FACE
    : faceOf(row);

/** The state, and why in its tip where a run ended badly. */
export function OperationState({ row }: { readonly row: Operation }) {
  const face = stateOf(row);
  const why = tip(!row.active && row.state !== 'succeeded' ? row.message : undefined);
  return face.role === 'progress' ? (
    <Status role="progress" queued={face.queued} motion="still" {...why}>
      {face.word}
    </Status>
  ) : (
    <Status role={face.role} {...why}>
      {face.word}
    </Status>
  );
}
