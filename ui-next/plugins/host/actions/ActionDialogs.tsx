import { FormActions, Notice, Sheet, Text } from '@omniviewdev/kit';
import { lazy, Suspense, useEffect, useSyncExternalStore, type ComponentType } from 'react';
import { connectionNameOf, type ConnectionNames } from '../connectionName';
import type { ActionDialogProps } from './ActionDialog';
import { loadDialogPart } from './dialogPart';
import { reloadWindow } from './reload';
import type { ActionRunner } from './run';

/**
 * A dialog that did not load: what it would have asked or said, on what and on which connection, are still said, and it can be closed, which ends the run that waits for it. Every name is isolated (`bdi`), as none of the
 * form's own words are here.
 */
function Unshown({ dialog, names }: ActionDialogProps) {
  const items = dialog.about.items;
  const [{ descriptor, ref: { target } }] = items;
  const { connection } = target.route;
  const name = names === undefined || connection === '' ? undefined : connectionNameOf(undefined, names, descriptor.connectionOwner ?? target.pluginID, connection) ?? 'Connection not known';
  const object = items.length > 1 ? `${String(items.length)} resources` : (dialog.about.subject ?? target.reference?.address.id ?? '');
  const said = <><bdi>{descriptor.label || descriptor.id}</bdi> <bdi>{object}</bdi></>;
  const asks = dialog.kind === 'parameters';
  const close = () => {
    Part = dialogPart();
    dialog.dismiss();
  };

  return (
    <Sheet title={asks ? 'Action not started' : dialog.kind === 'result' ? 'Action finished' : 'Action failed'} size="narrow" onClose={close} footer={<FormActions cancel={{ label: asks ? 'Cancel' : 'Done', onSelect: close }} primary={{ label: 'Reload window', onSelect: reloadWindow }} autoFocus="cancel" />}>
      {name === undefined ? null : <Text><bdi>{name}</bdi></Text>}
      {asks ? <div role="alert"><Text>{said} was not started.</Text></div> : (
        <>
          <Text>{said}</Text>
          <Notice tone={dialog.kind === 'result' ? 'info' : 'error'} live="alert">{dialog.message}</Notice>
          {dialog.kind === 'result' && dialog.text !== undefined ? <Text>{dialog.text}</Text> : null}
        </>
      )}
    </Sheet>
  );
}

/** What stands while the part loads: nothing to see, and Escape ends the dialog that has not come, so that it does not open later. */
function Coming({ dismiss }: { readonly dismiss: () => void }) {
  useEffect(() => {
    const escape = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !event.defaultPrevented) {
        dismiss();
      }
    };

    window.addEventListener('keydown', escape);
    return () => {
      window.removeEventListener('keydown', escape);
    };
  }, [dismiss]);
  return null;
}

// The form, its preview, its schema model and what says where an action runs are one part, asked for where actions are offered (`preloadDialogPart`).
const dialogPart = () => lazy<ComponentType<ActionDialogProps>>(async () => loadDialogPart().then(module => ({ default: module.ActionDialog }), () => ({ default: Unshown })));
// Shared, so that once it has loaded a dialog takes another's place in the same commit. A part that did not load is forgotten, and the next dialog asks for it again.
let Part = dialogPart();

export function ActionDialogs({ runner, pluginName, names }: {
  readonly runner: ActionRunner;
  readonly pluginName?: (id: string) => string;
  /** The window's names of its connections: what says in each dialog where its action runs (`ActionPlace`). */
  readonly names?: ConnectionNames;
}) {
  const dialog = useSyncExternalStore(runner.subscribe, runner.getSnapshot);
  return dialog === null ? null : (
    <Suspense fallback={<Coming dismiss={dialog.dismiss} />}>
      <Part dialog={dialog} pluginName={pluginName} names={names} />
    </Suspense>
  );
}
