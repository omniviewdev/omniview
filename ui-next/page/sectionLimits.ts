import type { DetailSection } from '@omniviewdev/runtime/ui/pages/v1';

// What a view may draw of the sections that hold rows. A plugin's rows are data from outside, so what the page mounts is bounded here, before a row is mapped or a node is made: a section over its limit shows its first rows and a fixed line says how many
// it left out. The numbers are four times what the first-party pages produce (a Details card of about 25 pairs, a list of at most 50 rows, a table of about 100 rows of 7 columns), and the same for every plugin.

export const SECTION_LIMITS = Object.freeze({
  /** The sections of one view. */
  sections: 64,
  /** The pairs of a key-value section. */
  pairs: 128,
  /** The rows of a list section. */
  listRows: 200,
  /** The units of a list row's note: the longest message a resource's condition states. */
  note: 32_768,
  /** The rows of a table section. */
  tableRows: 500,
  /** The columns of a table section. */
  columns: 24,
  /** The cells of every section of a view together (a pair is one, a list row is three, a table row is its columns): a view that asks for more has its first sections drawn whole and its later ones cut. */
  cells: 10_000,
  /** The series of a chart: more are not told apart by their colours. */
  series: 24,
  /** The points of one series, far past the pixels of a plot: its latest are kept. */
  points: 10_000,
  /** The points of every chart of a view together: one chart at both limits fits. */
  viewPoints: 250_000,
});

/** What the limits cut of one section: how many rows and columns were left out. */
export type Cut = {
  readonly hiddenRows: number;
  readonly hiddenColumns: number;
  /** The lines of a chart that were left out. */
  readonly hiddenSeries?: number | undefined;
  /** The first points of a chart were left out. */
  readonly earlier?: boolean | undefined;
  /** The series of a stack that has too many to be drawn: without some of them its bars would be shorter than the amounts. */
  readonly unstackable?: number | undefined;
  /** The charts before this one used up the points of the view, so it is not drawn. */
  readonly spent?: boolean | undefined;
};

export type LimitedSections = {
  /** The page's own value of each section, the first `SECTION_LIMITS.sections` of them, without the ones that have no cell left to draw. A section of a kind that holds no rows is the plugin's own object. */
  readonly sections: readonly DetailSection[];
  /** For a section the limits cut, by the page's own value of it. */
  readonly cuts: ReadonlyMap<DetailSection, Cut>;
};

/** A member of an object, only when it is an own data property: a getter is not run and a member that is not enumerable is not there. */
export function own(object: unknown, name: string): unknown {
  if (typeof object !== 'object' || object === null) {
    return undefined;
  }

  const found = Object.getOwnPropertyDescriptor(object, name);
  return found?.enumerable === true && 'value' in found ? found.value : undefined;
}

/** How many cells one row of a section can mount: a pair is one, a list row its state, its title and its trailing value, a table row one for each column. */
const CELLS_OF_LIST_ROW = 3;

/** What every section has. */
const COMMON = ['id', 'title', 'count', 'action', 'priority', 'placement', 'covers'] as const;

/**
 * The members the page reads of each kind of section, besides its kind, and, for a kind that holds rows, its rows and its columns. The page's own value of a section holds these and no other member: it is what every later reader (`hasContent`, the
 * columns, the card) reads, so nothing after `limitSections` touches the plugin's object. A kind that is not here is not a kind of this contract, and the section is left out.
 */
const MEMBERS: Readonly<Record<string, readonly string[]>> = Object.freeze({
  kv: [...COMMON, 'columns', 'labelWidth'],
  list: [...COMMON, 'meta'],
  table: [...COMMON, 'getRowKey', 'lines', 'groupStart'],
  tags: [...COMMON, 'items', 'visible'],
  stats: [...COMMON, 'items', 'columns'],
  meters: [...COMMON, 'items'],
  bar: [...COMMON, 'label', 'parts', 'max', 'legend'],
  chart: [
    ...COMMON,
    'label',
    'series',
    'range',
    'format',
    'min',
    'max',
    'thresholds',
    'height',
    'needsSource',
    'loading',
  ],
  buckets: [
    ...COMMON,
    'label',
    'bucketMs',
    'series',
    'range',
    'format',
    'max',
    'thresholds',
    'height',
  ],
  donut: [...COMMON, 'label', 'parts', 'center', 'centerNote', 'legend'],
});

/** The words of a section whose kind cannot be read, already told of: one line however many a plugin gives. */
let toldOfKind = false;

/** Forgets what was told of, so that a test starts from nothing. */
export function forgetKindRefusal(): void {
  toldOfKind = false;
}

/** The lists already taken, by the plugin's array: a table keeps its rows and its columns while the plugin gives the same arrays, so the page hands it the same lists. */
const taken = new WeakMap<
  readonly unknown[],
  { readonly limit: number; readonly length: number; readonly list: readonly unknown[] }
>();

/** The first `limit` members of a list, taken with the language's own `slice` (the plugin's array may say another): nothing when it is not a list or cannot be read. */
export function firstOf(value: unknown, limit: number): readonly unknown[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }

  const kept = taken.get(value);
  if (kept?.limit === limit && kept.length === value.length) {
    return kept.list;
  }

  try {
    const list = Array.prototype.slice.call<readonly unknown[], [number, number], unknown[]>(
      value,
      0,
      limit,
    );
    taken.set(value, { limit, length: value.length, list });
    return list;
  } catch {
    return undefined;
  }
}

/** The members the page reads of a series that it cuts, besides its points. */
const OF_SERIES = ['id', 'label', 'tone', 'area', 'dashed'] as const;

/** The series already cut, by the list they were cut from and how: a chart is prepared again only for a new list. */
const cutSeries = new WeakMap<readonly unknown[], Map<string, readonly unknown[]>>();

function pointsOf(series: unknown): readonly unknown[] {
  const points = own(series, 'points');
  return Array.isArray(points) ? points : [];
}

const timeOf = (point: unknown): number => Number(own(point, 'timeMs'));

/**
 * The series of a chart with the latest `latest` points of each. The parts of a stack, whose buckets are `bucketMs` long, all start where the most cut one does: a bar with a part missing would be shorter than its amount. Half a bucket is what
 * the kit allows between the starts of one bucket.
 */
function latestOf(
  series: readonly unknown[],
  latest: number,
  bucketMs: number | undefined,
): readonly unknown[] {
  const how = `${String(latest)}/${String(bucketMs)}`;
  const kept = cutSeries.get(series) ?? new Map<string, readonly unknown[]>();
  const known = kept.get(how);
  if (known !== undefined) {
    return known;
  }

  let since = -Infinity;
  if (bucketMs !== undefined) {
    for (const one of series) {
      const points = pointsOf(one);
      since =
        points.length > latest
          ? Math.max(since, timeOf(points[points.length - latest]) - bucketMs / 2)
          : since;
    }
  }

  const list = Array.prototype.map.call(series, (one: unknown) => {
    const points = pointsOf(one);
    let first = Math.max(0, points.length - latest);
    while (first < points.length && timeOf(points[first]) <= since) {
      first += 1;
    }

    return first === 0
      ? one
      : Object.fromEntries(
          [
            ...OF_SERIES.map((name) => [name, own(one, name)]),
            ['points', Array.prototype.slice.call(points, first)],
          ].filter(([, member]) => member !== undefined),
        );
  });
  cutSeries.set(series, kept.set(how, list));
  return list;
}

/** What the page draws of the series of a chart, with `budget` points left for the view. `bucketMs`: they are the parts of a stack. */
function boundSeries(
  given: readonly unknown[],
  stacked: boolean,
  bucketMs: unknown,
  budget: number,
): {
  readonly series: readonly unknown[] | undefined;
  readonly points: number;
  readonly cut: Partial<Cut>;
} {
  const hidden = given.length - SECTION_LIMITS.series;
  if (hidden > 0 && stacked) {
    return { series: undefined, points: 0, cut: { unstackable: given.length } };
  }

  const series = hidden > 0 ? firstOf(given, SECTION_LIMITS.series) : given;
  if (series === undefined) {
    return { series, points: 0, cut: {} };
  }

  const lengths: number[] = [];
  for (const one of series) {
    lengths.push(pointsOf(one).length);
  }

  const totalOf = (latest: number) =>
    lengths.reduce((sum, length) => sum + Math.min(length, latest), 0);
  const fits = totalOf(SECTION_LIMITS.points) <= budget;
  const latest = fits ? SECTION_LIMITS.points : Math.floor(budget / series.length);
  if (latest === 0) {
    return { series: undefined, points: 0, cut: { spent: true } };
  }

  const earlier = lengths.some((length) => length > latest);
  return {
    series: earlier
      ? latestOf(series, latest, stacked && typeof bucketMs === 'number' ? bucketMs : undefined)
      : series,
    points: totalOf(latest),
    cut: { ...(hidden > 0 ? { hiddenSeries: hidden } : {}), ...(earlier ? { earlier } : {}) },
  };
}

/**
 * The sections of a view as the page draws them. The view's `sections` is read once, as own data (a getter, or a value that is no list, is no sections); the first `SECTION_LIMITS.sections` are taken with the language's own `slice`. Each section is
 * read once, member by member, as own data (a getter is never run, an inherited member is not there, and the plugin's object is never spread: a spread runs every getter it has, used or not) into the page's OWN value, which is all that is read after.
 * A section whose kind is not an own data member naming a kind of the contract is left out (a kind that cannot be read is told of once, with its code). A section that holds rows (key-value, list, table) is cut to its own limit and to what is left of the
 * view's cells, a chart to its latest points and what is left of the view's (`boundSeries`), with its rows and columns as the bounded lists the page took; rows or columns that are not a list, or cannot be read or sliced, are none, and the section is then drawn as a section whose rows are not there, which its own card says.
 */
export function limitSections(view: unknown): LimitedSections {
  const cuts = new Map<DetailSection, Cut>();
  let budget = SECTION_LIMITS.cells;
  let pointsLeft: number = SECTION_LIMITS.viewPoints;
  const kept: DetailSection[] = [];
  for (const section of firstOf(view, SECTION_LIMITS.sections) ?? []) {
    const kind = own(section, 'kind');
    if (
      typeof section !== 'object' ||
      section === null ||
      typeof kind !== 'string' ||
      !Object.hasOwn(MEMBERS, kind)
    ) {
      if (
        typeof section === 'object' &&
        section !== null &&
        kind === undefined &&
        'kind' in section &&
        !toldOfKind
      ) {
        toldOfKind = true;
        console.warn('[detail] a section of a view was refused: kind');
      }

      continue;
    }

    const names = MEMBERS[kind] ?? [];
    if (kind !== 'kv' && kind !== 'list' && kind !== 'table') {
      // A kind that holds no rows: the page's own value of it, member by member.
      const mine = Object.fromEntries(
        [...names.map((name) => [name, own(section, name)]), ['kind', kind]].filter(
          ([, member]) => member !== undefined,
        ),
      ) as Record<string, unknown>;
      if ((kind === 'chart' || kind === 'buckets') && Array.isArray(mine.series)) {
        try {
          const { series, points, cut } = boundSeries(
            mine.series,
            kind === 'buckets',
            mine.bucketMs,
            pointsLeft,
          );
          pointsLeft -= points;
          mine.series = series;
          if (Object.keys(cut).length > 0) {
            cuts.set(mine as unknown as DetailSection, { hiddenRows: 0, hiddenColumns: 0, ...cut });
          }
        } catch {
          // A list that cannot be read is no series, which the section's own card says.
          mine.series = undefined;
        }
      }

      kept.push(mine as unknown as DetailSection);
      continue;
    }

    const given: unknown = own(section, 'rows');
    const cap =
      kind === 'kv'
        ? SECTION_LIMITS.pairs
        : kind === 'list'
          ? SECTION_LIMITS.listRows
          : SECTION_LIMITS.tableRows;
    const columnsGiven: unknown = kind === 'table' ? own(section, 'columns') : undefined;
    const columns = firstOf(columnsGiven, SECTION_LIMITS.columns);
    const perRow =
      kind === 'list'
        ? CELLS_OF_LIST_ROW
        : kind === 'table'
          ? Math.max(1, columns?.length ?? 0)
          : 1;
    const total = Array.isArray(given) ? (given as readonly unknown[]).length : 0;
    const shown = Math.min(total, cap, Math.floor(budget / perRow));
    if (shown === 0 && total > 0) {
      continue;
    }

    const rows = firstOf(given, shown);
    budget -= (rows?.length ?? 0) * perRow;
    // The page's own value of the section: a plain object of the members it reads, no more. One cast, for what `Object.fromEntries` cannot type.
    const mine = Object.fromEntries(
      [
        ...names.map((name) => [name, own(section, name)]),
        ['kind', kind],
        ['rows', rows],
        ...(kind === 'table' ? [['columns', columns]] : []),
      ].filter(([, member]) => member !== undefined),
    ) as unknown as DetailSection;
    const hiddenRows = rows === undefined ? 0 : total - rows.length;
    const hiddenColumns =
      columns === undefined || !Array.isArray(columnsGiven)
        ? 0
        : (columnsGiven as readonly unknown[]).length - columns.length;
    if (hiddenRows > 0 || hiddenColumns > 0) {
      cuts.set(mine, { hiddenRows, hiddenColumns });
    }

    kept.push(mine);
  }

  return { sections: kept, cuts };
}
