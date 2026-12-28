import type { Value, WriteOnlyStep, WriteOnlyValues } from '@omniviewdev/runtime/ui/v2';
import type { Edit } from './editDraft';

// The write-only values of a record, which the host's pages do not draw: the places are the ones the host found in the type's schema. It is what the pages draw, not an access boundary: the record the window holds is as it was read.

/** What a page draws where a write-only value is. */
export const WITHHELD = '(write-only, not shown)';

/** The value that stands where a write-only one is in a body: what draws the body knows it by itself, not by its words. */
export const HIDDEN = { kind: 'string', value: WITHHELD } as const;

/** The places as a tree of steps: what is here, and what lies under a field, any item and any member a schema does not name. */
type Place = {
  marked: boolean;
  readonly fields: Map<string, Place>;
  item?: Place;
  readonly members: Map<string, { readonly except: ReadonlySet<string>; readonly place: Place }>;
};

const emptyPlace = (): Place => ({ marked: false, fields: new Map(), members: new Map() });

function stepInto(place: Place, { Kind, Name, Except }: WriteOnlyStep): Place {
  if (Kind === 'item') {
    return (place.item ??= emptyPlace());
  }

  if (Kind === 'mapValue') {
    const key = JSON.stringify(Except ?? []);
    let members = place.members.get(key);
    if (members === undefined) {
      members = { except: new Set(Except), place: emptyPlace() };
      place.members.set(key, members);
    }

    return members.place;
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
  /** The places of the record's root. */
  readonly root: readonly Place[];
};

export function withheldOf(verdict: WriteOnlyValues): Withheld {
  const root = emptyPlace();
  for (const path of verdict.paths ?? []) {
    path.reduce(stepInto, root).marked = true;
  }

  return { everything: verdict.everything === true, root: [root] };
}

/** Everything beneath a write-only value is one. */
const ALL: readonly Place[] = [{ marked: true, fields: new Map(), members: new Map() }];

/** The places of the member `name`, or of an item, of `value`, which lies at `places`. */
const under = (places: readonly Place[], value: Value, name: string): readonly Place[] =>
  places.some((place) => place.marked)
    ? ALL
    : places
        .flatMap((place) =>
          value.kind === 'list'
            ? [place.item]
            : [
                place.fields.get(name),
                ...[...place.members.values()]
                  .filter(({ except }) => !except.has(name))
                  .map((members) => members.place),
              ],
        )
        .filter((place) => place !== undefined);

const member = (map: Readonly<Record<string, Value>>, name: string): Value | undefined =>
  Object.hasOwn(map, name) ? map[name] : undefined;

export type Held = {
  /** The record as it may be drawn. */
  readonly body: Value;
  /** Whether it holds a value that is not drawn. */
  readonly held: boolean;
};

/**
 * `value`, which lies at `places`, with each write-only value replaced by `shown`, or, with none given, left out of the map or the list that holds it. A null is no value, and stays.
 */
function cut(
  places: readonly Place[],
  value: Value,
  shown: Value | undefined,
  held: () => void,
): Value | undefined {
  if (places.length === 0 || value.kind === 'null') {
    return value;
  }

  if (places.some((place) => place.marked)) {
    held();
    return shown;
  }

  if (value.kind === 'map') {
    const entries = Object.entries(value.value).flatMap(
      ([name, item]): ReadonlyArray<readonly [string, Value]> => {
        const kept = cut(under(places, value, name), item, shown, held);
        return kept === undefined ? [] : [[name, kept]];
      },
    );
    return { kind: 'map', value: Object.fromEntries(entries) };
  }

  if (value.kind === 'list') {
    const items = under(places, value, '');
    return {
      kind: 'list',
      value: value.value
        .map((item) => cut(items, item, shown, held))
        .filter((item) => item !== undefined),
    };
  }

  return value;
}

/** A record with `shown` in the place of each write-only value it holds, or without them where `shown` is not given. */
export function withholdWriteOnly(
  body: Value,
  { everything, root }: Withheld,
  shown?: Value,
): Held {
  let held = false;
  const mark = () => {
    held = true;
  };

  if (!everything) {
    return { body: cut(root, body, shown, mark) ?? body, held };
  }

  if (body.kind !== 'map') {
    return { body: shown ?? { kind: 'null' }, held: body.kind !== 'null' };
  }

  const entries = Object.entries(body.value).flatMap(
    ([name, item]): ReadonlyArray<readonly [string, Value]> => {
      const kept = cut(ALL, item, shown, mark);
      return kept === undefined ? [] : [[name, kept]];
    },
  );
  return { body: { kind: 'map', value: Object.fromEntries(entries) }, held };
}

function holds(places: readonly Place[], value: Value): boolean {
  let held = false;
  cut(places, value, undefined, () => {
    held = true;
  });
  return held;
}

/** A change that is not sent: it would write over a value that is not shown, or, with `stored`, add a name that is one's already. */
export type WrittenOver = { readonly path: readonly string[]; readonly stored?: true };

/** A value a person types: not a map, a list or a null. */
const leaf = (value: Value): boolean =>
  value.kind !== 'map' && value.kind !== 'list' && value.kind !== 'null';

/**
 * The edits as they may be put onto `latest`. A value that is not shown is changed only by a new value typed at its own place: an object that holds one is changed one typed member at a time, a field left empty keeps what is stored, and a change that
 * would write over one otherwise is the first of the answer's failures. `declared` says whether a schema names the member at a path, so that a name that a person adds, and that is stored already, is not taken for a field of the form.
 */
export function keepingWithheld(
  edits: readonly Edit[],
  latest: Value,
  { everything, root }: Withheld,
  declared: (path: readonly string[]) => boolean,
): readonly Edit[] | WrittenOver {
  const kept: Edit[] = [];
  const keep = (
    edit: Edit,
    places: readonly Place[],
    stored: Value | undefined,
  ): WrittenOver | undefined => {
    const { path, value } = edit;
    if (stored === undefined || stored.kind === 'null' || !holds(places, stored)) {
      kept.push(edit);
      return undefined;
    }

    if (value !== undefined && stored.kind === 'map' && value.kind === 'map') {
      for (const [name, next] of Object.entries(value.value)) {
        const failure = keep(
          { path: [...path, name], value: next },
          under(places, stored, name),
          member(stored.value, name),
        );
        if (failure !== undefined) {
          return failure;
        }
      }

      return undefined;
    }

    if (
      value === undefined ||
      !places.some((place) => place.marked) ||
      !leaf(stored) ||
      (!leaf(value) && value.kind !== 'null')
    ) {
      return { path };
    }

    if (value.kind === 'null' || (value.kind === 'string' && value.value === '')) {
      return undefined;
    }

    if (!declared(path)) {
      return { path, stored: true };
    }

    kept.push(edit);
    return undefined;
  };

  for (const edit of edits) {
    let stored: Value | undefined = latest;
    let places = root;
    for (const name of edit.path) {
      places = stored === undefined ? [] : under(places, stored, name);
      stored =
        stored?.kind === 'map'
          ? member(stored.value, name)
          : stored?.kind === 'list'
            ? stored.value[Number(name)]
            : undefined;
    }

    const failure = everything ? { path: edit.path } : keep(edit, places, stored);
    if (failure !== undefined) {
      return failure;
    }
  }

  return kept;
}
