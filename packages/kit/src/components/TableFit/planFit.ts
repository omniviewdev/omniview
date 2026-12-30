// The fit planner: columns with their widths in, one width per column out. Pure arithmetic, no DOM, no React.
//
// The rules are the design mock's (research chapter 13, T3 to T7; `fitSolve` and `fitPin` in the mock's core.js). A table fits its container.
// A fixed column keeps its natural width and never moves. The flexible columns (text, and the identity column that names the row) share
// what is left: extra width goes to them in proportion to their natural widths; a deficit comes from the text columns first, in proportion
// to what each can give, then from the identity column, and each stops at a floor. There are two floors: the readable floor (the leading
// offset of the text, a measure of text, the trailing inset) holds whenever the columns fit with it; when only the compact floor fits the
// table still fits, with names clipped further; when neither fits the table scrolls sideways, with the readable floors and the identity at
// its full floor. When it scrolls, or even when it does not, the leading utility columns and the identity stay put (they are pinned).
// A column of commands that ends the row (`trailing`) is pinned to the end edge once the table scrolls, so the buttons of a row stay in reach when a region beside the
// page narrows it (the quick view). The mock pins at the start only; the end is the kit's.
// A column whose width the person set (`user`) is counted with the fixed columns, as the mock's solver counts it (`fitSolve`): it takes no part in
// sharing the room and gives none up. It keeps its kind, which the pins are planned from: an identity column the person made wider is still the identity.
// A table that fits fills its container, always: `shareOut` says who takes the room that is left. A width of the person's
// is drawn as they gave it, and nothing is left empty at the end of the table.
//
// What the mock does with the DOM (it measures every cell of every row in a probe) the kit does with numbers: the natural width of a
// flexible column comes from a sample of the rows (`sample.ts`, `fitColumns.ts`), and the planner only sees the result (ruling R9).

/** `fixed` never moves; `flex` is a text column; `id` is the identity column: the one that names the row, clipped last. */
export type FitKind = 'fixed' | 'flex' | 'id';

/** One column as the planner sees it, in px. All widths are cell widths: the cell's own padding is inside them. */
export type FitInput = {
  readonly id: string;
  readonly kind: FitKind;
  /** What the column takes when nothing presses it. For a fixed column, the declared width. */
  readonly natural: number;
  /** The compact floor, a cell width: the narrowest the column goes while the table still fits. Fixed columns: their width. */
  readonly min: number;
  /** The readable floor: the leading offset of the text, a measure of text and the trailing inset. Never above `natural`. */
  readonly read: number;
  /** The identity column's floor when the table scrolls: the full leading offset, text floor and trailing inset, even when its names are shorter. */
  readonly full: number;
  /**
   * The narrowest the person may make the column, a cell width: what a width they give it is held to (`fitInputs`). The planner does not read it; the table does, to hold a width that is dragged outside
   * React to the floor it holds one that is saved to.
   */
  readonly floor: number;
  /** A utility column (selection): it leads the table and is pinned with the identity. */
  readonly utility?: boolean | undefined;
  /** A column of commands that ends the row (the last, `fixed` and with no header word): it sticks to the end edge once the table scrolls. */
  readonly trailing?: boolean | undefined;
  /** The person cannot size this column (`resizable: false`): it takes no slack while another column can, as they would have no way to take it back. */
  readonly locked?: boolean | undefined;
  /** The person set this column's width, and `natural` is it: the column is counted with the fixed columns, whatever its kind, and keeps its kind for the pins. */
  readonly user?: boolean | undefined;
  /** A `fixed` column of words (a place, a state): it takes room that is free, where a number or an age has no use for it. */
  readonly words?: boolean | undefined;
  /** The column draws its own content over its whole width (a time axis). */
  readonly draws?: boolean | undefined;
  /** The width at which nothing of the column is cut, where `natural` is held under it. */
  readonly whole?: number | undefined;
};

export type FitPlan = {
  /** One whole-pixel width per column, in order. */
  readonly widths: readonly number[];
  /** The sum of the widths. */
  readonly total: number;
  /** The columns do not fit even at their compact floors: the table is wider than the container and scrolls sideways. */
  readonly scroll: boolean;
  /** Which floor the flexible columns were held to. */
  readonly floor: 'read' | 'min';
  /** Per column: whether it sticks to the start edge of the scroll region. */
  readonly pinned: readonly boolean[];
  /** Per column: the distance from the start edge at which a pinned column sticks; 0 for the others. */
  readonly offsets: readonly number[];
  /** The column that sticks to the end edge of the scroll region, or -1: the commands that end the row, once the table scrolls and leaves room for the rest. */
  readonly end: number;
};

export type FitOptions = {
  /** Give the room that is left to the columns (`shareOut`). Default true: the table fills its container. */
  readonly stretch?: boolean | undefined;
};

/** What a pinned group must leave for the rest of the table, in px (the mock's matrix floor). */
const PIN_RESERVE = 96;
/** The share of the container a pinned group may take together with its leading columns. */
const PIN_SHARE = 0.5;
/** The identity column pins only when it is within the first five columns. */
const PIN_REACH = 4;
/** The widest a column of words is stretched while another could be, in px. One whose text needs more, or that the person made wider, has what it needs. */
const WORDS_MOST = 640;

type FlexColumn = { readonly index: number; readonly input: FitInput };

/** Shares `room` out by weight, no column going over its `most`: what one leaves goes to the others. Answers what is left. */
function pour(
  real: number[],
  takers: ReadonlyArray<{ readonly index: number; readonly weight: number; readonly most: number }>,
  room: number,
): number {
  let left = room;
  let open = takers.filter(({ index, most, weight }) => weight > 0 && (real[index] ?? 0) < most);
  while (left > 0 && open.length > 0) {
    const weights = open.reduce((total, { weight }) => total + weight, 0);
    const share = left / weights;
    const full = open.filter(
      ({ index, weight, most }) => weight * share >= most - (real[index] ?? 0),
    );
    if (full.length === 0) {
      for (const { index, weight } of open) {
        real[index] = (real[index] ?? 0) + weight * share;
      }

      return 0;
    }

    for (const { index, most } of full) {
      left -= most - (real[index] ?? 0);
      real[index] = most;
    }

    open = open.filter((taker) => !full.includes(taker));
  }

  return left;
}

/**
 * Gives the columns the room that is left once each has what it asks for, all of it, so that the last one ends where the row does. Each step begins where the one before is full, so a pixel more of room moves no column by more
 * than a pixel, and a column that takes a width of the person's where it stands moves none:
 *
 * 1. what is still cut, up to the whole of its longest text;
 * 2. the name, up to `WORDS_MOST`, beside a column that draws (a time axis), which every pixel serves;
 * 3. the other columns of words, up to the same;
 * 4. all of these, evenly;
 * 5. where there are no words but the name's, the name and the numbers, by their widths, which keeps a number near what it is of.
 *
 * The last column has words of its own at most: a wider one would end in nothing. Commands and the selection column take nothing, nor does a column that the person sized or cannot size, while there is another.
 * Answers the columns that took room.
 */
function shareOut(
  columns: readonly FitInput[],
  real: number[],
  room: number,
): readonly FlexColumn[] {
  const all = columns.map((input, index) => ({ index, input }));
  const body = all.filter(({ input }) => input.trailing !== true && input.utility !== true);
  const free = body.filter(({ input }) => input.user !== true && input.locked !== true);
  const last = body.at(-1);
  const inner = free.filter(({ index, input }) => index !== last?.index || input.kind !== 'fixed');
  const wordy = inner.filter(({ input }) => input.kind !== 'fixed' || input.words === true);
  const taker =
    (most: (input: FitInput) => number) =>
    ({ index, input }: FlexColumn) => ({ index, weight: input.natural, most: most(input) });
  const limit = (input: FitInput) => (input.draws === true ? Infinity : WORDS_MOST);

  const lacking = free
    .filter(({ input }) => (input.whole ?? 0) > input.natural)
    .map(({ index, input }) => ({
      index,
      weight: (input.whole ?? 0) - input.natural,
      most: input.whole ?? 0,
    }));
  let left = pour(real, lacking, room);
  const first = wordy.filter(({ input }) => input.kind === 'id' || input.draws === true);
  left = pour(real, first.map(taker(limit)), left);
  left = pour(real, wordy.map(taker(limit)), left);
  const others = wordy.some(({ input }) => input.kind !== 'id');
  const rest = others ? wordy.map(({ index }) => ({ index, weight: 1, most: Infinity })) : [];
  left = pour(real, rest, left);
  left = pour(real, inner.map(taker(() => Infinity)), left);
  if (left > 0) {
    // Nothing is left to share it but what the person sized or cannot size, or the last column.
    const taken = free.at(-1) ?? body.findLast(({ input }) => input.locked !== true) ?? last;
    if (taken !== undefined) {
      real[taken.index] = (real[taken.index] ?? 0) + left;
    }
  }

  return all.filter(({ index, input }) => (real[index] ?? 0) > input.natural);
}

export function planFit(
  columns: readonly FitInput[],
  available: number,
  options: FitOptions = {},
): FitPlan {
  const stretch = options.stretch ?? true;
  if (columns.length === 0) {
    return { widths: [], total: 0, scroll: false, floor: 'read', pinned: [], offsets: [], end: -1 };
  }

  const flex: FlexColumn[] = [];
  let fixedTotal = 0;
  columns.forEach((input, index) => {
    // A fixed column with words of its own gives up what they need over the width it declares, as a text column does.
    if (input.user === true || (input.kind === 'fixed' && input.natural <= input.min)) {
      fixedTotal += input.natural;
    } else {
      flex.push({ index, input });
    }
  });
  const sumOf = (pick: (input: FitInput) => number) =>
    flex.reduce((total, column) => total + pick(column.input), 0);
  const minOf = (input: FitInput) => Math.min(input.natural, input.min);
  const readOf = (input: FitInput) => Math.min(input.natural, input.read);
  const naturalTotal = fixedTotal + sumOf((input) => input.natural);

  // Nothing to fit into yet (the container has not been measured, or is hidden): the columns as they want to be.
  if (!(available > 0)) {
    const widths = columns.map((input) => input.natural);
    // Until the container imposes a limit, keep the leading pins. A table
    // with room then fits its widths without rebuilding its rows.
    return {
      widths,
      total: naturalTotal,
      scroll: false,
      floor: 'read',
      ...pinPlan(columns, widths, Infinity, false),
    };
  }

  const scroll = fixedTotal + sumOf(minOf) > available;
  const floor = fixedTotal + sumOf(readOf) <= available || scroll ? 'read' : 'min';
  const floorOf = (input: FitInput) => (floor === 'read' ? readOf(input) : minOf(input));
  const real = columns.map((input) => input.natural);
  // The columns that take the spare pixels of the rounding: those that shared the room.
  let sharing: readonly FlexColumn[] = flex;

  if (available >= naturalTotal) {
    if (stretch) {
      sharing = shareOut(columns, real, available - naturalTotal);
    }
  } else {
    let need = naturalTotal - available;
    // The text columns give up the deficit first, then the identity column.
    for (const group of [
      flex.filter((column) => column.input.kind !== 'id'),
      flex.filter((column) => column.input.kind === 'id'),
    ]) {
      const room = group.reduce((total, { input }) => total + input.natural - floorOf(input), 0);
      const taken = Math.min(need, room);
      if (taken > 0) {
        for (const { index, input } of group) {
          real[index] = input.natural - ((input.natural - floorOf(input)) * taken) / room;
        }
      }

      need -= taken;
    }
  }

  const widths = wholePixels(
    real,
    sharing,
    scroll ? undefined : Math.round(real.reduce((total, width) => total + width, 0)),
  );
  if (scroll) {
    // A table that scrolls always gives its identity the full floor, so the identity shows its text in every row.
    for (const { index, input } of flex) {
      if (input.kind === 'id') {
        widths[index] = Math.max(widths[index] ?? 0, input.read, input.full);
      }
    }
  }

  const total = widths.reduce((sum, width) => sum + width, 0);
  const pins = pinPlan(columns, widths, available, scroll);
  return {
    widths,
    total,
    scroll,
    floor,
    pinned: pins.pinned,
    offsets: pins.offsets,
    end: pins.end,
  };
}

/** Whole pixels. With a `target` the widths add up to it: the columns with the largest fractions take the spare pixels. */
function wholePixels(
  real: readonly number[],
  sharing: readonly FlexColumn[],
  target: number | undefined,
): number[] {
  const widths = real.map((width) => Math.floor(width));
  if (target === undefined) {
    return real.map((width) => Math.round(width));
  }

  let spare = target - widths.reduce((total, width) => total + width, 0);
  const byFraction = sharing
    .map(({ index }) => ({ index, fraction: (real[index] ?? 0) - (widths[index] ?? 0) }))
    .sort((a, b) => b.fraction - a.fraction || a.index - b.index);
  for (const { index } of byFraction) {
    if (spare <= 0) {
      break;
    }

    widths[index] = (widths[index] ?? 0) + 1;
    spare -= 1;
  }

  return widths;
}

/**
 * Which columns stick to the edges of the scroll region. At the start (13 T7): everything up to the identity column when that takes at most half of
 * the container, else the utility columns and the identity alone while they leave `PIN_RESERVE` px for the rest, else nothing. At the end, once the table
 * scrolls: the column of commands, while it leaves `PIN_RESERVE` px for the rest. When it and the start pins together would leave less, the commands stay
 * and the start pins go: a row whose buttons cannot be reached cannot be used.
 */
function pinPlan(
  columns: readonly FitInput[],
  widths: readonly number[],
  available: number,
  scroll: boolean,
): { pinned: boolean[]; offsets: number[]; end: number } {
  const pinned = columns.map(() => false);
  const offsets = columns.map(() => 0);
  const widthOf = (index: number) => widths[index] ?? 0;
  const identity = columns.findIndex((column) => column.kind === 'id');
  const leading =
    identity < 0 || identity > PIN_REACH
      ? []
      : Array.from({ length: identity + 1 }, (_, index) => index);
  const utility = leading.filter((index) => index === identity || columns[index]?.utility === true);
  const sumOf = (indexes: readonly number[]) =>
    indexes.reduce((total, index) => total + widthOf(index), 0);
  let group: readonly number[] = [];
  if (sumOf(leading) <= available * PIN_SHARE) {
    group = leading;
  } else if (sumOf(utility) <= available - PIN_RESERVE) {
    group = utility;
  }

  const last = columns.length - 1;
  const end =
    scroll && columns[last]?.trailing === true && widthOf(last) <= available - PIN_RESERVE
      ? last
      : -1;
  if (end >= 0 && sumOf(group) + widthOf(end) > available - PIN_RESERVE) {
    group = [];
  }

  let left = 0;
  for (const index of group) {
    pinned[index] = true;
    offsets[index] = left;
    left += widthOf(index);
  }

  return { pinned, offsets, end };
}
