import { useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react';
import type { DataTableProps } from '../DataTable/types';
import { fitInputs, type FitColumnDeclaration } from './fitColumns';
import { planFit, type FitInput, type FitPlan } from './planFit';
import {
  createTextMeasurer,
  longestIndexes,
  measureSample,
  mergeSamples,
  sampleIndexes,
  SAMPLE_HEAD,
  SAMPLE_TAIL,
  warmTextMeasurer,
  type ColumnSample,
  type FitFont,
  type SampledColumn,
  type TextMeasurer,
} from './sample';

/** A column as the table hands it to the fit: what it declares and how to read its text. */
export type FitColumn<TRow> = FitColumnDeclaration &
  Omit<SampledColumn<TRow>, 'id'> & {
    /**
     * The object the column stands for, when the fit's column is one made for a render (the table builds them again whenever its list of columns
     * or its widths change): what the fit learns about a column, the widest text it has measured and the rows that hold its longest text, is kept
     * under this object, so a list that gains or loses another column does not make the rest forget. Absent: the column itself.
     */
    readonly source?: WeakKey | undefined;
  };

export type TableFitOptions<TRow> = {
  readonly initialFit?: DataTableProps<TRow>['initialFit'];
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
};

// Before the first layout there is no font to measure with, and a test without a canvas has none at all: seven pixels a character. Each table
// has a measurer of its own (what the fit remembers is kept by measurer), so this makes one.
const estimator = (): TextMeasurer => (text) => text.length * 7;

/** The font of each face, as a canvas wants it, read from what the scope element is drawn in. */
function faces(size: number, family: string, weight: string): Record<FitFont, string> {
  return {
    text: `${weight} ${size}px ${family}`,
    // The second line of a cell is 12 px beside a 13 px text: the same ratio at any text size.
    small: `${weight} ${(size * 12) / 13}px ${family}`,
  };
}

// The pages whose engine has been made to set its text up (`warmTextMeasurer`): the first `measureText` of a page costs 3 to 4.5 ms, once.
const warmed = new WeakSet<Document>();

function canvasContext(doc: Document) {
  const canvas = doc.createElement('canvas');
  try {
    return canvas.getContext('2d');
  } catch {
    return null;
  }
}

function sameSamples(
  a: ReadonlyMap<string, ColumnSample> | undefined,
  b: ReadonlyMap<string, ColumnSample>,
): boolean {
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

// What the fit remembers, and under what. Nothing here is kept per list of columns: a list changes whenever the person shows, hides or moves a
// column, and the columns that stayed must not measure again from nothing.
//
// The widest sample a column has had with ONE measurer: a width only grows while the user scrolls (a column does not shrink and grow again as
// rows come into view). It is kept by the measurer, because the widths of another measurer are not widths of this text: before the first layout
// the table measures with an estimate (seven pixels a character, wider than most faces), then with the canvas in the face it is drawn in, and
// again when the fonts have loaded or the text size changed. A width of the estimate that stayed as the widest ever seen left the columns too
// wide for good. A table has a measurer of its own, so a column that two tables share (one list of columns, two tables of different rows) is
// remembered for each. The merge only ever takes a maximum, so reading it twice in a render (strict mode, a render that is thrown away) gives
// the same answer.
const widest = new WeakMap<TextMeasurer, WeakMap<WeakKey, ColumnSample>>();
// The samples the measurer gave the table last, so that a reading that grew nothing is the same map and the plan is not made again.
const latest = new WeakMap<TextMeasurer, ReadonlyMap<string, ColumnSample>>();
// The rows that hold the longest text of a column, by the rows they were found in and the column: the pass over every row that finds them is
// the one cost of the fit that grows with the rows, and it is made once for a column and an array of rows.
const longestByRows = new WeakMap<readonly unknown[], WeakMap<WeakKey, readonly number[]>>();

function sourceOf<TRow>(column: FitColumn<TRow>): WeakKey {
  return column.source ?? column;
}

function grow<TRow>(
  columns: ReadonlyArray<FitColumn<TRow>>,
  measure: TextMeasurer,
  fresh: ReadonlyMap<string, ColumnSample>,
): ReadonlyMap<string, ColumnSample> {
  let remembered = widest.get(measure);
  if (remembered === undefined) {
    remembered = new WeakMap();
    widest.set(measure, remembered);
  }

  const before = new Map<string, ColumnSample>();
  for (const column of columns) {
    const sample = remembered.get(sourceOf(column));
    if (sample !== undefined) {
      before.set(column.id, sample);
    }
  }

  const next = mergeSamples(before, fresh);
  for (const column of columns) {
    const sample = next.get(column.id);
    if (sample !== undefined) {
      remembered.set(sourceOf(column), sample);
    }
  }

  const previous = latest.get(measure);
  if (previous !== undefined && sameSamples(previous, next)) {
    return previous;
  }

  latest.set(measure, next);
  return next;
}

/** The rows that hold the longest text of each column, found in one pass over the rows for the columns that have not been read in these rows yet. */
function longestRows<TRow>(
  rows: readonly TRow[],
  columns: ReadonlyArray<FitColumn<TRow>>,
): ReadonlyMap<string, readonly number[]> {
  let known = longestByRows.get(rows);
  if (known === undefined) {
    known = new WeakMap();
    longestByRows.set(rows, known);
  }

  const unread = columns.filter((column) => !known.has(sourceOf(column)));
  if (unread.length > 0) {
    const found = longestIndexes(rows, unread);
    for (const column of unread) {
      known.set(sourceOf(column), found.get(column.id) ?? []);
    }
  }

  return new Map(columns.map((column) => [column.id, known.get(sourceOf(column)) ?? []]));
}

/** What the fit gives the table: the plan, and the inputs it was made from (what each column wants, before the container's width is shared out). */
export type TableFit = { readonly plan: FitPlan; readonly inputs: FitInput[] };

/**
 * The column widths of a table (R9): declared widths for the fixed columns, a SAMPLED measurement for the flexible ones, one plan for the
 * container's width. The sample is the first and the last rows, the rows in view and the rows that hold the longest strings of each column
 * (found once for the rows, wherever they are, not for every window). It is measured when the rows, the window or the columns change, and
 * a width only grows from one measurement to the next with the same measurer. The plan is arithmetic over those numbers and runs for every
 * change of container width. A column that has a width of the person's (`user`) is not measured at all.
 */
export function useTableFit<TRow>({
  columns,
  rows,
  window,
  available,
  scope,
  epoch,
  initialFit,
}: TableFitOptions<TRow>): TableFit {
  const hint = useRef(initialFit);
  const [measure, setMeasure] = useState<TextMeasurer>(() => {
    if (!initialFit || typeof document === 'undefined') {
      return estimator();
    }

    const context = canvasContext(document);
    return context
      ? createTextMeasurer(faces(initialFit.fontSize, initialFit.fontFamily, '400'), context)
      : estimator();
  });

  useLayoutEffect(() => {
    const element = scope.current;
    if (element === null) {
      return undefined;
    }

    const doc = element.ownerDocument;
    const style = getComputedStyle(element);

    // A canvas keeps the face it resolved when its font was set, so a face that arrived since is only seen by a canvas that sets its font
    // again: every later reading makes a new one (a canvas is cheap beside the sample it measures).
    let live = true;
    const read = () => {
      const context = canvasContext(doc);
      if (!context) {
        return;
      }

      const current = faces(
        Number.parseFloat(style.fontSize) || 13,
        style.fontFamily || 'sans-serif',
        style.fontWeight,
      );
      if (!warmed.has(doc)) {
        warmed.add(doc);
        warmTextMeasurer(current, context);
      }

      setMeasure(() => createTextMeasurer(current, context));
    };

    // Trust the hint only for the first commit. A later density change or
    // Activity reconnect must measure afresh even if the font changes back.
    const initial = hint.current;
    hint.current = undefined;
    if (
      !initial ||
      doc !== document ||
      initial.fontSize !== Number.parseFloat(style.fontSize) ||
      initial.fontFamily !== style.fontFamily ||
      style.fontWeight !== '400'
    ) {
      read();
    }

    // A face that was not loaded measured as its fallback, and layout asks for a face only after the first paint, so the measure is made
    // again when the faces are in. `ready` is what says so in every engine: a face that layout asks for starts a load (`loading`), and
    // WebKit never sends `loadingdone` for it, so a table that waited for that event stayed in the fallback's widths for good.
    const fonts = element.ownerDocument.fonts as FontFaceSet | undefined;
    const whenLoaded = () => {
      void fonts?.ready.then(() => {
        if (live) {
          read();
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

  // Only columns of words are measured: another fixed column has the width it declares, and a column the person sized the width they gave.
  const flexible = useMemo(
    () =>
      columns.filter(
        (column) => (column.kind !== 'fixed' || column.words === true) && column.user === undefined,
      ),
    [columns],
  );
  // When head and tail meet, ranking strings can only select rows already in the sample.
  const longest = useMemo(
    () => (rows.length <= SAMPLE_HEAD + SAMPLE_TAIL ? undefined : longestRows(rows, flexible)),
    [rows, flexible],
  );
  // grow keeps the maximum, so the fixed sample and overlapping rows cannot add anything
  // on a scroll. Reset the interval whenever the data, column readers or font changes.
  const sampleWindow = useMemo(() => {
    let previous: TableFitOptions<TRow>['window'];
    let samples: ReadonlyMap<string, ColumnSample> | undefined;
    return (visible: TableFitOptions<TRow>['window']) => {
      if (samples === undefined) {
        samples = grow(
          columns,
          measure,
          measureSample(rows, sampleIndexes(rows.length, visible), flexible, measure, longest),
        );
      } else if (visible !== undefined) {
        const first = Math.max(SAMPLE_HEAD, visible.first);
        const last = Math.min(rows.length - SAMPLE_TAIL - 1, visible.last);
        const entering: number[] = [];
        for (let i = first; i <= last; i += 1) {
          if (previous === undefined || i < previous.first || i > previous.last) {
            entering.push(i);
          }
        }

        if (entering.length > 0) {
          samples = grow(columns, measure, measureSample(rows, entering, flexible, measure));
        }
      }

      previous = visible;
      return samples;
    };
  }, [rows, columns, flexible, longest, measure]);
  const samples = sampleWindow(window);
  const inputs = useMemo(() => fitInputs(columns, samples, measure), [columns, samples, measure]);
  const plan = useMemo(() => planFit(inputs, available), [inputs, available]);
  return useMemo(() => ({ plan, inputs }), [plan, inputs]);
}
