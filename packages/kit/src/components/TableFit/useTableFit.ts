import { useLayoutEffect, useMemo, useState, type RefObject } from 'react';
import { fitInputs, FIT_FLOOR, type FitColumnDeclaration } from './fitColumns';
import { recallPlan, rememberPlan } from './planMemory';
import { planFit, type FitPlan } from './planFit';
import {
  createTextMeasurer,
  longestIndexes,
  measureSample,
  mergeSamples,
  sampleIndexes,
  type ColumnSample,
  type FitFont,
  type SampledColumn,
  type TextMeasurer,
} from './sample';

/** A column as the table hands it to the fit: what it declares and how to read its text. */
export type FitColumn<TRow> = FitColumnDeclaration & Omit<SampledColumn<TRow>, 'id'>;

export type TableFitOptions<TRow> = {
  readonly columns: ReadonlyArray<FitColumn<TRow>>;
  readonly rows: readonly TRow[];
  /** The rows mounted now. They join the sample, so a column is measured on what the person sees. */
  readonly window: { readonly first: number; readonly last: number } | undefined;
  /** The width the columns share, in px; 0 until the container has been measured. */
  readonly available: number;
  /** The element whose font the text is measured in. */
  readonly scope: RefObject<Element | null>;
  /** Changes when something that changes text widths from outside did (a text size, a row height); it makes the measurer read the font again. */
  readonly epoch: number;
  /**
   * Names the list the table draws: the table then keeps ONE plan for as long as it is drawn, so that no column moves when its rows arrive. The plan opens on what the rows of this list measured the last time it was drawn, or, on a first visit, on the floors the
   * columns declare; what the rows measure now is kept for the next time. Without it the plan follows the rows.
   */
  readonly planKey?: string | undefined;
};

// Before the first layout there is no font to measure with, and a test without a canvas has none at all: seven pixels a character.
const estimate: TextMeasurer = (text) => text.length * 7;

/** The font of each face, as a canvas wants it, read from what the scope element is drawn in. */
function fontsOf(scope: Element): Record<FitFont, string> {
  const style = getComputedStyle(scope);
  const size = Number.parseFloat(style.fontSize) || 13;
  const family = style.fontFamily || 'sans-serif';
  return {
    text: `${style.fontWeight} ${size}px ${family}`,
    // The second line of a cell is 12 px beside a 13 px text: the same ratio at any text size.
    small: `${style.fontWeight} ${(size * 12) / 13}px ${family}`,
    mono: `${style.fontWeight} ${size}px monospace`,
  };
}

function canvasContext(scope: Element) {
  const canvas = scope.ownerDocument.createElement('canvas');
  try {
    return canvas.getContext('2d');
  } catch {
    return null;
  }
}

function sameSamples(a: ReadonlyMap<string, ColumnSample> | undefined, b: ReadonlyMap<string, ColumnSample>): boolean {
  if (a?.size !== b.size) {
    return false;
  }

  for (const [id, sample] of b) {
    const before = a.get(id);
    if (before?.textWidth !== sample.textWidth || before.tailWidth !== sample.tailWidth) {
      return false;
    }
  }

  return true;
}

// The widest sample each list of columns has had with ONE measurer: a width only grows while the user scrolls (a column does not shrink and
// grow again as rows come into view). It is keyed by the list of columns, so a new list measures again from nothing, and by the measurer,
// because the widths of another measurer are not widths of this text: before the first layout the table measures with an estimate (seven
// pixels a character, wider than most faces), then with the canvas in the face it is drawn in, and again when the fonts have loaded or the
// text size changed. A width of the estimate that stayed as the widest ever seen left the columns too wide for good. The merge only ever
// takes a maximum, so reading it twice in a render (strict mode, a render that is thrown away) gives the same answer.
const widest = new WeakMap<readonly unknown[], { readonly measure: TextMeasurer; readonly samples: ReadonlyMap<string, ColumnSample> }>();

function grow(columns: readonly unknown[], measure: TextMeasurer, fresh: ReadonlyMap<string, ColumnSample>): ReadonlyMap<string, ColumnSample> {
  const remembered = widest.get(columns);
  const before = remembered?.measure === measure ? remembered.samples : undefined;
  const next = mergeSamples(before, fresh);
  if (before !== undefined && sameSamples(before, next)) {
    return before;
  }

  widest.set(columns, { measure, samples: next });
  return next;
}

/**
 * The column widths of a table (R9): declared widths for the fixed columns, a SAMPLED measurement for the flexible ones, one plan for the
 * container's width. The sample is the first and the last rows, the rows in view and the rows that hold the longest strings of each column
 * (found once for the rows, wherever they are, not for every window). It is measured when the rows, the window or the columns change, and
 * a width only grows from one measurement to the next with the same measurer. The plan is arithmetic over those numbers and runs for every
 * change of container width.
 */
export function useTableFit<TRow>({ columns, rows, window, available, scope, epoch, planKey }: TableFitOptions<TRow>): FitPlan {
  const [measure, setMeasure] = useState<TextMeasurer>(() => estimate);
  // Whether the measure is the one the text is drawn with (the canvas), or the table has no canvas to wait for: only then are the widths worth keeping for the next visit.
  const [measured, setMeasured] = useState(false);

  useLayoutEffect(() => {
    const element = scope.current;
    const first = element === null ? null : canvasContext(element);
    // A page without a canvas (a test) keeps the estimate and has no faces to wait for.
    if (element === null || first === null) {
      setMeasured(true);
      return undefined;
    }

    // A canvas keeps the face it resolved when its font was set, so a face that arrived since is only seen by a canvas that sets its font
    // again: every later reading makes a new one (a canvas is cheap beside the sample it measures).
    let live = true;
    const read = (context: CanvasRenderingContext2D | null) => {
      if (context !== null) {
        setMeasure(() => createTextMeasurer(fontsOf(element), context));
        setMeasured(true);
      }
    };

    read(first);
    // A face that was not loaded measured as its fallback, and layout asks for a face only after the first paint, so the measure is made
    // again when the faces are in. `ready` is what says so in every engine: a face that layout asks for starts a load (`loading`), and
    // WebKit never sends `loadingdone` for it, so a table that waited for that event stayed in the fallback's widths for good.
    const fonts = element.ownerDocument.fonts as FontFaceSet | undefined;
    const whenLoaded = () => {
      void fonts?.ready.then(() => {
        if (live) {
          read(canvasContext(element));
        }
      });
    };

    if (fonts?.status === 'loading') {
      whenLoaded();
    }

    fonts?.addEventListener('loading', whenLoaded);
    return () => {
      live = false;
      fonts?.removeEventListener('loading', whenLoaded);
    };
  }, [scope, epoch]);

  // Only the flexible columns are measured: a fixed column has the width it declares.
  const flexible = useMemo(() => columns.filter((column) => column.kind !== 'fixed'), [columns]);
  const longest = useMemo(() => longestIndexes(rows, flexible), [rows, flexible]);
  const first = window?.first;
  const last = window?.last;
  const samples = useMemo(() => {
    const visible = first === undefined || last === undefined ? undefined : { first, last };
    return grow(columns, measure, measureSample(rows, sampleIndexes(rows.length, visible), flexible, measure, longest));
  }, [rows, columns, flexible, longest, first, last, measure]);
  // A table with a list's key plans from the samples it opened on, never from the rows it has now: a plan that followed the rows would move the columns the frame they arrive.
  const planned = useHeldSamples(planKey, columns, samples, rows.length > 0 && measured);
  const inputs = useMemo(() => fitInputs(columns, planned, measure), [columns, planned, measure]);
  return useMemo(() => planFit(inputs, available), [inputs, available]);
}


/** What a column that has not been measured takes: the floor of its text, the same for every list, so that a table that has not seen its rows is planned as the declared columns want to be. */
function floorSamples(columns: readonly FitColumnDeclaration[]): ReadonlyMap<string, ColumnSample> {
  const floors = new Map<string, ColumnSample>();
  for (const column of columns) {
    if (column.kind !== 'fixed') {
      floors.set(column.id, { textWidth: FIT_FLOOR[column.kind], tailWidth: 0 });
    }
  }

  return floors;
}

/**
 * The samples a plan is made from. With no key, the measured ones. With a key, the ones the table opened on (what this list measured last time, else the floors of its columns), for as long as the columns are those: the measured ones are written down
 * for the next visit once they are of the real text. The key of a list of columns includes their ids, so a list drawn with other columns opens on its own.
 */
function useHeldSamples(
  planKey: string | undefined,
  columns: readonly FitColumnDeclaration[],
  measured: ReadonlyMap<string, ColumnSample>,
  keep: boolean,
): ReadonlyMap<string, ColumnSample> {
  const key = planKey === undefined ? undefined : `${planKey}\u0000${columns.map((column) => column.id).join('\u0001')}`;
  const [opened, setOpened] = useState(() => ({ key, samples: key === undefined ? undefined : (recallPlan(key) ?? floorSamples(columns)) }));
  let held = opened;
  if (opened.key !== key) {
    held = { key, samples: key === undefined ? undefined : (recallPlan(key) ?? floorSamples(columns)) };
    setOpened(held);
  }

  useLayoutEffect(() => {
    if (key !== undefined && keep) {
      rememberPlan(key, measured);
    }
  }, [key, keep, measured]);
  return held.samples ?? measured;
}
