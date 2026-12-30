import { FormActions, Notice, Sheet, Text } from '@omniviewdev/kit';
import {
  lazy,
  Suspense,
  useEffect,
  useState,
  useSyncExternalStore,
  type ComponentType,
} from 'react';
import { useMaybeNotices } from '../../../shell/notices/context';
import { connectionNameOf, type ConnectionNames } from '../../../shell/connections/connectionName';
import { componentOf } from '../pages/lazyPart';
import type * as DialogModule from './ActionDialog';
import type { ActionDialogProps } from './ActionDialog';
import { loadDialogPart } from './dialogPart';
import type { ActionRunner } from './run';

/** `retry` forgets a part that did not load, so that it is asked for again. */
type PartProps = ActionDialogProps & { readonly retry: () => void };

/**
 * A dialog that did not load: what it would have asked or said, on what and on which connection, are still said, and it can be closed, which ends the run that waits for it. Every name is isolated (`bdi`), as none of the
 * form's own words are here.
 */
function Unshown({ dialog, names, retry }: PartProps) {
  const items = dialog.about.items;
  const [
    {
      descriptor,
      ref: { target },
    },
  ] = items;
  const { connection } = target.route;
  const name =
    names === undefined || connection === ''
      ? undefined
      : (connectionNameOf(
          undefined,
          names,
          descriptor.connectionOwner ?? target.pluginID,
          connection,
        ) ?? 'Connection not known');
  const object =
    items.length > 1
      ? `${String(items.length)} resources`
      : (dialog.about.subject ?? target.reference?.address.id ?? '');
  const said = (
    <>
      <bdi>{descriptor.label || descriptor.id}</bdi> <bdi>{object}</bdi>
    </>
  );
  // A form or a question: nothing has run.
  const asks =
    dialog.kind === 'parameters' || dialog.kind === 'question' || dialog.kind === 'planning';
  const close = () => {
    // The next dialog loads the part again.
    retry();
    dialog.dismiss();
  };

  return (
    <Sheet
      title={
        asks ? 'Action not started' : dialog.kind === 'result' ? 'Action finished' : 'Action failed'
      }
      size="narrow"
      onClose={close}
      footer={
        <FormActions
          cancel={{ label: asks ? 'Cancel' : 'Done', onSelect: close }}
          primary={{ label: 'Try again', onSelect: retry }}
          autoFocus="cancel"
        />
      }
    >
      {name === undefined ? null : (
        <Text>
          <bdi>{name}</bdi>
        </Text>
      )}
      {asks ? (
        <div role="alert">
          <Text>{said} was not started.</Text>
        </div>
      ) : (
        <>
          <Text>{said}</Text>
          <Notice tone={dialog.kind === 'result' ? 'info' : 'error'} live="alert">
            {dialog.message}
          </Notice>
          {dialog.kind === 'result' && dialog.text !== undefined ? (
            <Text>{dialog.text}</Text>
          ) : null}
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
const dialogPart = () =>
  lazy(
    componentOf<typeof DialogModule, ComponentType<PartProps>>(
      loadDialogPart,
      (module) => module.ActionDialog,
      Unshown,
    ),
  );
// Shared, so that once it has loaded a dialog takes another's place in the same commit. A part that did not load is forgotten, and the next dialog asks for it again.
let shared = dialogPart();

export function ActionDialogs({
  runner,
  pluginName,
  names,
}: {
  readonly runner: ActionRunner;
  readonly pluginName?: (id: string) => string;
  /** The window's names of its connections: what says in each dialog where its action runs (`ActionPlace`). */
  readonly names?: ConnectionNames;
}) {
  const dialog = useSyncExternalStore(runner.subscribe, runner.getSnapshot);
  // A result with nothing to show interrupts nobody: it is said in a quiet notice, where the window has notices.
  const notices = useMaybeNotices();
  const nothing =
    notices !== null && dialog?.kind === 'result' && dialog.text === undefined ? dialog : undefined;
  useEffect(() => {
    if (nothing) {
      const [
        {
          descriptor,
          ref: { target },
        },
      ] = nothing.about.items;
      const count = nothing.about.items.length;
      // Several are said by how many, never by one of them.
      const object =
        count > 1
          ? `(${String(count)} selected)`
          : (nothing.about.subject ?? target.reference?.address.id);
      notices?.store.notify({
        severity: 'success',
        title: nothing.message,
        detail: object === undefined ? descriptor.label : `${descriptor.label} ${object}`,
        initiator: 'user',
      });
      nothing.dismiss();
    }
  }, [notices, nothing]);
  // The part that stands is the module's, held in state so that a new one is drawn.
  const [Part, setPart] = useState(() => shared);
  const retry = () => {
    shared = dialogPart();
    setPart(() => shared);
  };

  return dialog === null || nothing ? null : (
    <Suspense fallback={<Coming dismiss={dialog.dismiss} />}>
      <Part dialog={dialog} pluginName={pluginName} names={names} retry={retry} />
    </Suspense>
  );
}
