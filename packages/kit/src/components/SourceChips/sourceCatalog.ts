// A catalog for the picker of the examples of the strip of sources: the sources, in memory, that answer the picker's two calls the way a provider's catalog would. It matches as a provider does (a
// case-insensitive substring of the label, the id and the values; OR inside a filter, AND across filters). Not part of the kit's surface.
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
} from '@omniviewdev/kit';

/** The values a first page lists of a dimension, and the page of the call that lists them all. */
const TOP_VALUES = 20;
const VALUES_PER_PAGE = 50;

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

function aborted(signal: AbortSignal): void {
  if (signal.aborted) {
    throw new DOMException('Aborted', 'AbortError');
  }
}

export type SourceCatalog = {
  readonly loadPage: (request: PagedPickerRequest, signal: AbortSignal) => Promise<PagedPickerPage>;
  readonly loadFacetValues: (
    request: PagedPickerFacetRequest,
    signal: AbortSignal,
  ) => Promise<PagedPickerFacetPage>;
  /** The ids of the rows a selection chooses: not those it leaves out, and those it names or a rule covers. */
  readonly ids: (selection: PagedPickerSelection) => string[];
};

/** A catalog of these rows, in the order of their labels, that gives `page` rows at a time, with the values of each of `dimensions` with the first page. */
export function sourceCatalog(
  rows: readonly PagedPickerRow[],
  page: number,
  dimensions: readonly PagedPickerDimension[],
): SourceCatalog {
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
        if (value?.toLowerCase().includes(request.text.toLowerCase()) === true) {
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
    ids: (selection) =>
      rows
        .filter(
          (row) =>
            !selection.exclude.includes(row.id) &&
            (selection.include.includes(row.id) ||
              selection.rules.some((rule) => covers(rule, row))),
        )
        .map((row) => row.id),
  };
}
