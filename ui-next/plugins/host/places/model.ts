import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { labelOf } from '../../../shell/connections/labels';
import { faceOf } from '../../../shell/connections/words';
import type { HostConnection } from '../../../shell/connections/types';
import { connectionArea, type AreaKey } from '../../../shell/core/tabs';
import type { Place, PlaceMark, PlaceUnit, ShellPlaces } from '../../../shell/frame/types';
import type { SaidHome, SaidRow } from '../../../shell/organization/types';

// The places of the row at the top of the window, in the order that Home has them: its folders, what is in none, and the apps. Pure: what the host says of the connections, what the window knows of them, and which places have a page open.

/** With no more connections than this, every one of them is in the row. */
const FEW = 6;

/** A place that has a tab. Without a key: the pages of an app that are read in none of its connections. */
export type OpenPlace = {
  readonly area: AreaKey;
  readonly plugin: string;
  readonly key?: string | undefined;
  /** What its tabs call it: all there is of a connection that nothing lists. */
  readonly name?: string | undefined;
};

/** An app, as the window draws it. */
export type AppFace = Pick<Place, 'icon' | 'image' | 'brand'> & { readonly name: string };

export type PlacesInput = {
  /** Absent: the host has not said it, or cannot. */
  readonly home: SaidHome | undefined;
  readonly connections: readonly HostConnection[];
  readonly open: readonly OpenPlace[];
  /** The place on screen. */
  readonly here: AreaKey;
  readonly app: (plugin: string) => AppFace;
  readonly markOf: (area: AreaKey) => PlaceMark | undefined;
  /** The lists over several connections that are open or on screen. */
  readonly several?: readonly Place[] | undefined;
};

const AWAY = new Set<SaidRow['place']>(['notListed', 'turnedOff', 'appMissing']);

export function placesOf({
  home,
  connections,
  open,
  here,
  app,
  markOf,
  several = [],
}: PlacesInput): ShellPlaces {
  const rows = home?.rows ?? [];
  const areaOf = (row: Pick<SaidRow, 'plugin' | 'key'>): AreaKey =>
    connectionArea(row.plugin, row.key);
  const rowsOf = (shelf: readonly number[]): readonly SaidRow[] =>
    shelf.flatMap((at) => rows[at] ?? []);
  const kept = new Set(rowsOf(home?.favourites.rows ?? []).map(areaOf));
  const opened = new Map(open.map((one) => [one.area, one]));
  const names = new Map(rows.map((row) => [areaOf(row), row]));
  const all = new Set([
    ...rows.filter((row) => !AWAY.has(row.place)).map(areaOf),
    ...connections.map(areaOf),
  ]);
  const few = home !== undefined && all.size <= FEW;
  const drawn = new Map<AreaKey, Place>();

  /** The place of a connection, once, where it belongs in the row. */
  const take = (one: Pick<SaidRow, 'plugin' | 'key'>): readonly Place[] => {
    const id = areaOf(one);
    if (drawn.has(id) || !((few && all.has(id)) || kept.has(id) || opened.has(id) || id === here)) {
      return [];
    }

    const live = connections.find(({ plugin, key }) => plugin === one.plugin && key === one.key);
    const name =
      (live && labelOf(live)) ??
      names.get(id)?.name ??
      // A tab says it with no letters.
      (opened.get(id)?.name === '' ? undefined : opened.get(id)?.name) ??
      'Unnamed connection';
    const place: Place = {
      id,
      name,
      app: app(one.plugin).name,
      word: names.get(id)?.word,
      identity: connectionIdentity({ plugin: one.plugin, key: one.key, name }),
      kept: kept.has(id),
      state: live && faceOf(live),
      mark: markOf(id),
    };
    drawn.set(id, place);
    return [place];
  };

  const units: PlaceUnit[] = [];
  for (const { key, name, keeper, rows: shelf } of home?.folders ?? []) {
    const places = rowsOf(shelf).flatMap(take);
    if (places.length > 0) {
      units.push({
        id: `folder:${key}`,
        folder: { name, id: key, key: keeper === undefined ? key : undefined },
        places,
      });
    }
  }

  const loose = [
    ...(home?.apps ?? []).flatMap((one) => rowsOf(one.rows)),
    ...rowsOf(home?.favourites.rows ?? []),
    ...connections,
    ...open.flatMap(({ plugin, key }) => (key === undefined ? [] : [{ plugin, key }])),
  ];
  for (const place of loose.flatMap(take)) {
    units.push({ id: place.id, places: [place] });
  }

  const order = new Map((home?.apps ?? []).map((one, at) => [one.plugin, at]));
  const apps = [...opened.values()]
    .filter(({ key }) => key === undefined)
    .sort(
      (a, b) =>
        (order.get(a.plugin) ?? order.size) - (order.get(b.plugin) ?? order.size) ||
        (a.plugin < b.plugin ? -1 : 1),
    );
  for (const { area, plugin } of apps) {
    const { name, ...mark } = app(plugin);
    const place: Place = { id: area, name, app: name, ...mark, kept: false, mark: markOf(area) };
    drawn.set(area, place);
    units.push({ id: area, places: [place] });
  }

  // Last, so that none of the others moves for one while there is room.
  for (const place of several) {
    drawn.set(place.id, place);
    units.push({ id: place.id, places: [place] });
  }

  return { units, chosen: drawn.get(here) };
}
