import { addressKey } from '@omniviewdev/runtime/ui/v2';
import type { ActivityFeed, ActivityRecordLike } from '../../../shell/panel/activity';
import type { Operation } from '../../../shell/panel/operations/types';
import type { ActionDialog } from '../actions/run';

export type OnScreen = {
  /** The dialog of an action that is open. */
  readonly dialog: () => ActionDialog | null;
  readonly records: ActivityFeed['getSnapshot'];
};

/** Whether the open dialog says how this run failed. A dialog knows its action and not its record. */
function isFailureOf(dialog: ActionDialog | null, record: ActivityRecordLike | undefined): boolean {
  // A form that a run sent back says at its fields why it was refused; one that still waits takes the refusal that its run's record now holds.
  const says =
    dialog?.kind === 'failure' ||
    (dialog?.kind === 'parameters' &&
      (dialog.refused !== undefined ||
        dialog.failure !== undefined ||
        (dialog.sending === true && record?.refused === true)));
  if (!says || record === undefined || dialog.about.items.length !== 1) {
    return false;
  }

  const { action, target } = dialog.about.items[0].ref;
  const { pluginID, connectionID, resource } = record.source;
  return (
    record.action?.id === action &&
    pluginID === target.pluginID &&
    connectionID === target.route.connection &&
    (target.reference === undefined
      ? resource === undefined
      : resource !== undefined &&
        addressKey(resource.reference.address) === addressKey(target.reference.address))
  );
}

/** Whether what is on screen in this window says how a run ended, beside its row: the open dialog of its failure, or its form sent back. The page of what it ran on says nothing of it. */
export function runOnScreen({ dialog, records }: OnScreen, row: Operation): boolean {
  if (document.visibilityState === 'hidden') {
    return false;
  }

  const id = row.attempt?.id ?? row.id;
  return isFailureOf(
    dialog(),
    records().find((record) => record.id === id),
  );
}
