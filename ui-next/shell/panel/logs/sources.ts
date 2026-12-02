import type { PagedPickerRow, PagedPickerState } from '@omniviewdev/kit';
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

/** Whether the session is over: it ended (a stream the registry closed says so too) or failed. It can choose its sources no more, and its strip is the view's own filter over the lines it holds. */
export function isOver(status: Pick<LogFeedStatus, 'state'>): boolean {
  return status.state === 'ended' || status.state === 'failed';
}

// ---- the strip ----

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

/**
 * The selection with a source that was left out no longer left out, and nothing else: the rules or the name it has select it again, and a source they do not select is not pinned. It is for a source that is gone from the
 * catalog, which is turned on to show what it wrote and never selected. The same selection comes back when the source is not left out.
 */
export function leftIn(selection: LogSourceSelection, id: string): LogSourceSelection {
  return selection.exclude.includes(id) ? { ...selection, exclude: selection.exclude.filter((other) => other !== id) } : selection;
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

/** What the picker's footer starts with while the draft in the dialog is not what is applied. */
export const NOT_APPLIED = 'Changes not applied';

/**
 * What the picker's footer says of the selection that is applied: that the changes in the dialog are not applied while its draft differs (first, since a footer that is cut loses its end, and a person must not miss that Apply has not
 * been pressed: the first real run of LOGS-MS read "10 more match (limi…"), how many of the catalog are selected (the size of the catalog is said here, and not in the button), how many stream and, when sources wait, how many more
 * match, with the limit; and that the list of sources is no longer updated when the feed stopped following its catalog. Each is a sentence, and the sentences are told apart by a full stop.
 */
export function footerText(summary: LogSummary, differs: boolean): string {
  const selected = summary.selected === undefined ? undefined : summary.total === undefined ? `${n(summary.selected)} selected` : `${n(summary.selected)} of ${n(summary.total)} selected`;
  const counts = [selected, `${n(summary.streaming)} stream`, (summary.waiting ?? 0) > 0 ? `${n(summary.waiting ?? 0)} more match` : undefined].filter((part) => part !== undefined);
  const sentences = [`${counts.join(', ')} (limit ${n(summary.limit)})`];
  if (differs) {
    sentences.unshift(NOT_APPLIED);
  }

  if (summary.catalogStopped === true) {
    sentences.push(CATALOG_STOPPED);
  }

  return sentences.join('. ');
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
 * The sentence the status strip says after the state. While the session can still choose its sources: the refusal of a change (`note`: the person's news) first; else, that the feed stopped following its catalog, since in chips
 * mode nothing else tells a person that the list is no longer updated. Once it is over: how it ended, in the feed's words, and nothing else: the person's news is over with the session, and a refusal that came before the end does
 * not stand in front of it (the words of an end that a running session holds are not said).
 */
export function statusNoteOf(note: string | undefined, status: Pick<LogFeedStatus, 'state' | 'endMessage' | 'summary'>): string | undefined {
  if (isOver(status)) {
    return status.state === 'ended' ? status.endMessage : undefined;
  }

  if (note !== undefined) {
    return note;
  }

  return status.summary?.catalogStopped === true ? `${CATALOG_STOPPED}.` : undefined;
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
