import { useCallback, useState } from 'react';
import type { PageMemory } from '../../../page';
import type { HomeConnectionRow } from './Home';
import { isHeading, type HomeTableRow } from './homeRows';

// Which connections are ticked on Home. It is of connections and not of rows: one that stands in two folders is ticked once. It lives as long as the tab, whatever is folded, grouped or searched for meanwhile; more than the tab can hold (some five hundred) live as long as the page.

const NONE: ReadonlySet<string> = new Set();

const keptIn = (memory: PageMemory | undefined): ReadonlySet<string> => {
  const kept = memory?.read();
  const ids: unknown =
    typeof kept === 'object' && kept !== null && 'selected' in kept ? kept.selected : undefined;
  return Array.isArray(ids) ? new Set(ids.filter((id) => typeof id === 'string')) : NONE;
};

export function useSelected(
  memory: PageMemory | undefined,
): readonly [
  selected: ReadonlySet<string>,
  select: (ids: readonly string[], on: boolean) => void,
  clear: () => void,
] {
  const [selected, setSelected] = useState(() => keptIn(memory));
  const keep = useCallback(
    (next: ReadonlySet<string>): void => {
      setSelected(next);
      memory?.write({ selected: [...next] });
      // More than the tab can hold is refused, and it would give back those that were ticked before.
      const kept = keptIn(memory);
      if (kept.size !== next.size || [...next].some((id) => !kept.has(id))) {
        memory?.write({ selected: [] });
      }
    },
    [memory],
  );
  const select = useCallback(
    (ids: readonly string[], on: boolean): void => {
      const next = new Set(selected);
      for (const id of ids) {
        if (on) {
          next.add(id);
        } else {
          next.delete(id);
        }
      }

      keep(next);
    },
    [selected, keep],
  );
  const clear = useCallback((): void => {
    keep(NONE);
  }, [keep]);
  return [selected, select, clear];
}

/** The connections that are to be seen, each once: those in an open heading and those in none. */
export function shownIn(
  rows: readonly HomeTableRow[],
  open: ReadonlySet<string>,
): ReadonlySet<string> {
  const shown = new Set<string>();
  const walk = (some: readonly HomeTableRow[]): void => {
    for (const row of some) {
      if (!isHeading(row)) {
        shown.add(row.id);
      } else if (open.has(row.id)) {
        walk(row.rows);
      }
    }
  };

  walk(rows);
  return shown;
}

/** The names of the headings that a connection stands in, where it stands in several. */
export function placesOf(rows: readonly HomeTableRow[], id: string): readonly string[] {
  const names = new Set<string>();
  const walk = (some: readonly HomeTableRow[], under: string | undefined): void => {
    for (const row of some) {
      if (isHeading(row)) {
        walk(row.rows, row.name);
      } else if (row.id === id && under !== undefined) {
        names.add(under);
      }
    }
  };

  walk(rows, undefined);
  return names.size > 1 ? [...names] : [];
}

/** "4 connections", or the name of the only one. */
export const chosenWords = (rows: readonly HomeConnectionRow[]): string =>
  rows.length === 1 ? rows[0].name : `${rows.length.toLocaleString('en-US')} connections`;
