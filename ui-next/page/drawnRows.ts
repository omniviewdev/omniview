// Which rows of a list are on screen, for whoever reads something of those rows alone (the row menus, the columns that are read for drawn rows). The table says which it has mounted (`onDrawnRows`); they are looked up once for all readers, and
// the readers are told when the table has rested, so that the rows a scroll passes are asked about by nobody. A list that nobody reads of looks nothing up and starts no timer.

/** How long the table rests before the readers are told. */
export const ROWS_REST_MS = 80;

export type DrawnRows<TRow> = {
  /** What the table calls with the keys of the rows it has mounted. One function for as long as the register. */
  readonly report: (keys: readonly string[]) => void;
  /** The rows of the list and how the page vouches for one, as they are now: called when either is another. */
  readonly list: (rows: readonly TRow[] | undefined, vouching: unknown) => void;
  /** Told when other rows are drawn, or the drawn ones are others. */
  readonly subscribe: (listener: () => void) => () => void;
  /** The mounted rows, in the order of the list's rows: the same array until they are others. */
  readonly rows: () => readonly TRow[];
};

const NONE: readonly never[] = [];

export function createDrawnRows<TRow>(getRowKey: (row: TRow) => string): DrawnRows<TRow> {
  let keys: readonly string[] = [];
  let listed: readonly TRow[] = [];
  let vouched: unknown;
  let found: readonly TRow[] | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const listeners = new Set<() => void>();

  const rows = () => {
    if (found === undefined) {
      const wanted = new Set(keys);
      const drawn: TRow[] = [];
      for (const row of listed) {
        if (wanted.size === 0) {
          break;
        }

        if (wanted.delete(getRowKey(row))) {
          drawn.push(row);
        }
      }

      found = drawn;
    }

    return found;
  };

  const tell = () => {
    timer = undefined;
    listeners.forEach((listener) => {
      listener();
    });
  };

  return {
    rows,
    report(next) {
      keys = next;
      found = undefined;
      clearTimeout(timer);
      timer = listeners.size === 0 ? undefined : setTimeout(tell, ROWS_REST_MS);
    },
    list(given, vouching) {
      const next = given ?? NONE;
      const before = found;
      const same = vouching === vouched;
      if (next === listed && same) {
        return;
      }

      listed = next;
      vouched = vouching;
      found = undefined;
      if (listeners.size === 0) {
        return;
      }

      // Rows that changed elsewhere in the list wake nobody.
      if (same && before !== undefined && before.length === rows().length && before.every((row, at) => row === rows()[at])) {
        found = before;
        return;
      }

      // A list that changes all the time is told of no later than one that changed once.
      timer ??= setTimeout(tell, ROWS_REST_MS);
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          clearTimeout(timer);
          timer = undefined;
        }
      };
    },
  };
}
