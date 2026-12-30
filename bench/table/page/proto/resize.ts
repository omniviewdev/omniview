// The resize strategies of bench/table's prototypes. They share the gesture (`startDrag`: pointer capture, one step per animation frame), the
// limits (`widths.ts`) and the planner (`planFit.ts`); they differ only in how a width reaches the screen while the pointer moves, and when
// React is asked to commit it. Each takes the table's facts through `ResizeEnv` and reads them when a drag starts, never during a render.
import type {
  MouseEvent as ReactMouseEvent,
  PointerEvent as ReactPointerEvent,
  RefObject,
  TouchEvent as ReactTouchEvent,
} from 'react';
import { flushSync } from 'react-dom';
import type { DataTableFit } from '../../../../packages/kit/src/components/DataTable/types';
import { planFit, type FitInput, type FitPlan } from './planFit';
import { withUserWidths } from './useTableFit';
import { floorOf, MAX_WIDTH, withWidth } from './widths';

/** The table as the last render left it. Written by a layout effect of the table; read by a drag. */
export type Live = {
  /** The columns as the fit takes them, the selection column first when there is one. */
  readonly fitted: ReadonlyArray<{ readonly id: string }>;
  /** The caller's columns. */
  readonly columns: ReadonlyArray<{ readonly id: string; readonly fit: DataTableFit }>;
  /** The planner's inputs before the person's widths. */
  readonly base: readonly FitInput[];
  readonly available: number;
  readonly plan: FitPlan;
  readonly overrides: ReadonlyMap<string, number>;
};

export type ResizeEnv = {
  readonly live: RefObject<Live | null>;
  readonly table: RefObject<HTMLTableElement | null>;
  readonly colgroup: RefObject<HTMLTableColElement | null>;
  readonly guide: RefObject<HTMLDivElement | null>;
  /** Set at the release of a drag that wrote to the DOM by hand: the commit that follows takes the writes back (not before: a commit in the middle of the drag must not). */
  readonly released: { current: boolean };
  readonly setOverrides: (next: ReadonlyMap<string, number>) => void;
};

export type StartPointer = (id: string, event: ReactPointerEvent<HTMLElement>) => void;
export type StartMouse = (
  id: string,
  event: ReactMouseEvent<HTMLElement> | ReactTouchEvent<HTMLElement>,
) => void;

/** The pin slots the table writes (`--_pin-0` to `--_pin-4`). */
const PIN_SLOTS = 5;

function target(env: ResizeEnv, id: string) {
  const live = env.live.current;
  if (live === null) {
    return null;
  }

  const slot = live.fitted.findIndex((column) => column.id === id);
  const column = live.columns.find((candidate) => candidate.id === id);
  if (slot < 0 || column === undefined) {
    return null;
  }

  return { live, slot, width: live.plan.widths[slot] ?? 0, floor: floorOf(column.fit) };
}

/**
 * A drag of one header edge. Captures the pointer on the handle, so every move and the release reach it wherever the pointer goes, and
 * asks for a width at most once per animation frame (`onMove`): the pointer can report faster than the screen draws. `onEnd` gets the width
 * of the release (the width the drag began with when the browser cancelled it), never a stale one.
 */
function startDrag({
  handle,
  event,
  startWidth,
  floor,
  onMove,
  onEnd,
}: {
  readonly handle: HTMLElement;
  readonly event: PointerEvent;
  readonly startWidth: number;
  readonly floor: number;
  readonly onMove: (width: number) => void;
  readonly onEnd: (width: number) => void;
}) {
  // A cancelled pointer-down gives no text selection and no focus change.
  event.preventDefault();
  handle.setPointerCapture(event.pointerId);
  const startX = event.clientX;
  let latest = startX;
  let frame = 0;
  const widthAt = (x: number) =>
    Math.round(Math.min(MAX_WIDTH, Math.max(floor, startWidth + x - startX)));
  const step = () => {
    frame = 0;
    onMove(widthAt(latest));
  };

  const move = (moved: PointerEvent) => {
    latest = moved.clientX;
    if (frame === 0) {
      frame = requestAnimationFrame(step);
    }
  };

  const finish = (ended: PointerEvent) => {
    handle.removeEventListener('pointermove', move);
    handle.removeEventListener('pointerup', finish);
    handle.removeEventListener('pointercancel', finish);
    if (frame !== 0) {
      cancelAnimationFrame(frame);
      frame = 0;
    }

    if (handle.hasPointerCapture(ended.pointerId)) {
      handle.releasePointerCapture(ended.pointerId);
    }

    onEnd(ended.type === 'pointercancel' ? startWidth : widthAt(ended.clientX));
  };

  handle.addEventListener('pointermove', move);
  handle.addEventListener('pointerup', finish);
  handle.addEventListener('pointercancel', finish);
}

// ---- P-A: React state --------------------------------------------------------------------------------------------------------------------

/** The width is state of the table, set once per animation frame. A step re-renders the table (its header, `<col>`s and style); the rows memo-bail. */
export function resizeByState(env: ResizeEnv, flush: 'sync' | 'async'): StartPointer {
  return (id, event) => {
    const t = target(env, id);
    if (t === null) {
      return;
    }

    const commit = (width: number) => {
      env.setOverrides(withWidth(env.live.current?.overrides ?? t.live.overrides, id, width));
    };

    startDrag({
      handle: event.currentTarget,
      event: event.nativeEvent,
      startWidth: t.width,
      floor: t.floor,
      onMove: (width) => {
        if (flush === 'sync') {
          flushSync(() => {
            commit(width);
          });
        } else {
          commit(width);
        }
      },
      onEnd: commit,
    });
  };
}

// ---- P-E: the naive caller ---------------------------------------------------------------------------------------------------------------

/** Every step is a new `columns` array from the parent: the table's inputs change, so its rows render again and the fit starts over. */
export function resizeByColumns(
  env: ResizeEnv,
  onColumnWidth: (id: string, width: number) => void,
): StartPointer {
  return (id, event) => {
    const t = target(env, id);
    if (t === null) {
      return;
    }

    startDrag({
      handle: event.currentTarget,
      event: event.nativeEvent,
      startWidth: t.width,
      floor: t.floor,
      onMove: (width) => {
        onColumnWidth(id, width);
      },
      onEnd: (width) => {
        onColumnWidth(id, width);
      },
    });
  };
}

// ---- P-B: straight to the DOM ------------------------------------------------------------------------------------------------------------

/**
 * The planner runs here, outside React, with the width the pointer asks for put over the person's widths; what changed since the last step is
 * written to the `<col>`s (`style.width`), to the `<table>` (`style.width`) and, only when a pinned column's width moved a later pin, to the pin
 * variables. React commits once, when the pointer is released; its layout effect then takes the hand-written widths back.
 */
export function resizeByDom(env: ResizeEnv): StartPointer {
  return (id, event) => {
    const t = target(env, id);
    const table = env.table.current;
    const cols = env.colgroup.current?.children;
    if (t === null || table === null || cols === undefined) {
      return;
    }

    let last = t.live.plan;
    startDrag({
      handle: event.currentTarget,
      event: event.nativeEvent,
      startWidth: t.width,
      floor: t.floor,
      onMove: (width) => {
        const next = planFit(
          withUserWidths(t.live.base, withWidth(t.live.overrides, id, width)),
          t.live.available,
        );
        for (let slot = 0; slot < next.widths.length; slot += 1) {
          if (next.widths[slot] !== last.widths[slot]) {
            (cols[slot] as HTMLElement).style.width = `${next.widths[slot] ?? 0}px`;
          }
        }

        if (next.total !== last.total) {
          table.style.width = `${next.total}px`;
        }

        for (let slot = 0; slot < PIN_SLOTS; slot += 1) {
          if ((next.offsets[slot] ?? 0) !== (last.offsets[slot] ?? 0)) {
            table.style.setProperty(`--_pin-${slot}`, `${next.offsets[slot] ?? 0}px`);
          }
        }

        last = next;
      },
      onEnd: (width) => {
        env.released.current = true;
        env.setOverrides(withWidth(t.live.overrides, id, width));
      },
    });
  };
}

/** After the commit that follows a drag of `resizeByDom`: the hand-written widths go, the committed plan (the same numbers) stays. */
export function takeBackDomWrites(env: ResizeEnv, plan: FitPlan) {
  if (!env.released.current) {
    return;
  }

  env.released.current = false;
  const table = env.table.current;
  const cols = env.colgroup.current?.children;
  if (table === null || cols === undefined) {
    return;
  }

  for (const col of cols) {
    (col as HTMLElement).style.width = '';
  }

  table.style.width = '';
  // React writes a pin variable only when its own value changed; the drag may have moved it and come back.
  for (let slot = 0; slot < PIN_SLOTS; slot += 1) {
    table.style.setProperty(`--_pin-${slot}`, `${plan.offsets[slot] ?? 0}px`);
  }
}

// ---- P-D: a guide line, one commit at the end --------------------------------------------------------------------------------------------

/** Only the guide line moves (a transform on one element) while the pointer does. At the release the width is committed, once. */
export function resizeAtEnd(env: ResizeEnv): StartPointer {
  return (id, event) => {
    const t = target(env, id);
    const guide = env.guide.current;
    const handle = event.currentTarget;
    const header = handle.closest('th');
    const region = handle.closest('[role="region"]');
    if (t === null || guide === null || header === null || region === null) {
      return;
    }

    // The column's start edge on the screen: its end edge is this plus the width the pointer asks for.
    const left = header.getBoundingClientRect().right - t.width;
    const box = region.getBoundingClientRect();
    guide.style.insetBlockStart = `${box.top}px`;
    guide.style.height = `${box.height}px`;
    guide.style.transform = `translate3d(${left + t.width}px, 0, 0)`;
    guide.hidden = false;
    startDrag({
      handle,
      event: event.nativeEvent,
      startWidth: t.width,
      floor: t.floor,
      onMove: (width) => {
        guide.style.transform = `translate3d(${left + width}px, 0, 0)`;
      },
      onEnd: (width) => {
        guide.hidden = true;
        env.setOverrides(withWidth(t.live.overrides, id, width));
      },
    });
  };
}

// ---- P-C: TanStack Table's own resizing, widths in CSS variables -------------------------------------------------------------------------

/** What of a TanStack table instance the strategy touches. */
export type SizingTable = {
  readonly atoms: {
    readonly columnSizing: {
      readonly get: () => Readonly<Record<string, number>>;
      readonly subscribe: (next: () => void) => { readonly unsubscribe: () => void };
    };
    readonly columnResizing: {
      readonly subscribe: (
        next: (state: { readonly isResizingColumn: false | string }) => void,
      ) => { readonly unsubscribe: () => void };
    };
  };
  readonly setColumnSizing: (
    updater: (old: Record<string, number>) => Record<string, number>,
  ) => void;
  readonly resetColumnSizing: (defaultState?: boolean) => void;
  readonly getFlatHeaders: () => ReadonlyArray<{
    readonly column: { readonly id: string };
    readonly getResizeHandler: () => (event: unknown) => void;
  }>;
};

/** The person's widths in TanStack's state, held to the same limits as every other strategy. */
function fromSizing(live: Live, sizing: Readonly<Record<string, number>>): Map<string, number> {
  const widths = new Map<string, number>();
  for (const column of live.columns) {
    const size = sizing[column.id];
    if (size !== undefined) {
      widths.set(column.id, Math.round(Math.min(MAX_WIDTH, Math.max(floorOf(column.fit), size))));
    }
  }

  return widths;
}

/** The TanStack pattern: the widths of every column (and the table's, and the pins') as custom properties of the `<table>`, written with `setProperty`. */
function writeVars(
  table: HTMLTableElement,
  fitted: ReadonlyArray<{ readonly id: string }>,
  plan: FitPlan,
) {
  for (let slot = 0; slot < fitted.length; slot += 1) {
    table.style.setProperty(
      `--col-${fitted[slot]?.id ?? slot}-size`,
      String(plan.widths[slot] ?? 0),
    );
  }

  table.style.setProperty('--_table-width', `${plan.total}px`);
  for (let slot = 0; slot < PIN_SLOTS; slot += 1) {
    table.style.setProperty(`--_pin-${slot}`, `${plan.offsets[slot] ?? 0}px`);
  }
}

/** Plan from TanStack's sizing state and write it. Called for every change of the state, and after every commit (a commit may change the container or the data). */
export function applySizing(env: ResizeEnv, table: SizingTable) {
  const live = env.live.current;
  const element = env.table.current;
  if (live === null || element === null) {
    return;
  }

  const plan = planFit(
    withUserWidths(live.base, fromSizing(live, table.atoms.columnSizing.get())),
    live.available,
  );
  writeVars(element, live.fitted, plan);
}

/** Start of a drag: TanStack's own handler, after the width the column has now is put in its state (it would otherwise start from the column's default size). */
export function resizeByTanstack(env: ResizeEnv, table: SizingTable): StartMouse {
  return (id, event) => {
    const t = target(env, id);
    const header = table.getFlatHeaders().find((candidate) => candidate.column.id === id);
    if (t === null || header === undefined) {
      return;
    }

    table.setColumnSizing((old) => ({ ...old, [id]: t.width }));
    header.getResizeHandler()(event);
  };
}

/** Subscribe the DOM writer to the sizing state, and tell React once when the drag ends. */
export function connectTanstack(env: ResizeEnv, table: SizingTable): () => void {
  let resizing = false;
  const sizing = table.atoms.columnSizing.subscribe(() => {
    applySizing(env, table);
  });
  const resize = table.atoms.columnResizing.subscribe((state) => {
    const now = state.isResizingColumn !== false;
    const ended = resizing && !now;
    resizing = now;
    const live = env.live.current;
    if (ended && live !== null) {
      env.setOverrides(fromSizing(live, table.atoms.columnSizing.get()));
    }
  });
  return () => {
    sizing.unsubscribe();
    resize.unsubscribe();
  };
}
