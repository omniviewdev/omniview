import type {
  LogFeedDimension,
  PagedPickerFacet,
  PagedPickerFacetPage,
  PagedPickerFacetRequest,
  PagedPickerFacetValue,
  PagedPickerPage,
  PagedPickerRequest,
  PagedPickerRow,
} from '@omniviewdev/kit';
import type { LogSourceListing } from './feed';
import { nameOf } from './sources';
import { compareText } from '../../core/values';

// The picker of a feed that has no catalog to ask (LOGS-MS S4b), and of a session that is over: it pages the sources the feed LISTS, the way a catalog would, so that the reader can search them, narrow them by the dimensions
// and the states, and choose which of them the view draws. Plain functions over a listing, which is all such a picker has. Nothing here names a kind of source or a dimension.

/** The most values of a dimension that come with a page: a dimension that has more is paged. */
const FACET_MAX = 20;

const stateOf = (listed: LogSourceListing): string => listed.state ?? 'streaming';
const byValue = (a: PagedPickerFacetValue, b: PagedPickerFacetValue): number =>
  compareText(a.value, b.value);
const byCount = (a: PagedPickerFacetValue, b: PagedPickerFacetValue): number =>
  (b.count ?? 0) - (a.count ?? 0) || byValue(a, b);

/** Whether a listed source passes a search: its text, one of its states and every filter, but the filter of the dimension `skip` (that dimension's values are counted among the sources every other part of the search leaves). */
function passes(
  listed: LogSourceListing,
  request: PagedPickerRequest,
  text: string,
  skip: string | undefined,
): boolean {
  const labels = listed.labels ?? {};
  if (request.states.length > 0 && !request.states.includes(stateOf(listed))) {
    return false;
  }

  if (
    text !== '' &&
    ![nameOf(listed), listed.id, ...Object.values(labels)].join('\n').toLowerCase().includes(text)
  ) {
    return false;
  }

  return request.where.every((filter) => {
    if (filter.key === skip) {
      return true;
    }

    const value = labels[filter.key];
    const has = value !== undefined && filter.values.includes(value);
    return filter.not === true ? !has : has;
  });
}

/** How many of the sources have each value of a dimension, as values: the sources with no value for it say nothing. */
function countsOf(
  sources: Iterable<LogSourceListing>,
  key: string,
  holds: (value: string) => boolean,
): PagedPickerFacetValue[] {
  const counts = new Map<string, number>();
  for (const listed of sources) {
    const value = listed.labels?.[key];
    if (value !== undefined && holds(value)) {
      counts.set(value, (counts.get(value) ?? 0) + 1);
    }
  }

  return [...counts].map(([value, count]) => ({ value, count }));
}

/** The values of a dimension that come with the first page, as a catalog says them: among the sources that match every part of the search but the dimension's own filter, the most frequent first, twenty at most. */
function facetOf(
  listing: readonly LogSourceListing[],
  request: PagedPickerRequest,
  text: string,
  key: string,
): PagedPickerFacet {
  const values = countsOf(
    listing.filter((listed) => passes(listed, request, text, key)),
    key,
    () => true,
  ).sort(byCount);
  return { key, values: values.slice(0, FACET_MAX), more: values.length > FACET_MAX };
}

const rowOf = (listed: LogSourceListing): PagedPickerRow => ({
  id: listed.id,
  label: nameOf(listed),
  values: listed.labels,
  default: true,
  state: stateOf(listed),
  note: listed.message,
});

/**
 * A page of the sources a feed LISTS, for a feed that has no catalog to ask: the listed sources that match the text, every filter and one of the states, in the order they are listed, all in one page, with the values of each of
 * the feed's `dimensions` that a catalog would send with its first page. The picker of such a feed chooses which of the listed sources the view draws, and asks nothing of the feed.
 */
export function localPageOf(
  listing: readonly LogSourceListing[],
  request: PagedPickerRequest,
  dimensions: readonly LogFeedDimension[] | undefined,
): PagedPickerPage {
  const text = request.text.trim().toLowerCase();
  const rows = listing.filter((listed) => passes(listed, request, text, undefined)).map(rowOf);
  return {
    rows,
    next: undefined,
    total: listing.length,
    matching: rows.length,
    facets: (dimensions ?? []).map((dimension) => facetOf(listing, request, text, dimension.key)),
  };
}

/** Every value the listed sources have for a dimension that holds the text (in any case), with how many have it, in the order of the values and all in one page: what a catalog pages for a dimension that has more values than it sent. */
export function localFacetValues(
  listing: readonly LogSourceListing[],
  request: PagedPickerFacetRequest,
): PagedPickerFacetPage {
  const text = request.text.trim().toLowerCase();
  return {
    values: countsOf(listing, request.key, (value) => value.toLowerCase().includes(text)).sort(
      byValue,
    ),
    next: undefined,
  };
}
