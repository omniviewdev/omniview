import { DATA_COLORS, isIconName, type DataColor, type StatusRole } from '@omniviewdev/kit';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { failureWords } from '../../loader/failure';
import { clip } from '../../../shell';
import { CODE, codeOf } from '../../../shell/core/title';
import { asOfWords } from './asOf';
import { nameText } from '../../../shell/connections/connectionName';
import type {
  HomeConnectionGroup,
  HomeConnectionRow,
  HomeEntry,
  HomeFolder,
  HomeShelf,
  HomeSorted,
} from './Home';
import { sameEnvironment } from '../../../shell/doubt';
import { environmentOf } from '../organization/environments';
import { canDisconnect, faceOf, loginActOf } from '../../../shell/connections/words';
import { type HostConnection } from '../../../shell/connections/types';
import { type ConnectionsState } from '../../../shell/connections/types';
import { labelled, labelOf, type Labelled } from '../../../shell/connections/labels';
import type {
  HomeBy,
  HomeLook,
  HomePlace,
  SaidAsk,
  SaidFolder,
  SaidHeading,
  SaidHome,
  SaidLast,
  SaidRow,
  SaidShelf,
  SaidUnread,
  SortedBy,
} from '../../../shell/organization/types';
import type { PluginEntry } from '../../loader/pluginStore';
import { compareRail, fallbackGlyphOf, railOf, type RailEntry } from '../../../shell/pluginRail';

// What Home draws (HM1, HM2), joined from two sources by a connection's plugin and key. The host says which blocks there are, what is in each and in what order, and how a connection is marked (`organization/types.ts`); the window's store of connections says
// how each one stands now and what it is called beside others of its name. Nothing is decided here: a connection that the host has not told of yet is drawn under its plugin, unmarked, so that no block of the host's is ever the reason that one
// cannot be opened.
//
// THE ROWS ARE KEPT. A row is plain data, and the page draws a row again only when it is another object (`Home.tsx`). `rowKeeper` hands back the row it made before for a connection of which nothing that is drawn changed.

/**
 * The identity of a connection on Home: its plugin and the plugin's key for it, as one text, made so that a plugin's id and a key that contain slashes, or each other, never run together. It is what a row is keyed by and what its
 * menu is opened for, so it names the record and not the element that draws it. Never drawn.
 */
export const homeIdOf = (plugin: string, key: string): string => JSON.stringify([plugin, key]);

type Keep = (row: HomeConnectionRow) => HomeConnectionRow;

/** Answers the row it was given before wherever the new one says the same. One for each page. */
export function rowKeeper(): Keep {
  const kept = new Map<string, HomeConnectionRow>();
  return (row) => {
    const before = kept.get(row.id);
    const names = Object.keys(row) as Array<keyof HomeConnectionRow>;
    if (
      before !== undefined &&
      Object.keys(before).length === names.length &&
      names.every((name) =>
        // An identity and an environment are made for each drawing: they are the same while what they say is.
        name === 'identity'
          ? before.identity.visual === row.identity.visual &&
            before.identity.name === row.identity.name
          : name === 'environment'
            ? sameEnvironment(before.environment, row.environment)
            : Object.is(before[name], row[name]),
      )
    ) {
      return before;
    }

    kept.set(row.id, row);
    return row;
  };
}

/** A plugin as its rows wear it. */
type Face = Pick<RailEntry, 'id' | 'label' | 'icon' | 'brand' | 'accent'> & {
  /** Why its connections cannot be opened now. Absent: they can. */
  readonly closed?: { readonly role: StatusRole; readonly word: string } | undefined;
};

const isDataColor = (name: string | undefined): name is DataColor =>
  DATA_COLORS.some((colour) => colour === name);

/** What a row says of a connection that cannot be opened, by where the host says that it stands. */
const PLACES: Readonly<
  Record<
    Exclude<HomePlace, 'listed'>,
    (app: string) => { readonly role: StatusRole; readonly word: string }
  >
> = {
  notListed: () => ({ role: 'info', word: 'Not listed now' }),
  starting: (app) => ({ role: 'progress', word: `${app} is starting` }),
  notStarted: (app) => ({ role: 'stopped', word: `${app} is not started` }),
  reading: () => ({ role: 'progress', word: 'Reading' }),
  unreadable: () => ({ role: 'error', word: 'Could not be read' }),
  turnedOff: (app) => ({ role: 'stopped', word: `${app} is turned off` }),
  appMissing: () => ({ role: 'info', word: 'App not installed' }),
};

/** What stands under a name, one after the other. */
const beside = (...said: ReadonlyArray<string | undefined>): string | undefined =>
  said.filter((one) => one !== undefined && one !== '').join(' · ') || undefined;

const DOUBTS = {
  replaced: 'set before this connection was replaced',
  unconfirmed: 'not confirmed since this connection changed',
} as const;

/** A connection of which nobody knows the name: the code that labels have tells it from another, and says nothing of its key. */
const unnamed = (key: string): string => `Unnamed connection (${codeOf(key).slice(0, CODE)})`;

const capital = (words: string | undefined): string | undefined =>
  words === undefined ? undefined : `${words.slice(0, 1).toUpperCase()}${words.slice(1)}`;

function rowOf(
  face: Face,
  key: string,
  live: HostConnection | undefined,
  said: SaidRow | undefined,
  now: Date,
  label: string | undefined,
  isFavourite: boolean,
): HomeConnectionRow {
  const doubt =
    said?.doubt === undefined || said.word === undefined
      ? undefined
      : `${said.word}: ${DOUBTS[said.doubt]}`;
  const environment = said && environmentOf(said);
  const lastName = nameText(said?.name) ?? unnamed(key);
  const own = {
    id: homeIdOf(face.id, key),
    plugin: face.id,
    key,
    app: face.label,
    // One that the window does not hold is asked for by its plugin and key, with the name it had.
    identity: connectionIdentity(live ?? { plugin: face.id, key, name: lastName }),
    ...(environment === undefined ? {} : { environment }),
    ...(isFavourite ? { favourite: true } : {}),
    ...(said?.opened === undefined ? {} : { opened: capital(asOfWords(said.opened, now)) }),
    ...(live?.sourceName === undefined ? {} : { source: live.sourceName }),
    ...(said?.tags === undefined ? {} : { tags: said.tags.join('\n') }),
    ...(said?.provider === undefined ? {} : { provider: said.provider }),
    ...(said?.account === undefined ? {} : { account: said.account }),
    ...(said?.region === undefined ? {} : { region: said.region }),
  };
  if (live === undefined) {
    const asOf = asOfWords(said?.asOf, now);
    const place = said?.place ?? 'reading';
    return {
      ...own,
      name: label ?? lastName,
      ...(label === undefined || label === lastName ? {} : { given: lastName }),
      detail: beside(asOf === undefined ? undefined : `As of ${asOf}`, doubt),
      ...PLACES[place === 'listed' ? 'reading' : place](face.label),
      closed: true,
      ...(place === 'notListed' || place === 'appMissing' ? { removable: true } : {}),
    };
  }

  return {
    ...own,
    name: labelOf(live),
    ...(live.label === undefined ? {} : { given: live.name }),
    detail: beside(live.detail, doubt),
    ...(face.closed ?? faceOf(live)),
    // Why the last start failed is no word of the one that waits for a login. What the row of a start of this window says is of that start: why it was not cancelled.
    reason:
      live.loggingIn === true && live.state !== 'connected' && live.busy !== 'connecting'
        ? undefined
        : live.reason,
    busy: live.state === 'connecting',
    ...(canDisconnect(live) ? { runs: true } : {}),
    signIn: live.busy === undefined && face.closed === undefined ? loginActOf(live) : undefined,
    ...(face.closed === undefined ? {} : { closed: true }),
  };
}

/** The faces of the window's plugins, in the order of the rail, those among them that are not ready yet. */
function facesOf(entries: readonly PluginEntry[]): readonly Face[] {
  const waiting = entries
    .filter((entry) => entry.phase !== 'ready')
    .map((entry): RailEntry & Face => ({
      id: entry.id,
      label: entry.name,
      icon: fallbackGlyphOf(entry),
      brand: entry.brand,
      order: undefined,
      place: entry.place,
      accent: undefined,
      closed:
        entry.phase === 'failed'
          ? { role: 'stopped', word: `${entry.name}: ${failureWords(entry.failure).label}` }
          : { role: 'progress', word: `${entry.name} is starting` },
    }));
  return [...railOf(entries), ...waiting].sort(compareRail);
}

/** What Home draws of the connections. */
export type HomeModel = {
  /** What needs an answer of the person. */
  readonly asks: readonly SaidAsk[];
  /** What the connections are grouped by. */
  readonly by: HomeBy;
  readonly favourites: HomeShelf;
  readonly folders: readonly HomeFolder[];
  /** The connections that are in no folder. */
  readonly loose: HomeShelf;
  /** The connections that the host has not told of: nobody knows whether they are marked. */
  readonly untold: ReadonlySet<string>;
  /** Every connection by its environment, its account and its region, and which of the three are offered. */
  readonly sorted: readonly HomeSorted[];
  readonly offers: readonly SortedBy[];
  /** The connections opened last, most recent first. */
  readonly recent: readonly HomeConnectionRow[];
  /** Every connection, a group for each plugin that has one. */
  readonly groups: readonly HomeConnectionGroup[];
  /** What could not be read of what a plugin keeps, a sentence each. */
  readonly notes: readonly string[];
  /** What the next undo takes back, in words. Absent: there is nothing. `of` is what it was made to. */
  readonly undo?:
    | { readonly revision: number; readonly label: string; readonly of?: string | undefined }
    | undefined;
  /** The host lists a connection that the window does not hold: the window missed a listing. */
  readonly missed: boolean;
  /** Every row, by its id, wherever the page draws it: what the menu of a row resolves its record against. */
  readonly rows: ReadonlyMap<string, HomeConnectionRow>;
};

/** The names of the headings, by which the host keeps which are closed (`backend/pkg/organization/look.go`). */
export const FAVOURITES = 'favorites';
export const LOOSE = 'loose';
export const folderHeading = (key: string): string => `folder:${key}`;
export const appHeading = (plugin: string): string => `app:${plugin}`;

/** So many connections need no heading. */
export const FEW = 6;

const NOTHING: SaidHome = {
  rows: [],
  asks: [],
  favourites: { rows: [] },
  folders: [],
  loose: { rows: [] },
  headings: [],
  offers: [],
  by: 'none',
  look: undefined,
  recents: { rows: [] },
  apps: [],
  unread: [],
};

/** What a heading is called that has no name of its own. */
const RESTS: Readonly<Record<NonNullable<SaidHeading['rest']>, (by: SortedBy) => string>> = {
  others: () => 'Other accounts',
  unset: () => 'Not set',
  unknown: () => 'Not known',
  none: (by) => `No ${by}`,
};

/** What a plugin keeps, as a note says it: one, several and all. */
const KEPT: Readonly<Record<SaidUnread['kind'], readonly [string, string]>> = {
  folders: ['saved folder', 'saved folders'],
  members: ['connection in its folders', 'connections in its folders'],
  cards: ["connection's tags and environment", "connections' tags and environments"],
  favourites: ['favorite', 'favorites'],
};

/** What is not known of the rule of a folder that a plugin keeps. */
const RULES: Readonly<Record<NonNullable<SaidFolder['rule']>, string>> = {
  unknown: 'Connections that its rule adds are not known now.',
  unreadable: "Its rule can't be read here, so it adds no connections.",
};

/** How much of a name an item of the menu says. */
const UNDO_NAME = 36;

type Verb = NonNullable<SaidLast['verb']>;
/** The change in words: one of a folder, by its name and what was put in or taken out, and one of connections alone. */
const DONE_TO_FOLDER: Partial<Record<Verb, (folder: string, some: string) => string>> = {
  added: (folder, some) => `Added ${some} to ${folder}`,
  removed: (folder, some) => `Removed ${some} from ${folder}`,
  refiled: (folder, some) => `Moved ${some} to ${folder}`,
  created: (folder) => `Created ${folder}`,
  renamed: (folder) => `Renamed ${folder}`,
  changed: (folder) => `Changed ${folder}`,
  moved: (folder) => `Moved ${folder}`,
  deleted: (folder) => `Deleted ${folder}`,
};
const DONE_TO_CONNECTIONS: Partial<Record<Verb, (some: string) => string>> = {
  details: (some) => `Changed details of ${some}`,
  favourite: (some) => `Added ${some} to favorites`,
  unfavourite: (some) => `Removed ${some} from favorites`,
};

/** What the next undo takes back. `calledHere` is what the window calls the connection, which tells it from another of its name. */
function undoOf(last: SaidLast, calledHere: string | undefined): NonNullable<HomeModel['undo']> {
  const { revision, verb, count = 0 } = last;
  const name = last.name === undefined ? undefined : clip(last.name, UNDO_NAME);
  const known = calledHere ?? nameText(last.called);
  const called = known === undefined ? undefined : clip(known, UNDO_NAME);
  // One connection of which nobody knows the name is not said.
  const some = called ?? (count > 1 ? `${String(count)} connections` : undefined);
  const said =
    verb === undefined
      ? undefined
      : name !== undefined
        ? DONE_TO_FOLDER[verb]?.(name, called ?? String(count))
        : some && DONE_TO_CONNECTIONS[verb]?.(some);
  return {
    revision,
    label: said === undefined ? 'Undo last change' : `Undo "${said}"`,
    of: name ?? called,
  };
}

/**
 * The blocks of the host with the rows of the window. `faces` that are not of a plugin the window lists are of one that it has not heard of yet, or that is not installed: the host says its name.
 * `current`: the host still tells of what changes. What it said last is otherwise no reason to close a connection that the window reads.
 */
export function homeModelOf(
  entries: readonly PluginEntry[],
  live: Pick<ConnectionsState, 'connections' | 'read' | 'failed' | 'gone'>,
  said: SaidHome = NOTHING,
  keep: Keep = (row) => row,
  now = new Date(),
  current = true,
): HomeModel {
  const faces = facesOf(entries);
  const face = new Map(faces.map((one) => [one.id, one]));
  const appNames = new Map(said.apps.map((app) => [app.plugin, app.name]));
  const faceIn = (plugin: string): Face =>
    face.get(plugin) ?? {
      id: plugin,
      label: appNames.get(plugin) ?? plugin,
      icon: 'package',
      accent: undefined,
    };
  const byId = new Map(
    live.connections.map((connection) => [homeIdOf(connection.plugin, connection.key), connection]),
  );

  const favourites = new Set(said.favourites.rows);
  const starred = new Set(
    said.rows.flatMap((row, at) => (favourites.has(at) ? [homeIdOf(row.plugin, row.key)] : [])),
  );
  const rows = new Map<string, HomeConnectionRow>();
  const add = (
    plugin: string,
    key: string,
    connection: HostConnection | undefined,
    row: SaidRow | undefined,
    label?: string,
  ): HomeConnectionRow => {
    const made = keep(
      rowOf(faceIn(plugin), key, connection, row, now, label, starred.has(homeIdOf(plugin, key))),
    );
    rows.set(made.id, made);
    return made;
  };

  // Where each of the host's rows stands: as the host says. One that is listed and that the window does not hold is still to be read by the window, or could not be.
  const placed = said.rows.map((row) => {
    const held =
      row.place === 'listed' || !current ? byId.get(homeIdOf(row.plugin, row.key)) : undefined;
    return {
      held,
      row:
        held === undefined && row.place === 'listed'
          ? { ...row, place: live.failed ? ('unreadable' as const) : ('reading' as const) }
          : row,
    };
  });
  // Those that the window does not hold are told apart from each other, and from those that it holds, as its own are.
  const absent = placed
    .filter(({ held }) => held === undefined)
    .map(({ row }): Labelled => ({
      plugin: row.plugin,
      key: row.key,
      name: nameText(row.name) ?? unnamed(row.key),
    }));
  const away = new Set(absent.map(({ plugin, key }) => homeIdOf(plugin, key)));
  const others = [...live.connections, ...(live.gone ?? [])].filter(
    (one) => !away.has(homeIdOf(one.plugin, one.key)),
  );
  const labels = new Map(
    (absent.length === 0 ? [] : labelled(absent, others)).map((one) => [
      homeIdOf(one.plugin, one.key),
      labelOf(one),
    ]),
  );
  // One that a tab still names is called as the tab calls it.
  for (const one of live.gone ?? []) {
    labels.set(homeIdOf(one.plugin, one.key), labelOf(one));
  }

  const all = placed.map(({ held, row }) =>
    add(row.plugin, row.key, held, row, labels.get(homeIdOf(row.plugin, row.key))),
  );
  const shelf = ({ rows: at, waiting = 0, unlisted = 0, closed }: SaidShelf): HomeShelf => ({
    rows: at.flatMap((index) => all[index] ?? []),
    waiting,
    unlisted,
    ...(closed === true ? { closed } : {}),
  });

  // Every connection under its plugin: those that the host tells of, in its order, and then those that only the window knows yet.
  const own = new Map<string, HomeConnectionRow[]>();
  for (const app of said.apps) {
    own.set(
      app.plugin,
      app.rows.flatMap((index) => all[index] ?? []),
    );
  }

  const told = new Set([...own.values()].flat().map((row) => row.id));
  for (const [id, connection] of byId) {
    if (!told.has(id) && face.has(connection.plugin)) {
      const list = own.get(connection.plugin) ?? [];
      list.push(rows.get(id) ?? add(connection.plugin, connection.key, connection, undefined));
      own.set(connection.plugin, list);
    }
  }

  const shelves = new Map(said.apps.map((app) => [app.plugin, app]));
  const listed = [
    ...faces,
    ...said.apps.filter((app) => !face.has(app.plugin)).map((app) => faceIn(app.plugin)),
  ]
    .map(({ id, label }) => ({
      plugin: id,
      label,
      rows: own.get(id) ?? [],
      waiting: shelves.get(id)?.waiting ?? 0,
      unlisted: shelves.get(id)?.unlisted ?? 0,
      ...(shelves.get(id)?.closed === true ? { closed: true } : {}),
    }))
    .filter((group) => group.rows.length + group.waiting + group.unlisted > 0);
  const filed = new Set(
    said.folders.flatMap((folder) => folder.rows.flatMap((index) => all[index]?.id ?? [])),
  );
  const untold = listed.flatMap((group) => group.rows.filter(({ id }) => !told.has(id)));
  const sorted = said.headings.map(({ id, by, name, text, rest, ...one }): HomeSorted => ({
    ...shelf(one),
    id,
    by,
    name: name ?? RESTS[rest ?? 'unknown'](by),
    ...(text === undefined ? {} : { text }),
  }));
  for (const by of untold.length === 0 ? [] : said.offers) {
    // Those that only the window knows stand with those of which nothing is known.
    const id = `${by}/unknown`;
    const at = sorted.findIndex((one) => one.id === id);
    if (at < 0) {
      sorted.push({ id, by, name: RESTS.unknown(by), rows: untold, waiting: 0, unlisted: 0 });
    } else {
      sorted[at] = { ...sorted[at], rows: [...sorted[at].rows, ...untold] };
    }
  }

  const total = listed.reduce((sum, group) => sum + group.rows.length, 0);
  return {
    asks: said.asks,
    // Before the host has said how Home looks it is as the host would say it (`look.go`).
    by: said === NOTHING ? (total > FEW ? 'app' : 'none') : said.by,
    favourites: shelf(said.favourites),
    // App by app as the rail has them, and with those that only the window knows.
    loose: {
      ...shelf(said.loose),
      rows: listed.flatMap((group) => group.rows.filter(({ id }) => !filed.has(id))),
    },
    untold: new Set(untold.map(({ id }) => id)),
    sorted,
    offers: said.offers,
    folders: said.folders.map((folder): HomeFolder => ({
      ...shelf(folder),
      key: folder.key,
      name: folder.name,
      ...(folder.parent === undefined ? {} : { parent: folder.parent }),
      ...(folder.keeper === undefined
        ? {}
        : { keeper: { plugin: folder.keeper, name: faceIn(folder.keeper).label } }),
      ...(isDataColor(folder.colour) ? { colour: folder.colour } : {}),
      icon: folder.icon !== undefined && isIconName(folder.icon) ? folder.icon : 'folder',
      count:
        folder.keeper === undefined
          ? folder.rows.length + (folder.waiting ?? 0) + (folder.unlisted ?? 0)
          : folder.count,
      ...(folder.rule === undefined ? {} : { note: RULES[folder.rule] }),
      ...(folder.ruled === true ? { ruled: true } : {}),
      ...(folder.noted === true && folder.keeper === undefined ? { noted: true } : {}),
    })),
    recent: shelf(said.recents).rows,
    groups: listed.map((group) => ({ ...group, named: listed.length > 1 })),
    notes: said.unread.map(({ plugin, kind, count }) => {
      const [one, several] = KEPT[kind];
      const what =
        count === undefined ? `The ${several}` : `${String(count)} ${count === 1 ? one : several}`;
      return `${faceIn(plugin).label}: ${what} can\'t be read here.`;
    }),
    undo:
      said.last &&
      undoOf(
        said.last,
        said.last.plugin === undefined || said.last.key === undefined
          ? undefined
          : rows.get(homeIdOf(said.last.plugin, said.last.key))?.name,
      ),
    missed:
      current &&
      placed.some(({ held }, index) => held === undefined && said.rows[index].place === 'listed'),
    rows,
  };
}

/** The model as the person wants it to look since the host said it. */
export function withFolds(model: HomeModel, { by, folds = [] }: HomeLook): HomeModel {
  if (by === undefined && folds.length === 0) {
    return model;
  }

  const closed = new Map(folds.map((one) => [one.heading, one.closed]));
  const fold = <Of extends HomeShelf>(heading: string, shelf: Of): Of => {
    const chosen = closed.get(heading);
    return chosen === undefined || chosen === (shelf.closed === true)
      ? shelf
      : { ...shelf, closed: chosen };
  };
  return {
    ...model,
    by: by ?? model.by,
    favourites: fold(FAVOURITES, model.favourites),
    loose: fold(LOOSE, model.loose),
    folders: model.folders.map((folder) => fold(folderHeading(folder.key), folder)),
    groups: model.groups.map((group) => fold(appHeading(group.plugin), group)),
    sorted: model.sorted.map((one) => fold(one.id, one)),
  };
}

/**
 * Every installed plugin, the ones that contribute first in the order of the rail, then the others by name: a plugin that is loading or did not load is still a place to go, because its
 * tab says what happened and offers the Retry, and it has no entry in the rail to reach it by.
 */
export function homeEntriesOf(entries: readonly PluginEntry[]): readonly HomeEntry[] {
  const ready = railOf(entries).map((entry): HomeEntry => ({
    id: entry.id,
    label: entry.label,
    icon: entry.icon,
    tone: entry.accent ?? 'neutral',
    ...(entry.brand === undefined ? {} : { brand: entry.brand }),
    state: undefined,
  }));
  const others = entries
    .filter((entry) => entry.phase !== 'ready')
    .map((entry): HomeEntry => ({
      id: entry.id,
      label: entry.name,
      icon: fallbackGlyphOf(entry),
      tone: 'neutral',
      ...(entry.brand === undefined ? {} : { brand: entry.brand }),
      state: entry.phase === 'loading' ? 'Loading' : failureWords(entry.failure).caption,
    }))
    .sort((a, b) => (a.label < b.label ? -1 : a.label > b.label ? 1 : a.id < b.id ? -1 : 1));
  return [...ready, ...others];
}
