import { ConfirmDialog } from '@omniviewdev/kit';
import type { Operation } from '../../panel/operations/types';
import { nameOf } from '../model';

export const placeOf = ({ target, scope }: Operation): string => [target, scope].filter((part) => part !== undefined).join(' / ');

/** Stop is the one thing a person decides here, so it asks. */
export function StopQuestion({ row, ended, onStop, onClose }: { readonly row: Operation; /** It ended while the question was open: there is nothing to stop. */ readonly ended: boolean; readonly onStop: () => void; readonly onClose: () => void }) {
  return <ConfirmDialog title={`Stop ${nameOf(row)}?`} icon="octagon-x" tone="danger" subject={{ name: row.object ?? row.title, meta: placeOf(row) }} message={ended ? 'It has ended.' : 'What is done stays.'} phase={ended ? 'result' : undefined} confirmLabel="Stop" onCancel={onClose} onConfirm={() => {
    onClose();
    onStop();
  }} />;
}
