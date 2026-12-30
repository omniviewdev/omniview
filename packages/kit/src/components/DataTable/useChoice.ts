// The chosen row: the one that has the focus, or had it last. A press takes the focus to its row, the arrows take it along, and with it goes the choice, so that there is one place where a person is.
// The rows of a nested table have keys of their own (`useNestView`); those of a flat one are here.
import { useCallback, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import type { RowKeys } from './useNestView';
import { bringIntoView, controlsOf, focusAcross, rowAt } from './useRowArrows';

/** The key of the chosen row. A new `current` (`DataTableProps.current`) is a new choice. */
export function useChoice(current: string | undefined) {
  const [choice, setChoice] = useState({ key: current, current });
  let { key } = choice;
  if (choice.current !== current) {
    key = current;
    setChoice({ key, current });
  }

  const latest = useRef(key);
  useLayoutEffect(() => {
    latest.current = key;
  });
  // Only a change is state: the same value again would cost a render.
  const choose = useCallback((next: string) => {
    if (latest.current !== next) {
      latest.current = next;
      setChoice((was) => ({ ...was, key: next }));
    }
  }, []);
  return { choice: key, choose };
}

/** The keys of the focused row of a flat table, and of the region while that row is not mounted. */
export function useFlatKeys<TRow>(
  regionRef: RefObject<HTMLElement | null>,
  rows: ReadonlyArray<{ readonly id: string; readonly original: TRow }> | undefined,
  {
    rowHeight,
    choice,
    choose,
    passes,
  }: {
    readonly rowHeight: number;
    readonly choice: string | undefined;
    readonly choose: (key: string) => void;
    /** Whether the keys go over a row. */
    readonly passes: ((row: TRow) => boolean) | undefined;
  },
): RefObject<RowKeys | undefined> {
  const keys = useRef<RowKeys | undefined>(undefined);
  const wanted = useRef<string | undefined>(undefined);
  const entering = useRef(false);
  const parking = useRef(false);
  useLayoutEffect(() => {
    if (rows === undefined) {
      keys.current = undefined;
      return;
    }

    const region = regionRef.current!;
    const park = () => {
      parking.current = true;
      region.focus({ preventScroll: true });
      parking.current = false;
    };

    // Focuses the row, scrolling no further than brings it into view. One that is not mounted takes the focus once the window has followed the scroll.
    const goTo = (index: number) => {
      const { id } = rows[index]!;
      const row = rowAt(region, index);
      choose(id);
      if (row === null) {
        wanted.current = id;
        park();
        bringIntoView(region, index, rowHeight);
      } else {
        wanted.current = undefined;
        focusAcross(region, row);
      }
    };

    if (wanted.current !== undefined) {
      const index =
        region.ownerDocument.activeElement === region
          ? rows.findIndex(({ id }) => id === wanted.current)
          : -1;
      if (index < 0) {
        wanted.current = undefined;
      } else if (rowAt(region, index) !== null) {
        goTo(index);
      }
    }

    /** Whether the table has a use for the key on the row at `at` (-1: no row is chosen). */
    const act = (key: string, at: number): boolean => {
      const row = at < 0 ? null : rowAt(region, at);
      let to = { ArrowUp: at - 1, ArrowDown: at + 1, Home: 0, End: rows.length - 1 }[key];
      if (to !== undefined) {
        const step = key === 'ArrowUp' || key === 'End' ? -1 : 1;
        for (let row = rows[to]; row !== undefined && passes?.(row.original) === true; ) {
          to += step;
          row = rows[to];
        }

        // A key that moves nothing is left to what stands around the table.
        if (to === at || rows[to] === undefined) {
          return false;
        }

        goTo(to);
        return true;
      }

      if (key === 'ArrowRight') {
        const first = controlsOf(row)[0];
        first?.focus();
        return first !== undefined;
      }

      // Nothing is opened that is not on screen.
      if (key !== 'Enter' || row === null) {
        return false;
      }

      entering.current = true;
      row.click();
      entering.current = false;
      return true;
    };

    const run = (event: KeyboardEvent, at: number) => {
      if (act(event.key, at)) {
        event.preventDefault();
        event.stopPropagation();
      }
    };

    keys.current = {
      onKey: (event, row) => {
        run(event, Number(row.getAttribute('data-ov-index')));
      },
      onRegionKey: (event) => {
        run(event, choice === undefined ? -1 : rows.findIndex(({ id }) => id === choice));
      },
      park,
      get parking() {
        return parking.current;
      },
      get entering() {
        return entering.current;
      },
      focusRow: goTo,
    };
  });
  return keys;
}
