import type { ListFilterSource, ListSource, ListSummaryV1 } from '@omniviewdev/runtime/ui/pages/v1';

/** What the page does with the summary a list's hook answered: draw nothing, draw it as of the rows loaded so far, or draw it as of every row. */
export type SummaryCoverage = 'hidden' | 'loaded' | 'all';

/**
 * A list's summary is drawn once the source has rows, or has listed them all and found none: with nothing loaded yet its figures would be zeros nobody read (the rule of no fake zeros). It is of every row once the set is whole
 * (`complete`), and of the rows loaded so far until then.
 */
export function listSummaryCoverage(source: ListSource<unknown>): SummaryCoverage {
  if (source.rows.length === 0 && !(source.complete && source.state.kind === 'ready')) {
    return 'hidden';
  }

  return source.complete ? 'all' : 'loaded';
}

/**
 * A structured list's, as a list's, and only while its rows are readable and were received for the scope it names: the page draws no figure from rows that nothing vouches for (`stale`, as it draws no count from them), and none
 * from rows it withholds (`denied`, `unavailable`). It is of every row once the enumeration is exhausted.
 */
export function filterListSummaryCoverage(source: ListFilterSource<unknown>): SummaryCoverage {
  const { access, received, enumeration } = source.filtering;
  if (
    access !== 'readable' ||
    received === 'none' ||
    (source.rows.length === 0 && enumeration !== 'exhausted')
  ) {
    return 'hidden';
  }

  return enumeration === 'exhausted' ? 'all' : 'loaded';
}

/**
 * The summary has something to draw: values, or a bar with parts. It is the plugin's data and is not trusted: a value that is no summary at all, or has neither, is not drawn, and one whose values or parts are not a list is DRAWN, so
 * that its own place says it failed to display (`ListSummary`'s boundary), as a section of the Overview does (`hasContent`).
 */
export function hasSummary(summary: ListSummaryV1 | undefined): summary is ListSummaryV1 {
  if (typeof summary !== 'object' || summary === null) {
    return false;
  }

  const { stats, bar } = summary;
  return (
    (stats !== undefined && (!Array.isArray(stats) || stats.length > 0)) ||
    (bar !== undefined &&
      (typeof bar !== 'object' ||
        bar === null ||
        !Array.isArray(bar.parts) ||
        bar.parts.length > 0))
  );
}
