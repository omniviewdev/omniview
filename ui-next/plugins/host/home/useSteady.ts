import { useState } from 'react';
import type { HomeBy } from '../../../shell/organization/types';
import type { HomeConnectionRow, HomeSorted } from './Home';
import type { HomeModel } from './homeModel';
import { nowSaying } from './homeRows';

type Stood = { readonly by: HomeBy | undefined; readonly headings: readonly HomeSorted[] };

/** The headings with each connection where it stood before, whatever is said of it since. A connection that is new stands under its heading, and a heading that is new at its place. */
export function settle(
  before: readonly HomeSorted[],
  now: readonly HomeSorted[],
  by: 'account' | 'region',
): readonly HomeSorted[] {
  const placed = new Map(before.flatMap((one) => one.rows.map(({ id }) => [id, one.id] as const)));
  const own = new Map(now.map((one) => [one.id, one]));
  const rows = new Map<string, HomeConnectionRow[]>();
  for (const heading of now) {
    for (const row of heading.rows) {
      const at = placed.get(row.id) ?? heading.id;
      const there = rows.get(at) ?? [];
      rows.set(at, there);
      there.push(at === heading.id || row[by] === factOf(at, by) ? row : nowSaying(row, by));
    }
  }

  const kept = before.map(({ id }) => id).filter((id) => own.has(id) || rows.has(id));
  const places = new Map(kept.map((id, at) => [id, at]));
  /** Those that are new, by the place of the last heading before them that stands. */
  const after = new Map<number, string[]>();
  let last = -1;
  for (const id of own.keys()) {
    const place = places.get(id);
    if (place === undefined) {
      const there = after.get(last) ?? [];
      after.set(last, there);
      there.push(id);
    } else {
      last = Math.max(last, place);
    }
  }

  const order = [
    ...(after.get(-1) ?? []),
    ...kept.flatMap((id, at) => [id, ...(after.get(at) ?? [])]),
  ];
  const was = new Map(before.map((one) => [one.id, one]));
  return order.flatMap((id) => {
    const one = own.get(id) ?? { ...was.get(id)!, waiting: 0, unlisted: 0 };
    const those = rows.get(id) ?? [];
    return those.length + one.waiting + one.unlisted === 0 ? [] : [{ ...one, rows: those }];
  });
}

/** The fact that a heading is of. */
const factOf = (id: string, by: 'account' | 'region'): string | undefined => {
  const key = id.startsWith(`${by}:`) ? id.slice(by.length + 1) : undefined;
  return by === 'region' ? key : key?.slice(key.indexOf('/') + 1);
};

/**
 * The model with the connections by account or region as they stood since the person chose that, or opened Home: what a plugin says late moves none of them away from under the pointer. What the person says themselves, an environment, moves at once.
 */
export function useSteady(model: HomeModel, by: HomeBy | undefined): HomeModel {
  const [stood, setStood] = useState<Stood>({ by: undefined, headings: [] });
  const [seen, setSeen] = useState<{ readonly of: HomeModel; readonly made: HomeModel }>();
  if (by !== 'account' && by !== 'region') {
    if (stood.by !== by) {
      setStood({ by, headings: [] });
    }

    return model;
  }

  if (seen?.of === model && stood.by === by) {
    return seen.made;
  }

  const now = model.sorted.filter((one) => one.by === by);
  const headings = stood.by === by ? settle(stood.headings, now, by) : now;
  const made = { ...model, sorted: [...model.sorted.filter((one) => one.by !== by), ...headings] };
  setStood({ by, headings });
  setSeen({ of: model, made });
  return made;
}
