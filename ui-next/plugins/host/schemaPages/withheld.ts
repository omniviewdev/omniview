import type { Value, WriteOnlyStep, WriteOnlyValues } from '@omniviewdev/runtime/ui/v2';

// The write-only values of a record, which the host's pages do not draw: the places are the ones the host found in the type's schema. It is what the pages draw, not an access boundary: the record the window holds is as it was read.

/** What a page draws where a write-only value is. */
export const WITHHELD = '(write-only, not shown)';

/** The places as a tree of steps: what is here, and what lies under a field, any item and any member. */
type Place = { marked: boolean; readonly fields: Map<string, Place>; item?: Place; mapValue?: Place };

const emptyPlace = (): Place => ({ marked: false, fields: new Map() });

function stepInto(place: Place, { Kind, Name }: WriteOnlyStep): Place {
  if (Kind === 'item') {
    return place.item ??= emptyPlace();
  }

  if (Kind === 'mapValue') {
    return place.mapValue ??= emptyPlace();
  }

  let next = place.fields.get(Name ?? '');
  if (next === undefined) {
    next = emptyPlace();
    place.fields.set(Name ?? '', next);
  }

  return next;
}

/** Where the values that are not drawn are, to ask of a record and of a place in one. */
export type Withheld = {
  /** Whether no value of a record may be drawn. */
  readonly everything: boolean;
  /** The places that `path`, names of members and positions in lists from the root of a record, lies in: none where nothing is marked at it or beneath. */
  readonly at: (path: readonly string[], record: Value) => readonly Place[];
};

const under = (places: readonly Place[], value: Value, name: string): readonly Place[] => places
  .flatMap((place) => (value.kind === 'list' ? [place.item] : [place.fields.get(name), place.mapValue]))
  .filter((place) => place !== undefined);

export function withheldOf(verdict: WriteOnlyValues): Withheld {
  const root = emptyPlace();
  for (const path of verdict.paths ?? []) {
    path.reduce(stepInto, root).marked = true;
  }

  const everything = verdict.everything === true;
  return {
    everything,
    at: (path, record) => {
      let places: readonly Place[] = [root];
      let value: Value | undefined = record;
      for (const name of path) {
        if (value === undefined || places.length === 0) {
          return [];
        }

        places = under(places, value, name);
        value = value.kind === 'map' ? member(value.value, name) : value.kind === 'list' ? value.value[Number(name)] : undefined;
      }

      return places;
    },
  };
}

const member = (map: Readonly<Record<string, Value>>, name: string): Value | undefined => (Object.hasOwn(map, name) ? map[name] : undefined);

export type Held = {
  /** The record as it may be drawn. */
  readonly body: Value;
  /** Whether it holds a value that is not drawn. */
  readonly held: boolean;
};

/**
 * `value`, which lies at `places`, with each write-only value replaced by `shown`, or, with none given, left out of the map or the list that holds it. A null is no value, and stays.
 */
function cut(places: readonly Place[], value: Value, shown: Value | undefined, held: () => void): Value | undefined {
  if (places.length === 0 || value.kind === 'null') {
    return value;
  }

  if (places.some((place) => place.marked)) {
    held();
    return shown;
  }

  if (value.kind === 'map') {
    const entries = Object.entries(value.value).flatMap(([name, item]): ReadonlyArray<readonly [string, Value]> => {
      const kept = cut(under(places, value, name), item, shown, held);
      return kept === undefined ? [] : [[name, kept]];
    });
    return { kind: 'map', value: Object.fromEntries(entries) };
  }

  if (value.kind === 'list') {
    const items = under(places, value, '');
    return { kind: 'list', value: value.value.map((item) => cut(items, item, shown, held)).filter((item) => item !== undefined) };
  }

  return value;
}

/** A record with `shown` in the place of each write-only value it holds, or without them where `shown` is not given. */
export function withholdWriteOnly(body: Value, withheld: Withheld, shown?: Value): Held {
  let held = false;
  const mark = () => {
    held = true;
  };

  if (withheld.everything) {
    if (body.kind !== 'map') {
      return { body: shown ?? { kind: 'null' }, held: body.kind !== 'null' };
    }

    const places = [{ ...emptyPlace(), marked: true }];
    return { body: { kind: 'map', value: Object.fromEntries(Object.entries(body.value).flatMap(([name, item]) => {
      const kept = cut(places, item, shown, mark);
      return kept === undefined ? [] : [[name, kept]];
    })) }, held };
  }

  return { body: cut(withheld.at([], body), body, shown, mark) ?? body, held };
}

export type WrittenOver = { readonly path: readonly string[] };

/** The edits, without those that would empty a write-only value that is stored; or the first that would write over one without saying so. */
export function keepingWithheld<E extends { readonly path: readonly string[]; readonly value?: Value | undefined }>(edits: readonly E[], latest: Value, withheld: Withheld): readonly E[] | WrittenOver {
  const kept: E[] = [];
  for (const edit of edits) {
    let stored: Value | undefined = latest;
    for (const name of edit.path) {
      stored = stored?.kind === 'map' ? member(stored.value, name) : stored?.kind === 'list' ? stored.value[Number(name)] : undefined;
    }

    if (stored === undefined || stored.kind === 'null') {
      kept.push(edit);
      continue;
    }

    const places = withheld.at(edit.path, latest);
    if (withheld.everything || places.some((place) => place.marked)) {
      // A new value typed over one is meant. A field left empty keeps what is stored.
      if (edit.value === undefined || withheld.everything) {
        return { path: edit.path };
      }

      if (edit.value.kind !== 'null' && !(edit.value.kind === 'string' && edit.value.value === '')) {
        kept.push(edit);
      }

      continue;
    }

    if (holds(places, stored)) {
      return { path: edit.path };
    }

    kept.push(edit);
  }

  return kept;
}

function holds(places: readonly Place[], value: Value): boolean {
  let held = false;
  cut(places, value, undefined, () => {
    held = true;
  });
  return held;
}
