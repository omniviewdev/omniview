// From what a column declares and what a sample of its rows measured to the numbers the planner takes. The floors are the mock's
// (13 T3, T4): a measure of TEXT, "after ALL the content around the text": 160 px of text for the identity column and 72 px for the other
// text columns, plus the leading offset (the cell inset, a tile, its gap) and the trailing inset; the compact floor is the same amounts
// without the leading offset. A fixed column's width is declared, not measured.
import type { FitInput, FitKind } from './planFit';
import type { ColumnSample, TextMeasurer } from './sample';

/** The cell inset on each side, in px. */
export const CELL_INSET = 10;
/** The inset at the outer edge of the first and the last column, in px. */
export const EDGE_INSET = 12;
/** What the sort button adds to a header: the gap and the 12 px arrow. */
export const SORT_AFFORDANCE = 4 + 12;
/** What an owner's mark adds to a header: the 16 px box and the gap. */
export const MARK_ROOM = 16 + 4;
/** Text floors, in px of text: the identity column clips last, down to 160; the other text columns down to 72. */
export const FIT_FLOOR = { flex: 72, id: 160 } as const;
/** No column wants more than this, whatever its longest name (the mock's cap). */
export const FIT_CAP = 520;
/** The start of a cut value that stays beside its kept end and the ellipsis, in px. */
export const HEAD_MIN = 24;
/** The narrowest a text column goes when the person sizes it, as a cell width in px: the mock's floors (`columns.floor`), 160 for the identity column and 72 for the others. */
export const USER_FLOOR = { flex: 72, id: 160 } as const;

/** What a column declares for the planner. */
export type FitColumnDeclaration = {
  readonly id: string;
  readonly kind: FitKind;
  /** The header text, one noun. */
  readonly header: string;
  readonly sortable: boolean;
  /** A utility column (selection): it leads the table and is pinned with the identity. */
  readonly utility?: boolean | undefined;
  /** A column of commands that ends the row: the last, fixed, with no header word. It sticks to the end edge once the table scrolls. */
  readonly trailing?: boolean | undefined;
  /** The person cannot size it (`resizable: false`). */
  readonly locked?: boolean | undefined;
  /** `fixed`: the width of the cell in px. */
  readonly width?: number | undefined;
  /**
   * The width the person gave the column, in px: the column takes it, never less than its floor (`USER_FLOOR` for a text column, the width it
   * declares for a fixed one, and what its header needs), and is counted with the fixed columns whatever its kind. A column that has one is not
   * measured: there is no text to sample.
   */
  readonly user?: number | undefined;
  /** The column draws its own header (a time axis) and has no text to measure: a flexible one takes its declared width when nothing presses it. */
  readonly draws?: boolean | undefined;
  /** The header draws its owner's mark before the word. A `fixed` column with one is at least as wide as its header. */
  readonly mark?: boolean | undefined;
  /** A `fixed` column of words, whose text is measured: it is never narrower than `width`, and has room for its longest text before any other column has more than it needs. */
  readonly words?: boolean | undefined;
  /** A flexible column whose text is a stand-in for what it draws, which can be shorter (a key to sort by): it asks for no more than the cap, however long that text is. */
  readonly guessed?: boolean | undefined;
  /** A flexible column: what sits between the cell inset and the text (a tile and its gap), in px. */
  readonly lead?: number | undefined;
  /** A flexible column: what sits after the text beyond the cell inset (a copy button, a trailing chip), in px. */
  readonly trail?: number | undefined;
};

/** What a column's header needs: its word, the sort affordance and the two insets. A header clips for no column, so no width is under it. */
function headerWidth(
  column: FitColumnDeclaration,
  measure: TextMeasurer,
  insetStart: number,
  insetEnd: number,
): number {
  return (
    Math.ceil(measure(column.header, 'text')) +
    (column.sortable ? SORT_AFFORDANCE : 0) +
    (column.mark === true ? MARK_ROOM : 0) +
    insetStart +
    insetEnd
  );
}

/** The planner's input for every column, in order. `samples` holds the measured text of the flexible columns, by column id. */
export function fitInputs(
  declared: readonly FitColumnDeclaration[],
  samples: ReadonlyMap<string, ColumnSample>,
  measure: TextMeasurer,
): FitInput[] {
  const last = declared.length - 1;
  const ellipsis = measure('\u2026', 'text');
  return declared.map((column, index) => {
    const insetStart = index === 0 ? EDGE_INSET : CELL_INSET;
    const insetEnd = index === last ? EDGE_INSET : CELL_INSET;
    const header = headerWidth(column, measure, insetStart, insetEnd);
    // The narrowest a width of the person's goes, whatever the column has now. A fixed cell does not clip, so a fixed column only grows from the width it declares.
    const floor =
      column.kind === 'fixed'
        ? Math.max(column.width ?? 0, header)
        : Math.max(USER_FLOOR[column.kind], header);
    if (column.user !== undefined) {
      // The person's width, in whole pixels.
      const width = Math.max(floor, Math.round(column.user));
      return {
        id: column.id,
        kind: column.kind,
        natural: width,
        min: width,
        read: width,
        full: width,
        floor,
        utility: column.utility,
        trailing: column.trailing,
        user: true,
      };
    }

    if (column.kind === 'fixed') {
      // Another's column is given a width before its header is known to fit it: the word can widen it, and nothing else does.
      const width =
        column.mark === true ? Math.max(column.width ?? 0, header) : (column.width ?? 0);
      const text = column.words === true ? (samples.get(column.id)?.textWidth ?? 0) : 0;
      const whole =
        text === 0
          ? width
          : Math.max(
              width,
              Math.ceil(insetStart + (column.lead ?? 0) + text + (column.trail ?? 0) + insetEnd),
            );
      return {
        id: column.id,
        kind: column.kind,
        natural: Math.max(width, Math.min(FIT_CAP, whole)),
        min: width,
        read: width,
        full: width,
        floor,
        utility: column.utility,
        trailing: column.trailing,
        locked: column.locked,
        words: column.words,
        whole,
      };
    }

    const lead = insetStart + (column.lead ?? 0);
    const trail = insetEnd + (column.trail ?? 0);
    const sample = samples.get(column.id) ?? { textWidth: 0, tailWidth: 0 };
    // A value cut in the middle keeps its end: the floor never takes less than the end, an ellipsis and the start of it.
    const kept = sample.tailWidth > 0 ? sample.tailWidth + ellipsis + HEAD_MIN : 0;
    const text = Math.max(FIT_FLOOR[column.kind], kept);
    const asked = Math.max(header, lead + sample.textWidth + trail);
    const whole = column.guessed === true ? Math.min(FIT_CAP, asked) : asked;
    const natural =
      column.draws && column.width ? Math.max(header, column.width) : Math.min(FIT_CAP, whole);
    const min = Math.min(natural, Math.max(text, header));
    const read = Math.max(min, Math.min(natural, Math.max(Math.ceil(lead + text + trail), header)));
    const full = Math.max(read, Math.ceil(lead + text + trail));
    return {
      id: column.id,
      kind: column.kind,
      natural,
      min,
      read,
      full,
      floor,
      utility: column.utility,
      locked: column.locked,
      draws: column.draws,
      whole,
    };
  });
}
