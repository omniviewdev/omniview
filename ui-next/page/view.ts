import type { CollectionFooterProps, DataViewState } from '@omniviewdev/kit';
import type { ListPageDefinition, ListSource } from '@omniviewdev/runtime/ui/pages/v1';

/** Everything the page draws that is a decision rather than a layout. */
export type ListView<TRow> = {
  /** The rows to show: the source's, narrowed by the search. The source's own array while nothing narrows them. */
  readonly rows: readonly TRow[];
  /** What the body shows. */
  readonly state: DataViewState;
  /** The footer's count: how many are shown, of how many (exactly, or as far as they are loaded). */
  readonly footer: Pick<CollectionFooterProps, 'shown' | 'total'>;
  /** A search narrows the list: the page offers Clear filters. */
  readonly active: boolean;
};

/** The search the list applies: what was typed, trimmed and lower case, matched as one substring (the design's search). */
export const normalizeSearch = (typed: string): string => typed.trim().toLowerCase();

/**
 * The page as a function of its definition, its source and the person's search, as applied: trimmed and lower case (`normalizeSearch`), empty for none (design 13 N1, ES1, ES2; plan 1.3, 1.4):
 *
 * - the rows are the source's, in its order, narrowed by the search;
 * - the body is loading until the first rows or the whole (empty) set arrive, an error when a failure left no rows, empty when the whole set
 *   holds nothing, no-match when rows exist and the search hides them all, and ready otherwise; a failure that came after rows does not replace them;
 * - the count is exact once the set is complete, and "as far as loaded" while it is not.
 */
export function deriveListView<TRow>(
  definition: ListPageDefinition<TRow>,
  source: ListSource<TRow>,
  text: string,
): ListView<TRow> {
  const { rows } = source;
  const shown =
    text === '' ? rows : rows.filter((row) => definition.searchText(row).includes(text));

  return {
    rows: shown,
    state: bodyState(source, shown.length),
    footer: {
      shown: shown.length,
      total: source.complete
        ? { kind: 'exact', value: rows.length }
        : { kind: 'unknown', loaded: rows.length },
    },
    active: text !== '',
  };
}

function bodyState<TRow>(source: ListSource<TRow>, shown: number): DataViewState {
  const { rows, state } = source;
  if (rows.length === 0) {
    if (state.kind === 'failed') {
      return { kind: 'error', message: state.message, onRetry: state.retry };
    }

    return state.kind === 'ready' && source.complete ? { kind: 'empty' } : { kind: 'loading' };
  }

  return shown === 0 ? { kind: 'no-match' } : { kind: 'ready' };
}
