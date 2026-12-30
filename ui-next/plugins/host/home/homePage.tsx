import { useMenu, type MenuItem } from '@omniviewdev/kit';
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import {
  clip,
  copyToClipboard,
  dispositionOf,
  platformOf,
  type ModifierEvent,
} from '../../../shell';
import type { OpenHow } from '../../../shell/core/tabs';
import { editIdentityItem } from '../connections';
import { type HostConnections } from '../../../shell/connections/contracts';
import { type ConnectionsState } from '../../../shell/connections/types';
import type { PluginSource } from '../../loader/pluginSource';
import {
  Home,
  type HomeAnnouncement,
  type HomeConnectionRow,
  type HomeFolder,
  type HomeProps,
} from './Home';
import {
  appHeading,
  folderHeading,
  homeEntriesOf,
  homeModelOf,
  rowKeeper,
  withFolds,
} from './homeModel';
import { headingsIn, rowOfMenu, tableRowsOf } from './homeRows';
import type { HomePart } from './parts';
import { useLook } from './useLook';
import type HomeLeftOpen from '../leftopen/HomeLeftOpen';
import type HomeResolved from '../problems/HomeResolved';
import type { resolvedOf } from '../problems/resolved';
import type FolderPlace from '../organization/FolderPlace';
import type { FolderWork } from '../organization/FolderPlace';
import { staysWords } from '../organization/folders';
import type { OrganizationState } from '../../../shell/organization/types';
import { useReadAgain } from './readAgain';
import {
  HOME_PAGE_ID,
  type HostPageDefinition,
  type HostPageProps,
} from '../../../shell/hostPages';
import type { HomeProblems } from '../../../shell/panel/problems/hostProblems';
import { Question } from '../../../shell/Question';

// Home as a page of the host (HM1, HM2; ch16 S8, S9, S34: "Home is an ordinary tab and several may exist"): the same content the empty window shows (decision A17), in a tab. `HomeContent` is that one content: both draw it, so they
// cannot differ. It reads what the window knows (the plugins and the connections), joins it with what the host says of them (`homeModel.ts`), and decides what a choice means; `Home` draws what it is given. A window with no connection
// API (`connections` absent) lists none and says nothing of them.

/** What a window with no connection API reads: nothing, ever. */
const NONE: ConnectionsState = { loaded: true, read: new Set(), failed: false, connections: [] };
const NO_CONNECTIONS = {
  subscribe: (): (() => void) => () => undefined,
  getSnapshot: (): ConnectionsState => NONE,
};

/** What is drawn while the host is asked. */
const NO_MODEL = homeModelOf([], NONE);

const NO_ENTRIES: HomeProps['entries'] = [];

const NOT_SAID: OrganizationState = { phase: 'unread' };
const NO_ORGANIZATION = {
  subscribe: (): (() => void) => () => undefined,
  getSnapshot: (): OrganizationState => NOT_SAID,
};

type LateCards = {
  readonly Left?: typeof HomeLeftOpen | undefined;
  readonly Resolved?: typeof HomeResolved | undefined;
  readonly resolvedOf?: typeof resolvedOf | undefined;
};
const NO_CARDS: LateCards = {};

const unsubscribed = (): (() => void) => () => undefined;
const none = (): number => 0;

const PLATFORM = platformOf(navigator);

/** Why Open is refused on a row whose start is under way: said on the item itself, where the person looks, and not by an item that does nothing. */
const STILL_CONNECTING = 'This connection is still connecting. Open it when it has connected.';
const COPY_FAILED = "Couldn't copy the name. The clipboard isn't available here.";

type HomeContentProps = {
  /** The window's plugin store: the plugins Home offers and the connections of the ones that contribute. */
  readonly plugins: PluginSource;
  /** What the window knows of the connections and what choosing one does. Absent: the window has none, and Home lists none. */
  readonly connections: HostConnections | undefined;
  /** The window has no tab: Home says so under its title. */
  readonly empty: boolean;
  /** A plugin was chosen: its id, and the click or key that chose it. */
  readonly onOpenPlugin: HomeProps['onOpenPlugin'];
  /** Opens the registry: no plugin is installed. Absent: one is, or it is not known yet (the host's one rule, `PluginHost.tsx`). */
  readonly onAddPlugin?: HomeProps['onAddPlugin'];
  /** Opens the registry. Absent: this window has none. */
  readonly onBrowsePlugins?: (() => void) | undefined;
  /** Absent: the window has no list of problems. */
  readonly problems?: HomeProblems | undefined;
};

/**
 * What Home is, wherever it is drawn: the tab's page and the empty window both draw THIS (decision A17).
 *
 * THE MENU OF A ROW is defined here (`useMenu`) and Home only makes each row a context trigger of it, keyed by the row's record (its plugin and key, `homeModel.ts`), never by its element. The menu host resolves the key when the menu opens,
 * against the rows as they are then, so the items are the connection's own: Open and Open in new tab start it if it needs starting and open it (`actions.go`, as a press on the row does), and Copy name puts its name on the clipboard and says
 * so. A connection whose start is under way is refused, on the items and with the reason, not silently; and a menu that is open when a connection starts connecting is put away, because what it offered is not so any more (`revision`).
 *
 * THE HANDLERS ARE THE SAME BETWEEN RENDERS (`useCallback`), as Home's rows are drawn again when one changes (`Home.tsx`, WHAT IT COSTS).
 */
export function HomeContent({
  plugins,
  connections,
  empty,
  onOpenPlugin,
  onAddPlugin,
  onBrowsePlugins,
  problems,
}: HomeContentProps) {
  const entries = useSyncExternalStore(plugins.subscribe, plugins.getSnapshot);
  const source = connections?.store ?? NO_CONNECTIONS;
  const state = useSyncExternalStore(source.subscribe, source.getSnapshot);
  const organization = connections?.organization;
  const { subscribe, getSnapshot } = organization ?? NO_ORGANIZATION;
  const organized = useSyncExternalStore(subscribe, getSnapshot);
  const offered = useMemo(() => homeEntriesOf(entries), [entries]);
  const [keep] = useState(rowKeeper);
  const said = useMemo(
    () =>
      homeModelOf(entries, state, organized.home, keep, undefined, organized.phase !== 'unread'),
    [entries, state, organized, keep],
  );
  // The host answers from its memory, before any plugin runs: what it knows is drawn as soon as it is told, and the page is not drawn twice for it.
  const asked = organization !== undefined && organized.phase === 'asked';
  const [look, chooseLook] = useLook(
    said,
    // An empty list says nothing of how a full one looks.
    !asked && (organized.home !== undefined || state.loaded) && said.rows.size > 0,
    organized.home,
    organization?.setLook,
  );
  const model = useMemo(() => withFolds(said, look), [said, look]);
  // The host lists what the window does not hold: the window reads again, at once for each thing that the host says, and then as for an app that does not answer.
  const changed = connections?.store.changed;
  const missed = state.loaded && !state.failed && model.missed;
  useEffect(() => {
    if (missed) {
      void changed?.();
    }
  }, [missed, organized.home, changed]);
  useReadAgain(
    missed || state.failed || state.connections.some((one) => one.unanswered === true),
    changed,
  );
  const reading = asked || (!state.loaded && model.groups.length === 0);
  const host = problems?.host;
  const some = useSyncExternalStore(
    host?.subscribe ?? unsubscribed,
    () => host?.getSnapshot().resolved,
  );
  // The list of what was left open is read while Home is on screen.
  const left = problems?.leftOpen;
  const leftCount = useSyncExternalStore(
    left?.list.subscribe ?? unsubscribed,
    left === undefined ? none : () => left.list.getSnapshot().length,
  );
  // The code of the two parts comes when one of them has something to say, and together, so that the faster one does not decide which stands first. One that does not arrive leaves Home as it is, and is asked for again.
  const [{ Left, Resolved, resolvedOf: listOf }, setCards] = useState<LateCards>(NO_CARDS);
  const anyLeft = leftCount > 0;
  useEffect(() => {
    if (anyLeft || some) {
      void Promise.allSettled([
        import('../leftopen/HomeLeftOpen').then(({ default: card }) => card),
        Promise.all([
          import('../problems/HomeResolved').then(({ default: card }) => card),
          import('../problems/resolved').then(({ resolvedOf: list }) => list),
        ]),
      ]).then(([leftOpen, resolved]) => {
        setCards({
          Left: leftOpen.status === 'fulfilled' ? leftOpen.value : undefined,
          Resolved: resolved.status === 'fulfilled' ? resolved.value[0] : undefined,
          resolvedOf: resolved.status === 'fulfilled' ? resolved.value[1] : undefined,
        });
      });
    }
  }, [anyLeft, some]);
  const resolvedList = some === true && host !== undefined ? listOf?.(host) : undefined;
  const resolvedCount = useSyncExternalStore(
    resolvedList?.subscribe ?? unsubscribed,
    resolvedList === undefined ? none : () => resolvedList.getSnapshot().total,
  );
  const late = [
    ...(anyLeft && Left !== undefined
      ? [
          {
            id: 'host/left-open',
            title: 'Left open',
            count: leftCount,
            body: <Left {...left!} open={problems!.open} />,
          } satisfies HomePart,
        ]
      : []),
    ...(resolvedCount > 0 && Resolved !== undefined
      ? [
          {
            id: 'host/resolved',
            title: 'Resolved',
            count: resolvedCount,
            body: <Resolved problems={problems!} />,
          } satisfies HomePart,
        ]
      : []),
  ];
  const [told, setTold] = useState<HomeAnnouncement | undefined>(undefined);

  const go = useCallback(
    (plugin: string, key: string, how: OpenHow): void => {
      void connections?.actions.go(plugin, key, { how, source: 'home' });
    },
    [connections],
  );
  const open = useCallback(
    (plugin: string, key: string, event: ModifierEvent | undefined): void => {
      go(plugin, key, dispositionOf(event, { platform: PLATFORM }));
    },
    [go],
  );
  const signIn = useCallback(
    (plugin: string, key: string): void => {
      // A start never rejects: why it failed is what the row then says.
      void connections?.store.startOver(plugin, key);
    },
    [connections],
  );
  const cancel = useCallback(
    (plugin: string, key: string): void => {
      void connections?.store.cancel(plugin, key);
    },
    [connections],
  );
  const retry = useCallback((): void => {
    void connections?.store.refresh();
  }, [connections]);
  const confirm = useCallback(
    (noted: number): void => {
      // One that the host refuses leaves the question where it is.
      organization?.confirm(noted).catch(() => undefined);
    },
    [organization],
  );
  const tell = useCallback((text: string): void => {
    setTold((before) => ({ serial: (before?.serial ?? 0) + 1, text }));
  }, []);

  // What a person does to the folders. The code of the sheets comes with the first one.
  const folders =
    organized.phase === 'ready' && organized.home !== undefined ? connections?.folders : undefined;
  const [work, setWork] = useState<FolderWork>();
  const [Place, setPlace] = useState<typeof FolderPlace>();
  const [deleting, setDeleting] = useState<HomeFolder>();
  const begin = (next: FolderWork): void => {
    setWork(next);
    if (Place === undefined) {
      import('../organization/FolderPlace')
        .then((module) => {
          const { default: place } = module;
          setPlace(() => place);
        })
        .catch(() => {
          setWork(undefined);
          connections?.folders?.unloaded();
        });
    }
  };

  const own = model.folders.filter(({ keeper }) => keeper === undefined);
  const countOf = ({ rows, waiting, unlisted }: HomeFolder): number =>
    rows.length + waiting + unlisted;
  const drop = (folder: HomeFolder): void => {
    void folders?.drop({
      key: folder.key,
      name: folder.name,
      count: countOf(folder),
      inside: own.filter(({ parent }) => parent === folder.key).length,
    });
  };

  const folderItemsOf = (folder: HomeFolder): readonly MenuItem[] | undefined => {
    const { keeper } = folder;
    if (keeper !== undefined) {
      return [
        {
          kind: 'action',
          id: 'edit',
          label: `Edit in ${keeper.name}`,
          onSelect: () => {
            onOpenPlugin(keeper.plugin, undefined);
          },
        },
      ];
    }

    if (folders === undefined) {
      return undefined;
    }

    const beside = own.filter(({ parent }) => parent === folder.parent);
    const place = beside.findIndex(({ key }) => key === folder.key);
    const move = (id: string, label: string, by: -1 | 1): MenuItem => {
      return {
        kind: 'action',
        id,
        label,
        disabled: beside[place + by] === undefined,
        onSelect: () => {
          void folders.move(folder, by);
        },
      };
    };

    const opens = (id: 'add' | 'rename' | 'edit', label: string): MenuItem => ({
      kind: 'action',
      id,
      label,
      onSelect: () => {
        begin({ do: id, folder });
      },
    });
    return [
      opens('add', 'Add connections…'),
      opens('rename', 'Rename'),
      opens('edit', 'Edit folder…'),
      move('up', 'Move up', -1),
      move('down', 'Move down', 1),
      { kind: 'separator', id: 'delete-separator' },
      {
        kind: 'action',
        id: 'delete',
        label: 'Delete folder',
        destructive: true,
        onSelect: () => {
          // It asks only where there is no way back, so it deletes nothing that the host cannot say that of.
          folders.card(folder.key).then(
            ({ final }) => {
              if (final === true) {
                setDeleting(folder);
              } else {
                drop(folder);
              }
            },
            () => {
              folders.undeleted(folder.name);
            },
          );
        },
      },
    ];
  };

  const pageItems: readonly MenuItem[] = [
    ...(folders === undefined
      ? []
      : [
          ...(model.undo === undefined
            ? []
            : [
                {
                  kind: 'action' as const,
                  id: 'undo',
                  label: model.undo.label,
                  onSelect: () => {
                    void folders.undo(model.undo!.revision, model.undo!.of);
                  },
                },
              ]),
          {
            kind: 'action' as const,
            id: 'new-folder',
            label: 'New folder…',
            onSelect: () => {
              begin({ do: 'new' });
            },
          },
        ]),
    ...(onBrowsePlugins === undefined
      ? []
      : [
          {
            kind: 'action' as const,
            id: 'browse-plugins',
            label: 'Browse plugins…',
            onSelect: onBrowsePlugins,
          },
        ]),
  ];

  /** What a heading offers: what is done to the folder or the app, and then to all headings. */
  const headingItemsOf = (id: string): readonly MenuItem[] | undefined => {
    const headings = headingsIn(tableRowsOf(model));
    const folder = model.folders.find(({ key }) => id === folderHeading(key));
    const app = model.groups.find(({ plugin }) => id === appHeading(plugin));
    const all = (closed: boolean): MenuItem => ({
      kind: 'action',
      id: closed ? 'close-all' : 'open-all',
      label: closed ? 'Collapse all' : 'Expand all',
      disabled: headings.every((heading) => heading.closed === closed),
      onSelect: () => {
        chooseLook({ folds: headings.map((heading) => ({ heading: heading.id, closed })) });
      },
    });
    const own =
      folder !== undefined
        ? (folderItemsOf(folder) ?? [])
        : app === undefined
          ? []
          : [
              {
                kind: 'action' as const,
                id: 'open',
                label: `Open ${app.label}`,
                onSelect: () => {
                  onOpenPlugin(app.plugin, undefined);
                },
              },
            ];
    return [
      ...own,
      ...(own.length === 0 ? [] : [{ kind: 'separator' as const, id: 'all-separator' }]),
      all(false),
      all(true),
    ];
  };

  const editIdentity = connections?.identity?.open;
  const itemsOf = (row: HomeConnectionRow, inside: string | undefined): readonly MenuItem[] => {
    const copy: MenuItem = {
      kind: 'action',
      id: 'copy-name',
      label: 'Copy name',
      onSelect: () => {
        void copyToClipboard(row.given ?? row.name).then((copied) => {
          tell(copied ? `Copied ${row.given ?? row.name}` : COPY_FAILED);
        });
      },
    };
    const where = connections?.cards?.where(row.plugin);
    const isFavourite = model.favourites.rows.some(({ id }) => id === row.id);
    const folder = own.find(({ key }) => key === inside);
    const filing: readonly MenuItem[] =
      folders === undefined
        ? []
        : [
            {
              kind: 'action',
              id: 'add-to-folder',
              label: 'Add to folder…',
              onSelect: () => {
                begin({ do: 'file', connection: row });
              },
            },
            ...(folder === undefined
              ? []
              : [
                  {
                    kind: 'action' as const,
                    id: 'remove-from-folder',
                    label: `Remove from ${clip(folder.name, 40)}`,
                    onSelect: () => {
                      void folders.remove(folder, row);
                    },
                  },
                ]),
          ];
    const marks: readonly MenuItem[] =
      where === undefined
        ? []
        : where === 'app'
          ? [
              {
                kind: 'action',
                id: 'edit',
                label: `Edit in ${entries.find((entry) => entry.id === row.plugin)?.name ?? row.plugin}`,
                onSelect: () => {
                  onOpenPlugin(row.plugin, undefined);
                },
              },
            ]
          : [
              {
                kind: 'action',
                id: 'edit',
                label: 'Edit details…',
                onSelect: () => {
                  connections?.cards?.edit(row.plugin, row.key);
                },
              },
              {
                kind: 'action',
                id: 'favourite',
                label: isFavourite ? 'Remove from favorites' : 'Add to favorites',
                onSelect: () => {
                  void connections?.cards
                    ?.favourite(row.plugin, row.key, !isFavourite)
                    .then((done) => {
                      if (done) {
                        tell(
                          isFavourite
                            ? `Removed ${row.name} from favorites`
                            : `Added ${row.name} to favorites`,
                        );
                      }
                    });
                },
              },
            ];
    const card = [...marks, ...filing];
    const disconnect = row.runs === true ? connections?.disconnect : undefined;
    const ends: readonly MenuItem[] =
      disconnect === undefined
        ? []
        : [
            {
              kind: 'action',
              id: 'disconnect',
              label: 'Disconnect',
              onSelect: () => {
                disconnect(row.plugin, row.key);
              },
            },
          ];
    const remove = row.removable === true ? connections?.removeFromHome : undefined;
    if (row.closed === true) {
      return remove === undefined
        ? [...ends, ...card, copy]
        : [
            ...card,
            copy,
            { kind: 'separator', id: 'remove-separator' },
            {
              kind: 'action',
              id: 'remove',
              label: 'Remove from Home',
              onSelect: () => {
                remove(row.plugin, row.key, row.name);
              },
            },
          ];
    }

    const refused = row.busy === true ? STILL_CONNECTING : false;
    return [
      {
        kind: 'action',
        id: 'open',
        label: 'Open',
        disabled: refused,
        onSelect: () => {
          go(row.plugin, row.key, 'smart');
        },
      },
      {
        kind: 'action',
        id: 'open-new',
        label: 'Open in new tab',
        disabled: refused,
        onSelect: () => {
          go(row.plugin, row.key, 'new');
        },
      },
      ...(ends.length === 0
        ? []
        : [{ kind: 'separator' as const, id: 'disconnect-separator' }, ...ends]),
      ...(editIdentity === undefined
        ? []
        : [
            { kind: 'separator' as const, id: 'identity-separator' },
            editIdentityItem(() => {
              editIdentity(row.plugin, row.key);
            }),
          ]),
      ...card,
      { kind: 'separator', id: 'copy-separator' },
      copy,
    ];
  };

  // The connections whose start is under way: what the items of an open menu depend on. A start that begins or ends puts an open menu away; any other change of a connection leaves it where it is.
  const starting = useMemo(
    () =>
      JSON.stringify(
        [...model.rows.values()].filter((row) => row.busy === true).map((row) => row.id),
      ),
    [model],
  );
  const menu = useMenu((contextKey) => {
    const { id, folder } = rowOfMenu(contextKey ?? '');
    const row = model.rows.get(id);
    return row === undefined ? headingItemsOf(id) : itemsOf(row, folder);
  }, starting);
  const pageMenu = useMenu(() => pageItems, '');

  const page = (
    <Home
      // With the first answer, so that what the person did last does not push them down.
      entries={asked ? NO_ENTRIES : offered}
      model={asked ? NO_MODEL : model}
      connections={
        connections === undefined
          ? 'absent'
          : reading
            ? 'loading'
            : state.failed
              ? 'failed'
              : 'ready'
      }
      unread={organization !== undefined && organized.phase === 'unread'}
      onConfirm={confirm}
      onReadAgain={organization?.retry}
      reading={state.reading
        ?.map((id) => entries.find((entry) => entry.id === id)?.name ?? id)
        .join(', ')}
      empty={empty}
      menu={menu}
      pageMenu={asked || pageItems.length === 0 ? undefined : pageMenu}
      onLook={chooseLook}
      onNote={
        folders === undefined
          ? undefined
          : (folder) => {
              begin({ do: 'edit', folder });
            }
      }
      announcement={told}
      onOpenPlugin={onOpenPlugin}
      onAddPlugin={onAddPlugin}
      onOpenConnection={open}
      onSignIn={signIn}
      onCancel={cancel}
      onRetry={retry}
      late={late}
    />
  );
  return (
    <>
      {page}
      {work === undefined || Place === undefined || connections?.folders === undefined ? null : (
        <Place
          work={work}
          connections={model.groups.flatMap(({ rows }) => rows)}
          folders={model.folders}
          actions={connections.folders}
          onClose={() => {
            setWork(undefined);
          }}
        />
      )}
      {deleting === undefined ? null : (
        <Question
          of="folder"
          title={`Delete "${deleting.name}"`}
          message={['This cannot be undone.', staysWords(countOf(deleting))]
            .filter(Boolean)
            .join(' ')}
          confirmLabel="Delete"
          tone="danger"
          onConfirm={() => {
            setDeleting(undefined);
            drop(deleting);
          }}
          onCancel={() => {
            setDeleting(undefined);
          }}
        />
      )}
    </>
  );
}

function HomePage({
  plugins,
  connections,
  openPlugin,
  addPlugin,
  browsePlugins,
  problems,
}: HostPageProps) {
  return (
    <HomeContent
      plugins={plugins}
      connections={connections}
      empty={false}
      onOpenPlugin={openPlugin}
      onAddPlugin={addPlugin}
      onBrowsePlugins={browsePlugins}
      problems={problems}
    />
  );
}

/** The Home page, registered with the window's host pages (`PluginHost.tsx`). */
export const homePage: HostPageDefinition = {
  id: HOME_PAGE_ID,
  title: 'Home',
  icon: 'house',
  singleton: false,
  reuse: true,
  layout: 'frame',
  Page: HomePage,
};
