import { ConfirmDialog, SheetMarkProvider, type ConfirmDialogProps } from '@omniviewdev/kit';
import { UNKNOWN } from './doubt';
import { ConnectionInWords, ConnectionLine, type NamedKey } from './organization/environment';
import { PlateInWords } from './Plate';

/** The questions that are of no connection, and why a yes to each changes nothing on one. This is the one list: a question that is not in it names its connection. */
export const OF_NO_CONNECTION = {
  'query text': 'replaces what is typed in the editor of a query',
  shortcuts: 'deletes a scheme of shortcuts',
  folder: 'deletes a folder of Home, whose connections stay',
  draft: 'discards what was typed, which nothing was sent of',
  visuals: 'resets how things are drawn in this app',
  credential: 'deletes a saved credential, which says how many connections use it',
  'credential store': 'empties the store of credentials',
  plugin: 'installs a plugin',
  account: 'signs in to the account of this app',
  layouts: 'resets the layouts of this app',
  registry: 'removes a registry of plugins or its token',
  'history file': 'compacts the file of the history',
  'own work': "stops work of the app's own, which runs on no connection",
} as const;

export type Of = NamedKey | 'not known' | keyof typeof OF_NO_CONNECTION;

/**
 * A question of the window before something is changed, deleted or ended. `of` is the connection that it reaches, whose environment the dialog says beside its name: nobody asks without saying which one it is, that nobody knows which, or why there is none.
 * A subject that is the connection has the word beside its name; any other question has a line with both.
 */
export function Question({ of, ...asked }: ConfirmDialogProps & { readonly of: Of }) {
  // Over a page of a connection too it is said once, and not of a question that is of none.
  return <SheetMarkProvider mark={undefined}>{dialogOf(of, asked)}</SheetMarkProvider>;
}

function dialogOf(of: Of, asked: ConfirmDialogProps) {
  if (of === 'not known') {
    return <ConfirmDialog {...asked} place={<PlateInWords environment={UNKNOWN} />} />;
  }

  if (typeof of === 'string') {
    return <ConfirmDialog {...asked} />;
  }

  return asked.subject?.identity === undefined ? (
    <ConfirmDialog {...asked} place={<ConnectionLine of={of} />} />
  ) : (
    <ConfirmDialog {...asked} subject={{ ...asked.subject, mark: <ConnectionInWords of={of} /> }} />
  );
}
