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
function kept(before: readonly Row[], now: readonly Row[], all: readonly Operation[]): Omit<SteadyRows, 'update'> {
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

  const runs = new Map(all.map((row) => [row.id, row]));
  let moved = false;
  const rows = before.map((row): Row => {
    if (isSection(row)) {
      part = row.section;
      return headings.get(part) ?? headingOf(row.section, 0);
    }

    moved ||= parts.get(row.id) !== part;
    parts.delete(row.id);
    return runs.get(row.id) ?? goneRow(row);
  });
  return { rows: rows.every((row, index) => row === before[index]) ? before : rows, fresh: parts.size, moved };
}

/** A run stands under `Needs an answer` that needs none any more, and the person is not on it. */
function isAnswered(before: readonly Row[], all: readonly Operation[], on: string | undefined): boolean {
  const from = before.findIndex((row) => isSection(row) && row.section === 'asks');
  if (from < 0) {
    return false;
  }

  const next = before.findIndex((row, index) => index > from && isSection(row));
  return before.slice(from + 1, next < 0 ? undefined : next).some((row) => !isSection(row) && row.id !== on && all.find(({ id }) => id === row.id)?.asks !== true);
}

/** While a person is in the list (`busy`) no row moves, comes or goes under them. `reason` is what was asked for: another one is another list. `on` is the run the keys are on, where they alone hold the list: the answer to another one puts it right. */
export function useSteadyRows(rows: readonly Row[], all: readonly Operation[], busy: boolean, reason: string, on: string | null | undefined): SteadyRows {
  const [held, setHeld] = useState<Held>();
  const valid = busy && held?.reason === reason && (on === undefined || !isAnswered(held.rows, all, on ?? undefined)) ? held : undefined;
  const steady = useMemo(() => (valid === undefined ? { rows, fresh: 0, moved: false } : kept(valid.rows, rows, all)), [valid, rows, all]);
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
