import { useMemo, useState } from 'react';
import { goneRow } from './model';
import { headingOf, isSection, type Row } from './rows';
import type { Operation } from '../panel/operations/types';

type Held = { readonly reason: string; readonly rows: readonly Row[] };

export type SteadyRows = {
  readonly rows: readonly Row[];
  /** How many runs are not in the list yet. */
  readonly fresh: number;
  /** A run stands where it does not belong any more: it changed its part, left the filter or the history. */
  readonly moved: boolean;
  /** Puts the list right at once. */
  readonly update: () => void;
};

/** The rows that were shown, each as it is now and where it was, whether or not it still fits what was asked for. `now` is the list as it should be, `all` every run there is. */
function kept(
  before: readonly Row[],
  now: readonly Row[],
  all: readonly Operation[],
  on: string | null | undefined,
): Omit<SteadyRows, 'update'> {
  const parts = new Map<string, string>();
  const headings = new Map<string, Row>();
  let part = '';
  for (const row of now) {
    if (isSection(row)) {
      part = row.section;
      headings.set(part, row);
    } else {
      parts.set(row.id, part);
    }
  }

  // A pile of messages is made by the list and is in it alone.
  const runs = new Map(
    [...all, ...now.filter((row): row is Operation => !isSection(row))].map((row) => [row.id, row]),
  );
  let moved = false;
  let settles = false;
  const rows = before.map((row): Row => {
    if (isSection(row)) {
      part = row.section;
      return headings.get(part) ?? headingOf(row.section, 0);
    }

    if (parts.get(row.id) !== part) {
      moved = true;
      settles ||= on !== undefined && row.id !== on;
    }

    parts.delete(row.id);
    return runs.get(row.id) ?? goneRow(row);
  });
  if (settles) {
    return { rows: now, fresh: 0, moved: false };
  }

  return {
    rows: rows.every((row, index) => row === before[index]) ? before : rows,
    fresh: parts.size,
    moved,
  };
}

/** While a person is in the list (`busy`) no row moves, comes or goes under them. `reason` is what was asked for: another one is another list. `on` is the run the keys are on, where they alone hold the list: they hold that one, and another one that changed its part puts the list right. */
export function useSteadyRows(
  rows: readonly Row[],
  all: readonly Operation[],
  busy: boolean,
  reason: string,
  on: string | null | undefined,
): SteadyRows {
  const [held, setHeld] = useState<Held>();
  const valid = busy && held?.reason === reason ? held : undefined;
  const steady = useMemo(
    () =>
      valid === undefined ? { rows, fresh: 0, moved: false } : kept(valid.rows, rows, all, on),
    [valid, rows, all, on],
  );
  if (busy ? held?.reason !== reason || held.rows !== steady.rows : held !== undefined) {
    setHeld(busy ? { reason, rows: steady.rows } : undefined);
  }

  return {
    ...steady,
    update: () => {
      setHeld({ reason, rows });
    },
  };
}
