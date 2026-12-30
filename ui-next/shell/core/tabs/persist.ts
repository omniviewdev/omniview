import { areaOfTab, withinArea } from './area';
import { isPlainObject } from './json';
import { clip, savedFace, keepSaid, keyOf } from './face';
import { normaliseKeepAlive } from './keepAlive';
import { guardContributions, logError, type ErrorHook, type Plugins } from './plugins';
import { repairHistory, windowHistory } from './resolve';
import { normaliseTabRoute, sameRoute } from './route';
import { changeTab, makeTab } from './state';
import {
  LIMITS,
  STATE_VERSION,
  type Contributions,
  type KeepAlive,
  type PersistedTab,
  type PersistedTabs,
  type Tab,
  type TabId,
  type TabRoute,
  type TabsState,
  type ViewWords,
} from './types';
import { errorMessage } from '../values';

// The saved session (ch16 S32, S150). The document carries its version, `migrate` brings an older one up to the current, and what is read back is repaired rather than
// discarded: a damaged tab is dropped alone and the rest of the session is kept. The old app has 36 stores that were never versioned; this is not the 37th.

/** One step of a migration: a document of version N to a document of version N + 1. Pure, and it must say its new version. */
export type Migration = (value: Record<string, unknown>) => Record<string, unknown>;

/** The steps from older versions of the tab document, keyed by the version they start from. Version 2 is what 0.37 writes, the first release that has one. Version 3 adds the order of use: a document of version 2 knows only which tab was on screen, and the strip's order is no guess at the rest. */
export const MIGRATIONS: Readonly<Record<number, Migration>> = Object.freeze({
  2: (value: Record<string, unknown>) => ({ ...value, version: 3, recent: [value.active] }),
});

export type MigrateOptions = {
  readonly current?: number | undefined;
  readonly steps?: Readonly<Record<number, Migration>> | undefined;
};

export type MigrateResult =
  | { readonly ok: true; readonly version: number; readonly value: Record<string, unknown> }
  | {
      readonly ok: false;
      readonly reason: 'missing' | 'unreadable' | 'foreign-version';
      readonly detail: string;
    };

/**
 * A saved document at the current version, or why it cannot be. Nothing saved is `missing`; text that is not a versioned document is `unreadable`; a version newer than this
 * build, or older with no way up, is `foreign-version`: it is never half used.
 */
export function migrate(raw: unknown, options: MigrateOptions = {}): MigrateResult {
  const current = options.current ?? STATE_VERSION;
  const steps = options.steps ?? MIGRATIONS;
  if (raw === undefined || raw === null) {
    return { ok: false, reason: 'missing', detail: 'nothing was saved' };
  }

  if (!isPlainObject(raw) || typeof raw.version !== 'number' || !Number.isInteger(raw.version)) {
    return {
      ok: false,
      reason: 'unreadable',
      detail: 'the saved value is not a document with a whole-number version',
    };
  }

  let value: Record<string, unknown> = raw;
  let version = raw.version;
  if (version > current) {
    return {
      ok: false,
      reason: 'foreign-version',
      detail: `saved by a newer version (${version}); this one reads up to ${current}`,
    };
  }

  while (version < current) {
    const step: Migration | undefined = steps[version];
    if (!step) {
      return {
        ok: false,
        reason: 'foreign-version',
        detail: `no migration from version ${version}`,
      };
    }

    try {
      value = step(value);
    } catch (error) {
      return {
        ok: false,
        reason: 'unreadable',
        detail: `the migration from version ${version} failed: ${errorMessage(error)}`,
      };
    }

    if (!isPlainObject(value) || value.version !== version + 1) {
      return {
        ok: false,
        reason: 'unreadable',
        detail: `the migration from version ${version} did not produce version ${version + 1}`,
      };
    }

    version += 1;
  }

  return { ok: true, version, value };
}

const paramsOf = (route: TabRoute): Readonly<Record<string, string>> | undefined =>
  route.kind === 'extension-view' ? route.params : undefined;

/** A location as it is saved: a view's without its parameters (`PersistedTab.route`). */
function bare(route: TabRoute): TabRoute {
  if (route.kind !== 'extension-view' || route.params === undefined) {
    return route;
  }

  const { params: _beside, ...view } = route;
  return view;
}

/** A saved location with what was saved beside it, for `normaliseTabRoute` to read: only a view takes any. */
const beside = (route: unknown, params: unknown): unknown =>
  params !== undefined && params !== null && isPlainObject(route) && route.kind === 'extension-view'
    ? { ...route, params }
    : route;

/** A saved history with the parameters of its entries in them again. */
function historyBeside(history: unknown): unknown {
  if (
    !isPlainObject(history) ||
    !Array.isArray(history.entries) ||
    !Array.isArray(history.params)
  ) {
    return history;
  }

  const params: readonly unknown[] = history.params;
  return {
    index: history.index,
    entries: history.entries.map((route: unknown, at) => beside(route, params[at])),
  };
}

/** What the session saves: the order of use, the tab on screen, and the tabs in strip order, each with its route, flags and a window of its history. No page state, and nothing that means "now". */
export function serialise(state: TabsState, plugins?: Pick<Plugins, 'afterLast'>): PersistedTabs {
  const tabs: PersistedTab[] = [];
  for (const id of state.order) {
    const tab = state.tabs[id];
    if (tab) {
      const route = tab.location.route;
      const presentation =
        route.kind === 'extension-view'
          ? tab.said === undefined
            ? {}
            : { said: tab.said }
          : { key: tab.location.key, face: tab.face };
      const params = paramsOf(route);
      const { entries, index } = windowHistory(tab.history);
      const history = entries.some(paramsOf)
        ? {
            entries: entries.map(bare),
            index,
            params: entries.map((entry) => paramsOf(entry) ?? null),
          }
        : { entries, index };
      // An empty tab is Home to a build that knows none.
      const home =
        tab.face.empty === true && route.kind === undefined
          ? plugins?.afterLast({ ...route, params: {} })
          : undefined;
      if (home && route.kind === undefined) {
        tabs.push({
          id,
          route: home,
          empty: route,
          pinned: tab.flags.pinned,
          history: { entries: [home], index: 0 },
        });
        continue;
      }

      tabs.push({
        id,
        route: bare(route),
        ...(params === undefined ? {} : { params }),
        ...presentation,
        pinned: tab.flags.pinned,
        ...(tab.beside === 'pins' ? { beside: 'pins' as const } : {}),
        history,
      });
    }
  }

  return {
    version: STATE_VERSION,
    active: state.active,
    recent: state.recent,
    ...(state.left === undefined ? {} : { left: bare(state.left) }),
    tabs,
  };
}

export type RestoreOptions = {
  readonly contributions: Contributions;
  readonly keepAlive?: Partial<KeepAlive> | undefined;
  readonly onError?: ErrorHook | undefined;
};

export type RestoreResult =
  | {
      readonly ok: true;
      readonly state: TabsState;
      /** Something was dropped or fixed. */ readonly repaired: boolean;
      readonly problems: readonly string[];
    }
  | {
      readonly ok: false;
      readonly reason: 'missing' | 'unreadable' | 'foreign-version' | 'empty';
      readonly detail: string;
    };

const text = (value: unknown): string => (typeof value === 'string' ? value : '');

/**
 * Reads a saved session back into a state. A tab that cannot be read is dropped alone; the pinned zone is put first, one tab beside the pins of an area and one tab per singleton page is kept, and
 * the tab on screen is found again. A tab's face is described again by its plugin; when the plugin says nothing yet (it has not loaded) the face it was saved with is kept, so
 * the strip draws the tab as the user left it. Only the tab on screen is mounted: a restored tab has no page until it is shown (ch16 S32).
 */
export function restoreTabs(raw: unknown, options: RestoreOptions): RestoreResult {
  const migrated = migrate(raw);
  if (!migrated.ok) {
    return migrated;
  }

  const { tabs, recent } = migrated.value;
  if (!Array.isArray(tabs)) {
    return { ok: false, reason: 'unreadable', detail: 'the saved document has no list of tabs' };
  }

  const plugins = guardContributions(options.contributions, options.onError ?? logError);
  const problems: string[] = [];
  const read: Tab[] = [];
  const seen = new Set<TabId>();
  tabs.forEach((entry: unknown, index) => {
    const tab = readTab(entry, plugins, (why) => problems.push(`tab ${index} ${why}`));
    if (tab && seen.has(tab.id)) {
      problems.push(`tab ${index} has the id of another tab`);
    } else if (tab) {
      seen.add(tab.id);
      read.push(tab);
    }
  });

  const kept = settle(
    withoutSpareHomes(read, migrated.value, plugins, problems),
    plugins,
    problems,
  );
  const left = migrated.value.active === null ? leftOf(migrated.value.left, plugins) : undefined;
  if (kept.length === 0 && (left === undefined || tabs.length > 0)) {
    return { ok: false, reason: 'empty', detail: 'no saved tab could be read' };
  }

  const wanted = migrated.value.active;
  const selected = kept.find((tab) => tab.id === wanted);
  // A background-only window can be saved. When a selected tab is corrupt, never promote a background mount to issue demand on restore.
  const noSelection = wanted === null;
  const active =
    selected?.id ??
    (noSelection ? null : (kept.find((tab) => tab.location.route.kind === undefined)?.id ?? null));
  if (typeof wanted === 'string' && active !== wanted) {
    problems.push('the tab on screen is not one of the tabs');
  }

  const byId: Record<TabId, Tab> = {};
  for (const tab of kept) {
    byId[tab.id] = tab;
  }

  // The tab on screen leads, whatever a damaged document says, and what is not one of the tabs is left out.
  const used = new Set<TabId>([
    ...(active === null ? [] : [active]),
    ...(Array.isArray(recent) ? recent : []).filter(
      (id: unknown): id is TabId => typeof id === 'string' && Object.hasOwn(byId, id),
    ),
  ]);
  const state: TabsState = Object.freeze({
    version: STATE_VERSION,
    tabs: Object.freeze(byId),
    order: Object.freeze(kept.map((tab) => tab.id)),
    active,
    ...(left === undefined ? {} : { left }),
    activeVisit: 0,
    mounted: Object.freeze(active === null ? [] : [active]),
    recent: Object.freeze([...used]),
    closed: Object.freeze([]),
    keepAlive: normaliseKeepAlive(options.keepAlive),
    serial: 0,
    started: true,
  });
  return { ok: true, state, repaired: problems.length > 0, problems };
}

/** The place of a window that was saved with no page of a connection open; none for a damaged one. */
function leftOf(saved: unknown, plugins: Plugins): TabRoute | undefined {
  const asked = normaliseTabRoute(saved);
  const back = asked === undefined ? false : plugins.restore(asked);
  return back === false ? undefined : back;
}

/**
 * Without the Home tabs that nobody did anything with, all but one, where an older build saved the session: it knows no empty tab and keeps one as Home (`serialise`). Its tabs say whether they are a preview, which none
 * says today, so two Homes that a person has open in this build stay. The one on screen stays, else one that was used.
 */
function withoutSpareHomes(
  read: readonly Tab[],
  { tabs, active }: Record<string, unknown>,
  plugins: Plugins,
  problems: string[],
): readonly Tab[] {
  if (!(tabs as unknown[]).some((entry) => isPlainObject(entry) && 'preview' in entry)) {
    return read;
  }

  const homes = read.filter(({ location: { route } }) => {
    const home = plugins.afterLast(route);
    return home && sameRoute(home, route);
  });
  const used = (tab: Tab) => tab.flags.pinned || tab.history.entries.length > 1;
  const stays = homes.find((tab) => tab.id === active) ?? homes.find(used) ?? homes[0];
  return read.filter((tab) => {
    const spare = homes.includes(tab) && tab !== stays && !used(tab);
    if (spare) {
      problems.push('Home was open twice');
    }

    return !spare;
  });
}

/** The pinned zone first, one tab beside the pins of an area, one tab per singleton page: the rules a sound strip keeps, applied to what was read. */
function settle(read: readonly Tab[], plugins: Plugins, problems: string[]): Tab[] {
  const ordered = [
    ...read.filter((tab) => tab.flags.pinned),
    ...read.filter((tab) => !tab.flags.pinned),
  ];
  if (ordered.some((tab, i) => tab !== read[i])) {
    problems.push('the pinned tabs were not first');
  }

  const singletons = new Set<string>();
  const besides = new Set<string | undefined>();
  const kept: Tab[] = [];
  for (const tab of ordered) {
    if (tab.face.singleton) {
      if (singletons.has(tab.location.key)) {
        problems.push(`${tab.location.key} was open twice`);
        continue;
      }

      singletons.add(tab.location.key);
    }

    if (tab.beside !== undefined) {
      const area = areaOfTab(plugins, tab);
      if (tab.flags.pinned || besides.has(area)) {
        problems.push('there was more than one tab beside the pins');
        kept.push(changeTab(tab, { beside: undefined }));
        continue;
      }

      besides.add(area);
    }

    kept.push(tab);
  }

  return kept;
}

export function readTab(
  entry: unknown,
  plugins: Plugins,
  note: (why: string) => void,
): Tab | undefined {
  if (!isPlainObject(entry)) {
    note('is not an object');
    return undefined;
  }

  const id = text(entry.id);
  const empty = normaliseTabRoute(entry.empty);
  const saved = empty ?? normaliseTabRoute(beside(entry.route, entry.params));
  if (id === '' || !saved) {
    note('has no id or no valid route');
    return undefined;
  }

  const route = plugins.restore(saved);
  if (route === false) {
    note('was dropped by its plugin');
    return undefined;
  }

  const same = sameRoute(route, saved);
  // The face the tab was saved with, as the host lets it stand (and what the host learns from it) before the plugin is asked: the plugin's description then has what the window learned.
  const kept =
    same && route.kind === undefined
      ? plugins.restoreFace(savedFace(entry.face, route), route)
      : undefined;
  const words = route.kind === 'extension-view' && same ? savedWords(entry.said) : undefined;
  const looked = plugins.look(route, words);
  const face =
    kept === undefined ? looked.face : looked.described ? keepSaid(looked.face, kept) : kept;
  const key =
    looked.described || kept === undefined
      ? looked.key
      : text(entry.key) || keyOf(route, undefined, face);
  const history = withinArea(
    plugins,
    repairHistory(
      empty === undefined ? historyBeside(entry.history) : undefined,
      route,
      (other) => plugins.restore(other),
      LIMITS.persistedHistory,
    ),
  );
  if (isPlainObject(entry.history) && !sameHistory(entry.history, history)) {
    note('had a history that was repaired');
  }

  return makeTab({
    id,
    route,
    key,
    face,
    history,
    said: words,
    flags: { pinned: entry.pinned === true },
    ...(entry.beside === 'pins' ? { beside: 'pins' } : {}),
  });
}

/** What a view had said when its tab was saved: a text of a title's length, and nothing else of what was saved. What is drawn of it is made one clean line where it is drawn, as what a view says now is (`viewFace`). */
function savedWords(value: unknown): ViewWords | undefined {
  if (!isPlainObject(value) || typeof value.name !== 'string' || value.name === '') {
    return undefined;
  }

  return {
    name: clip(value.name, LIMITS.viewTitle),
    ...(typeof value.kind === 'string' && value.kind !== ''
      ? { kind: clip(value.kind, LIMITS.viewTitle) }
      : {}),
  };
}

/** True when the repaired history is the saved one: every entry kept, at the same place. */
const sameHistory = (
  saved: Record<string, unknown>,
  repaired: { readonly entries: readonly unknown[]; readonly index: number },
): boolean =>
  Array.isArray(saved.entries) &&
  saved.entries.length === repaired.entries.length &&
  saved.index === repaired.index;
