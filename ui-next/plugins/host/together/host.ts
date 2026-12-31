import { environmentOf } from '../organization/environments';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import type { ScopeDimensionV1, SidebarNodeV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { chordGlyphs, type MenuItem, type StatusRole } from '@omniviewdev/kit';
import { platformOf } from '../../../shell/core/chords';
import { addListener, tellAll } from '../../../listen';
import type { ColumnLayouts } from '../../../page/columnLayout';
import { layoutScope } from '../../../page/columnLayout';
import type { HostConnection } from '../../../shell/connections/types';
import type { HostConnections } from '../../../shell/connections/contracts';
import { activePageIn } from '../../../shell/core/context';
import type { PanelStore } from '../../../shell/core/panel';
import type { AreaKey, Route, TabRoute, TabsStore } from '../../../shell/core/tabs';
import { isPlainObject } from '../../../shell/core/tabs/json';
import type { Place, SeveralWay } from '../../../shell/frame/types';
import { enterPage } from '../../../shell/tabs/pageFocus';
import type { SaidHome } from '../../../shell/organization/types';
import { type PluginSource, entryOf } from '../../loader/pluginSource';
import type { ScopeSelectionStore } from '../scopes';
import { connectionOf } from '../context/contributions';
import { dimensionsOf } from './lane';
import { createLists, type TogetherApi, type TogetherLists } from './list';
import { recordsOf, togetherArea, togetherOf, togetherRoute } from './route';
import { MOST, type Sets, type Together } from './sets';
import { tickList } from './ticks';
import {
  connectionNames,
  counted,
  inFolder,
  inWholeFolder,
  membersOf,
  nounsOf,
  setName,
  type Nouns,
  markOf,
  restOf,
} from './words';

/** The parameter of the area of a set, for what is asked by an area. */
const idOfArea = (sets: Sets, area: AreaKey): string | undefined =>
  sets.getSnapshot().find(({ id }) => togetherArea(id) === area)?.id;

/** The key of the ticking list, of a Mac alone: with Control and Alt it types a letter on some keyboards. */
const CHORD = 'Mod+Alt+A';

/** What the header says of a connection of the list on screen. */
export type Gap = { readonly role: StatusRole; readonly word: string };

export type SetFace = {
  readonly members: readonly string[];
  readonly names: readonly string[];
  readonly name: string;
  /** The name with all of them, but where it is the name of their folder. */
  readonly full: string;
  readonly reaches: Nouns;
};

export type TogetherHost = {
  readonly api: TogetherApi;
  /** Opens a connection at its first page. */
  readonly open: (plugin: string, connection: string) => void;
  /** Says a line to the person. */
  readonly tell: (title: string) => void;
  readonly sets: Sets;
  readonly lists: TogetherLists;
  /** What the page of a set found of its connections, for the header. */
  readonly gaps: { readonly say: (id: string, gaps: ReadonlyMap<string, Gap>) => void };
  /** The member of `PlacesDeps`. */
  readonly places: {
    readonly placeOf: (area: AreaKey) => Omit<Place, 'id' | 'kept'> | undefined;
    readonly subscribe: (listener: () => void) => () => void;
    readonly getSnapshot: () => unknown;
    readonly way: SeveralWay;
    readonly folderItems: (folder: string) => readonly MenuItem[];
  };
  /** The item of a folder's menu that opens its connections in one list. Nothing for a folder with fewer than two of an app that can do it. */
  readonly folderItems: (folder: string) => readonly MenuItem[];
};

export function faceOfSet(
  set: Together,
  connections: readonly HostConnection[],
  home: SaidHome | undefined,
): SetFace {
  const members = membersOf(set, home);
  const names = connectionNames(set, members, connections, home);
  const name = setName(set, names, home);
  return {
    members,
    names,
    name,
    full: set.folder === undefined && names.length > 1 ? names.join(' + ') : name,
    reaches: nounsOf(connections, set.plugin),
  };
}

type Deps = {
  readonly api: TogetherApi;
  readonly sets: Sets;
  readonly tabs: TabsStore;
  readonly plugins: PluginSource;
  readonly connections: HostConnections;
  readonly selection: ScopeSelectionStore | undefined;
  readonly panel: PanelStore | undefined;
  readonly layouts: () => ColumnLayouts | undefined;
} & Pick<TogetherHost, 'open' | 'tell'>;

/** The columns that a person chose in the list of several connections, apart from those of a single one. */
export const severalScope = (resourceType: string | undefined, page: string): string =>
  `several:${layoutScope(resourceType, page)}`;

/** Whose the filters in a tab's memory are, as `ListPage` binds them. */
export const holderOf = (plugin: string, page: string, id: string): string =>
  JSON.stringify([plugin, page, 'together', id]);

/** What the page of a tab was left with, for another page of the same list: its search, its filters and its sort, and not where it was scrolled. */
export function memoryFor(state: unknown, holder: string): unknown {
  if (!isPlainObject(state)) {
    return null;
  }

  const { scroll: _scroll, askedFilter: _asked, ...kept } = state;
  return isPlainObject(kept.listFilters)
    ? { ...kept, listFilters: { ...kept.listFilters, contextKey: holder } }
    : kept;
}

/** The lists over several connections of the window: which there are, how they are opened and changed. A press on a button that says so is the one thing here that starts a connection. */
export function createTogether({
  api,
  sets,
  tabs,
  plugins,
  connections,
  selection,
  panel,
  layouts,
  open,
  tell,
}: Deps): TogetherHost {
  const { store, organization } = connections;
  const homeNow = () => organization?.getSnapshot().home;
  const rows = () => store.getSnapshot().connections;
  const gaps = new Map<string, ReadonlyMap<string, Gap>>();
  const gapListeners = new Set<() => void>();
  let revision = 0;
  const askers = new Set<() => void>();
  sets.uses(() => {
    const state = tabs.getSnapshot();
    return new Set(
      state.order.flatMap((id) => {
        const tab = state.tabs[id];
        return tab === undefined ? [] : (togetherOf(tab.location.route) ?? []);
      }),
    );
  });

  const ready = (plugin: string) => {
    const entry = entryOf(plugins, plugin);
    return entry?.phase === 'ready' ? entry : undefined;
  };

  /** The page on screen, where its list can be drawn over several connections. */
  const here = ():
    | {
        readonly tab: string;
        readonly route: Route;
        readonly set?: Together;
        readonly key?: string;
      }
    | undefined => {
    const page = activePageIn(tabs);
    const route: TabRoute | undefined = page?.location.route;
    if (page === undefined || route === undefined || route.kind !== undefined) {
      return undefined;
    }

    const pages = ready(route.plugin)?.contribution.pages;
    if (recordsOf(route.plugin, pages?.[route.contribution]) === undefined) {
      return undefined;
    }

    const set = sets.get(togetherOf(route));
    const key = connectionOf(route);
    return set === undefined && key === undefined
      ? undefined
      : {
          tab: page.tabId,
          route,
          ...(set === undefined ? {} : { set }),
          ...(key === undefined ? {} : { key }),
        };
  };

  /** Starts those that are not connected: the person pressed a button that said so. */
  const start = (plugin: string, keys: readonly string[]): void => {
    for (const row of rows()) {
      if (
        row.plugin === plugin &&
        keys.includes(row.key) &&
        row.state !== 'connected' &&
        row.state !== 'connecting' &&
        row.busy === undefined
      ) {
        void store.connect(plugin, row.key);
      }
    }
  };

  const copyLayout = (plugin: string, page: string): void => {
    const own = layouts()?.of(plugin);
    const type = ready(plugin)?.contribution.pages[page];
    const resource = type?.kind === 'filter-list' ? type.resourceType : undefined;
    const to = severalScope(resource, page);
    const from = own?.snapshot(layoutScope(resource, page));
    if (
      own !== undefined &&
      from?.layout !== undefined &&
      own.snapshot(to).layout === undefined &&
      own.snapshot(to).writable
    ) {
      // Only of the columns that the list has, and no buttons: its rows have none.
      const known = new Set(
        type?.kind === 'filter-list' ? (recordsOf(plugin, type)?.columns ?? []) : [],
      );
      const { order, hidden, widths } = from.layout;
      own.writer(to)({
        order: order?.filter((id) => known.has(id)),
        hidden: hidden?.filter((id) => known.has(id)),
        widths:
          widths && Object.fromEntries(Object.entries(widths).filter(([id]) => known.has(id))),
      });
    }
  };

  const show = (id: string, plugin: string, page: string, state: unknown): void => {
    const area = togetherArea(id);
    const { recent, order } = tabs.getSnapshot();
    const open = [...recent, ...order].find((tab) => tabs.areaOf(tab) === area);
    if (open !== undefined && state === undefined) {
      tabs.activate(open);
    } else {
      const opened = tabs.open(
        { route: togetherRoute(plugin, page, id) },
        { how: 'new', source: 'places' },
      );
      if (opened.status === 'done' && state !== undefined) {
        tabs.setPageState(opened.id, memoryFor(state, holderOf(plugin, page, id)));
      }
    }

    // Once React has drawn the page the tab shows.
    queueMicrotask(() => {
      enterPage(panel);
    });
  };

  const isOpen = (id: string): boolean => {
    const { order } = tabs.getSnapshot();
    return order.some((tab) => tabs.areaOf(tab) === togetherArea(id));
  };

  const apply = (keys: readonly string[]): void => {
    const at = here();
    if (at === undefined || keys.length < 2 || keys.length > MOST) {
      return;
    }

    const { plugin, contribution: page } = at.route;
    start(plugin, keys);
    const same = sets.find({ plugin, connections: keys }, isOpen);
    if (at.set !== undefined && at.set.folder === undefined) {
      if (same === undefined || same === at.set) {
        sets.change(at.set.id, { connections: keys });
        queueMicrotask(() => {
          enterPage(panel);
        });
        return;
      }
    }

    const state = tabs.getSnapshot().tabs[at.tab]?.pageState ?? null;
    if (same !== undefined) {
      show(same.id, plugin, page, undefined);
      return;
    }

    const dimensions: readonly ScopeDimensionV1[] = ready(plugin)?.contribution.scopes ?? [];
    const chosen = at.key === undefined ? [] : (selection?.get(plugin, at.key, dimensions) ?? []);
    const id = sets.make({
      plugin,
      connections: keys,
      from: at.set === undefined ? at.route : at.set.from,
      scope:
        at.set?.scope ??
        Object.fromEntries(
          chosen.flatMap((one) => (one.match === 'oneOf' ? [[one.dimension, one.values]] : [])),
        ),
    });
    copyLayout(plugin, page);
    show(id, plugin, page, state);
  };

  /** The page that a folder's connections open at: the first list of the app's sidebar that can be drawn over several and is narrowed by what the app narrows its lists by; the first at all where none is. */
  const firstPage = (plugin: string): string | undefined => {
    const contribution = ready(plugin)?.contribution;
    const pagesOf = (nodes: readonly SidebarNodeV1[]): readonly string[] =>
      nodes.flatMap((node) =>
        node.children === undefined ? [node.page ?? node.id] : pagesOf(node.children),
      );
    const lists = pagesOf(contribution?.sidebar.nodes ?? []).flatMap((page) => {
      const records = recordsOf(plugin, contribution?.pages[page]);
      return records === undefined ? [] : [{ page, records }];
    });
    return (
      lists.find(({ records }) => dimensionsOf(contribution?.scopes, records).length > 0) ??
      lists[0]
    )?.page;
  };

  const folderItems = (key: string): readonly MenuItem[] => {
    const home = homeNow();
    const folder = home?.folders.find((one) => one.key === key);
    if (home === undefined || folder === undefined) {
      return [];
    }

    const apps = [...new Set(inWholeFolder(home, key)?.map(({ plugin }) => plugin))];
    return apps.flatMap((plugin): readonly MenuItem[] => {
      const page = firstPage(plugin);
      const members = inFolder(home, key, plugin) ?? [];
      if (page === undefined || members.length < 2) {
        return [];
      }

      const { one, other } = nounsOf(rows(), plugin);
      const keys = members.map((member) => member.key);
      const down = rows().filter(
        (row) =>
          row.plugin === plugin &&
          keys.includes(row.key) &&
          row.state !== 'connected' &&
          row.state !== 'connecting' &&
          row.busy === undefined,
      );
      const all = counted(members.length, { one, other });
      return [
        {
          kind: 'action',
          id: `together:${plugin}`,
          label: `Open ${all} together`,
          disabled:
            members.length > MOST
              ? `A list takes up to ${String(MOST)} ${other}. ${folder.name} has ${String(members.length)}.`
              : false,
          // The words of the item say nothing of connecting, so it connects none.
          tip:
            down.length === 0
              ? undefined
              : `${counted(down.length, { one, other })} ${down.length === 1 ? 'is' : 'are'} not connected`,
          onSelect: () => {
            const kept = { key: folder.key, name: folder.name };
            const same = sets.find({ plugin, connections: [], folder: kept }, isOpen);
            const id = same?.id ?? sets.make({ plugin, connections: keys, folder: kept });
            copyLayout(plugin, page);
            show(id, plugin, page, undefined);
          },
        },
      ];
    });
  };

  const ask = (): void => {
    tellAll(askers);
  };

  return {
    api,
    open,
    tell,
    sets,
    lists: createLists(tabs),
    gaps: {
      say: (id, next) => {
        const was = gaps.get(id);
        if (JSON.stringify([...(was ?? [])]) !== JSON.stringify([...next])) {
          gaps.set(id, next);
          revision += 1;
          tellAll(gapListeners);
        }
      },
    },
    places: {
      getSnapshot: () => `${String(revision)} ${JSON.stringify(sets.getSnapshot())}`,
      subscribe: (listener) => {
        const stops = [addListener(gapListeners, listener), sets.subscribe(listener)];
        return () => {
          for (const stop of stops) {
            stop();
          }
        };
      },
      placeOf: (area) => {
        const set = sets.get(idOfArea(sets, area));
        if (set === undefined) {
          return undefined;
        }

        const home = homeNow();
        const { members, names, name, full } = faceOfSet(set, rows(), home);
        const said = gaps.get(set.id);
        const marked = markOf(
          members.map((key) => {
            const row = home?.rows.find((one) => one.plugin === set.plugin && one.key === key);
            return row && environmentOf(row);
          }),
        );
        const rest = restOf(names);
        const bad = members.findIndex((key) =>
          ['error', 'attention'].includes(said?.get(key)?.role ?? ''),
        );
        return {
          name,
          full: set.folder === undefined ? full : undefined,
          app: entryOf(plugins, set.plugin)?.name ?? set.plugin,
          several: {
            count: members.length,
            tiles: members
              .slice(0, 2)
              .map((key, at) => ({
                identity: connectionIdentity({ plugin: set.plugin, key, name: names[at] }),
                mark: said?.get(key),
              })),
            rest: set.folder === undefined && name.endsWith(rest) ? rest : undefined,
            marked,
          },
          mark:
            bad < 0
              ? undefined
              : {
                  kind: said?.get(members[bad])?.role === 'error' ? 'failed' : 'signIn',
                  word: `${names[bad]}: ${said?.get(members[bad])?.word ?? ''}`,
                },
        };
      },
      way: {
        label: () => {
          const at = here();
          if (at === undefined) {
            return undefined;
          }

          const { one, other } = nounsOf(rows(), at.route.plugin);
          return at.set !== undefined
            ? `Change the ${other} in this list…`
            : rows().filter((row) => row.plugin === at.route.plugin).length < 2
              ? undefined
              : `Show several ${one}s…`;
        },
        list: () => {
          const at = here();
          if (at === undefined) {
            return undefined;
          }

          const { plugin } = at.route;
          const list = tickList({
            plugin,
            home: homeNow(),
            connections: rows(),
            ticked:
              at.set === undefined
                ? at.key === undefined
                  ? []
                  : [at.key]
                : membersOf(at.set, homeNow()),
            reaches: nounsOf(rows(), plugin),
          });
          return { ...list, apply };
        },
        shortcut: () => (platformOf(navigator) === 'mac' ? chordGlyphs(CHORD, 'mac') : undefined),
        open: ask,
        asked: (listener) => addListener(askers, listener),
      },
      folderItems,
    },
    folderItems,
  };
}
