import type { MenuItem } from '@omniviewdev/kit';
import { clip } from '../../../shell';
import type { ConnectionNamed } from '../../../shell/organization/contracts';
import type { HostConnections } from '../../../shell/connections/contracts';
import { loginActOf } from '../../../shell/connections/words';
import type { TabId, TabsStore } from '../../../shell/core/tabs';
import { editIdentityItem } from '../connections/picker';
import type { ConnectionVerbs } from '../connections/verbs';

export type PlaceMenuDeps = {
  readonly tabs: Pick<TabsStore, 'closeMany'>;
  readonly connections: HostConnections | undefined;
  readonly verbs: Pick<ConnectionVerbs, 'disconnect'> | undefined;
  /** What the app of a plugin is called. */
  readonly appName: (plugin: string) => string;
};

export type PlaceOfMenu = {
  /** Absent: the place is no connection. */
  readonly connection?: { readonly plugin: string; readonly key: string } | undefined;
  readonly kept: boolean;
  /** Its tabs, in their order. */
  readonly tabs: readonly TabId[];
};

const separated = (groups: ReadonlyArray<readonly MenuItem[]>): readonly MenuItem[] =>
  groups
    .filter((items) => items.length > 0)
    .flatMap((items, at) =>
      at === 0 ? items : [{ kind: 'separator' as const, id: `separator-${String(at)}` }, ...items],
    );

/** The person's own folders, and the way into each and out of it: a move to another takes the connection out of the one that it stands in here. */
function foldersOf(connections: HostConnections, named: ConnectionNamed): readonly MenuItem[] {
  const { folders, organization } = connections;
  const home = organization?.getSnapshot().home;
  const own = home?.folders.filter(({ keeper }) => keeper === undefined) ?? [];
  if (folders === undefined || home === undefined || own.length === 0) {
    return [];
  }

  const holds = own.filter(({ rows }) =>
    rows.some((at) => home.rows[at]?.plugin === named.plugin && home.rows[at].key === named.key),
  );
  const from = holds.at(0);
  return [
    {
      kind: 'submenu',
      id: 'folder',
      label: from === undefined ? 'Add to folder' : 'Move to folder',
      items: own.map((folder) => ({
        kind: 'action',
        id: folder.key,
        label: folder.name,
        disabled: holds.includes(folder) ? 'It is in this folder' : false,
        onSelect: () => {
          void folders.add(folder, [named]).then(async (answer) => {
            if (answer.kind === 'saved' && from !== undefined) {
              await folders.remove(from, named);
            }
          });
        },
      })),
    },
    ...(from === undefined
      ? []
      : [
          {
            kind: 'action' as const,
            id: 'out-of-folder',
            label: `Remove from ${clip(from.name, 40)}`,
            onSelect: () => {
              void folders.remove(from, named);
            },
          },
        ]),
  ];
}

/** What can be done with a place from the row. No command here deletes. */
export function placeMenu(
  { tabs, connections, verbs, appName }: PlaceMenuDeps,
  { connection, kept, tabs: open }: PlaceOfMenu,
): readonly MenuItem[] {
  const closing: readonly MenuItem[] =
    open.length === 0
      ? []
      : [
          {
            kind: 'action',
            id: 'close-tabs',
            label: open.length === 1 ? 'Close its tab' : `Close its ${String(open.length)} tabs`,
            onSelect: () => {
              tabs.closeMany('area', open[0]);
            },
          },
        ];
  if (connection === undefined || connections === undefined) {
    return closing;
  }

  const { plugin, key } = connection;
  const { store, actions, cards, identity } = connections;
  const live = store
    .getSnapshot()
    .connections.find((one) => one.plugin === plugin && one.key === key);
  const where = cards?.where(plugin);
  const login = live?.busy === undefined && live !== undefined ? loginActOf(live) : undefined;
  const name =
    live?.name ??
    connections.organization
      ?.getSnapshot()
      .home?.rows.find((row) => row.plugin === plugin && row.key === key)?.name ??
    key;
  return separated([
    [
      {
        kind: 'action',
        id: 'open-new',
        label: 'Open in new tab',
        disabled: live === undefined ? 'It is not listed now' : false,
        onSelect: () => {
          void actions.go(plugin, key, { how: 'new', source: 'places' });
        },
      },
    ],
    [
      where === 'here'
        ? {
            kind: 'action',
            id: 'keep',
            label: kept ? 'Stop keeping in this row' : 'Keep in this row',
            onSelect: () => {
              void cards?.favourite(plugin, key, !kept);
            },
          }
        : {
            kind: 'action',
            id: 'keep',
            label: 'Keep in this row',
            disabled:
              where === 'app'
                ? `${appName(plugin)} keeps its favorites: mark it as one there`
                : 'Not known now',
            onSelect: () => undefined,
          },
      ...foldersOf(connections, { plugin, key, name }),
    ],
    [
      ...(login === undefined
        ? []
        : [
            {
              kind: 'action' as const,
              id: 'sign-in',
              label: login,
              onSelect: () => {
                void store.startOver(plugin, key);
              },
            },
          ]),
      ...(identity === undefined
        ? []
        : [
            editIdentityItem(() => {
              identity.open(plugin, key);
            }),
          ]),
      ...(where === 'here'
        ? [
            {
              kind: 'action' as const,
              id: 'edit',
              label: 'Edit details…',
              onSelect: () => {
                cards?.edit(plugin, key);
              },
            },
          ]
        : []),
      ...(live?.state === 'connected' && live.busy === undefined && verbs !== undefined
        ? [
            {
              kind: 'action' as const,
              id: 'disconnect',
              label: 'Disconnect',
              onSelect: () => {
                void verbs.disconnect(plugin, key);
              },
            },
          ]
        : []),
    ],
    closing,
  ]);
}
