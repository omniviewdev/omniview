// A catalog for the examples of the paged picker and of the strip of sources: rows made from a number, that answer the picker's two calls the way a provider's catalog would. It keeps its rows in memory, which
// the picker never does: the picker asks for a page at a time, with a text, filters and states, and for the values of a dimension. It matches the way a provider does (a case-insensitive substring of the label, the id
// and the values; OR inside a filter, AND across filters), with its own code and none of the picker's: the examples entry shares nothing with the kit's root entry but the kit. Not part of the kit's surface.
import type {
  PagedPickerDimension,
  PagedPickerFacet,
  PagedPickerFacetPage,
  PagedPickerFacetRequest,
  PagedPickerFilter,
  PagedPickerPage,
  PagedPickerQuery,
  PagedPickerRequest,
  PagedPickerRow,
  PagedPickerRule,
  PagedPickerSelection,
  PagedPickerState,
} from '@omniviewdev/kit';

export const DIMENSIONS: readonly PagedPickerDimension[] = [
  { key: 'group', label: 'Group' },
  { key: 'zone', label: 'Zone' },
];

export const STATES: readonly PagedPickerState[] = [
  { id: 'active', label: 'Active', role: 'running' },
  { id: 'waiting', label: 'Waiting', role: 'progress', queued: true },
  { id: 'failed', label: 'Failed', role: 'error' },
  { id: 'ended', label: 'Ended', role: 'stopped' },
];

const GROUPS = ['checkout', 'payments', 'catalog', 'search', 'accounts', 'inventory'] as const;
const OF_STATE = [
  'active',
  'active',
  'active',
  'waiting',
  'active',
  'failed',
  'active',
  'ended',
] as const;
/** The values a first page lists of a dimension, and the page of the call that lists them all. */
const TOP_VALUES = 20;
const VALUES_PER_PAGE = 50;

const pad = (n: number, width: number) => String(n).padStart(width, '0');

/** `size` rows: the group goes round six, the zone round `zones`, the state round eight (mostly active), every third is in the default set. */
export function makeRows(size: number, zones: number): PagedPickerRow[] {
  return Array.from({ length: size }, (_, index) => {
    const n = index + 1;
    return {
      id: `item-${pad(n, 5)}`,
      label: `Item ${pad(n, 5)}`,
      values: { group: GROUPS[n % GROUPS.length] ?? 'checkout', zone: `zone-${pad(n % zones, 2)}` },
      default: n % 3 === 0,
      state: OF_STATE[n % OF_STATE.length],
      figure: `${((n * 37) % 900) + 10} lines`,
    };
  });
}

function hasText(row: PagedPickerRow, text: string): boolean {
  return (
    text.trim() === '' ||
    [row.label, row.id, ...Object.values(row.values ?? {})]
      .join('\n')
      .toLowerCase()
      .includes(text.trim().toLowerCase())
  );
}

function hasValue(row: PagedPickerRow, filter: PagedPickerFilter): boolean {
  const value = row.values?.[filter.key];
  const has = value !== undefined && filter.values.includes(value);
  return filter.not === true ? !has : has;
}

/** Whether a row answers a query: its text, every filter but the one of the dimension `except`, and one of its states. */
function matches(
  row: PagedPickerRow,
  query: PagedPickerQuery,
  except: string | undefined,
): boolean {
  if (
    !hasText(row, query.text) ||
    !query.where.every((filter) => filter.key === except || hasValue(row, filter))
  ) {
    return false;
  }

  return query.states.length === 0 || (row.state !== undefined && query.states.includes(row.state));
}

function covers(rule: PagedPickerRule, row: PagedPickerRow): boolean {
  return (
    (rule.defaultsOnly !== true || row.default === true) &&
    hasText(row, rule.text ?? '') &&
    (rule.where ?? []).every((filter) => hasValue(row, filter))
  );
}

/** Whether a selection has a row: not when it leaves it out, and else when it names it or a rule covers it. */
function chosen(selection: PagedPickerSelection, row: PagedPickerRow): boolean {
  return (
    !selection.exclude.includes(row.id) &&
    (selection.include.includes(row.id) || selection.rules.some((rule) => covers(rule, row)))
  );
}

function aborted(signal: AbortSignal): void {
  if (signal.aborted) {
    throw new DOMException('Aborted', 'AbortError');
  }
}

export type Catalog = {
  readonly size: number;
  readonly loadPage: (request: PagedPickerRequest, signal: AbortSignal) => Promise<PagedPickerPage>;
  readonly loadFacetValues: (
    request: PagedPickerFacetRequest,
    signal: AbortSignal,
  ) => Promise<PagedPickerFacetPage>;
  /** How many rows a selection chooses: what a footer says. */
  readonly count: (selection: PagedPickerSelection) => number;
  /** The ids of the rows a selection chooses. */
  readonly ids: (selection: PagedPickerSelection) => string[];
};

/** A catalog of these rows, in the order of their labels, that gives `page` rows at a time, with its counts and the values of each of `dimensions` with the first page. */
export function makeCatalog(
  rows: readonly PagedPickerRow[],
  page: number,
  dimensions: readonly PagedPickerDimension[] = DIMENSIONS,
): Catalog {
  const sorted = [...rows].sort(
    (a, b) => a.label.localeCompare(b.label) || a.id.localeCompare(b.id),
  );

  const facetOf = (key: string, query: PagedPickerQuery): PagedPickerFacet => {
    const counts = new Map<string, number>();
    for (const row of sorted) {
      const value = row.values?.[key];
      if (value !== undefined && matches(row, query, key)) {
        counts.set(value, (counts.get(value) ?? 0) + 1);
      }
    }

    const values = [...counts].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
    return {
      key,
      values: values.slice(0, TOP_VALUES).map(([value, count]) => ({ value, count })),
      more: values.length > TOP_VALUES,
    };
  };

  return {
    size: rows.length,
    loadPage: async (request, signal) => {
      await Promise.resolve();
      aborted(signal);
      const found = sorted.filter((row) => matches(row, request, undefined));
      const start = request.cursor === undefined ? 0 : Number(request.cursor);
      const end = start + page;
      const next = end < found.length ? String(end) : undefined;
      const slice = found.slice(start, end);
      return request.cursor === undefined
        ? {
            rows: slice,
            next,
            total: rows.length,
            matching: found.length,
            facets: dimensions.map((dimension) => facetOf(dimension.key, request)),
          }
        : { rows: slice, next };
    },
    loadFacetValues: async (request, signal) => {
      await Promise.resolve();
      aborted(signal);
      const counts = new Map<string, number>();
      for (const row of sorted) {
        const value = row.values?.[request.key];
        if (value === undefined) {
          continue;
        }

        if (value.toLowerCase().includes(request.text.toLowerCase())) {
          counts.set(value, (counts.get(value) ?? 0) + 1);
        }
      }

      const values = [...counts].sort((a, b) => a[0].localeCompare(b[0]));
      const start = request.cursor === undefined ? 0 : Number(request.cursor);
      const end = start + VALUES_PER_PAGE;
      return {
        values: values.slice(start, end).map(([value, count]) => ({ value, count })),
        next: end < values.length ? String(end) : undefined,
      };
    },
    count: (selection) => rows.filter((row) => chosen(selection, row)).length,
    ids: (selection) => rows.filter((row) => chosen(selection, row)).map((row) => row.id),
  };
}
