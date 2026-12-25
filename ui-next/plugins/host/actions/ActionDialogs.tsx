import { FormActions, Notice, Sheet, Text } from '@omniviewdev/kit';
import { lazy, Suspense, useSyncExternalStore } from 'react';
import { connectionNameOf, type ConnectionNames } from '../connectionName';
import type { ActionDialogProps } from './ActionDialog';
import type { ActionRunner } from './run';

/** A dialog that did not load: what it would have asked or said, and on which connection, are still said, and it can be closed, which ends the run that waits for it. */
function Unshown({ dialog, names }: ActionDialogProps) {
  const [{ descriptor, ref: { target } }] = dialog.kind === 'parameters' ? [dialog.item] : dialog.about.items;
  const { connection } = target.route;
  const name = names === undefined || connection === '' ? undefined : connectionNameOf(undefined, names, descriptor.connectionOwner ?? target.pluginID, connection) ?? 'Connection not known';
  const asks = dialog.kind === 'parameters';
  const close = asks ? 'Cancel' : 'Done';
  return (
    <Sheet title={asks ? 'Action parameters' : dialog.kind === 'result' ? 'Action finished' : 'Action failed'} size="narrow" onClose={dialog.dismiss} footer={<FormActions cancel={{ label: close, onSelect: dialog.dismiss }} autoFocus="cancel" />}>
      {name === undefined ? null : <Text><bdi>{name}</bdi></Text>}
      <Notice tone={dialog.kind === 'result' ? 'info' : 'error'} live="alert">{asks ? 'The parameters cannot be shown.' : dialog.message}</Notice>
    </Sheet>
  );
}

// The form, its preview, its schema model and what says where an action runs load when the first dialog opens.
const ActionDialog = lazy(async () => import('./ActionDialog').then(module => ({ default: module.ActionDialog }), () => ({ default: Unshown })));

export function ActionDialogs({ runner, pluginName, names }: {
  readonly runner: ActionRunner;
  readonly pluginName?: (id: string) => string;
  /** The window's names of its connections: what says in each dialog where its action runs (`ActionPlace`). */
  readonly names?: ConnectionNames;
}) {
  const dialog = useSyncExternalStore(runner.subscribe, runner.getSnapshot);
  return dialog === null ? null : (
    <Suspense fallback={null}>
      <ActionDialog dialog={dialog} pluginName={pluginName} names={names} />
    </Suspense>
  );
}
