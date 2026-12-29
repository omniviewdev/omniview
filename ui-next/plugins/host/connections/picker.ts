import type { IconName, MenuItem, ScopePickerOption } from '@omniviewdev/kit';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { clipText } from '../../../page/sectionClip';
import type { ShellScopePicker } from '../../../shell';
import { sinceText } from '../../../../packages/omniviewdev-runtime/src/connection/silentSentence';
import { labelOf } from '../../../shell/connections/labels';
import type { HostConnection } from '../../../shell/connections/types';
import { faceOf, loginActOf } from '../../../shell/connections/words';
import { addListener } from '../../../listen';

// The picker the scope lane's connection face opens (HM1), made from what the window knows: the connections of the plugin whose page is on screen, each by its NAME with the state it is in (`words.ts`), and the one the face says
// now. The shell draws it and tells the host what was chosen; nothing here draws.

/** What the picker needs from the window. */
export type PickerInput = {
  /** The plugin whose page is on screen: only its connections are offered. */
  readonly plugin: string;
  /** Every connection the window knows, of every plugin. */
  readonly connections: readonly HostConnection[];
  /** The key the page's route names. Absent: the plugin chose one itself, and the face's own text is all there is to know it by. */
  readonly named: string | undefined;
  /** The key of the connection the page is changing to, while it waits for it (`ConnectionActions.pending`). */
  readonly pending?: string | undefined;
  /** What the connection face says (the connection's name, as the page's lane published it). */
  readonly text: string | undefined;
  /** The face's own glyph: a command of the picker that is no connection wears it. */
  readonly icon: IconName;
  /** The picker opened: read the states again. */
  readonly onOpen: () => void;
  /** An option was chosen: its key. */
  readonly onChoose: (key: string) => void;
  /** The connection the face says is to be disconnected. Absent: nothing here can. */
  readonly onDisconnect?: ((key: string) => void) | undefined;
  /** The connection the face says is to be signed in to, where its login was refused. Absent: nothing here can. */
  readonly onSignIn?: ((key: string) => void) | undefined;
  /** The name and the look of an option are to be changed. Absent: nothing here can. */
  readonly onEdit?: ((key: string) => void) | undefined;
  /** The start under way of the connection the face says is to end. Absent: nothing here can. */
  readonly onCancel?: ((key: string) => void) | undefined;
  /** What edits the card of the connection the face says, in the words of who keeps it. Absent: nobody has said who does. */
  readonly edit?: { readonly label: string; readonly run: (key: string) => void } | undefined;
};

const EDIT_IDENTITY = 'Edit identity…';

/** The item of a connection's menu that opens the editor of its name and look. */
export const editIdentityItem = (onSelect: () => void): MenuItem => ({
  kind: 'action',
  id: 'edit-identity',
  label: EDIT_IDENTITY,
  icon: 'pencil',
  onSelect,
});

const TITLE = 'Connections';
const NAME_AT = 32;
const NAME_END = 12;

const requests = new Set<() => void>();

/** Opens the picker of the connection face that the window draws: what a page that has no connection offers. */
export const askForConnectionPicker = (): void => {
  for (const show of requests) {
    show();
  }
};

const asked = (show: () => void): (() => void) => addListener(requests, show);

/** Why a connection is in the state it is. One the host lost has since when, first so that the clipped row still says it ("Since 14:32 · The connection needs you to sign in."); the sentence of a silent server says it itself. */
export function reasonOf(connection: HostConnection): string | undefined {
  if (
    connection.state === 'unreachable' ||
    connection.since === undefined ||
    connection.reason === undefined
  ) {
    return connection.reason;
  }

  return `Since ${sinceText(connection.since)} \u00b7 ${connection.reason}`;
}

/** What the command that disconnects a connection is called: with its name, so that it is not read as belonging to the row above it. A long name is cut in the middle: what tells siblings apart is at its end. */
export const disconnectLabel = (name: string): string =>
  `Disconnect ${clipText(name, NAME_AT, NAME_END)}`;

/**
 * The picker of the connection face, or `undefined` when the plugin has no connection the window knows (the face is then text, as it always was). The CURRENT option is the one the route names; when the route names none (the
 * plugin chose its first itself) it is the one connection whose name is the face's text, and when two share it, none is: nothing is marked rather than the wrong one.
 */
export function pickerOf({
  plugin,
  connections,
  named,
  pending,
  text,
  icon,
  onOpen,
  onChoose,
  onDisconnect,
  onSignIn,
  onCancel,
  onEdit,
  edit,
}: PickerInput): Extract<ShellScopePicker, { readonly many?: undefined }> | undefined {
  const mine = connections.filter((connection) => connection.plugin === plugin);
  if (mine.length === 0) {
    return undefined;
  }

  const options = mine.map((connection): ScopePickerOption => ({
    id: connection.key,
    label: labelOf(connection),
    identity: connectionIdentity(connection),
    // Said once: a label that needs it holds it.
    detail:
      connection.detail !== undefined &&
      labelOf(connection).startsWith(`${connection.name} (${connection.detail}`)
        ? undefined
        : connection.detail,
    state: faceOf(connection),
    reason: reasonOf(connection),
    busy: connection.state === 'connecting',
  }));
  const byName =
    text === undefined ? [] : mine.filter((connection) => labelOf(connection) === text);
  // The route's own key when it names one; only a route that names none is read by the name its face says (and only when one connection has it).
  const current =
    named !== undefined
      ? mine.some((connection) => connection.key === named)
        ? named
        : undefined
      : byName.length === 1
        ? byName[0]?.key
        : undefined;
  const here = mine.find((connection) => connection.key === current);
  const next =
    pending === current
      ? undefined
      : options.find((option) => option.id === pending && option.busy);
  const login = here && loginActOf(here);
  // A start under way can be left, and a connection whose login is not done can also be disconnected.
  const acts =
    here === undefined
      ? []
      : [
          ...(here.busy === undefined && login !== undefined && onSignIn !== undefined
            ? [
                {
                  label:
                    login === 'Sign in'
                      ? `Sign in to ${clipText(labelOf(here), NAME_AT, NAME_END)}`
                      : login,
                  icon: 'log-in' as const,
                  run: onSignIn,
                },
              ]
            : []),
          // The two editors stand in the order of every menu: the identity, then what is said of the connection.
          ...(onEdit === undefined
            ? []
            : [{ label: EDIT_IDENTITY, icon: 'pencil' as const, run: onEdit }]),
          ...(edit === undefined
            ? []
            : [{ label: edit.label, icon: 'pencil' as const, run: edit.run }]),
          ...(here.busy === undefined && here.state === 'connected' && onDisconnect !== undefined
            ? [
                {
                  label: disconnectLabel(labelOf(here)),
                  icon: 'unplug' as const,
                  run: onDisconnect,
                },
              ]
            : []),
          ...(here.state === 'connecting' && onCancel !== undefined
            ? [{ label: 'Cancel', icon: 'unplug' as const, run: onCancel }]
            : []),
        ];
  const actions =
    here === undefined || acts.length === 0
      ? undefined
      : acts.map(({ label, icon: glyph, run }) => ({
          label,
          icon: glyph,
          onSelect: () => {
            run(here.key);
          },
        }));
  return {
    title: TITLE,
    placeholder: 'Search connections',
    empty: 'None to choose from',
    icon,
    options,
    current,
    ...(next === undefined ? {} : { pending: { id: next.id, label: next.label } }),
    onOpen,
    onChoose,
    asked,
    actions,
    ...(onEdit === undefined && edit === undefined
      ? {}
      : {
          itemsOf: (key: string): readonly MenuItem[] => [
            ...(onEdit === undefined
              ? []
              : [
                  editIdentityItem(() => {
                    onEdit(key);
                  }),
                ]),
            ...(edit === undefined
              ? []
              : [
                  {
                    kind: 'action' as const,
                    id: 'edit-details',
                    label: edit.label,
                    onSelect: () => {
                      edit.run(key);
                    },
                  },
                ]),
          ],
        }),
  };
}
