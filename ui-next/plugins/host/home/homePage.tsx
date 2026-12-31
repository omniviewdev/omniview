import { useMenu, type CollectionFooterAction, type MenuItem } from '@omniviewdev/kit';
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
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
import type { PageMemory } from '../../../page';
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
  homeIdOf,
  homeModelOf,
  rowKeeper,
  withFolds,
} from './homeModel';
import { headingsIn, rowOfMenu, tableRowsOf } from './homeRows';
import { endOf, needsOf, stillThere, waitingRuns, type Need } from './needs';
import { putAway } from './putAway';
import type { HomePart } from './parts';
import { chosenWords, useSelected } from './selection';
import { useLook } from './useLook';
import { useLongWork } from './useLongWork';
import { useSteady } from './useSteady';
import type HomeLeftOpen from '../leftopen/HomeLeftOpen';
import type HomeResolved from '../problems/HomeResolved';
import type { resolvedOf } from '../problems/resolved';
import type FolderPlace from '../organization/FolderPlace';
import type { FolderWork } from '../organization/FolderPlace';
import { staysWords } from '../organization/folders';
import type { OrganizationState } from '../../../shell/organization/types';
import { useReadAgain } from './readAgain';
import { OPERATIONS_PAGE } from '../../../shell/activity/page/route';
import { pluginTarget } from '../../../shell/settings/model/target';
import { usePageMemory } from '../../../shell/pageMemory';
import {
  CREDENTIALS_PAGE,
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

/** Why a menu does not begin a second change. */
const UNDER_WAY = 'Another change is under way';
const countWords = (rows: readonly HomeConnectionRow[]): string =>
  rows.length === 1 ? clip(rows[0].name, 40) : `${rows.length.toLocaleString('en-US')} connections`;
const NO_NEEDS: readonly Need[] = [];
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
const nothing = (): undefined => undefined;

const PLATFORM = platformOf(navigator);

/** Why Open is refused on a row whose start is under way: said on the item itself, where the person looks, and not by an item that does nothing. */
const STILL_CONNECTING = 'This connection is still connecting. Open it when it has connected.';
const COPY_FAILED = "Couldn't copy the name. The clipboard isn't available here.";

type HomeContentProps = {
  /** The window's plugin store: the plugins Home offers and the connections of the ones that contribute. */
  readonly plugins: PluginSource;
  /** What the window knows of the connections and what choosing one does. Absent: the window has none, and Home lists none. */
  readonly connections: HostConnections | undefined;
  /** A plugin was chosen: its id, and the click or key that chose it. */
  readonly onOpenPlugin: HomeProps['onOpenPlugin'];
  /** Opens the registry: no plugin is installed. Absent: one is, or it is not known yet (the host's one rule, `PluginHost.tsx`). */
  readonly onAddPlugin?: HomeProps['onAddPlugin'];
  /** Opens the registry. Absent: this window has none. */
  readonly onBrowsePlugins?: (() => void) | undefined;
  /** Where the tab keeps what is ticked. Absent: it is gone with the page. */
  readonly memory?: PageMemory | undefined;
  /** Absent: the window has no list of problems. */
  readonly problems?: HomeProblems | undefined;
  /** The window's runs, and the way to what one is about. Absent: the window has none. */
  readonly runs?: Pick<NonNullable<HostPageProps['runs']>, 'model' | 'open'> | undefined;
  /** Loads a plugin again that did not load. Absent: the window cannot. */
  readonly onRetry?: HostPageProps['onRetry'] | undefined;
  readonly openSettings?: HostPageProps['openSettings'];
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
  onOpenPlugin,
  onAddPlugin,
  onBrowsePlugins,
  memory,
  problems,
  runs,
  onRetry,
  openSettings,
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
  const steady = useSteady(said, look.by ?? said.by);
  const model = useMemo(() => withFolds(steady, look), [steady, look]);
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
  const readRuns = useMemo(() => waitingRuns(runs?.model), [runs?.model]);
  const waiting = useSyncExternalStore(runs?.model.subscribe ?? unsubscribed, readRuns);
  const stored = connections?.credentials;
  const credentials = useSyncExternalStore(
    stored?.subscribe ?? unsubscribed,
    stored?.getSnapshot ?? nothing,
  );
  const away = useSyncExternalStore(putAway.subscribe, putAway.getSnapshot);
  const [needs, setNeeds] = useState<readonly Need[]>(NO_NEEDS);
  const nowNeeds = useMemo(
    () =>
      asked
        ? needs
        : needsOf(
            {
              asks: model.asks,
              entries,
              connections: state.connections,
              rows: model.rows,
              runs: waiting,
              credentials,
              canLoad: onRetry !== undefined,
              canOpen: runs !== undefined,
              canSet: openSettings !== undefined,
              away,
            },
            needs,
          ),
    [asked, needs, model, entries, state, waiting, credentials, onRetry, runs, openSettings, away],
  );
  if (nowNeeds !== needs) {
    setNeeds(nowNeeds);
  }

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
  const dismiss = ({ away: some }: Need): void => {
    putAway.add(some ?? [], stillThere({ entries, ...state, runs: allRuns() }));
  };
  const allRuns = () => runs?.model.getSnapshot().rows ?? [];
  const ended = (need: Need): string =>
    endOf(need, {
      entries,
      rows: model.rows,
      runs: allRuns(),
      read: state.read,
      isSaid: organized.phase === 'ready',
    });

  const solve = ({ act }: Need): void => {
    switch (act.do) {
      case 'answer':
        void runs?.model.answer(act.run);
        break;
      case 'look':
        runs?.open({ kind: 'host', page: OPERATIONS_PAGE, params: { id: act.run } }, undefined);
        break;
      case 'review':
        go(act.plugin, act.key, 'smart');
        break;
      case 'start':
        void connections?.store.startOver(act.plugin, act.key).then((outcome) => {
          if (outcome.status === 'failed' && outcome.cancelled !== true) {
            const name = model.rows.get(homeIdOf(act.plugin, act.key))?.name ?? 'It';
            tell(
              outcome.moved === true
                ? `${name} reaches another system now and was not started. Review it first.`
                : `${name} failed again. ${outcome.reason}`,
            );
          }
        });
        break;
      case 'app':
        onOpenPlugin(act.plugin, undefined);
        break;
      case 'settings':
        openSettings?.(pluginTarget(act.plugin));
        break;
      case 'credentials':
        runs?.open({ kind: 'host', page: CREDENTIALS_PAGE }, undefined);
        break;
      case 'load':
        onRetry?.(act.plugin);
        break;
      case 'confirm':
        // One that the host refuses leaves the line where it is.
        organization?.confirm(act.noted).catch(() => {
          tell('That could not be saved. Try again.');
        });
        break;
    }
  };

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

  const long = useLongWork(tell);
  const [selected, select, clear] = useSelected(memory);
  // One that is gone from Home is not ticked any more, and is again when it comes back.
  const chosen = useMemo(
    () => [...model.rows.values()].filter(({ id }) => selected.has(id)),
    [model, selected],
  );
  const shown = useRef<ReadonlySet<string>>(new Set());
  const noteShown = useCallback((ids: ReadonlySet<string>): void => {
    shown.current = ids;
  }, []);
  /** Puts connections into a folder, or moves them out of `from`. It says how many of them are not to be seen. */
  const file = (connections: readonly HomeConnectionRow[], from?: HomeFolder): void => {
    begin({
      do: 'file',
      connections,
      from,
      unseen: connections.filter(({ id }) => !shown.current.has(id)).length,
    });
  };
  const takeOut = (folder: HomeFolder, some: readonly HomeConnectionRow[]): void => {
    if (folders !== undefined) {
      long.during(`Removing ${countWords(some)} from ${clip(folder.name, 40)}…`, async () =>
        folders.remove(folder, some),
      );
    }
  };
  const chosenIds = useMemo(() => new Set(chosen.map(({ id }) => id)), [chosen]);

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
        ? [...(connections?.folderItems?.(folder.key) ?? []), ...(folderItemsOf(folder) ?? [])]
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

  const isStarred = ({ id }: HomeConnectionRow): boolean =>
    model.favourites.rows.some((row) => row.id === id);
  /** Puts the star on connections or takes it off all of them. The details of some are kept by their app: they are left out, which is said. */
  const starring = (
    rows: readonly HomeConnectionRow[],
  ):
    | { readonly label: string; readonly why: string | undefined; readonly run: () => void }
    | undefined => {
    const cards = connections?.cards;
    if (cards === undefined || rows.some(({ plugin }) => cards.where(plugin) === undefined)) {
      return undefined;
    }

    const mine = rows.filter(({ plugin }) => cards.where(plugin) === 'here');
    const theirs = rows.filter(({ plugin }) => cards.where(plugin) === 'app');
    const apps = [...new Set(theirs.map(({ app }) => app))];
    const keepers = apps.join(' and ');
    const [keep, them] = apps.length > 1 ? ['keep their', 'them'] : ['keeps its', keepers];
    const on = mine.length === 0 || !mine.every(isStarred);
    return {
      label: on ? 'Add to favorites' : 'Remove from favorites',
      why: long.isBusy
        ? UNDER_WAY
        : mine.length === 0
          ? `${keepers} ${keep} own favorites. Open ${them} and mark them there.`
          : undefined,
      run: () => {
        long.during(
          `${on ? 'Adding' : 'Removing'} ${countWords(mine)} ${on ? 'to' : 'from'} favorites…`,
          async () =>
            cards
              .favourites(
                mine,
                on,
                theirs.length === 0
                  ? undefined
                  : `${String(theirs.length)} ${theirs.length === 1 ? 'is' : 'are'} left out: ${keepers} ${keep} own favorites.`,
              )
              .then((done) => {
                if (done && rows.length === 1) {
                  tell(
                    on
                      ? `Added ${rows[0].name} to favorites`
                      : `Removed ${rows[0].name} from favorites`,
                  );
                }
              }),
        );
      },
    };
  };

  /** What is done with the row: with it alone, or with all that are ticked where it is one of them. */
  const withTicked = (row: HomeConnectionRow): readonly HomeConnectionRow[] =>
    chosenIds.has(row.id) ? chosen : [row];
  /** What can be done with connections and the folders. `inside`: the folder that the menu was opened in. */
  const filingOf = (
    rows: readonly HomeConnectionRow[],
    inside: string | undefined,
  ): readonly MenuItem[] => {
    if (folders === undefined) {
      return [];
    }

    const add: MenuItem = {
      kind: 'action',
      id: 'add-to-folder',
      label: 'Add to folder…',
      onSelect: () => {
        file(rows);
      },
    };
    const folder = own.find(({ key }) => key === inside);
    if (folder === undefined) {
      return [add];
    }

    const there = rows.filter(({ id }) => folder.rows.some((row) => row.id === id));
    const some = there.length === rows.length ? '' : `${String(there.length)} `;
    return [
      add,
      {
        kind: 'action',
        id: 'move-to-folder',
        label: `Move ${some}to folder…`,
        onSelect: () => {
          file(there, folder);
        },
      },
      {
        kind: 'action',
        id: 'remove-from-folder',
        label: `Remove ${some}from ${clip(folder.name, 40)}`,
        disabled: long.isBusy ? UNDER_WAY : false,
        onSelect: () => {
          takeOut(folder, there);
        },
      },
    ];
  };

  const chosenItemsOf = (inside: string | undefined): readonly MenuItem[] => {
    const star = starring(chosen);
    return [
      {
        kind: 'group',
        id: 'chosen',
        label: chosenWords(chosen),
        items: [
          ...(star === undefined
            ? []
            : [
                {
                  kind: 'action' as const,
                  id: 'favourite',
                  label: star.label,
                  disabled: star.why ?? false,
                  onSelect: star.run,
                },
              ]),
          ...filingOf(chosen, inside),
        ],
      },
      { kind: 'separator', id: 'clear-separator' },
      { kind: 'action', id: 'clear', label: 'Clear selection', onSelect: clear },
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
    const star = starring([row]);
    const filing = filingOf([row], inside);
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
                label: star!.label,
                disabled: star!.why ?? false,
                onSelect: star!.run,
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
    return row === undefined
      ? headingItemsOf(id)
      : chosen.length > 1 && chosenIds.has(id)
        ? chosenItemsOf(folder)
        : itemsOf(row, folder);
  }, starting);
  const pageMenu = useMenu(() => pageItems, '');

  const chosenStar = chosen.length === 0 ? undefined : starring(chosen);
  const footerActions: readonly CollectionFooterAction[] = [
    {
      id: 'add-to-folder',
      label: 'Add to folder…',
      onSelect: () => {
        file(chosen);
      },
    },
    ...(chosenStar === undefined
      ? []
      : [
          {
            id: 'favourite',
            label: chosenStar.label,
            disabledReason: chosenStar.why,
            onSelect: chosenStar.run,
          },
        ]),
  ];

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
      needs={nowNeeds}
      onNeed={solve}
      onDismiss={dismiss}
      endOf={ended}
      underWay={long.said}
      onReadAgain={organization?.retry}
      reading={state.reading
        ?.map((id) => entries.find((entry) => entry.id === id)?.name ?? id)
        .join(', ')}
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
      selection={
        folders === undefined
          ? undefined
          : {
              selected: chosenIds,
              onSelect: select,
              onClear: clear,
              onShown: noteShown,
              actions: footerActions,
              onTakeOut: (row, inside) => {
                const folder = own.find(({ key }) => key === inside);
                const some = withTicked(row).filter(({ id }) =>
                  folder?.rows.some((one) => one.id === id),
                );
                if (folder !== undefined && some.length > 0) {
                  takeOut(folder, some);
                }
              },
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
  runs,
  onRetry,
  openSettings,
  tabs,
  tabId,
}: HostPageProps) {
  const memory = usePageMemory(tabs, tabId);
  return (
    <HomeContent
      plugins={plugins}
      connections={connections}
      onOpenPlugin={openPlugin}
      onAddPlugin={addPlugin}
      onBrowsePlugins={browsePlugins}
      memory={memory}
      problems={problems}
      runs={runs}
      onRetry={onRetry}
      openSettings={openSettings}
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
