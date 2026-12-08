import { MICROS, parseInstant, type RangePresetValue, type StatusSummaryItem, type TimeBand, type TimeSpan } from '@omniviewdev/kit';
import type { GraphHistoryDetails, GraphHistoryOlderDetails, GraphHistoryRecording, GraphHistoryTypeState } from '@omniviewdev/runtime/models';
import { MAX_DEPTH } from '../route';
import { ACCESS, AXIS, BANNER, CANVAS, causeWord, COMPARE, detailsWord, FAILURE, FINDER, HISTORY, ignoredWord, INSPECTOR, RECORDED, STATUS_LINE, stateWords } from '../words';
import { MAX_NODES, type GraphSnapshot } from './model';
import { agoLong, agoShort, momentText, spanText, type ZoneMode } from './time';
import type { Problem } from './problem';
import type { FinderResults, Found } from './types';
import type { When } from './inspector';

// What the page says about its state, as data the views draw: the banners over and under the canvas, what the canvas itself is (loading, empty and why, failed, ready), the status line, and what a time is in terms of what was observed. All pure: a
// snapshot and the page's way of saying a time give the same plan every time, so every state of screen 06 is a case here and is tested here. No sentence is made in a view.

/** The page's way of saying a time: the zone the person chose is behind it. */
export type Say = {
  /** `Dec 2, 14:20:07`. */
  readonly moment: (instant: string) => string;
  /** `5 days ago`. */
  readonly ago: (instant: string) => string;
  /** `5 d ago`. */
  readonly agoShort: (instant: string) => string;
};

// ---- What was observed at a time ----

/** What the axis's bands say of one instant. `unknown`: the bands are not known (not read yet, or could not be read), or none covers it. */
export type Where =
  | { readonly state: 'live' }
  | { readonly state: 'observed' }
  | { readonly state: 'partial'; readonly note: string }
  | { readonly state: 'not-observed'; readonly span: TimeSpan; readonly lastKnown: string }
  | { readonly state: 'before-start'; readonly span: TimeSpan }
  | { readonly state: 'unknown' };

/** The stretch of the bands that holds `at`, as the axis would say it. A gap's `lastKnown` is the instant its stretch begins: the last time before it that the history was watching. */
export function whereAt(bands: readonly TimeBand[] | undefined, at: string | undefined): Where {
  if (at === undefined) {
    return { state: 'live' };
  }

  const point = parseInstant(at);
  if (bands === undefined || point === undefined) {
    return { state: 'unknown' };
  }

  for (const band of bands) {
    const from = parseInstant(band.span.from);
    const to = parseInstant(band.span.to);
    if (from === undefined || to === undefined || point < from || point >= to) {
      continue;
    }

    switch (band.kind) {
      case 'observed':
        return { state: 'observed' };
      case 'partial':
        return { state: 'partial', note: band.note ?? '' };
      case 'not-observed':
        return { state: 'not-observed', span: band.span, lastKnown: band.span.from };
      case 'before-start':
        return { state: 'before-start', span: band.span };
    }
  }

  return { state: 'unknown' };
}

// ---- Banners ----

/** What a banner's button does on the graph: the view maps each to the model. */
export type BannerAction = 'live' | 'retry-graph' | 'retry-changes' | 'retry-coverage' | 'fewer-steps' | 'more-steps' | 'start-of-history';

/** What a banner's button does over the list of versions. */
export type HistoryBannerAction = 'retry-history' | 'retry-gaps';

export type Banner<Action extends string = BannerAction> = {
  readonly id: string;
  readonly tone: 'info' | 'warning' | 'error';
  readonly title: string | undefined;
  readonly message: string;
  readonly actions: ReadonlyArray<{ readonly id: Action; readonly label: string }>;
};

const historyStartOf = (state: GraphSnapshot): string => (state.access.kind === 'ready' ? state.access.historyStart : '');

/** The link that was followed names what the page could not read: it says so, in every view. */
export const ignoredBanners = (state: GraphSnapshot): Array<Banner<never>> =>
  state.ignored.length === 0 ? [] : [{ id: 'ignored', tone: 'info', title: undefined, message: BANNER.ignored(state.ignored.map(ignoredWord)), actions: [] }];

/** What the page tells the person about what is drawn, in the order it matters: the link, the time, what the last read could not do, what was not observed, what was left out. */
export function bannersOf(state: GraphSnapshot, say: Say): readonly Banner[] {
  const banners: Banner[] = ignoredBanners(state);
  const { graph, axis, request } = state;

  const ready = graph.kind === 'ready' ? graph.data : undefined;
  const where = whereAt(axis.bands, request.at);
  if (request.at !== undefined) {
    banners.push({ id: 'past', tone: 'info', title: BANNER.pastTitle(say.moment(request.at)), message: BANNER.pastMessage, actions: [{ id: 'live', label: AXIS.backToLive }] });
  }

  // The graph draws a resource that is gone dashed and says nothing of when it went: that is read apart, and said here once it is known. A name that holds another object now has no end of its own to say. A resource that a relationship only names
  // has no state at the time shown, so nothing of it was removed or replaced: it is said to be only referred to.
  const centre = state.scene === undefined ? undefined : state.scene.byId.get(state.scene.centreId);
  if (centre?.unresolved === true) {
    banners.push({ id: 'unresolved', tone: 'info', title: BANNER.unresolvedTitle, message: BANNER.unresolvedMessage, actions: [] });
  } else if (centre?.state === 'historical') {
    banners.push({ id: 'replaced', tone: 'info', title: BANNER.replacedTitle, message: BANNER.replacedMessage, actions: [] });
  } else if (centre?.state === 'removed' && state.centreGone.kind !== 'loading') {
    const gone = state.centreGone.kind === 'ready' ? state.centreGone.gone : undefined;
    banners.push({ id: 'gone', tone: 'info', title: BANNER.goneTitle, message: gone === undefined ? BANNER.goneUnknown : BANNER.goneMessage(whenText(gone.when, say, 'sentence')), actions: [] });
  }

  if (where.state === 'not-observed') {
    banners.push({ id: 'gap', tone: 'warning', title: BANNER.gapTitle, message: BANNER.gapMessage(say.moment(where.lastKnown), say.moment(where.span.from), say.moment(where.span.to)), actions: [] });
  }

  const start = historyStartOf(state);
  if ((ready?.read.coverage.beforeHistoryStart === true || where.state === 'before-start') && start !== '') {
    banners.push({ id: 'before-start', tone: 'info', title: BANNER.beforeStartTitle(say.moment(start)), message: BANNER.beforeStartMessage, actions: [{ id: 'start-of-history', label: AXIS.startOfHistory }] });
  }

  if (graph.kind === 'ready' && graph.stale !== undefined) {
    banners.push({ id: 'stale', tone: 'warning', title: BANNER.staleTitle, message: `${BANNER.staleMessage(say.ago(graph.data.readAt))} ${problemLine(graph.stale)}`.trim(), actions: [{ id: 'retry-graph', label: BANNER.retry }] });
  }

  if (ready !== undefined && ready.read.coverage.partial && ready.read.coverage.unobserved.length > 0) {
    const kinds = [...new Set(ready.read.coverage.unobserved.map((population) => state.kindName(population.type)))].sort();
    banners.push({ id: 'partial', tone: 'warning', title: BANNER.partialTitle, message: BANNER.partialMessage(kinds, ready.read.coverage.unobservedTotal > ready.read.coverage.unobserved.length), actions: [] });
  }

  if (ready?.read.truncation.truncated === true) {
    const { causes } = ready.read.truncation;
    if (causes.length > 0 && causes.every((cause) => cause === 'depth')) {
      // Nothing was left out by a limit: the graph stops at the steps that were asked for, and there is more beyond. That is information, with the way to see more, not a warning.
      banners.push({ id: 'more-steps', tone: 'info', title: BANNER.moreStepsTitle(state.depth), message: BANNER.moreStepsMessage, actions: state.depth < MAX_DEPTH ? [{ id: 'more-steps', label: BANNER.moreSteps(state.depth + 1) }] : [] });
    } else {
      const shown = state.scene?.read.resources ?? ready.read.nodes.length;
      banners.push({
        id: 'truncated',
        tone: 'warning',
        title: BANNER.truncatedTitle(shown),
        message: `${causes.map((cause) => causeWord(cause, state.depth)).join(' ')} ${BANNER.truncatedMessage}`.trim(),
        actions: state.depth > 1 ? [{ id: 'fewer-steps', label: BANNER.fewerSteps(state.depth - 1) }] : [],
      });
    }
  }

  if (axis.changes === 'ready' && axis.changesScanCut) {
    banners.push({ id: 'changes-scan', tone: 'warning', title: undefined, message: BANNER.changesScan, actions: [] });
  }

  if (axis.changes === 'failed') {
    banners.push({ id: 'changes-failed', tone: 'warning', title: undefined, message: BANNER.changesFailed, actions: [{ id: 'retry-changes', label: BANNER.retry }] });
  }

  if (axis.coverage === 'too-many-gaps') {
    banners.push({ id: 'too-many-gaps', tone: 'info', title: undefined, message: BANNER.tooManyGaps, actions: [] });
  }

  if (axis.unitsCut && axis.coverage === 'ready') {
    banners.push({ id: 'units-cut', tone: 'info', title: undefined, message: BANNER.unitsCut, actions: [] });
  }

  return banners;
}

/** What the page tells the person about the list of versions: the link, then what its reads could not do. A gap that could not be read is unknown, not absent, and the list does not draw it. */
export function historyBannersOf(state: GraphSnapshot): ReadonlyArray<Banner<HistoryBannerAction>> {
  const banners: Array<Banner<HistoryBannerAction>> = ignoredBanners(state);
  const { versions, gaps } = state.history;
  if (versions.kind === 'ready') {
    if (versions.more.kind === 'failed') {
      banners.push({ id: 'more-failed', tone: 'warning', title: HISTORY.moreFailed, message: problemLine(versions.more.problem), actions: [{ id: 'retry-history', label: BANNER.retry }] });
    }

    if (versions.scanCut) {
      banners.push({ id: 'versions-scan', tone: 'warning', title: undefined, message: HISTORY.scan, actions: [] });
    }
  }

  if (gaps.kind === 'failed') {
    banners.push({ id: 'gaps-failed', tone: 'warning', title: undefined, message: HISTORY.gapsFailed, actions: [{ id: 'retry-gaps', label: BANNER.retry }] });
  }

  if (gaps.kind === 'ready' && gaps.cut) {
    banners.push({ id: 'gaps-cut', tone: 'info', title: undefined, message: HISTORY.gapsCut, actions: [] });
  }

  return banners;
}

/**
 * What the page tells the person about a comparison of the graph at two times, besides the note that says what is compared (a line of its own that the person can close, not a banner). Warnings are banners and every one is said: a bound that cut a neighbourhood, the
 * changes that were left out, a stretch of the window in which nothing was observed, a read that failed. Information is said by one banner at a time, the one that matters most to how the marks on the graph are read, in this order: the link that named what the page could
 * not read; resources drawn without a mark because what they are was not observed (unknown, not absent); a time before the history starts, which nothing is known of; changes with no time of their own; and last that the graph goes on beyond the steps that were asked
 * for. The others wait while a banner above them is said: the list of the changes and the axis hold what they say, and each is said when the ones before it no longer hold.
 */
export function compareBannersOf(state: GraphSnapshot, say: Say): readonly Banner[] {
  const { compare, axis, depth } = state;
  const warnings: Banner[] = [];
  const information: Banner[] = ignoredBanners(state);
  if (compare.view.kind === 'ready') {
    const { data } = compare.view;
    const causes = [...new Set([...data.truncation.a, ...data.truncation.b])];
    const stepsOnly = causes.length > 0 && causes.every((cause) => cause === 'depth');
    const gaps = compare.gaps?.length ?? 0;
    if (causes.length > 0 && !stepsOnly) {
      warnings.push({ id: 'truncated', tone: 'warning', title: BANNER.truncatedTitle(data.read.nodes.length), message: `${causes.map((cause) => causeWord(cause, depth)).join(' ')} ${BANNER.truncatedMessage}`.trim(), actions: depth > 1 ? [{ id: 'fewer-steps', label: BANNER.fewerSteps(depth - 1) }] : [] });
    }

    if (data.changesCut) {
      warnings.push({ id: 'changes-cut', tone: 'warning', title: undefined, message: COMPARE.changesCut, actions: [] });
    }

    if (gaps > 0) {
      warnings.push({ id: 'compare-gaps', tone: 'warning', title: undefined, message: data.undated ? `${COMPARE.gaps(gaps)} ${COMPARE.undated}` : COMPARE.gaps(gaps), actions: [] });
    }

    if (data.counts.unknown > 0) {
      information.push({ id: 'compare-unknown', tone: 'info', title: undefined, message: COMPARE.unknown(data.counts.unknown), actions: [] });
    }

    const start = historyStartOf(state);
    if ((data.beforeStart.a || data.beforeStart.b) && start !== '') {
      information.push({ id: 'compare-before-start', tone: 'info', title: BANNER.beforeStartTitle(say.moment(start)), message: COMPARE.beforeStart, actions: [{ id: 'start-of-history', label: AXIS.startOfHistory }] });
    }

    // The gaps' own sentence says it too, so a change with no time of its own is said here only when no gap is.
    if (data.undated && gaps === 0) {
      information.push({ id: 'compare-undated', tone: 'info', title: undefined, message: COMPARE.undated, actions: [] });
    }

    if (stepsOnly) {
      information.push({ id: 'more-steps', tone: 'info', title: BANNER.moreStepsTitle(depth), message: BANNER.moreStepsMessage, actions: depth < MAX_DEPTH ? [{ id: 'more-steps', label: BANNER.moreSteps(depth + 1) }] : [] });
    }
  }

  if (axis.coverage === 'failed') {
    warnings.push({ id: 'compare-coverage-failed', tone: 'warning', title: undefined, message: COMPARE.coverageFailed, actions: [{ id: 'retry-coverage', label: BANNER.retry }] });
  }

  if (compare.view.kind === 'ready' && state.graph.kind === 'ready' && state.graph.stale !== undefined) {
    warnings.push({ id: 'stale', tone: 'warning', title: BANNER.staleTitle, message: `${BANNER.staleMessage(say.ago(state.graph.data.readAt))} ${problemLine(state.graph.stale)}`.trim(), actions: [{ id: 'retry-graph', label: BANNER.retry }] });
  }

  return [...warnings, ...information.slice(0, 1)];
}

/** The host's own sentence for a problem, or its title when it gave none. */
export const problemLine = (problem: Problem): string => (problem.detail === '' ? problem.title : problem.detail);

// ---- The canvas ----

export type CanvasPlan =
  | { readonly kind: 'loading' }
  | { readonly kind: 'empty'; readonly title: string; readonly hint: string }
  | { readonly kind: 'failed'; readonly title: string; readonly message: string }
  | { readonly kind: 'ready' };

/** What the canvas is. A failed read is `failed`, never `empty`; the history having nothing of the resource is `empty` and says which empty it is. */
export function canvasOf(state: GraphSnapshot, say: Say): CanvasPlan {
  const { graph, request } = state;
  if (request.resource === undefined) {
    return { kind: 'empty', title: CANVAS.find.title, hint: CANVAS.find.hint };
  }

  switch (graph.kind) {
    case 'idle':
    case 'loading':
      return { kind: 'loading' };
    case 'failed':
      return { kind: 'failed', title: CANVAS.failed, message: problemLine(graph.problem) };
    case 'absent':
      return request.at === undefined ? { kind: 'empty', ...CANVAS.noRecordNow } : { kind: 'empty', ...CANVAS.noRecord };
    case 'ready': {
      if (graph.data.read.nodes.length > 0) {
        return { kind: 'ready' };
      }

      const start = historyStartOf(state);
      return graph.data.read.coverage.beforeHistoryStart && start !== '' ? { kind: 'empty', ...CANVAS.beforeStart(say.moment(start)) } : { kind: 'empty', ...CANVAS.noRecord };
    }
  }
}

/** The canvas's accessible name: what is drawn, how much, around what, and when. */
export function canvasLabelOf(state: GraphSnapshot, say: Say): string {
  const scene = state.scene;
  const { request } = state;
  const when =
    request.compare !== undefined && request.at !== undefined
      ? CANVAS.showingBetween(say.moment(request.at), request.compare === 'live' ? CANVAS.showingNowLater : CANVAS.showingAtLater(say.moment(request.compare)))
      : request.at === undefined
        ? CANVAS.showingNow
        : CANVAS.showingAt(say.moment(request.at));
  const centre = scene?.nodes.find((node) => node.id === scene.centreId)?.label ?? '';
  return CANVAS.label({ resources: scene?.shown.resources ?? 0, relationships: scene?.shown.relationships ?? 0, centre, steps: state.depth, when });
}

// ---- The status line ----

/** What the status line says of a read that was cut: the cause, so that a graph that stops at the steps that were asked for is not called a limit, and a limit is named for what it is. */
function statusCutOf(causes: readonly string[], depth: number): StatusSummaryItem {
  if (causes.length > 0 && causes.every((cause) => cause === 'depth')) {
    return { text: STATUS_LINE.moreBeyond(depth), tone: 'muted' };
  }

  if (causes.includes('nodes')) {
    return { text: STATUS_LINE.cut(MAX_NODES), tone: 'warning' };
  }

  const text = causes.includes('edges') ? STATUS_LINE.cutEdges : causes.includes('fanOut') ? STATUS_LINE.cutFanOut : causes.includes('rows') ? STATUS_LINE.cutRows : causes.includes('scan') ? STATUS_LINE.cutScan : STATUS_LINE.cutOther;
  return { text, tone: 'warning' };
}

/** The two groups of the status line under the axis: what is drawn and what was left out, and how fresh it is. */
export function statusLineOf(state: GraphSnapshot, say: Say): { readonly start: readonly StatusSummaryItem[]; readonly end: readonly StatusSummaryItem[] } {
  const { scene, graph, axis, request } = state;
  const start: StatusSummaryItem[] = [];
  const end: StatusSummaryItem[] = [];
  if (scene === undefined || graph.kind !== 'ready') {
    return { start, end };
  }

  const centre = scene.nodes.find((node) => node.id === scene.centreId)?.label ?? '';
  const resources = STATUS_LINE.resources(scene.read.resources);
  const relationships = STATUS_LINE.relationships(scene.read.relationships);
  start.push({ value: resources.value, label: resources.label }, { value: relationships.value, label: relationships.label });
  if (centre !== '') {
    start.push({ text: STATUS_LINE.stepsFrom(state.depth, centre) });
    if (scene.read.resources <= 1 && scene.read.relationships === 0) {
      start.push({ text: request.at === undefined ? STATUS_LINE.nothingJoined : STATUS_LINE.nothingJoinedThen, tone: 'muted' });
    }
  }

  if (scene.shown.resources !== scene.read.resources) {
    start.push({ text: STATUS_LINE.shown(scene.shown.resources, scene.read.resources), tone: 'warning' });
  }

  if (axis.changes === 'ready' && axis.changeTimes.length === 0 && !axis.changesCut) {
    const nothing = axis.bands?.every((band) => band.kind === 'not-observed' || band.kind === 'before-start') === true;
    start.push({ text: nothing ? STATUS_LINE.nothingObserved : STATUS_LINE.noChanges, tone: nothing ? 'warning' : 'muted' });
  } else if (axis.changes === 'ready' && axis.changesCut) {
    start.push({ text: STATUS_LINE.changesCut, tone: 'muted' });
  }

  const { truncated, causes } = graph.data.read.truncation;
  end.push(truncated ? statusCutOf(causes, state.depth) : { text: STATUS_LINE.complete(MAX_NODES), tone: 'muted' });
  if (request.at === undefined) {
    end.push({ text: graph.refreshing ? STATUS_LINE.refreshing : STATUS_LINE.updated(say.agoShort(graph.data.readAt)), tone: 'muted' });
  } else {
    end.push({ text: STATUS_LINE.asOf(say.moment(request.at)), tone: 'muted' });
  }

  end.push({ text: STATUS_LINE.readIn(graph.data.readMs), tone: 'muted' });
  return { start, end };
}

// ---- What failed ----

/** The facts of a failed read, for a person who reports it: what failed, why in the host's words, which connection, which request. */
export function failureRows(state: GraphSnapshot, what: 'access' | 'graph', connection: string): ReadonlyArray<{ readonly label: string; readonly value: string; readonly mono?: boolean }> {
  const problem = state.access.kind === 'failed' && what === 'access' ? state.access.problem : state.graph.kind === 'failed' ? state.graph.problem : undefined;
  if (problem === undefined) {
    return [];
  }

  const centre = state.request.resource?.id ?? '';
  return [
    { label: FAILURE.what, value: what === 'access' ? FAILURE.readingAccess : FAILURE.readingGraph(centre, state.depth) },
    { label: FAILURE.why, value: problemLine(problem) },
    ...(connection === '' ? [] : [{ label: FAILURE.connection, value: connection }]),
    ...(problem.requestId === undefined ? [] : [{ label: FAILURE.request, value: problem.requestId, mono: true }]),
  ];
}

/** The presets the axis offers, with the words of each button: "24 h" and "7 d" as they are, and "All" with the age of the history while that is less than a week, so that a button says what it would show. */
export function presetOptionsOf(state: GraphSnapshot): ReadonlyArray<{ readonly value: RangePresetValue; readonly label: string }> {
  const start = state.access.kind === 'ready' ? parseInstant(state.access.historyStart) : undefined;
  const now = parseInstant(state.now);
  const age = start === undefined || now === undefined ? undefined : now - start;
  return state.axis.presets.map((value) => ({
    value,
    label: value === '24h' ? AXIS.preset24h : value === '7d' ? AXIS.preset7d : age !== undefined && age <= 7n * MICROS.day ? AXIS.presetAllSince(spanText(age)) : AXIS.presetAll,
  }));
}

// ---- The left pane ----

/** One kind of the connection, as the "What is recorded" section lists it: what the host does with it, and the line under it (that what is recorded of it can't be complete, and what is kept of its resources). */
export type RecordedRow = {
  readonly id: string;
  readonly label: string;
  readonly state: GraphHistoryTypeState;
  readonly partial: boolean;
  readonly details: GraphHistoryDetails | undefined;
  readonly detail: string | undefined;
  /** What stands of the details the host recorded of the kind before its plugin declared it sensitive: absent when the host has nothing to say. */
  readonly older: GraphHistoryOlderDetails | undefined;
};

const detailLineOf = (partial: boolean, details: GraphHistoryDetails | undefined): string | undefined => {
  const parts = [partial ? FINDER.partialKind : undefined, details === undefined ? undefined : detailsWord(details)].filter((part) => part !== undefined);
  return parts.length === 0 ? undefined : parts.join(' · ');
};

/** What the host records of the connection, kind by kind, and the relationships it does not record. Nothing when the history is not ready for the connection; when none of its kinds can be recorded, the kinds with the reason, which is all there is. */
export function recordedOf(state: GraphSnapshot): { readonly kinds: readonly RecordedRow[]; readonly unrecorded: readonly string[] } | undefined {
  const { access } = state;
  if (access.kind !== 'ready' && access.kind !== 'unrecordable') {
    return undefined;
  }

  const { recording } = access;
  return {
    kinds: recording.types
      .map((type) => ({ id: type.type, label: state.kindName(type.type), state: type.state, partial: type.partial, details: type.details, detail: detailLineOf(type.partial, type.details), older: type.olderDetails }))
      .sort((a, b) => a.label.localeCompare(b.label)),
    unrecorded: recording.unrecordedRelationships,
  };
}

/**
 * How many of the kinds the host means to record with the connection it records now. A kind counts when the host follows it, or would but for the connection's own access (it is stopped, or the plugin could list only part of it); one the host will
 * not record at all (no identity that outlives the connection, over the limit, no list by scope) is not one it meant to.
 */
export function recordedKinds(recording: GraphHistoryRecording): { readonly recorded: number; readonly meant: number } {
  const meant = recording.types.filter((type) => type.state === 'recording' || type.state === 'starting' || type.state === 'interrupted' || type.state === 'incomplete' || type.state === 'stopped');
  return { recorded: meant.filter((type) => type.state === 'recording').length, meant: meant.length };
}

/** Whether the connection's own access lets the host read none of its kinds: each is stopped, or listed only in part. Nothing is read with the connection, whatever other connections to the same system recorded. */
export function withoutAccess(recording: GraphHistoryRecording): boolean {
  return recording.types.length > 0 && recording.types.every((type) => type.state === 'stopped' || type.state === 'incomplete');
}

/**
 * The line under "What is recorded" about the older details of a kind, or nothing when there are none: that they are still in the history and a person has yet to choose, that they are being removed, were removed (and when), or are kept by choice.
 * It says which details by the time the host stopped recording them, and says so when it cannot tell.
 */
export function olderDetailsLine(row: Pick<RecordedRow, 'label' | 'older'>, say: Say): string | undefined {
  const { older } = row;
  if (older === undefined) {
    return undefined;
  }

  const instant = older.stopped === '' ? older.before : older.stopped;
  const before = instant === '' ? RECORDED.older.beforeUnknown : say.moment(instant);
  switch (older.state) {
    case 'awaiting':
      return older.recorded === undefined ? RECORDED.older.awaitingUnknown(row.label) : RECORDED.older.awaiting(row.label);
    case 'removing':
      return RECORDED.older.removing(row.label, before);
    case 'removed':
      return RECORDED.older.removed(row.label, before, say.moment(older.finished));
    case 'kept':
      return RECORDED.older.kept(row.label, before, older.removed);
  }
}

/** What the host keeps of the labels and the facts of the resources of a kind: nothing is said when the history is not ready for the connection, or the host does not follow the kind. */
export function typeDetailsOf(state: GraphSnapshot, type: string): GraphHistoryDetails | undefined {
  return state.access.kind === 'ready' ? state.access.recording.types.find((entry) => entry.type === type)?.details : undefined;
}

/** The name the page gives the connection it is about. */
export const connectionName = (state: GraphSnapshot): string => (state.connections.kind === 'ready' ? (state.connections.current?.name ?? ACCESS.unnamed) : ACCESS.unnamed);

/** What decides the notice of the inspector: the history holds no state of the resource at the time shown (a relationship only names it), its population was not observed, or the resource was removed (when). */
export type InspectorNoticeInput = { readonly unresolved: boolean; readonly unobserved: boolean; readonly removed: When | undefined };

/** A time of the history as the page says it, in a row (`row`) or in a sentence: the moment, or, when the host noticed it only after a gap in what it observed, the stretch it lies in. */
export function whenText(when: When, say: Say, place: 'row' | 'sentence'): string {
  if (when.after === '') {
    return say.moment(when.at);
  }

  const [from, to] = [say.moment(when.after), say.moment(when.at)];
  return place === 'row' ? INSPECTOR.betweenValue(from, to) : INSPECTOR.between(from, to);
}

/** The notice the inspector gives for a resource that is gone or last known. */
export function inspectorNotice(input: InspectorNoticeInput, say: Say): { readonly tone: 'info' | 'warning'; readonly title: string; readonly message: string } | undefined {
  if (input.unresolved) {
    return { tone: 'info', title: INSPECTOR.unresolvedTitle, message: INSPECTOR.unresolvedMessage };
  }

  if (input.unobserved) {
    return { tone: 'warning', title: INSPECTOR.lastSeenTitle, message: INSPECTOR.lastSeenMessage };
  }

  if (input.removed !== undefined) {
    return { tone: 'info', title: INSPECTOR.removedTitle, message: INSPECTOR.removedMessage(whenText(input.removed, say, 'sentence')) };
  }

  return undefined;
}

/** The page's way of saying a time in the zone the person chose (the viewer's own when `timeZone` is absent), measured from `now`. */
export function sayOf(zone: ZoneMode, timeZone: string | undefined, now: string): Say {
  const clock = { zone, timeZone };
  // The page's clock ticks every few seconds, so a read that finished after the last tick is later than `now`: it is measured from itself, which is no time ago, and never from a moment before it was.
  const upTo = (instant: string): string => {
    const then = parseInstant(instant);
    const at = parseInstant(now);
    return then !== undefined && at !== undefined && then > at ? instant : now;
  };

  return { moment: (instant) => momentText(instant, clock, now), ago: (instant) => agoLong(instant, upTo(instant)), agoShort: (instant) => agoShort(instant, upTo(instant)) };
}

// ---- The finder ----

/** What the finder says of how far to trust its list: part of the kind that was not observed at the time read, a time before the history starts, and a page that the history's bound on its work ended, so that it may hold fewer matches than there are. */
export type FinderNote = { readonly id: 'before-start' | 'partial' | 'scan'; readonly tone: 'info' | 'warning'; readonly message: string };

/** What a match of the finder says besides its name: where it is, and how it stands compared with the time that was read. A resource that did not exist then says when it was removed, and one that existed then and does not now says it was removed since. */
export function foundWordsOf(found: Found, place: string, say: Say): { readonly detail: string | undefined; readonly meta: string | undefined; readonly tip: string | undefined } {
  if (found.removed !== undefined) {
    const when = whenText(found.removed, say, 'sentence');
    const removed = FINDER.removedAt(when);
    return { detail: place === '' ? removed : `${place} · ${removed}`, meta: FINDER.removedWord(found.state), tip: FINDER.removedTip(found.state, when) };
  }

  return {
    detail: place === '' ? undefined : place,
    meta: found.state === 'live' ? undefined : stateWords.sublabel(found.state, false),
    tip: found.state === 'live' ? undefined : stateWords.label(found.state, false),
  };
}

export function finderNotesOf(results: FinderResults, say: Say, at: string | undefined): readonly FinderNote[] {
  if (results.kind !== 'ready') {
    return [];
  }

  const notes: FinderNote[] = [];
  if (results.coverage.beforeHistoryStart) {
    // A find at a time before the history starts finds nothing at all. A find that includes the removed resources reaches back from any time, and says it leaves out the ones that were removed before the history started.
    const start = parseInstant(results.coverage.historyStart);
    const asked = at === undefined ? undefined : parseInstant(at);
    const before = start !== undefined && asked !== undefined && asked < start;
    notes.push({ id: 'before-start', tone: 'info', message: (before ? FINDER.beforeStart : FINDER.removedBeforeStart)(say.moment(results.coverage.historyStart)) });
  }

  if (results.coverage.partial) {
    notes.push({ id: 'partial', tone: 'warning', message: FINDER.partial });
  }

  if (results.scanCut && results.more.kind !== 'looking') {
    notes.push({ id: 'scan', tone: 'warning', message: FINDER.scan(results.pages) });
  }

  return notes;
}
