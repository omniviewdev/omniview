import type { PagedPickerRow, PagedPickerState } from '@omniviewdev/kit';
import type { LogSourceFilter, LogSourceRow, LogSourceRule, LogSourceSelection } from './catalog';
import type { LogFeedStatus, LogSourceListing, LogRetrying, LogStalled, LogSummary } from './feed';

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
export function withReasons(
  listing: readonly LogSourceListing[],
  limit: number | undefined,
): readonly LogSourceListing[] {
  return listing.map((listed) => {
    if (listed.state !== 'waiting' || (listed.message?.trim() ?? '') !== '') {
      return listed;
    }

    if (listed.waitingReason === 'limit') {
      return {
        ...listed,
        message: limit === undefined ? 'limit reached' : `limit ${n(limit)} reached`,
      };
    }

    return listed.waitingReason === 'breaker'
      ? { ...listed, message: 'held back until the failures stop' }
      : listed;
  });
}

// ---- the selection a press makes ----

/**
 * The selection with a source left out. A selection that has rules leaves it out by excluding it (a source that is also named keeps its name, with the exclusion beside it: the exclusion wins while it stands, and taking it
 * out finds the name where it was); a fixed selection, which names what it streams, forgets its name. The same selection comes back when the source is as asked.
 */
export function turnedOff(selection: LogSourceSelection, id: string): LogSourceSelection {
  if (selection.rules.length === 0) {
    return selection.include.includes(id)
      ? { ...selection, include: selection.include.filter((other) => other !== id) }
      : selection;
  }

  return selection.exclude.includes(id)
    ? selection
    : { ...selection, exclude: [...selection.exclude, id] };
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

  return {
    ...selection,
    include: named ? selection.include : [...selection.include, id],
    exclude: left ? selection.exclude.filter((other) => other !== id) : selection.exclude,
  };
}

/**
 * The selection with a source that was left out no longer left out, and nothing else: the rules or the name it has select it again, and a source they do not select is not pinned. It is for a source that is gone from the
 * catalog, which is turned on to show what it wrote and never selected. The same selection comes back when the source is not left out.
 */
export function leftIn(selection: LogSourceSelection, id: string): LogSourceSelection {
  return selection.exclude.includes(id)
    ? { ...selection, exclude: selection.exclude.filter((other) => other !== id) }
    : selection;
}

/** The selection of "Show only this": that one source, pinned, and nothing else. A fixed selection: a source that joins the catalog later is not in it. */
export function onlyThis(id: string): LogSourceSelection {
  return { rules: [], include: [id], exclude: [] };
}

/**
 * The selections that ask a feed to try a failed source again, in the order they are sent. A pin on a source that fails is what asks for another try, and a pin that does not change asks for nothing: a source that is pinned
 * already has its pin taken away first, and put back by the next. A source that was left out is taken back with its pin.
 */
export function retrySteps(
  selection: LogSourceSelection,
  id: string,
): readonly LogSourceSelection[] {
  const named = selection.include.includes(id);
  const pinned: LogSourceSelection = {
    ...selection,
    include: named
      ? selection.include.filter((other) => other !== id).concat(id)
      : [...selection.include, id],
    exclude: selection.exclude.filter((other) => other !== id),
  };
  return named
    ? [{ ...selection, include: selection.include.filter((other) => other !== id) }, pinned]
    : [pinned];
}

const DEFAULT_RULE: LogSourceRule = { defaultsOnly: true };

/**
 * The selection of "Show all": the rules and the pins the selection has, the default rule added (once), and no exclusion, so that every source that was left out comes back by the rule or the pin that took it. A listed source that the
 * selection did not leave out and does not take (`ids`: the ones the strip shows as off) is pinned, since no rule the selection has is known to cover it: a person who shows every source means to see it, and in a fixed selection a pin is
 * the only way a source is taken. The same selection comes back for a selection that has the rule and no exclusion and names every one of `ids`.
 */
export function turnedAllOn(
  selection: LogSourceSelection,
  ids: Iterable<string>,
): LogSourceSelection {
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
  return {
    rules: covered ? selection.rules : [...selection.rules, DEFAULT_RULE],
    include,
    exclude: [],
  };
}

const sameNames = (a: readonly string[], b: readonly string[]): boolean => {
  const left = new Set(a);
  const right = new Set(b);
  return left.size === right.size && [...left].every((id) => right.has(id));
};

/** A rule as text that two rules that say the same thing have in common: the order of the filters and of their values is no difference, nor is an absent flag, nor the white space round a text. */
function ruleKey(rule: LogSourceRule): string {
  const where = (rule.where ?? [])
    .map((filter: LogSourceFilter) =>
      JSON.stringify([filter.key, filter.not === true, [...filter.values].sort()]),
    )
    .sort();
  return JSON.stringify([rule.defaultsOnly === true, rule.text?.trim() ?? '', where]);
}

/** Whether two selections name and leave out the same sources and have the same rules, in any order. */
export function sameSelection(a: LogSourceSelection, b: LogSourceSelection): boolean {
  return (
    sameNames(a.include, b.include) &&
    sameNames(a.exclude, b.exclude) &&
    sameNames(a.rules.map(ruleKey), b.rules.map(ruleKey))
  );
}

// ---- the words ----

/** The class of a failure in words: `PERMISSION_DENIED` is "Permission denied". */
function classWords(failureClass: string | undefined): string {
  const words = (failureClass ?? '').trim().toLowerCase().replaceAll('_', ' ');
  return words === '' ? '' : `${words.charAt(0).toUpperCase()}${words.slice(1)}`;
}

/** A sentence of the feed without its closing full stop, for a label that ends with it and for a sentence that another part follows. */
function withoutStop(words: string): string {
  return words.replace(/[.!?]+$/u, '');
}

/** "24 failed: Forbidden": how many failed, and why in the feed's words when it gives some. */
function failedClause(failed: number, said: string): string {
  const why = withoutStop(said);
  return `${n(failed)} failed${why === '' ? '' : `: ${why}`}`;
}

/**
 * What the feed says of the failures behind sources that do not stream (the first real run of LOGS-MS, evidence 22-j-nologs-web-logs: the cluster refused the logs of 24 of 60 sources, the scheduler held promotions back after failures
 * of one class in a row, and the 36 that waited did not wait for a slot). It is what the feed's own words add up to; nothing here names what a source is.
 */
export type LogFailure = {
  /** The class of the failure, as the summary says it; '' when it says none. */
  readonly failureClass: string;
  /** How many sources failed. */
  readonly failed: number;
  /** The feed's sentence for it: the words of the first source it lists as failed that has some, else the words of its stalled fact, else the class in words; '' when it names none. */
  readonly said: string;
  /** How many sources wait because the failures hold promotions back, and not because of the limit; 0 when none do. */
  readonly held: number;
  /** No source streams and none is waiting for an instance to read: what is left is failed, held back or over. */
  readonly idle: boolean;
};

/** The feed's sentence for the failures (see `LogFailure.said`). */
function failureWords(
  listing: readonly LogSourceListing[],
  stalled: LogStalled | undefined,
  failureClass: string,
): string {
  for (const listed of listing) {
    const words = listed.state === 'failed' ? (listed.message?.trim() ?? '') : '';
    if (words !== '') {
      return words;
    }
  }

  const stalledWords = stalled?.message.trim() ?? '';
  return stalledWords === '' ? classWords(failureClass) : stalledWords;
}

/**
 * The failures the strip, the footer and the empty list explain, and undefined when there is none to explain. Sources are held back by the failures, and not by the limit, when some wait and either no source streams and the summary
 * carries the class of the failures (a limit holds sources back only while the slots are all taken), or the feed says that is why a source it lists waits. A session whose sources all failed and none waits has the failures to explain too,
 * when the summary carries their class. While sources stream and the feed says nothing of why they wait, the limit is why, as it always was.
 */
export function failureOf(
  summary: LogSummary | undefined,
  listing: readonly LogSourceListing[],
  stalled: LogStalled | undefined,
): LogFailure | undefined {
  if (summary === undefined) {
    return undefined;
  }

  const failureClass = (summary.failureClass ?? '').trim();
  const waiting = summary.waiting ?? 0;
  const none = summary.streaming === 0;
  const named = none && failureClass !== '';
  const held =
    waiting > 0 &&
    (named ||
      listing.some((listed) => listed.state === 'waiting' && listed.waitingReason === 'breaker'))
      ? waiting
      : 0;
  if (!named && held === 0) {
    return undefined;
  }

  return {
    failureClass,
    failed: summary.failed ?? 0,
    said: failureWords(listing, stalled, failureClass),
    held,
    idle: none && (summary.pending ?? 0) === 0,
  };
}

/**
 * What the summary button says: how many of the sources the selection takes stream (the sources that match: a catalog of sixty with thirty selected says thirty, and the footer of the picker says the sixty), and, when there are some,
 * how many more match (they wait for a slot, with the limit that holds them) and how many failed. When failures hold sources back, and the limit is not why they wait, it says how many failed and why, in the feed's words, and how many
 * are held back, and never the limit ("0 of 60 sources · 24 failed: Forbidden · 36 held back"). A feed that does not say how many are selected counts them out of its catalog, and one that knows neither says how many stream: what it
 * lists is not the size of the catalog. It never says "waiting": that is the strip's word for the lines it holds back. A feed that says no counts is counted from what it lists.
 */
export function triggerText(
  summary: LogSummary | undefined,
  fallback: { readonly shown: number; readonly listed: number },
  failure?: LogFailure,
): string {
  if (summary === undefined) {
    return `${n(fallback.shown)} of ${n(fallback.listed)} sources`;
  }

  const matching = summary.selected ?? summary.total;
  const parts = [
    matching === undefined
      ? `${n(summary.streaming)} streaming`
      : `${n(summary.streaming)} of ${n(matching)} sources`,
  ];
  if (failure !== undefined) {
    if ((summary.failed ?? 0) > 0) {
      parts.push(failedClause(summary.failed ?? 0, failure.said));
    }

    if (failure.held > 0) {
      parts.push(`${n(failure.held)} held back`);
    }

    return parts.join(' · ');
  }

  if ((summary.waiting ?? 0) > 0) {
    parts.push(`${n(summary.waiting ?? 0)} more match (limit ${n(summary.limit)})`);
  }

  if ((summary.failed ?? 0) > 0) {
    parts.push(`${n(summary.failed ?? 0)} failed`);
  }

  return parts.join(' · ');
}

/** How many sources the list leaves out, undefined when it leaves out none. */
function unlistedText({ unlisted = 0 }: LogSummary): string | undefined {
  if (unlisted <= 0) {
    return undefined;
  }

  return unlisted === 1 ? '1 source is not listed' : `${n(unlisted)} sources are not listed`;
}

/** What the picker's footer starts with while the draft in the dialog is not what is applied. */
export const NOT_APPLIED = 'Changes not applied';

/**
 * What the picker's footer says of the selection that is applied: that the changes in the dialog are not applied while its draft differs (first, since a footer that is cut loses its end, and a person must not miss that Apply has not
 * been pressed: the first real run of LOGS-MS read "10 more match (limi…"), how many of the catalog are selected (the size of the catalog is said here, and not in the button), how many stream and, when sources wait, how many more
 * match, with the limit (when failures hold them back, how many failed and why and how many are held back, and no limit: it is not why they wait); and that the list of sources is no longer updated when the feed stopped following its
 * catalog. Each is a sentence, and the sentences are told apart by a full stop.
 */
export function footerText(summary: LogSummary, differs: boolean, failure?: LogFailure): string {
  const selected =
    summary.selected === undefined
      ? undefined
      : summary.total === undefined
        ? `${n(summary.selected)} selected`
        : `${n(summary.selected)} of ${n(summary.total)} selected`;
  const counts = [selected, `${n(summary.streaming)} stream`];
  if (failure !== undefined && failure.held > 0) {
    counts.push(
      (summary.failed ?? 0) > 0 ? failedClause(summary.failed ?? 0, failure.said) : undefined,
      `${n(failure.held)} held back`,
    );
  } else if ((summary.waiting ?? 0) > 0) {
    counts.push(`${n(summary.waiting ?? 0)} more match`);
  }

  const held = failure !== undefined && failure.held > 0;
  const sentences = [
    `${counts.filter((part) => part !== undefined).join(', ')}${held ? '' : ` (limit ${n(summary.limit)})`}`,
  ];
  if (differs) {
    sentences.unshift(NOT_APPLIED);
  }

  if (summary.catalogStopped === true) {
    sentences.push(CATALOG_STOPPED);
  }

  const left = unlistedText(summary);
  if (left !== undefined) {
    sentences.push(left);
  }

  return sentences.join('. ');
}

/** The limit the picker offers to raise to when sources wait: as many as are selected, up to what the feed allows, and only when that is more than the limit. None while failures hold sources back: a higher limit starts none of them. */
export function raiseLimitOf(
  summary: LogSummary,
  failure?: LogFailure,
): { readonly label: string; readonly value: number } | undefined {
  if ((summary.waiting ?? 0) <= 0 || (failure?.held ?? 0) > 0) {
    return undefined;
  }

  const value = Math.min(
    summary.ceiling,
    summary.selected ?? summary.streaming + (summary.waiting ?? 0),
  );
  return value > summary.limit ? { label: `Raise limit to ${n(value)}`, value } : undefined;
}

/** What the list says when every selected source failed and nothing streams: how many failed and why, in the feed's sentence (else the class of the failure), and how many sources are held back when there are some. */
export function stalledText(stalled: LogStalled, held = 0): string {
  const said =
    stalled.message.trim() === '' ? classWords(stalled.failureClass) : stalled.message.trim();
  const why = held > 0 ? withoutStop(said) : said;
  return `No source is streaming · ${n(stalled.failed)} failed${why === '' ? '' : `: ${why}`}${held > 0 ? ` · ${n(held)} held back` : ''}`;
}

/**
 * What the list says when it has no line to show and no source streams: the feed's own fact that every selected source failed (`stalled`), or the failures it carries in its counts while the sources it holds back wait, which that fact
 * does not cover (it is made only when no source waits). While every source it follows is opened again after a failure (`retrying`), why, and that it goes on. Nothing while a source streams, and while the limit is why sources wait.
 */
export function emptyNoticeOf(
  stalled: LogStalled | undefined,
  failure: LogFailure | undefined,
  retrying?: LogRetrying,
  waits?: string,
): string | undefined {
  const held = failure?.held ?? 0;
  if (stalled !== undefined) {
    return stalledText(stalled, held);
  }

  // What the sources wait for says more than that they are tried again: a container that cannot start is asked over and over.
  if (waits !== undefined) {
    return waits;
  }

  if (retrying !== undefined) {
    return `${withoutStop(retrying.message)}. Retrying…`;
  }

  return failure?.idle === true && failure.failed > 0
    ? stalledText(
        { failureClass: failure.failureClass, failed: failure.failed, message: failure.said },
        held,
      )
    : undefined;
}

/**
 * What the list says when it has no line to show and none of the sources that may still write has started: what they wait for, as the feed says it on each (the label `waiting`: a container's `ImagePullBackOff`, say). A source that has
 * ended writes nothing more and is not asked. Undefined as soon as one of the others streams or waits for no word of a start, since its lines may come.
 */
export function waitingNoticeOf(listing: readonly LogSourceListing[]): string | undefined {
  const followed = listing.filter(
    (listed) =>
      listed.selected !== false &&
      listed.state !== 'removed' &&
      listed.state !== 'available' &&
      listed.state !== 'ended',
  );
  const reasons = new Set<string>();
  for (const listed of followed) {
    const reason = listed.state === 'streaming' ? undefined : listed.labels?.waiting;
    if (reason === undefined || reason === '') {
      return undefined;
    }

    reasons.add(reason);
  }

  const only = followed.length === 1 ? followed[0] : undefined;
  if (followed.length === 0) {
    return undefined;
  }

  return `${only === undefined ? `${n(followed.length)} sources are` : `${only.label ?? only.id} is`} waiting to start: ${[...reasons].join(', ')}`;
}

/**
 * What the list says when it has no line to show and every source the feed lists has ended while the session goes on (a follow leaves it open): nothing more is coming, and the words of a log that waits ("Waiting for lines…") would say
 * the opposite. A source that is only in the catalog or is gone from it is not followed, as the strip counts them, and a source the feed says nothing of is taken to be followed. The feed's own words when the sources that have some all
 * say the same ("No previous instance": a source that has nothing more to give is not a failure), and that every source ended when they differ or there are none. Nothing while a source is still to come, or has failed: that is another
 * sentence (`emptyNoticeOf`).
 */
export function endedNoticeOf(listing: readonly LogSourceListing[]): string | undefined {
  let ended = false;
  const words = new Set<string>();
  for (const listed of listing) {
    if (listed.state === 'ended') {
      ended = true;
      const said = withoutStop(listed.message?.trim() ?? '');
      if (said !== '') {
        words.add(said);
      }
    } else if (listed.state !== 'available' && listed.state !== 'removed') {
      return undefined;
    }
  }

  if (!ended) {
    return undefined;
  }

  const [only] = words;
  return words.size === 1 && only !== undefined
    ? `Every source has ended: ${only}`
    : 'Every source has ended';
}

/**
 * What the status strip says when the feed refused a change of the sources: that they were not changed, and why in the feed's words. A change made in steps that was refused after its first step says what became of the sources: they
 * were put back as they were (`restored`), or they were changed in part and could not be (`partial`).
 */
export function failureNote(
  error: unknown,
  outcome: 'unchanged' | 'restored' | 'partial' = 'unchanged',
): string {
  const said =
    error instanceof Error ? error.message.trim() : typeof error === 'string' ? error.trim() : '';
  const head =
    outcome === 'unchanged'
      ? 'The sources were not changed'
      : outcome === 'restored'
        ? 'The sources were put back as they were'
        : 'The sources were changed in part and could not be put back';
  return said === '' ? `${head}.` : `${head}: ${/[.!?]$/.test(said) ? said : `${said}.`}`;
}

/**
 * The sentence the status strip says after the state. While the session can still choose its sources, the first of these that there is: the refusal of a change (`note`: the person's news, which stands until they ask again); that the feed stopped
 * following its catalog, since in chips mode nothing else tells a person that the list is no longer updated; and what became of a reading the reader asked for (`news`: that the log was read again, or why it was not), which goes after a while
 * and when the sources are changed. The feed's own facts outrank the news: it says nothing when every source the feed lists has ended and the session is live, so that the kit's strip says it in its own words ("Every source has ended"), as it
 * does for a feed that was not read again. Once the session is over: how it ended, in the feed's words, and nothing else: the person's news is over with the session, and a refusal that came before the end does not stand in front of it (the
 * words of an end that a running session holds are not said), and how many sources its list leaves out, since that list is still read.
 */
export function statusNoteOf(
  note: string | undefined,
  status: Pick<LogFeedStatus, 'state' | 'endMessage' | 'summary' | 'sources'>,
  news?: string,
): string | undefined {
  if (isOver(status)) {
    const end = status.state === 'ended' ? status.endMessage : undefined;
    const left = status.summary === undefined ? undefined : unlistedText(status.summary);
    if (left === undefined) {
      return end;
    }

    return end === undefined ? `${left}.` : `${end} ${left}.`;
  }

  if (note !== undefined) {
    return note;
  }

  if (status.summary?.catalogStopped === true) {
    return `${CATALOG_STOPPED}.`;
  }

  // The kit's strip says every source ended for a session that is live; while the feed starts it says nothing of its own, and the news is the only word there is.
  const live = status.state === 'streaming' || status.state === 'paused';
  return live && endedNoticeOf(status.sources ?? []) !== undefined ? undefined : news;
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

/** A row of the feed's catalog as the picker draws it: its visual is the glyph of the row, and only of the row (a line of the log never draws one). */
export function rowOf(row: LogSourceRow, limit: number | undefined): PagedPickerRow {
  return {
    id: row.id,
    label: row.label,
    values: row.labels,
    default: row.default,
    state: row.state,
    note: noteOf(row, limit),
    visual: row.visual,
  };
}
