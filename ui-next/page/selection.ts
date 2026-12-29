import type { OfferedRowButton } from './rowButtons';
import type { ButtonProps, MenuItem } from '@omniviewdev/kit';
import { useCallback, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react';

/** A whole, identity-checked batch. Row keys and rows line up in the source's order at activation. */
export type ListSelectionBatch<TRow> = {
  readonly rows: readonly TRow[];
  readonly rowKeys: readonly string[];
  /** Revalidate against the committed list, in the original batch order, for a later attempt. */
  readonly current: () => readonly TRow[] | undefined;
  /** Recheck current evidence after the list, filter, or membership commits or unmounts. */
  readonly watch: (notify: () => void) => () => void;
  readonly witnessFor: (rowKey: string) => unknown;
  readonly capturedFor: (rowKey: string) => string | undefined;
  /** Forget only accepted keys whose selected identity still agrees with this batch. */
  readonly clear: (
    acceptedRowKeys: ReadonlySet<string>,
    rowWitness?: string,
    options?: { readonly sameIntent: true },
  ) => void;
};

export type ListSelectionAction<TRow> = Pick<
  ButtonProps,
  'icon' | 'tone' | 'busy' | 'disabledReason'
> & {
  readonly id: string;
  readonly label: string;
  readonly limit?: { readonly max: number; readonly reason: string } | undefined;
  readonly blocked?:
    | { readonly includes: (identity: unknown, rowKey: string) => boolean; readonly reason: string }
    | undefined;
  /** Why the selected rows cannot take it, asked of all of them together; nothing where they can. Asked as the list draws and each time the selection's `subscribe` says, only while nothing else dims it. */
  readonly refuses?: ((rows: Iterable<TRow>) => string | undefined) | undefined;
  readonly onSelect: (batch: ListSelectionBatch<TRow>) => void;
};

/**
 * What the host is told of a selection (`ListMenus.onSelected`): how many rows are selected, and the selected rows that are in the list now, in the list's order, read lazily. `count` includes the unavailable pins that fence a batch; `rows` holds only the rows that
 * are checked. `ready`: the rows may be acted on (they are the list's, whole and not being read again); a selection of rows that may not be acted on is still counted, and the host names none of them. `rows` is valid for the call it is given in, and the host takes
 * what it needs from it there.
 */
export type SelectedRows<TRow> = {
  readonly count: number;
  readonly ready: boolean;
  readonly rows: Iterable<TRow>;
};

/** Internal host adapter. Action targets and row menu items are never part of selection state. */
export type ListSelectionOptions<TRow> = {
  readonly actions: ReadonlyArray<ListSelectionAction<TRow>>;
  /** Stable host scope token. A batch taken under another one is never revived: its retry is refused. */
  readonly scope?: unknown;
  /** What names a selected object from one reading of the rows to the next, where a row's key does not: the row's address. Without it, the row's key. */
  readonly getSelectionKey?: ((row: TRow) => string) | undefined;
  /** What the selection belongs to: the connection of the rows. Another one ends the selection. */
  readonly owner?: string | undefined;
  /** A cheap, stable witness for a key that can be reused. Without it, the key itself names the identity. */
  readonly getRowIdentity?: ((row: TRow) => unknown) | undefined;
  /** Bounded compatibility evidence for one action. Read only when the person explicitly selects rows. */
  readonly capture?: SelectionCapture<TRow> | undefined;
  readonly subscribe?: ((listener: () => void) => () => void) | undefined;
  readonly rowItems?:
    | ((row: TRow, batch: ListSelectionBatch<TRow>) => readonly MenuItem[])
    | undefined;
  /** What `rowItems` draws, as text that changes only when what it draws does. A row menu that is open when it changes is dismissed: it would show the old drawing over the new. */
  readonly rowItemsRevision?: string | undefined;
  /** The items of `rowItems` a person can add to the rows as buttons. */
  readonly rowButtons?: readonly OfferedRowButton[] | undefined;
};

type SelectionCapture<TRow> = {
  readonly action: string;
  readonly max: number;
  readonly required: (identity: unknown) => boolean;
  readonly witness: (row: TRow) => string | undefined;
  readonly reason: string;
};

type LiveRows<TRow> = {
  readonly text: string;
  readonly filter: string | null;
  readonly scope: unknown;
  readonly owner: string | undefined;
  /** What chose the rows: the search, the filter and the host's choice of what is read, as one comparable text. */
  readonly view: string;
  readonly rows: readonly TRow[];
  /** Every row that was read, of which `rows` are those a search and a filter leave. */
  readonly all: readonly TRow[];
  /** Which reading `all` is of, as one comparable text: the host's choice of what is read. */
  readonly read: string;
  readonly rowsKey: symbol;
  readonly ready: boolean;
  readonly settled: boolean;
  readonly enabled: boolean;
  readonly getRowKey: (row: TRow) => string;
  readonly getRowIdentity: ListSelectionOptions<TRow>['getRowIdentity'];
  readonly getSelectionKey: ListSelectionOptions<TRow>['getSelectionKey'];
  readonly capture: ListSelectionOptions<TRow>['capture'];
};

/** `missing`: not among the rows shown, which may be hidden or still read. `stale`: something of its key is there that cannot be told to be it. */
type PinState = 'matched' | 'missing' | 'stale';
type Pin<TRow> = {
  /** The key of the row in the table, as it was last seen: pins are held by what names the object. */
  readonly rowKey: string;
  /** Keep the clicked row only until its index is known. */
  readonly row: TRow | undefined;
  readonly identity: unknown;
  readonly captured: string | undefined;
  /** Source-order hint, never trusted without checking the row. A row click needs no index lookup. */
  readonly index: number;
  readonly state: PinState;
  /** The view the row was last found in: rows that the same view lacks, with nothing hiding any, are gone. */
  readonly seen: string;
  /** The reading it was last found in (`LiveRows.read`): a row that a whole one lacks is gone also where a search hides rows. */
  readonly read: string;
};

type Snapshot<TRow> = {
  readonly owner: string | undefined;
  readonly view: string;
  /** What read the identities of the rows: another one can know what this one did not. */
  readonly identify: unknown;
  /** Match the observed view without retaining its unselected rows through live patches. */
  readonly rowsKey: symbol;
  /** Stable through live row changes, new for each change to the user's selection. */
  readonly intent: symbol;
  readonly settled: boolean;
  readonly pins: ReadonlyMap<string, Pin<TRow>>;
  readonly matched: number;
};

type CommittedSelection<TRow> = {
  readonly live: LiveRows<TRow>;
  readonly selection: Snapshot<TRow> | undefined;
  readonly verifyFilter: (() => boolean) | undefined;
};

// Position hints track the last committed view and never keep a superseded view alive.
const committedRows = new WeakMap<Snapshot<unknown>, readonly unknown[]>();

export type ListSelectionState<TRow> = {
  readonly checked: ReadonlySet<string>;
  /** Includes unavailable pins retained to fence a whole batch. */
  readonly count: number;
  /** Of those, the ones that are not among the rows shown. */
  readonly hidden: number;
  readonly unavailable: boolean;
  readonly captureReason: string | undefined;
  readonly all: boolean | 'mixed' | undefined;
  readonly clear: () => void;
  readonly toggle: (row: TRow) => void;
  /** Some rows of the list, all checked or all not. */
  readonly set: (rows: readonly TRow[], checked: boolean) => void;
  readonly toggleAll: () => void;
  readonly hasBlocked: (
    actionId: string,
    includes: (identity: unknown, rowKey: string) => boolean,
  ) => boolean;
  /** The checked rows of the list, in the list's order, read lazily: a new function when the selection or the rows change. */
  readonly checkedRows: () => Generator<TRow, void, undefined>;
  readonly batch: () => ListSelectionBatch<TRow> | undefined;
  readonly rowBatch: (row: TRow) => ListSelectionBatch<TRow>;
};

const NO_KEYS: ReadonlySet<string> = new Set();

/** A selection of at most this many rows is found from the places the selection knows its rows at; a larger one from the top of the list, which reaches the rows a reader takes soon. */
const SPARSE_SELECTION = 64;

/** What names the object of a row from one reading to the next. */
function keyOf<TRow>({ getSelectionKey, getRowKey }: LiveRows<TRow>) {
  return getSelectionKey ?? getRowKey;
}

/** Two rows of one list can name one object; each is then held by its own row as well. */
const twin = (name: string, rowKey: string) => `${name}\u0000${rowKey}`;

/** What a row's pin is held by among `pins`, whose row keys are those of the rows as they are. */
function pinKey<TRow>(
  row: TRow,
  live: LiveRows<TRow>,
  pins: ReadonlyMap<string, Pin<TRow>> | undefined,
): string {
  const name = keyOf(live)(row);
  const rowKey = live.getRowKey(row);
  const held = pins?.get(name);
  return pins?.has(twin(name, rowKey)) === true ||
    (held?.state === 'matched' && held.rowKey !== rowKey)
    ? twin(name, rowKey)
    : name;
}

function pinRow<TRow>(
  row: TRow,
  live: LiveRows<TRow>,
  index = -1,
  capture?: SelectionCapture<TRow>,
): Pin<TRow> {
  const identity = live.getRowIdentity?.(row);
  const captured = capture?.required(identity) === true ? capture.witness(row) : undefined;
  return {
    rowKey: live.getRowKey(row),
    row: index === -1 ? row : undefined,
    identity,
    captured,
    index,
    state: 'matched',
    seen: live.view,
    read: live.read,
  };
}

function matchesWitness<TRow>(
  pin: Pin<TRow>,
  row: TRow,
  getRowIdentity: LiveRows<TRow>['getRowIdentity'],
) {
  return Object.is(pin.identity, getRowIdentity?.(row));
}

/** The pins among `pins` that no row of the whole reading is. */
function lackedBy<TRow>(
  live: LiveRows<TRow>,
  pins: ReadonlyMap<string, Pin<TRow>>,
): ReadonlySet<string> {
  const left = new Set(pins.keys());
  const nameOf = keyOf(live);
  for (let at = 0; left.size !== 0 && at < live.all.length; at++) {
    // The row's own pin first: of two rows that name one object, the one that is there keeps its own.
    const name = nameOf(live.all[at]);
    if (!left.delete(twin(name, live.getRowKey(live.all[at])))) {
      left.delete(name);
    }
  }

  return left;
}

/**
 * Check known positions first. An action also checks live witnesses, even for an unchanged presentation row. A row leaves the selection where it is known to be gone: another object is at its key, or the whole
 * of the reading it was last seen in lacks it, whatever a search or a filter shows of that reading.
 */
function align<TRow>(saved: Snapshot<TRow>, live: LiveRows<TRow>, verify = false): Snapshot<TRow> {
  const { rows, rowsKey, settled, view, getRowIdentity, getRowKey } = live;
  const nameOf = keyOf(live);
  const holds = (key: string, row: TRow) => {
    const name = nameOf(row);
    return key === name || key === twin(name, getRowKey(row));
  };

  if (
    !verify &&
    saved.rowsKey === rowsKey &&
    saved.settled === settled &&
    saved.view === view &&
    saved.identify === getRowIdentity
  ) {
    return saved;
  }

  const observed = committedRows.get(saved) as readonly TRow[] | undefined;
  function lastRow(pin: Pin<TRow>) {
    return pin.index === -1 ? pin.row : observed?.[pin.index];
  }

  let next: Map<string, Pin<TRow>> | undefined;
  let matched = saved.matched;
  function put(
    key: string,
    pin: Pin<TRow>,
    state: PinState,
    index: number,
    identity = pin.identity,
  ) {
    const seen = state === 'matched' ? view : pin.seen;
    const read = state === 'matched' ? live.read : pin.read;
    const rowKey = index === -1 ? pin.rowKey : getRowKey(rows[index]);
    if (
      state !== pin.state ||
      index !== pin.index ||
      seen !== pin.seen ||
      rowKey !== pin.rowKey ||
      !Object.is(identity, pin.identity)
    ) {
      (next ??= new Map(saved.pins)).set(key, {
        ...pin,
        rowKey,
        identity,
        row: state === 'missing' ? pin.row : undefined,
        state,
        index,
        seen,
        read,
      });
      matched += Number(state === 'matched') - Number(pin.state === 'matched');
    }
  }

  function drop(key: string, pin: Pin<TRow>) {
    (next ??= new Map(saved.pins)).delete(key);
    matched -= Number(pin.state === 'matched');
  }

  function found(key: string, pin: Pin<TRow>, index: number, previous: TRow | undefined) {
    const row = rows[index];
    // A row that did not change is the object it was, and its identity need not be read again once it is said in words.
    if (
      !verify &&
      row === previous &&
      pin.state === 'matched' &&
      typeof pin.identity === 'string'
    ) {
      put(key, pin, 'matched', index);
      return;
    }

    const identity = getRowIdentity?.(row);
    if (Object.is(pin.identity, identity)) {
      put(key, pin, 'matched', index);
    } else if (typeof identity === 'string' && typeof pin.identity === 'string') {
      // Both say which object they are, and it is another one.
      drop(key, pin);
    } else if (typeof identity === 'string' && (row === previous || identity === pin.captured)) {
      // What stood for itself now says which object it is: the same row, or the one that was verified when it was ticked.
      put(key, pin, 'matched', index, identity);
    } else {
      put(key, pin, 'stale', index);
    }
  }

  let unlocated: Map<string, Pin<TRow>> | undefined;
  for (const [key, pin] of saved.pins) {
    const at = pin.index;
    const previous = lastRow(pin);
    if (at >= 0 && at < rows.length && (rows[at] === previous || holds(key, rows[at]))) {
      found(key, pin, at, previous);
    } else {
      (unlocated ??= new Map()).set(key, pin);
    }
  }

  if (unlocated !== undefined) {
    if (unlocated.size === 1) {
      // The common first patch after a single click: immutable, unchanged rows need no key scan.
      for (const [key, pin] of unlocated) {
        const previous = lastRow(pin);
        const at = previous === undefined ? -1 : rows.indexOf(previous);
        if (at !== -1) {
          found(key, pin, at, previous);
          unlocated.delete(key);
        }
      }
    }

    if (unlocated.size !== 0) {
      for (let at = 0; at < rows.length; at++) {
        const name = nameOf(rows[at]);
        const key = unlocated.has(name) ? name : twin(name, getRowKey(rows[at]));
        const pin = unlocated.get(key);
        if (pin !== undefined) {
          found(key, pin, at, lastRow(pin));
          unlocated.delete(key);
          if (unlocated.size === 0) {
            break;
          }
        }
      }

      const whole = settled && live.text === '' && live.filter === null;
      // Under a search or a filter a row that is not shown may be hidden. One that no row of the whole reading is, is not.
      const lacked = settled && !whole ? lackedBy(live, unlocated) : undefined;
      for (const [key, pin] of unlocated) {
        if (whole ? pin.seen === view : pin.read === live.read && lacked?.has(key) === true) {
          drop(key, pin);
        } else {
          put(key, pin, 'missing', -1);
        }
      }
    }
  }

  return next === undefined
    ? saved
    : { ...saved, rowsKey, settled, view, identify: getRowIdentity, pins: next, matched };
}

function snapshot<TRow>(
  live: LiveRows<TRow>,
  pins: ReadonlyMap<string, Pin<TRow>>,
  matched = pins.size,
): Snapshot<TRow> {
  return {
    owner: live.owner,
    view: live.view,
    identify: live.getRowIdentity,
    rowsKey: live.rowsKey,
    intent: Symbol(),
    settled: live.settled,
    pins,
    matched,
  };
}

function rowsFor<TRow>(saved: Snapshot<TRow>, live: LiveRows<TRow>, keys: readonly string[]) {
  return keys.map((key) => live.rows[saved.pins.get(key)!.index]);
}

/** A stored retry retains only keys, a scope and an intent, not the old rows or their pins. */
function bulkRetry<TRow>(
  latest: RefObject<CommittedSelection<TRow> | undefined>,
  scope: unknown,
  intent: symbol,
  keys: readonly string[],
) {
  return () => {
    const committed = latest.current;
    if (
      committed?.selection?.intent !== intent ||
      committed.live.scope !== scope ||
      !committed.live.ready ||
      committed.verifyFilter?.() === false
    ) {
      return undefined;
    }

    const { live, selection } = committed;
    const verified = align(selection, live, true);
    return verified.matched === keys.length ? rowsFor(verified, live, keys) : undefined;
  };
}

/**
 * A selection lasts as long as its rows: a sort, a search, a filter, a reading again and a reload leave it, and rows that are not shown stay counted and keep every command off. A row that is gone leaves it, and another
 * object of the same name is not selected. It ends with its owner. The header replaces the selection with exactly the present match set, or clears it when checked.
 */
export function useListSelection<TRow>(
  live: LiveRows<TRow> | undefined,
  verifyFilter?: () => boolean,
  owner?: string | null,
): ListSelectionState<TRow> {
  const [saved, setSaved] = useState<Snapshot<TRow>>();
  const aligned = useMemo(() => {
    // `null`: the person may no longer read these rows, so they are no one's.
    if (
      saved === undefined ||
      owner === null ||
      (owner !== undefined && saved.owner !== undefined && saved.owner !== owner)
    ) {
      return undefined;
    }

    // Rows that are being read, or that nothing vouches for, say nothing of what is there.
    const next = live?.enabled === true && live.ready ? align(saved, live) : saved;
    return next.pins.size === 0 ? undefined : next;
  }, [saved, live, owner]);
  // Remember structural changes once. An unrelated patch with the same selected positions returns the original snapshot.
  if (aligned !== saved) {
    setSaved(aligned);
  }

  const latest = useRef<CommittedSelection<TRow> | undefined>(undefined);
  const watchers = useRef<Set<() => void> | undefined>(undefined);
  useLayoutEffect(() => {
    if (live !== undefined && aligned !== undefined) {
      committedRows.set(aligned, live.rows);
    }

    latest.current = live === undefined ? undefined : { live, selection: aligned, verifyFilter };
    return () => {
      if (aligned !== undefined) {
        committedRows.delete(aligned);
      }

      latest.current = undefined;
      if (watchers.current?.size) {
        // Sibling layout effects publish current filter and action evidence in the same commit.
        queueMicrotask(() => {
          for (const notify of watchers.current ?? []) {
            notify();
          }
        });
      }
    };
  }, [live, aligned, verifyFilter]);

  // The table's selection is a set of its row keys.
  const checked = useMemo(() => {
    if (aligned === undefined || aligned.matched === 0) {
      return NO_KEYS;
    }

    const keys = new Set<string>();
    for (const pin of aligned.pins.values()) {
      if (pin.state === 'matched') {
        keys.add(pin.rowKey);
      }
    }

    return keys;
  }, [aligned]);
  const count = aligned?.pins.size ?? 0;
  const hidden = useMemo(() => {
    let missing = 0;
    for (const pin of aligned?.pins.values() ?? []) {
      missing += Number(pin.state === 'missing');
    }

    return missing;
  }, [aligned]);
  const capture = live?.capture;
  const captureReason = useMemo(() => {
    if (capture === undefined || aligned === undefined || aligned.pins.size > capture.max) {
      return undefined;
    }

    for (const pin of aligned.pins.values()) {
      if (pin.captured === undefined && capture.required(pin.identity)) {
        return capture.reason;
      }
    }

    return undefined;
  }, [aligned, capture]);
  const checkedRows = useCallback(
    function* (): Generator<TRow, void, undefined> {
      if (aligned === undefined || live === undefined || aligned.matched === 0) {
        return;
      }

      const { rows, getRowKey } = live;
      if (aligned.matched > SPARSE_SELECTION) {
        // Most of a list that is long is checked, or the reader stops soon: walk from the top, as far as the last checked row.
        let left = aligned.matched;
        for (let at = 0; left > 0 && at < rows.length; at++) {
          if (checked.has(getRowKey(rows[at]))) {
            left--;
            yield rows[at];
          }
        }

        return;
      }

      // A few rows are checked: each is where the selection last saw it, which a key read confirms. A row it has not placed yet (it was just checked) is found by the object, which reads no key; one that is not where it was is looked for by its key, once for all.
      const places: number[] = [];
      let lost: Set<string> | undefined;
      for (const pin of aligned.pins.values()) {
        if (pin.state !== 'matched') {
          continue;
        }

        const at = pin.index === -1 && pin.row !== undefined ? rows.indexOf(pin.row) : pin.index;
        if (at >= 0 && at < rows.length && getRowKey(rows[at]) === pin.rowKey) {
          places.push(at);
        } else {
          (lost ??= new Set()).add(pin.rowKey);
        }
      }

      if (lost !== undefined) {
        for (let at = 0; lost.size > 0 && at < rows.length; at++) {
          if (lost.delete(getRowKey(rows[at]))) {
            places.push(at);
          }
        }
      }

      places.sort((a, b) => a - b);
      for (const at of places) {
        yield rows[at];
      }
    },
    [aligned, checked, live],
  );
  const allState = checked.size === 0 ? false : checked.size === live?.rows.length ? true : 'mixed';
  const hasAll = live !== undefined && live.rows.length !== 0;
  const clear = () => {
    setSaved(undefined);
  };

  function toggle(row: TRow) {
    if (live === undefined) {
      return;
    }

    const key = pinKey(row, live, aligned?.pins);
    const prior = aligned?.pins.get(key);
    const selecting = prior?.state !== 'matched';
    const observe =
      capture !== undefined && count + Number(prior === undefined) <= capture.max
        ? capture
        : undefined;
    const picked = selecting ? pinRow(row, live, -1, observe) : undefined;
    setSaved((before) => {
      const selected = before?.pins.get(key)?.state === 'matched';
      if (selecting === selected) {
        return before;
      }

      if (selected && before?.pins.size === 1) {
        return undefined;
      }

      const pins = new Map(before?.pins);
      if (picked === undefined) {
        pins.delete(key);
      } else {
        pins.set(key, picked);
      }

      return snapshot(live, pins, (before?.matched ?? 0) + (selected ? -1 : 1));
    });
  }

  function set(rows: readonly TRow[], checked: boolean) {
    if (live === undefined) {
      return;
    }

    // Walked in the list's order, so each pin knows its place.
    const wanted = new Set(rows);
    setSaved((before) => {
      const pins = new Map(before?.pins);
      let matched = before?.matched ?? 0;
      // A row that is held and taken again is one row.
      let fresh = 0;
      for (const row of wanted) {
        fresh += Number(checked && pins.get(pinKey(row, live, pins))?.state !== 'matched');
      }

      const observe =
        capture !== undefined && pins.size + fresh <= capture.max ? capture : undefined;
      live.rows.forEach((row, index) => {
        if (!wanted.has(row)) {
          return;
        }

        const key = pinKey(row, live, pins);
        const held = pins.get(key)?.state === 'matched';
        if (checked && !held) {
          pins.set(key, pinRow(row, live, index, observe));
          matched++;
        } else if (!checked && pins.delete(key)) {
          matched -= Number(held);
        }
      });
      return pins.size === 0 ? undefined : snapshot(live, pins, matched);
    });
  }

  function toggleAll() {
    if (live === undefined) {
      return;
    }

    if (allState === true) {
      clear();
      return;
    }

    const pins = new Map<string, Pin<TRow>>();
    const observe = capture !== undefined && live.rows.length <= capture.max ? capture : undefined;
    live.rows.forEach((row, index) => {
      // The identity is read first: what it reads of the row can name it.
      const pin = pinRow(row, live, index, observe);
      pins.set(pinKey(row, live, pins), pin);
    });
    setSaved(snapshot(live, pins));
  }

  function hasBlocked(
    actionId: string,
    includes: NonNullable<ListSelectionAction<TRow>['blocked']>['includes'],
  ) {
    if (aligned !== undefined) {
      const useCaptured = capture?.action === actionId;
      for (const pin of aligned.pins.values()) {
        if (includes(useCaptured ? (pin.captured ?? pin.identity) : pin.identity, pin.rowKey)) {
          return true;
        }
      }
    }

    return false;
  }

  function makeBatch(
    activated: Snapshot<TRow>,
    rows: readonly TRow[],
    keys: readonly string[],
    current: ListSelectionBatch<TRow>['current'],
  ): ListSelectionBatch<TRow> {
    // The batch speaks of the table's row keys; the selection holds what names the object.
    const rowKeys = keys.map((key) => activated.pins.get(key)!.rowKey);
    const names = new Map(rowKeys.map((rowKey, at) => [rowKey, keys[at]]));
    const pinned = (rowKey: string) => activated.pins.get(names.get(rowKey) ?? '');
    return {
      rows,
      rowKeys,
      current,
      watch(notify) {
        const listeners = (watchers.current ??= new Set());
        listeners.add(notify);
        return () => {
          listeners.delete(notify);
        };
      },
      witnessFor: (rowKey) => pinned(rowKey)?.identity,
      capturedFor: (rowKey) => pinned(rowKey)?.captured,
      clear: (accepted, rowWitness, options) => {
        setSaved((before) => {
          if (
            before === undefined ||
            before.owner !== activated.owner ||
            (options?.sameIntent && before.intent !== activated.intent)
          ) {
            return before;
          }

          let next: Map<string, Pin<TRow>> | undefined;
          let matched = before.matched;
          for (const rowKey of accepted) {
            const key = names.get(rowKey) ?? '';
            const target = activated.pins.get(key);
            const pin = before.pins.get(key);
            if (
              target !== undefined &&
              pin !== undefined &&
              Object.is(target.identity, pin.identity) &&
              (rowWitness ?? target.captured) === pin.captured
            ) {
              (next ??= new Map(before.pins)).delete(key);
              matched -= Number(pin.state === 'matched');
            }
          }

          return next === undefined
            ? before
            : next.size === 0
              ? undefined
              : { ...before, intent: Symbol(), pins: next, matched };
        });
      },
    };
  }

  function batch(): ListSelectionBatch<TRow> | undefined {
    const committed = latest.current;
    if (
      aligned === undefined ||
      committed?.selection !== aligned ||
      !committed.live.ready ||
      committed.verifyFilter?.() === false
    ) {
      return undefined;
    }

    const { live } = committed;

    const verified = align(aligned, live, true);
    // A row that only this check finds gone was still counted for the person: nothing is done on what they did not see.
    if (verified.matched !== verified.pins.size || verified.pins.size !== aligned.pins.size) {
      setSaved((before) => (before === aligned ? verified : before));
      return undefined;
    }

    const keys: string[] = [];
    let inOrder = true;
    let last = -1;
    for (const [key, pin] of verified.pins) {
      inOrder &&= last < pin.index;
      last = pin.index;
      keys.push(key);
    }

    if (!inOrder) {
      keys.sort((a, b) => verified.pins.get(a)!.index - verified.pins.get(b)!.index);
    }

    return makeBatch(
      verified,
      rowsFor(verified, live, keys),
      keys,
      bulkRetry(latest, live.scope, verified.intent, keys),
    );
  }

  function rowBatch(row: TRow): ListSelectionBatch<TRow> {
    // Only a host row-menu adapter calls this, on menu opening, with the current row.
    const { live } = latest.current!;
    const key = keyOf(live)(row);
    const pin = pinRow(row, live);
    const activated = snapshot(live, new Map([[key, pin]]));
    const rows = [row];
    const keys = [key];
    return makeBatch(activated, rows, keys, () => {
      const committed = latest.current;
      const current = committed?.live;
      if (
        current === undefined ||
        !current.ready ||
        current.scope !== live.scope ||
        committed?.verifyFilter?.() === false
      ) {
        return undefined;
      }

      if (activated.rowsKey === current.rowsKey) {
        return matchesWitness(pin, row, current.getRowIdentity) ? rows : undefined;
      }

      const verified = align(activated, current, true);
      return verified.matched === 1 ? rowsFor(verified, current, keys) : undefined;
    });
  }

  return {
    checked,
    count,
    hidden,
    unavailable: checked.size !== count,
    captureReason,
    all: hasAll ? allState : undefined,
    clear,
    toggle,
    set,
    toggleAll,
    hasBlocked,
    checkedRows,
    batch,
    rowBatch,
  };
}
