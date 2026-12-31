import { addListener, tellAll } from '../../../listen';
import {
  connectionArea,
  type AreaKey,
  type TabId,
  type TabRoute,
  type TabsStore,
} from '../../../shell/core/tabs';
import { worseMark } from '../../../shell/frame/marks';
import type {
  Place,
  PlaceMark,
  PlacesSource,
  SeveralWay,
  ShellPlaces,
} from '../../../shell/frame/types';
import { fallbackGlyphOf, railOf } from '../../../shell/pluginRail';
import type { PanelStore } from '../../../shell/core/panel';
import { TERMINAL_TOOL_ID } from '../../../shell/panel/terminal/tool';
import type {
  EnvironmentSource,
  Folders,
  OrganizationStore,
} from '../../../shell/organization/contracts';
import type { ConnectionsRead } from '../../../shell/connections/types';
import type { MenuItem } from '@omniviewdev/kit';
import type { PluginSource } from '../../loader/pluginSource';
import { HOST_PLUGIN } from '../../../shell/hostPages';
import { appArea, areaConnectionOf, HOME_AREA } from '../context/contributions';
import { newTabPlace } from '../pages/newTabRoute';
import { connectionMark, SHELL, UNSAVED } from './marks';
import { switcherOf } from './switcher';
import type { PlaceOfMenu } from './menu';
import { placesOf, type AppFace, type OpenPlace } from './model';

export type PlacesDeps = {
  readonly tabs: TabsStore;
  readonly plugins: PluginSource;
  readonly connections: ConnectionsRead | undefined;
  readonly organization: Pick<OrganizationStore, 'getSnapshot' | 'subscribe'> | undefined;
  /** Says whether the connection on screen is production. */
  readonly environments?: EnvironmentSource | undefined;
  /** The sessions of the bottom panel: which place has a terminal. */
  readonly panel: Pick<PanelStore, 'getSnapshot' | 'subscribe'>;
  /** Opens a connection that has no tab, as Home does. */
  readonly open: (plugin: string, key: string, apart: boolean) => void;
  readonly home: () => void;
  readonly folders?: Pick<Folders, 'put'> | undefined;
  readonly itemsOf: (place: PlaceOfMenu) => readonly MenuItem[];
  /** The lists over several connections. Absent: the window has none. */
  readonly several?:
    | {
        /** What is drawn of the one of an area, `undefined` for any other area. */
        readonly placeOf: (area: AreaKey) => Omit<Place, 'id' | 'kept'> | undefined;
        readonly subscribe: (listener: () => void) => () => void;
        readonly getSnapshot: () => unknown;
        readonly way: SeveralWay;
        readonly folderItems: PlacesSource['folderItems'];
      }
    | undefined;
};

const NONE: ShellPlaces = { units: [] };

/** The app a tab stands in: the page of an empty one is the window's own, and says whose place it is in. */
const ownerOf = (route: TabRoute | undefined): string =>
  newTabPlace(route)?.plugin ?? route?.plugin ?? HOST_PLUGIN;

/** The window's places, for the row at its top: it follows the tabs, the connections and what the host says of them, and holds nothing of its own but the last answer. */
export function createPlaces(deps: PlacesDeps): PlacesSource {
  const {
    tabs,
    plugins,
    connections,
    organization,
    environments,
    panel,
    open,
    home,
    folders,
    itemsOf,
    several,
  } = deps;
  const listeners = new Set<() => void>();
  let said = NONE;
  let keys = new Map<AreaKey, { readonly plugin: string; readonly key: string }>();
  // Every plugin has answered once: what is still to come of the order is waited for no longer.
  let settled = false;
  let read: readonly unknown[] = [];

  const of = (id: TabId): AreaKey => {
    const plugin = ownerOf(tabs.getSnapshot().tabs[id]?.location.route);
    return tabs.areaOf(id) ?? (plugin === HOST_PLUGIN ? HOME_AREA : appArea(plugin));
  };

  const here = (): AreaKey => {
    const { active, left } = tabs.getSnapshot();
    if (active !== null) {
      return of(active);
    }

    // The last tab of a connection was closed: the window is there still.
    const connection = left && areaConnectionOf(plugins.getSnapshot(), left);
    return connection === undefined ? HOME_AREA : connectionArea(connection.plugin, connection.key);
  };

  const app = (plugin: string): AppFace => {
    const entries = plugins.getSnapshot();
    const face = railOf(entries).find((one) => one.id === plugin);
    if (face !== undefined) {
      const { label, icon, image, brand } = face;
      return { name: label, icon, image, brand };
    }

    const entry = entries.find((one) => one.id === plugin);
    if (entry !== undefined) {
      return { name: entry.name, icon: fallbackGlyphOf(entry), brand: entry.brand };
    }

    // The window opens before it has read its plugins: what a saved tab says of its own is the name that stays.
    const saved = Object.values(tabs.getSnapshot().tabs).find(
      ({ location, face }) => face.pluginName !== '' && ownerOf(location.route) === plugin,
    );
    return { name: saved?.face.pluginName ?? plugin, icon: 'package' };
  };

  const openPlaces = (): readonly OpenPlace[] => {
    const state = tabs.getSnapshot();
    const found = new Map<AreaKey, OpenPlace>();
    for (const id of state.order) {
      const area = of(id);
      const tab = state.tabs[id];
      if (area === HOME_AREA || found.has(area)) {
        continue;
      }

      const { route } = tab.location;
      const said = tab.face.context?.connection?.name;
      // No letters: nobody has named it, which is no word of it until the host has said which there are.
      const name = said === '' && connections?.getSnapshot().loaded === true ? undefined : said;
      const one = [areaConnectionOf(plugins.getSnapshot(), route), keys.get(area)].find(
        (known) => known !== undefined && connectionArea(known.plugin, known.key) === area,
      );
      found.set(area, { area, plugin: ownerOf(route), name, ...one });
    }

    return [...found.values()];
  };

  const marksOf = (
    listed: ReturnType<ConnectionsRead['getSnapshot']>['connections'],
  ): ReadonlyMap<AreaKey, PlaceMark> => {
    const marks = new Map<AreaKey, PlaceMark>();
    const mark = (area: AreaKey, one: PlaceMark | undefined): void => {
      const worse = worseMark(marks.get(area), one);
      if (worse !== undefined) {
        marks.set(area, worse);
      }
    };

    for (const connection of listed) {
      mark(connectionArea(connection.plugin, connection.key), connectionMark(connection));
    }

    const state = tabs.getSnapshot();
    for (const id of state.order) {
      if (state.tabs[id].flags.unsaved) {
        mark(of(id), UNSAVED);
      }
    }

    for (const { tool, state: now, context } of Object.values(panel.getSnapshot().sessions)) {
      if (
        tool === TERMINAL_TOOL_ID &&
        now === 'running' &&
        context?.plugin !== undefined &&
        context.connection !== undefined
      ) {
        mark(connectionArea(context.plugin.id, context.connection.id), SHELL);
      }
    }

    return marks;
  };

  /** The connection that was chosen last and where, and whether its start has begun. */
  let asked: { readonly to: AreaKey; readonly from: AreaKey; readonly began?: boolean } | undefined;

  const make = (): ShellPlaces => {
    const state = organization?.getSnapshot();
    const entries = plugins.getSnapshot();
    settled ||= entries.length > 0 && entries.every(({ phase }) => phase !== 'loading');
    const listed = connections?.getSnapshot().connections ?? [];
    keys = new Map(
      [...(state?.home?.rows ?? []), ...listed].map(({ plugin, key }) => [
        connectionArea(plugin, key),
        { plugin, key },
      ]),
    );
    const marks = marksOf(listed);
    const sets = new Map<AreaKey, Place>();
    for (const area of [...tabs.getSnapshot().order.map(of), here()]) {
      const place = sets.has(area) ? undefined : several?.placeOf(area);
      if (place !== undefined) {
        // It gives way last: it is the way back.
        sets.set(area, { ...place, id: area, kept: true });
      }
    }

    const next = placesOf({
      home: state?.home,
      connections: listed,
      open: openPlaces().filter(({ area }) => !sets.has(area)),
      several: [...sets.values()],
      here: here(),
      app,
      markOf: (area) => marks.get(area),
    });
    const runs = listed.find(
      ({ plugin, key, busy }) => busy === 'connecting' && connectionArea(plugin, key) === asked?.to,
    );
    if (runs !== undefined && asked !== undefined) {
      asked = { ...asked, began: true };
    } else if (asked?.began === true) {
      // Its end is the end of the wait: a later start of the same one is not this choice.
      asked = undefined;
    }

    const answer =
      runs === undefined || asked?.from !== here() ? next : { ...next, starting: runs.name };
    // The order is on its way: what stood here before it came would move when it does. The place on screen is named by the row below meanwhile.
    return state?.phase === 'asked' && !settled ? { ...answer, units: NONE.units } : answer;
  };

  // The environment of the connection on screen alone is followed.
  let marked: { readonly id: AreaKey; readonly stop: () => void } | undefined;
  const follow = (id: AreaKey | undefined): void => {
    if (marked?.id === id) {
      return;
    }

    marked?.stop();
    const target = id === undefined ? undefined : keys.get(id);
    marked =
      id === undefined || target === undefined || environments === undefined
        ? undefined
        : {
            id,
            stop: environments.follow(target.plugin, target.key, () => {
              read = [];
              update();
            }),
          };
  };
  const withEnvironment = (next: ShellPlaces): ShellPlaces => {
    const target = next.chosen && keys.get(next.chosen.id);
    const environment = target && environments?.of(target.plugin, target.key);
    return next.chosen === undefined || environment === undefined
      ? next
      : { ...next, chosen: { ...next.chosen, environment } };
  };

  let told: AreaKey | undefined;
  const update = (): void => {
    const { tabs: all, order, active, left } = tabs.getSnapshot();
    const inputs = [
      all,
      order,
      active,
      left,
      organization?.getSnapshot(),
      connections?.getSnapshot(),
      plugins.getSnapshot(),
      panel.getSnapshot().sessions,
      several?.getSnapshot(),
    ];
    if (inputs.every((one, at) => one === read[at]) && read.length > 0) {
      return;
    }

    read = inputs;
    const made = make();
    if (stops.length > 0) {
      follow(made.chosen?.id);
    }

    const next = withEnvironment(made);
    const at = here();
    const moved = at !== told;
    told = at;
    const changed = JSON.stringify(next) !== JSON.stringify(said);
    if (changed) {
      said = next;
    }

    // Two places can look the same in the row (`here`).
    if (changed || moved) {
      tellAll(listeners);
    }
  };

  let stops: ReadonlyArray<() => void> = [];
  const placeOf = (id: AreaKey): Place | undefined =>
    said.units.flatMap(({ places }) => places).find((place) => place.id === id);

  return {
    getSnapshot: () => {
      if (listeners.size === 0) {
        update();
      }

      return said;
    },
    subscribe: (listener) => {
      const stop = addListener(listeners, listener);
      if (stops.length === 0) {
        stops = [tabs, plugins, connections, organization, panel, several].flatMap((one) =>
          one === undefined ? [] : [one.subscribe(update)],
        );
        update();
      }

      return () => {
        stop();
        if (listeners.size === 0) {
          for (const end of stops) {
            end();
          }

          stops = [];
          follow(undefined);
        }
      };
    },
    of,
    here,
    choose: (id, apart = false) => {
      const { recent, order } = tabs.getSnapshot();
      const last = recent.find((tab) => of(tab) === id) ?? order.find((tab) => of(tab) === id);
      if (last !== undefined && !apart) {
        tabs.activate(last);
        return;
      }

      const target = keys.get(id);
      if (target !== undefined) {
        asked = { to: id, from: here() };
        read = [];
        update();
        open(target.plugin, target.key, apart);
      }
    },
    move:
      folders &&
      ((id, { folder, beside }) => {
        const named = organization?.getSnapshot().home?.folders ?? [];
        const one = keys.get(id);
        const to = named.find(({ key }) => key === folder);
        const from = said.units.find(({ places }) => places.some((place) => place.id === id));
        const next = beside && keys.get(beside.place);
        if (one !== undefined && to !== undefined) {
          void folders.put({ ...one, name: placeOf(id)?.name ?? one.key }, to, {
            from: named.find(({ key }) => key === from?.folder?.key),
            beside: beside && next && { connection: next, side: beside.side },
          });
        }
      }),
    switcher: () => {
      const { recent, order } = tabs.getSnapshot();
      const now = here();
      return switcherOf({
        home: organization?.getSnapshot().home,
        connections: connections?.getSnapshot().connections ?? [],
        here: now,
        before: recent.map(of).find((area) => area !== now && keys.has(area)),
        open: new Set(order.map(of)),
        appName: (plugin) => app(plugin).name,
      });
    },
    several: several?.way,
    folderItems: several?.folderItems,
    home,
    itemsOf: (id) =>
      itemsOf({
        connection: keys.get(id),
        kept: placeOf(id)?.kept ?? said.chosen?.kept ?? false,
        tabs: tabs.getSnapshot().order.filter((tab) => of(tab) === id),
      }),
  };
}
