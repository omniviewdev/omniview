import type { PagedPickerPage, PagedPickerRequest, PagedPickerRow, PagedPickerState } from '@omniviewdev/kit';
import type { LogSourceFilter, LogSourceRow, LogSourceRule, LogSourceSelection } from './catalog';
import type { LogFeedStatus, LogSourceListing, LogStalled, LogSummary } from './feed';

// What the host says and decides about the sources of a Logs session, as plain functions (LOGS-MS S4b): which listed source is selected, the selection a press of a chip makes, the words of the summary button, the picker's
// footer and the limit it offers to raise, why nothing streams, and what a refused change says. Nothing here names a kind of source or a dimension: everything comes from the feed's own counts, labels and words.

const NUMBER = new Intl.NumberFormat('en-US');
const n = (value: number): string => NUMBER.format(value);

/** A count as the log words it: grouped in threes. */
export const countText = n;

/** What the footer says when the feed stopped following its catalog. */
export const CATALOG_STOPPED = 'The list of sources is no longer updated';

/** Whether the selection takes a listed source: what the feed says, and when it says nothing, whether the source is listed as followed and not merely known (`available` is in the catalog, not selected). */
export function selectedOf(source: LogSourceListing): boolean {
  return source.selected ?? source.state !== 'available';
}

/** What a listed source is called: the name the feed gave it, else its id (the kit's strip and its picker say the same). */
export function nameOf(source: Pick<LogSourceListing, 'id' | 'label'>): string {
  return source.label === undefined || source.label === '' ? source.id : source.label;
}

// ---- which sources the view shows ----

/**
 * The ids of the listed sources the strip shows as on. For a feed with calls to choose its sources with (`catalog`): the sources the selection takes, with what the person turned on and off since (`overlay`) shown first; a
 * source that is gone from the catalog is on until the reader hides it, since what it wrote is still in the log. For a feed with none, the view's own filter: every listed source is on until the reader hides it.
 */
export function shownIds(listing: readonly LogSourceListing[], catalog: boolean, overlay: ReadonlyMap<string, boolean>, hidden: ReadonlySet<string>): ReadonlySet<string> {
  const ids = new Set<string>();
  for (const listed of listing) {
    const on = !catalog || listed.state === 'removed' ? !hidden.has(listed.id) : (overlay.get(listed.id) ?? selectedOf(listed));
    if (on) {
      ids.add(listed.id);
    }
  }

  return ids;
}

/**
 * The ids whose lines the view does not draw (`LogView`'s `hiddenSources`). For a feed with calls to choose with: every source it has listed that is not on, and not only the ones it lists now (a catalog of more than fifty sources
 * lists only the sources that are selected, so a source the person turned off is gone from the listing and its lines are still in the log), and the sources gone from the catalog that the reader hid. For a feed with none: what the
 * reader hid.
 */
export function hiddenIds(listing: readonly LogSourceListing[], known: ReadonlySet<string>, shown: ReadonlySet<string>, hidden: ReadonlySet<string>, catalog: boolean): ReadonlySet<string> {
  if (!catalog) {
    return hidden;
  }

  const ids = new Set<string>();
  const states = new Map(listing.map((listed) => [listed.id, listed.state]));
  for (const id of hidden) {
    // A source that came back to the catalog is not gone any more: it is shown or not as the selection says.
    if (states.get(id) === 'removed' || !states.has(id)) {
      ids.add(id);
    }
  }

  for (const id of known) {
    if (!shown.has(id)) {
      ids.add(id);
    }
  }

  for (const listed of listing) {
    if (listed.state !== 'removed' && !shown.has(listed.id)) {
      ids.add(listed.id);
    }
  }

  return ids;
}

/** The sources as the strip draws them: a source that waits for a slot says why in the feed's words, and when the feed gave none and the reason is the limit, with the number, so that the tip of a chip says it. */
export function withReasons(listing: readonly LogSourceListing[], limit: number | undefined): readonly LogSourceListing[] {
  return listing.map((listed) => {
    if (listed.state !== 'waiting' || (listed.message?.trim() ?? '') !== '') {
      return listed;
    }

    if (listed.waitingReason === 'limit') {
      return { ...listed, message: limit === undefined ? 'limit reached' : `limit ${n(limit)} reached` };
    }

    return listed.waitingReason === 'breaker' ? { ...listed, message: 'held back until the failures stop' } : listed;
  });
}

// ---- the selection a press makes ----

/**
 * The selection with a source left out. A selection that has rules leaves it out by excluding it (a source that is also named keeps its name, with the exclusion beside it: the exclusion wins while it stands, and taking it
 * out finds the name where it was); a fixed selection, which names what it streams, forgets its name. The same selection comes back when the source is as asked.
 */
export function turnedOff(selection: LogSourceSelection, id: string): LogSourceSelection {
  if (selection.rules.length === 0) {
    return selection.include.includes(id) ? { ...selection, include: selection.include.filter((other) => other !== id) } : selection;
  }

  return selection.exclude.includes(id) ? selection : { ...selection, exclude: [...selection.exclude, id] };
}

/**
 * The selection with a source taken back. A source that was left out is taken back by forgetting the exclusion: the rules, or its name, select it again. A source that is neither left out nor selected is one no rule takes, and
 * a person who turns it on means it, so it is pinned (D5: a manual choice is a pin); in a fixed selection that is the only way a source is taken. The same selection comes back when the source is as asked.
 */
export function turnedOn(selection: LogSourceSelection, id: string): LogSourceSelection {
  const left = selection.exclude.includes(id);
  const named = selection.include.includes(id);
  if (selection.rules.length > 0 && left) {
    return { ...selection, exclude: selection.exclude.filter((other) => other !== id) };
  }

  if (named && !left) {
    return selection;
  }

  return { ...selection, include: named ? selection.include : [...selection.include, id], exclude: left ? selection.exclude.filter((other) => other !== id) : selection.exclude };
}

/** The selection of "Show only this": that one source, pinned, and nothing else. A fixed selection: a source that joins the catalog later is not in it. */
export function onlyThis(id: string): LogSourceSelection {
  return { rules: [], include: [id], exclude: [] };
}

/**
 * The selections that ask a feed to try a failed source again, in the order they are sent. A pin on a source that fails is what asks for another try, and a pin that does not change asks for nothing: a source that is pinned
 * already has its pin taken away first, and put back by the next. A source that was left out is taken back with its pin.
 */
export function retrySteps(selection: LogSourceSelection, id: string): readonly LogSourceSelection[] {
  const named = selection.include.includes(id);
  const pinned: LogSourceSelection = { ...selection, include: named ? selection.include.filter((other) => other !== id).concat(id) : [...selection.include, id], exclude: selection.exclude.filter((other) => other !== id) };
  return named ? [{ ...selection, include: selection.include.filter((other) => other !== id) }, pinned] : [pinned];
}

const DEFAULT_RULE: LogSourceRule = { defaultsOnly: true };

/**
 * The selection of "Show all": the rules and the pins the selection has, the default rule added (once), and no exclusion, so that every source that was left out comes back by the rule or the pin that took it. A listed source that the
 * selection did not leave out and does not take (`ids`: the ones the strip shows as off) is pinned, since no rule the selection has is known to cover it: a person who shows every source means to see it, and in a fixed selection a pin is
 * the only way a source is taken. The same selection comes back for a selection that has the rule and no exclusion and names every one of `ids`.
 */
export function turnedAllOn(selection: LogSourceSelection, ids: Iterable<string>): LogSourceSelection {
  const left = new Set(selection.exclude);
  const named = new Set(selection.include);
  const include = [...selection.include];
  for (const id of ids) {
    if (!left.has(id) && !named.has(id)) {
      named.add(id);
      include.push(id);
    }
  }

  const covered = selection.rules.some((rule) => ruleKey(rule) === ruleKey(DEFAULT_RULE));
  return { rules: covered ? selection.rules : [...selection.rules, DEFAULT_RULE], include, exclude: [] };
}

const sameNames = (a: readonly string[], b: readonly string[]): boolean => {
  const left = new Set(a);
  const right = new Set(b);
  return left.size === right.size && [...left].every((id) => right.has(id));
};

/** A rule as text that two rules that say the same thing have in common: the order of the filters and of their values is no difference, nor is an absent flag, nor the white space round a text. */
function ruleKey(rule: LogSourceRule): string {
  const where = (rule.where ?? []).map((filter: LogSourceFilter) => JSON.stringify([filter.key, filter.not === true, [...filter.values].sort()])).sort();
  return JSON.stringify([rule.defaultsOnly === true, rule.text?.trim() ?? '', where]);
}

/** Whether two selections name and leave out the same sources and have the same rules, in any order. */
export function sameSelection(a: LogSourceSelection, b: LogSourceSelection): boolean {
  return sameNames(a.include, b.include) && sameNames(a.exclude, b.exclude) && sameNames(a.rules.map(ruleKey), b.rules.map(ruleKey));
}

// ---- the words ----

/**
 * What the summary button says: how many of the sources the selection takes stream (the sources that match: a catalog of sixty with thirty selected says thirty, and the footer of the picker says the sixty), and, when there are some,
 * how many more match (they wait for a slot, with the limit that holds them) and how many failed. A feed that does not say how many are selected counts them out of its catalog, and one that knows neither says how many stream: what it
 * lists is not the size of the catalog. It never says "waiting": that is the strip's word for the lines it holds back. A feed that says no counts is counted from what it lists.
 */
export function triggerText(summary: LogSummary | undefined, fallback: { readonly shown: number; readonly listed: number }): string {
  if (summary === undefined) {
    return `${n(fallback.shown)} of ${n(fallback.listed)} sources`;
  }

  const matching = summary.selected ?? summary.total;
  const parts = [matching === undefined ? `${n(summary.streaming)} streaming` : `${n(summary.streaming)} of ${n(matching)} sources`];
  if ((summary.waiting ?? 0) > 0) {
    parts.push(`${n(summary.waiting ?? 0)} more match (limit ${n(summary.limit)})`);
  }

  if ((summary.failed ?? 0) > 0) {
    parts.push(`${n(summary.failed ?? 0)} failed`);
  }

  return parts.join(' · ');
}

/**
 * What the picker's footer says of the selection that is applied: how many of the catalog are selected (the size of the catalog is said here, and not in the button), how many stream and, when sources wait, how many more match, with the
 * limit; that the changes in the dialog are not applied while its draft differs; and that the list of sources is no longer updated when the feed stopped following its catalog.
 */
export function footerText(summary: LogSummary, differs: boolean): string {
  const selected = summary.selected === undefined ? undefined : summary.total === undefined ? `${n(summary.selected)} selected` : `${n(summary.selected)} of ${n(summary.total)} selected`;
  const counts = [selected, `${n(summary.streaming)} stream`, (summary.waiting ?? 0) > 0 ? `${n(summary.waiting ?? 0)} more match` : undefined].filter((part) => part !== undefined);
  const text = `${counts.join(', ')} (limit ${n(summary.limit)})${differs ? ', changes not applied' : ''}`;
  return summary.catalogStopped === true ? `${text}. ${CATALOG_STOPPED}` : text;
}

/** The limit the picker offers to raise to when sources wait: as many as are selected, up to what the feed allows, and only when that is more than the limit. */
export function raiseLimitOf(summary: LogSummary): { readonly label: string; readonly value: number } | undefined {
  if ((summary.waiting ?? 0) <= 0) {
    return undefined;
  }

  const value = Math.min(summary.ceiling, summary.selected ?? summary.streaming + (summary.waiting ?? 0));
  return value > summary.limit ? { label: `Raise limit to ${n(value)}`, value } : undefined;
}

/** The class of a failure in words: `PERMISSION_DENIED` is "Permission denied". */
function classWords(failureClass: string | undefined): string {
  const words = (failureClass ?? '').trim().toLowerCase().replaceAll('_', ' ');
  return words === '' ? '' : `${words.charAt(0).toUpperCase()}${words.slice(1)}`;
}

/** What the list says when every selected source failed and nothing streams: how many failed and why, in the feed's sentence (else the class of the failure). */
export function stalledText(stalled: LogStalled): string {
  const said = stalled.message.trim() === '' ? classWords(stalled.failureClass) : stalled.message.trim();
  return `No source is streaming · ${n(stalled.failed)} failed${said === '' ? '' : `: ${said}`}`;
}

/**
 * What the status strip says when the feed refused a change of the sources: that they were not changed, and why in the feed's words. A change made in steps that was refused after its first step says what became of the sources: they
 * were put back as they were (`restored`), or they were changed in part and could not be (`partial`).
 */
export function failureNote(error: unknown, outcome: 'unchanged' | 'restored' | 'partial' = 'unchanged'): string {
  const said = error instanceof Error ? error.message.trim() : typeof error === 'string' ? error.trim() : '';
  const head = outcome === 'unchanged' ? 'The sources were not changed' : outcome === 'restored' ? 'The sources were put back as they were' : 'The sources were changed in part and could not be put back';
  return said === '' ? `${head}.` : `${head}: ${/[.!?]$/.test(said) ? said : `${said}.`}`;
}

/**
 * The sentence the status strip says after the state: the refusal of a change (`note`: the person's news) first; else how the session ended, in the feed's words, once it has (the words of an end that a running session holds are not
 * said); else, while the session runs, that the feed stopped following its catalog, since in chips mode nothing else tells a person that the list is no longer updated.
 */
export function statusNoteOf(note: string | undefined, status: Pick<LogFeedStatus, 'state' | 'endMessage' | 'summary'>): string | undefined {
  if (note !== undefined) {
    return note;
  }

  if (status.state === 'ended') {
    return status.endMessage;
  }

  return status.state !== 'failed' && status.summary?.catalogStopped === true ? `${CATALOG_STOPPED}.` : undefined;
}

// ---- the picker ----

/** The states a row of the picker can be in, in the host's words: each with the role that gives it its glyph, so that a state is never colour alone. */
export const PICKER_STATES: readonly PagedPickerState[] = [
  { id: 'streaming', label: 'Streaming', role: 'running' },
  { id: 'connecting', label: 'Connecting', role: 'progress' },
  { id: 'reconnecting', label: 'Reconnecting', role: 'progress' },
  { id: 'waiting', label: 'Waiting', role: 'progress', queued: true },
  { id: 'pending', label: 'Pending', role: 'progress', queued: true },
  { id: 'ended', label: 'Ended', role: 'stopped' },
  { id: 'failed', label: 'Failed', role: 'error' },
  { id: 'available', label: 'Not selected', role: 'stopped' },
  { id: 'removed', label: 'Removed', role: 'stopped' },
];

/** Why a row is in its state, in its tooltip: the feed's own words, else the reason a source waits (the limit that holds it, with the number) or the class of its failure. */
function noteOf(row: LogSourceRow, limit: number | undefined): string | undefined {
  const said = row.message?.trim() ?? '';
  if (said !== '') {
    return said;
  }

  if (row.state === 'waiting') {
    if (row.waitingReason === 'limit') {
      return limit === undefined ? 'limit reached' : `limit ${n(limit)} reached`;
    }

    return row.waitingReason === 'breaker' ? 'held back until the failures stop' : undefined;
  }

  return row.state === 'failed' && row.code !== undefined && row.code !== '' ? row.code : undefined;
}

/** A row of the feed's catalog as the picker draws it. */
export function rowOf(row: LogSourceRow, limit: number | undefined): PagedPickerRow {
  return { id: row.id, label: row.label, values: row.labels, default: row.default, state: row.state, note: noteOf(row, limit) };
}

/**
 * A page of the sources a feed LISTS, for a feed that has no catalog to ask: the listed sources that match the text, every filter and one of the states, in the order they are listed, all in one page. The picker of such a
 * feed chooses which of the listed sources the view draws, and asks nothing of the feed.
 */
export function localPageOf(listing: readonly LogSourceListing[], request: PagedPickerRequest): PagedPickerPage {
  const text = request.text.trim().toLowerCase();
  const rows = listing
    .filter((listed) => {
      const labels = listed.labels ?? {};
      const words = [listed.label ?? listed.id, listed.id, ...Object.values(labels)].join('\n').toLowerCase();
      const inStates = request.states.length === 0 || request.states.includes(listed.state ?? 'streaming');
      const inFilters = request.where.every((filter) => {
        const value = labels[filter.key];
        const has = value !== undefined && filter.values.includes(value);
        return filter.not === true ? !has : has;
      });
      return inStates && inFilters && (text === '' || words.includes(text));
    })
    .map((listed): PagedPickerRow => ({ id: listed.id, label: listed.label ?? listed.id, values: listed.labels, default: true, state: listed.state ?? 'streaming', note: listed.message }));
  return { rows, next: undefined, total: listing.length, matching: rows.length };
}

/** The ids the view has heard of, with the ones the listing now adds (not the ones gone from the catalog): the same set when it adds none. */
export function grownKnown(known: ReadonlySet<string>, listing: readonly LogSourceListing[]): ReadonlySet<string> {
  let grown: Set<string> | undefined;
  for (const listed of listing) {
    if (listed.state !== 'removed' && !known.has(listed.id)) {
      grown ??= new Set(known);
      grown.add(listed.id);
    }
  }

  return grown ?? known;
}
