import {
  MICROS,
  parseInstant,
  type BadgeProps,
  type IconName,
  type RangePresetValue,
  type StatusSummaryItem,
  type TimeBand,
  type TimeSpan,
} from '@omniviewdev/kit';
import type {
  GraphHistoryDetails,
  GraphHistoryOlderDetails,
  GraphHistoryRecording,
  GraphHistoryTypeState,
} from '@omniviewdev/runtime/models';
import {
  ACCESS,
  AXIS,
  BANNER,
  CANVAS,
  causeName,
  causeWord,
  COMPARE,
  detailsLabel,
  detailsWord,
  FAILURE,
  FINDER,
  HISTORY,
  ignoredWord,
  INSPECTOR,
  RECORDED,
  STATUS_LINE,
  typeStateLabel,
  typeStateWord,
} from '../words';
import type { GraphSnapshot } from './model';
import { agoLong, agoShort, momentText, spanText, type ZoneMode } from './time';
import { linksIncomplete } from './links';
import type { Problem } from './problem';
import type { FinderResults, Found, GraphData } from './types';
import type { RecordedWhen } from '@omniviewdev/runtime/api';

// What the page says about its state, as data the views draw: the one banner over the canvas, what the canvas itself is (loading, empty and why, failed, ready), the status line, and what a time is in terms of what was observed. All pure: a
// snapshot and the page's way of saying a time give the same plan every time, so every state of screen 06 is a case here and is tested here. No sentence is drawn from here: a state is a mark (a glyph or a count with a name, and a sentence that is its tip), and a banner holds a
// time or a few words and the way out.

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
export type BannerAction =
  | 'live'
  | 'retry-graph'
  | 'retry-changes'
  | 'retry-coverage'
  | 'retry-catalog'
  | 'start-of-history';

/** What a banner's button does over the list of versions. */
export type HistoryBannerAction = 'retry-history' | 'retry-gaps';

/**
 * A banner is a time or a few words and the way out. `icon` is a glyph before it that says what the view is (`eye-off` for a time nobody observed); `message` is what stands after the title, a value and never a sentence (the moment the graph is as of, when the history
 * starts, the kinds that were not observed); `description` is the sentence it does not draw: what a screen reader reads after the title. It is not a tip: a banner has none.
 */
export type Banner<Action extends string = BannerAction> = {
  readonly id: string;
  readonly tone: 'info' | 'warning' | 'error';
  readonly icon?: IconName | undefined;
  readonly title: string;
  readonly message?: string | undefined;
  readonly description: string | undefined;
  readonly actions: ReadonlyArray<{ readonly id: Action; readonly label: string }>;
};

const historyStartOf = (state: GraphSnapshot): string =>
  state.access.kind === 'ready' ? state.access.historyStart : '';

/** The banner of a read again that failed: what is drawn is the read before it, and the banner says as of when. */
function staleBanner(data: GraphData, stale: Problem, say: Say): Banner {
  const moment = say.moment(data.settled === '' ? data.readAt : data.settled);
  return {
    id: 'stale',
    tone: 'warning',
    title: BANNER.staleTitle,
    message: BANNER.asOf(moment),
    description: `${BANNER.staleDetail(moment)} ${problemLine(stale)}`.trim(),
    actions: [{ id: 'retry-graph', label: BANNER.retry }],
  };
}

/** The link that was followed names what the page could not read: it says so, in every view. */
export const ignoredBanners = (state: GraphSnapshot): Array<Banner<never>> =>
  state.ignored.length === 0
    ? []
    : [
        {
          id: 'ignored',
          tone: 'info',
          title: BANNER.ignoredTitle,
          description: BANNER.ignored(state.ignored.map(ignoredWord)),
          actions: [],
        },
      ];

/**
 * The one banner of the Explore view, and never a second: a read that failed (the graph is older than it looks, or the bars are not drawn), else the past time with the way back to live, else the link that named what the page could not read. A past time that was not fully
 * observed (nobody watched, it is before the history starts, or only part of it was observed) makes the view untrustworthy, so its banner takes the warning tone and a glyph before the time that says which (`eye-off`, `history`, `circle-half`: the glyphs of the axis's readout), and the
 * canvas shows it too. What the page used to say in a banner besides these (a resource that is gone, a limit) is a mark in the status line (`statusLineOf`) or on the canvas, so that no banner stacks on another.
 */
export function bannersOf(state: GraphSnapshot, say: Say): readonly Banner[] {
  const { graph, axis, request } = state;
  if (graph.kind === 'ready' && graph.stale !== undefined) {
    return [staleBanner(graph.data, graph.stale, say)];
  }

  if (axis.changes === 'failed') {
    return [
      {
        id: 'changes-failed',
        tone: 'warning',
        title: BANNER.changesFailedTitle,
        description: BANNER.changesFailed,
        actions: [{ id: 'retry-changes', label: BANNER.retry }],
      },
    ];
  }

  if (request.at !== undefined) {
    return [pastBanner(state, say, request.at)];
  }

  return ignoredBanners(state);
}

/** The banner of a past time: what the bands say of it and what the read says (a read may say a kind was not observed while the bands say the time was), as a tone, a glyph and a sentence. */
function pastBanner(state: GraphSnapshot, say: Say, at: string): Banner {
  const { graph, axis } = state;
  const where = whereAt(axis.bands, at);
  const coverage = graph.kind === 'ready' ? graph.data.read.coverage : undefined;
  const start = historyStartOf(state);
  const open = {
    id: 'past',
    title: say.moment(at),
    actions: [{ id: 'live', label: AXIS.backToLive }],
  } as const;
  if (where.state === 'not-observed') {
    return {
      ...open,
      tone: 'warning',
      icon: 'eye-off',
      description: `${BANNER.pastDetail} ${BANNER.gap(say.moment(where.lastKnown), say.moment(where.span.from), say.moment(where.span.to))}`,
    };
  }

  if ((where.state === 'before-start' || coverage?.beforeHistoryStart === true) && start !== '') {
    return {
      ...open,
      tone: 'warning',
      icon: 'history',
      message: BANNER.startsAt(say.moment(start)),
      description: `${BANNER.pastDetail} ${BANNER.beforeStart(say.moment(start))}`,
    };
  }

  if (
    where.state === 'partial' ||
    (coverage?.partial === true && coverage.unobserved.length > 0) ||
    (coverage !== undefined && coverage.skipped.length > 0)
  ) {
    const kinds =
      coverage === undefined
        ? []
        : [
            ...new Set(coverage.unobserved.map((population) => state.kindName(population.type))),
          ].sort();
    const said =
      kinds.length === 0
        ? where.state === 'partial'
          ? where.note
          : ''
        : BANNER.partial(
            kinds,
            coverage !== undefined && coverage.unobservedTotal > coverage.unobserved.length,
          );
    const named =
      kinds.length === 0
        ? where.state === 'partial' && where.note !== ''
          ? `Not observed: ${where.note}`
          : undefined
        : BANNER.notObserved(
            kinds,
            coverage !== undefined && coverage.unobservedTotal > coverage.unobserved.length,
          );
    return {
      ...open,
      tone: 'warning',
      icon: 'circle-half',
      message: named,
      description: said === '' ? BANNER.pastDetail : `${BANNER.pastDetail} ${said}`,
    };
  }

  return { ...open, tone: 'info', description: BANNER.pastDetail };
}

/** What the page tells the person about the list of versions: a read that failed, else the link. A gap that could not be read is unknown, not absent: the list does not draw it, and the failure is the one banner. */
export function historyBannersOf(state: GraphSnapshot): ReadonlyArray<Banner<HistoryBannerAction>> {
  const { versions, gaps } = state.history;
  if (versions.kind === 'ready' && versions.more.kind === 'failed') {
    return [
      {
        id: 'more-failed',
        tone: 'warning',
        title: HISTORY.moreFailed,
        description: problemLine(versions.more.problem),
        actions: [{ id: 'retry-history', label: BANNER.retry }],
      },
    ];
  }

  if (gaps.kind === 'failed') {
    return [
      {
        id: 'gaps-failed',
        tone: 'warning',
        title: HISTORY.gapsFailedTitle,
        description: HISTORY.gapsFailed,
        actions: [{ id: 'retry-gaps', label: BANNER.retry }],
      },
    ];
  }

  return ignoredBanners(state);
}

/** What the list of versions could not say, as marks beside the name of the resource, never as a banner: a bound on the history's work (a version with no gap mark may still have been found after one), and gaps that were left out. */
export function historyMarksOf(state: GraphSnapshot): readonly BadgeProps[] {
  const { versions, gaps } = state.history;
  const marks: BadgeProps[] = [];
  if (versions.kind === 'ready' && versions.scanCut) {
    marks.push({ icon: 'circle-half', tone: 'warning', ...HISTORY.marks.scan });
  }

  if (gaps.kind === 'ready' && gaps.cut) {
    marks.push({
      icon: 'eye-off',
      tone: 'warning',
      count: gaps.spans.length,
      atLeast: true,
      ...HISTORY.marks.gapsCut,
    });
  }

  return marks;
}

/** The one banner over a comparison: a read that failed (the graph is older than it looks, or the gaps of the window are not known), else the link. The two times are the strip's, and the rest is a mark beside the counts of the changes. */
export function compareBannersOf(state: GraphSnapshot, say: Say): readonly Banner[] {
  const { compare, axis, graph } = state;
  if (compare.view.kind === 'ready' && graph.kind === 'ready' && graph.stale !== undefined) {
    return [staleBanner(graph.data, graph.stale, say)];
  }

  if (axis.coverage === 'failed') {
    return [
      {
        id: 'compare-coverage-failed',
        tone: 'warning',
        title: COMPARE.coverageFailedTitle,
        description: COMPARE.coverageFailed,
        actions: [{ id: 'retry-coverage', label: BANNER.retry }],
      },
    ];
  }

  return ignoredBanners(state);
}

/**
 * What a comparison could not see or leaves out, as marks beside the counts of its changes (never as banners, and never as a note): a bound that cut a neighbourhood, the changes that were left out, the stretches of the window in which nothing was observed (a gap's count, and
 * that a change found after one has no time of its own), the resources drawn without a mark because what they are was not observed (unknown, not absent), a time before the history starts, and that the graph goes on beyond the steps that were asked for.
 */
export function compareMarksOf(state: GraphSnapshot, say: Say): readonly BadgeProps[] {
  const { compare, depth } = state;
  if (compare.view.kind !== 'ready') {
    return [];
  }

  const { data } = compare.view;
  const marks: BadgeProps[] = [];
  const causes = [...new Set([...data.truncation.a, ...data.truncation.b])];
  if (causes.length > 0) {
    marks.push(cutOf(causes, depth));
  }

  if (data.changesCut) {
    marks.push({
      icon: 'circle-half',
      tone: 'warning',
      label: COMPARE.marks.changesCut,
      description: COMPARE.changesCut,
    });
  }

  const gaps = compare.gaps?.length ?? 0;
  if (gaps > 0) {
    marks.push({
      icon: 'eye-off',
      tone: 'warning',
      count: gaps,
      label: COMPARE.marks.gaps,
      description: data.undated ? `${COMPARE.gaps(gaps)} ${COMPARE.undated}` : COMPARE.gaps(gaps),
    });
  } else if (data.undated) {
    marks.push({
      icon: 'circle-dashed',
      label: COMPARE.marks.undated,
      description: COMPARE.undated,
    });
  }

  if (data.counts.unknown > 0) {
    marks.push({
      icon: 'circle-dashed',
      count: data.counts.unknown,
      label: COMPARE.marks.unknown,
      description: COMPARE.unknown(data.counts.unknown),
    });
  }

  // The hub's index of keys did not know every type at one of the two times: a link that is missing from either may only be unknown.
  if (data.linksIncomplete) {
    marks.push({ icon: 'link', ...STATUS_LINE.marks.linksIndexing });
  }

  const start = historyStartOf(state);
  if ((data.beforeStart.a || data.beforeStart.b) && start !== '') {
    marks.push({
      icon: 'history',
      label: STATUS_LINE.marks.beforeStart(say.moment(start)).label,
      description: COMPARE.beforeStart,
    });
  }

  return marks;
}

/** The host's own sentence for a problem, or its title when it gave none. */
export const problemLine = (problem: Problem): string =>
  problem.detail === '' ? problem.title : problem.detail;

// ---- The canvas ----

export type CanvasPlan =
  | { readonly kind: 'loading' }
  | {
      readonly kind: 'empty';
      readonly icon: IconName;
      readonly title: string;
      readonly action: BannerAction | undefined;
    }
  | { readonly kind: 'failed'; readonly title: string }
  | { readonly kind: 'ready' };

/** What the canvas is. A failed read is `failed`, never `empty`; the history having nothing of the resource is `empty` and says which empty it is, by its glyph and its title, with at most one way out. */
export function canvasOf(state: GraphSnapshot, say: Say): CanvasPlan {
  const { graph, request } = state;
  if (request.resource === undefined) {
    return { kind: 'empty', ...CANVAS.find, action: undefined };
  }

  switch (graph.kind) {
    case 'idle':
    case 'loading':
      return { kind: 'loading' };
    case 'failed':
      return { kind: 'failed', title: CANVAS.failed };
    case 'absent':
      return {
        kind: 'empty',
        ...CANVAS.noRecord,
        action: request.at === undefined ? undefined : 'live',
      };
    case 'ready': {
      if (graph.data.read.nodes.length > 0) {
        return { kind: 'ready' };
      }

      const start = historyStartOf(state);
      return graph.data.read.coverage.beforeHistoryStart && start !== ''
        ? { kind: 'empty', ...CANVAS.beforeStart(say.moment(start)), action: 'start-of-history' }
        : {
            kind: 'empty',
            ...CANVAS.noRecord,
            action: request.at === undefined ? undefined : 'live',
          };
    }
  }
}

/** The canvas's accessible name: what is drawn, how much, around what, and when. */
export function canvasLabelOf(state: GraphSnapshot, say: Say): string {
  const scene = state.scene;
  const { request } = state;
  const when =
    request.compare !== undefined && request.at !== undefined
      ? CANVAS.showingBetween(
          say.moment(request.at),
          request.compare === 'live'
            ? CANVAS.showingNowLater
            : CANVAS.showingAtLater(say.moment(request.compare)),
        )
      : request.at === undefined
        ? CANVAS.showingNow
        : CANVAS.showingAt(say.moment(request.at));
  const middle = scene?.nodes.find((node) => node.id === scene.centreId);
  // The centre is named with its kind, since the toolbar no longer says it: the canvas is read around "Widget checkout-api-7f", not around a bare name.
  const centre =
    middle === undefined ? '' : `${scene?.kinds[middle.kind]?.label ?? ''} ${middle.label}`.trim();
  return CANVAS.label({
    resources: scene?.shown.resources ?? 0,
    relationships: scene?.shown.relationships ?? 0,
    centre,
    steps: state.depth,
    when,
  });
}

// ---- The status line ----

/** A read that was cut, as the status line says it: only a count that is a lower bound (`250+`) and a mark whose tip names the bound. A graph that stops at the steps that were asked for is no limit, and is told apart. */
const cutOf = (causes: readonly string[], depth: number): BadgeProps => {
  if (causes.length > 0 && causes.every((cause) => cause === 'depth')) {
    return { icon: 'plus', ...STATUS_LINE.marks.moreBeyond(depth) };
  }

  return {
    icon: 'status-warning',
    tone: 'warning',
    ...STATUS_LINE.marks.cut(
      causes.map(causeName),
      causes.map((cause) => causeWord(cause, depth)).join(' '),
    ),
  };
};

/**
 * The status line under the axis, in one line and with no sentence: what is drawn (the counts, `250+` when a limit cut them, `5/7` when the filters hide some), then a mark for each thing the person should know of what is drawn, in the order it matters: a resource
 * that is gone, replaced or only referred to, a start of history, what was not observed, a limit, what the bars of the axis cover, and how old the read is. A mark is a glyph with a name, which is the whole of its tip, and its sentence is for assistive technology; none is a banner, so none stacks on another.
 */
export function statusLineOf(state: GraphSnapshot, say: Say): readonly StatusSummaryItem[] {
  const { scene, graph, axis, request } = state;
  if (scene === undefined || graph.kind !== 'ready') {
    return [];
  }

  const read = graph.data.read;
  const { truncated, causes } = read.truncation;
  const nodesCut = truncated && causes.includes('nodes');
  const edgesCut = truncated && causes.includes('edges');
  const resources = STATUS_LINE.resources(scene.read.resources, nodesCut);
  const relationships = STATUS_LINE.relationships(scene.read.relationships, edgesCut);
  const items: StatusSummaryItem[] = [
    { value: resources.value, label: resources.label, tone: nodesCut ? 'warning' : undefined },
    {
      value: relationships.value,
      label: relationships.label,
      tone: edgesCut ? 'warning' : undefined,
    },
  ];
  if (scene.shown.resources !== scene.read.resources) {
    const shown = STATUS_LINE.shown(scene.shown.resources, scene.read.resources);
    items.push({ value: shown.value, label: shown.label, tone: 'warning' });
  }

  const marks: BadgeProps[] = [];
  // The graph draws a resource that is gone dashed and says nothing of when it went: that is read apart, and said here once it is known. A name that holds another object now has no end of its own to say. A resource that a relationship only names has no
  // state at the time shown, so nothing of it was removed or replaced: it is said to be only referred to.
  const centre = scene.byId.get(scene.centreId);
  if (centre?.unresolved === true) {
    marks.push({
      icon: 'circle-dashed',
      label: STATUS_LINE.marks.unresolved,
      description: BANNER.unresolved,
    });
  } else if (centre?.state === 'historical') {
    marks.push({ icon: 'repeat', label: STATUS_LINE.marks.replaced, description: BANNER.replaced });
  } else if (centre?.state === 'removed' && state.centreGone.kind !== 'loading') {
    const gone = state.centreGone.kind === 'ready' ? state.centreGone.gone : undefined;
    marks.push({
      icon: 'circle-minus',
      label: STATUS_LINE.marks.gone(
        gone === undefined ? undefined : whenText(gone.when, say, 'row'),
      ),
      description:
        gone === undefined
          ? BANNER.goneUnknown
          : BANNER.goneKnown(whenText(gone.when, say, 'sentence')),
    });
  }

  const start = historyStartOf(state);
  if (
    (read.coverage.beforeHistoryStart ||
      whereAt(axis.bands, request.at).state === 'before-start') &&
    start !== ''
  ) {
    marks.push({ icon: 'history', ...STATUS_LINE.marks.beforeStart(say.moment(start)) });
  }

  if (read.coverage.partial && read.coverage.unobserved.length > 0) {
    const kinds = [
      ...new Set(read.coverage.unobserved.map((population) => state.kindName(population.type))),
    ].sort();
    const others = read.coverage.unobservedTotal > read.coverage.unobserved.length;
    marks.push({
      icon: 'circle-half',
      tone: 'warning',
      label: STATUS_LINE.marks.partial(kinds, others),
      description: BANNER.partial(kinds, others),
    });
  } else if (read.coverage.skipped.length > 0) {
    // A connection the read left out is a part of what the caller may read that the answer does not hold: it is marked as partly observed, with no kinds to name.
    marks.push({
      icon: 'circle-half',
      tone: 'warning',
      label: STATUS_LINE.marks.partial([], false),
      description: STATUS_LINE.marks.partial([], false),
    });
  }

  // The hub's live index of keys does not know every type the caller may read: a link that such a type would make is missing from what is drawn, which is not that there is none. One mark, naming no connection and no type.
  if (linksIncomplete(read.coverage)) {
    marks.push({ icon: 'link', ...STATUS_LINE.marks.linksIndexing });
  }

  if (truncated) {
    marks.push(cutOf(causes, state.depth));
  }

  if (axis.changes === 'ready' && axis.changeTimes.length === 0 && !axis.changesCut) {
    const nothing =
      axis.bands?.every((band) => band.kind === 'not-observed' || band.kind === 'before-start') ===
      true;
    marks.push(
      nothing
        ? { icon: 'eye-off', tone: 'warning', ...STATUS_LINE.marks.nothingObserved }
        : { icon: 'circle-check', ...STATUS_LINE.marks.noChanges },
    );
  } else if (axis.changes === 'ready' && axis.changesCut) {
    marks.push({ icon: 'circle-half', ...STATUS_LINE.marks.changesCut });
  }

  if (axis.changes === 'ready' && axis.changesScanCut) {
    marks.push({ icon: 'circle-half', tone: 'warning', ...STATUS_LINE.marks.changesScan });
  }

  if (axis.coverage === 'too-many-gaps') {
    marks.push({ icon: 'eye-off', ...STATUS_LINE.marks.tooManyGaps });
  }

  if (axis.unitsCut && axis.coverage === 'ready') {
    marks.push({ icon: 'circle-half', ...STATUS_LINE.marks.unitsCut });
  }

  if (state.updating) {
    marks.push({ icon: 'loader-circle', spin: true, tone: 'info', ...STATUS_LINE.marks.updating });
  }

  return [...items, ...marks.map((badge): StatusSummaryItem => ({ badge }))];
}

// ---- What failed ----

/** The facts of a failed read, for a person who reports it: what failed, why in the host's words, which connection, which request. */
export function failureRows(
  state: GraphSnapshot,
  what: 'access' | 'graph',
  connection: string,
): ReadonlyArray<{ readonly label: string; readonly value: string; readonly code?: boolean }> {
  const problem =
    state.access.kind === 'failed' && what === 'access'
      ? state.access.problem
      : state.graph.kind === 'failed'
        ? state.graph.problem
        : undefined;
  if (problem === undefined) {
    return [];
  }

  const centre = state.request.resource?.id ?? '';
  return [
    {
      label: FAILURE.what,
      value: what === 'access' ? FAILURE.readingAccess : FAILURE.readingGraph(centre, state.depth),
    },
    { label: FAILURE.why, value: problemLine(problem) },
    ...(connection === '' ? [] : [{ label: FAILURE.connection, value: connection }]),
    ...(problem.requestId === undefined
      ? []
      : [{ label: FAILURE.request, value: problem.requestId, code: true }]),
  ];
}

/** The presets the axis offers, with the words of each button: "24 h" and "7 d" as they are, and "All" with the age of the history while that is less than a week, so that a button says what it would show. */
export function presetOptionsOf(
  state: GraphSnapshot,
): ReadonlyArray<{ readonly value: RangePresetValue; readonly label: string }> {
  const start = state.access.kind === 'ready' ? parseInstant(state.access.historyStart) : undefined;
  const now = parseInstant(state.now);
  const age = start === undefined || now === undefined ? undefined : now - start;
  return state.axis.presets.map((value) => ({
    value,
    label:
      value === '24h'
        ? AXIS.preset24h
        : value === '7d'
          ? AXIS.preset7d
          : age !== undefined && age <= 7n * MICROS.day
            ? AXIS.presetAllSince(spanText(age))
            : AXIS.presetAll,
  }));
}

// ---- The left pane ----

/** One kind of the connection, as the "What is recorded" section lists it: what the host does with it, that what is recorded of it can't be complete, what is kept of its resources, and what stands of the details it kept before. */
export type RecordedRow = {
  readonly id: string;
  readonly label: string;
  readonly state: GraphHistoryTypeState;
  readonly partial: boolean;
  readonly details: GraphHistoryDetails | undefined;
  /** What stands of the details the host recorded of the kind before its plugin declared it sensitive: absent when the host has nothing to say. */
  readonly older: GraphHistoryOlderDetails | undefined;
};

/** The mark of what the host does with a kind: a glyph and a name, which is the whole of its tip, and the sentence that says it for assistive technology. A kind that is recorded has a dot; every other state is a glyph that says it is not, or not yet. */
const STATE_MARKS: Readonly<
  Record<GraphHistoryTypeState, Pick<BadgeProps, 'icon' | 'tone' | 'spin'>>
> = {
  recording: { icon: 'dot', tone: 'success' },
  starting: { icon: 'loader-circle', tone: 'info', spin: true },
  interrupted: { icon: 'status-warning', tone: 'warning' },
  stopped: { icon: 'status-error', tone: 'error' },
  incomplete: { icon: 'circle-half', tone: 'warning' },
  noEnvironment: { icon: 'eye-off' },
  overLimit: { icon: 'eye-off' },
  unsupportedScope: { icon: 'eye-off' },
};

/** The mark of what the host does with a kind, as it is drawn wherever the kind is: the glyph, the name of the state for its accessible name and its tip, and the sentence that says it for assistive technology. The finder draws it in place of a list while the host is not reading the kind. */
export const kindStateMark = (state: GraphHistoryTypeState): BadgeProps => ({
  ...STATE_MARKS[state],
  label: typeStateLabel(state),
  description: typeStateWord(state),
});

/** What the host records of the connection, kind by kind, and the relationships it does not record. Nothing when the history is not ready for the connection; when none of its kinds can be recorded, the kinds with the reason, which is all there is. */
export function recordedOf(
  state: GraphSnapshot,
): { readonly kinds: readonly RecordedRow[]; readonly unrecorded: readonly string[] } | undefined {
  const { access } = state;
  if (access.kind !== 'ready' && access.kind !== 'unrecordable') {
    return undefined;
  }

  const { recording } = access;
  return {
    kinds: recording.types
      .map((type) => ({
        id: type.type,
        label: state.kindName(type.type),
        state: type.state,
        partial: type.partial,
        details: type.details,
        older: type.olderDetails,
      }))
      .sort((a, b) => a.label.localeCompare(b.label)),
    unrecorded: recording.unrecordedRelationships,
  };
}

/**
 * How many of the kinds the host means to record with the connection it records now. A kind counts when the host follows it, or would but for the connection's own access (it is stopped, or the plugin could list only part of it); one the host will
 * not record at all (no identity that outlives the connection, over the limit, no list by scope) is not one it meant to.
 */
export function recordedKinds(recording: GraphHistoryRecording): {
  readonly recorded: number;
  readonly meant: number;
} {
  const meant = recording.types.filter(
    (type) =>
      type.state === 'recording' ||
      type.state === 'starting' ||
      type.state === 'interrupted' ||
      type.state === 'incomplete' ||
      type.state === 'stopped',
  );
  return {
    recorded: meant.filter((type) => type.state === 'recording').length,
    meant: meant.length,
  };
}

/** Whether the connection's own access lets the host read none of its kinds: each is stopped, or listed only in part. Nothing is read with the connection, whatever other connections to the same system recorded. */
export function withoutAccess(recording: GraphHistoryRecording): boolean {
  return (
    recording.types.length > 0 &&
    recording.types.every((type) => type.state === 'stopped' || type.state === 'incomplete')
  );
}

/**
 * The line under "What is recorded" about the older details of a kind, or nothing when there are none: that they are still in the history and a person has yet to choose, that they are being removed, were removed (and when), or are kept by choice.
 * It says which details by the time the host stopped recording them, and says so when it cannot tell.
 */
export function olderDetailsLine(
  row: Pick<RecordedRow, 'label' | 'older'>,
  say: Say,
): string | undefined {
  const { older } = row;
  if (older === undefined) {
    return undefined;
  }

  const instant = older.stopped === '' ? older.before : older.stopped;
  const before = instant === '' ? RECORDED.older.beforeUnknown : say.moment(instant);
  switch (older.state) {
    case 'awaiting':
      return older.recorded === undefined
        ? RECORDED.older.awaitingUnknown(row.label)
        : RECORDED.older.awaiting(row.label);
    case 'removing':
      return RECORDED.older.removing(row.label, before);
    case 'removed':
      return RECORDED.older.removed(row.label, before, say.moment(older.finished));
    case 'kept':
      return RECORDED.older.kept(row.label, before, older.removed);
  }
}

/** The mark of the older details of a kind: a glyph for what stands of them (still in the history, being removed, removed, kept) and the sentence as its tip, or nothing when there are none. */
export function olderDetailsMark(
  row: Pick<RecordedRow, 'label' | 'older'>,
  say: Say,
): BadgeProps | undefined {
  const line = olderDetailsLine(row, say);
  const state = row.older?.state;
  if (line === undefined || state === undefined) {
    return undefined;
  }

  const label = RECORDED.older.label[state];
  switch (state) {
    case 'awaiting':
      return { icon: 'status-warning', tone: 'warning', label, description: line };
    case 'removing':
      return { icon: 'loader-circle', spin: true, tone: 'info', label, description: line };
    case 'removed':
      return { icon: 'status-success', tone: 'success', label, description: line };
    case 'kept':
      return { icon: 'archive', label, description: line };
  }
}

/** The marks of one kind of what is recorded, in the order of what matters: what the host does with it, that it is recorded as its resources are met, what it keeps of the resources, and what stands of the older details. No sentence: each is a glyph with a name, and its sentence is for assistive technology. */
export function recordedMarksOf(row: RecordedRow, say: Say): readonly BadgeProps[] {
  const marks: BadgeProps[] = [kindStateMark(row.state)];
  if (row.partial) {
    marks.push({ icon: 'circle-half', ...RECORDED.partial });
  }

  const kept = row.details === undefined ? undefined : detailsLabel(row.details);
  if (row.details !== undefined && kept !== undefined) {
    marks.push({
      icon: row.details === 'sensitive' ? 'shield' : 'circle-half',
      label: kept,
      description: detailsWord(row.details),
    });
  }

  const older = olderDetailsMark(row, say);
  return older === undefined ? marks : [...marks, older];
}

/**
 * Whether the page knows what the host keeps of the details of a resource's kind. It reads what is recorded of its own connection alone (`Info`), so it knows nothing of the kinds of another plugin or connection that a link brought: the details of such a resource are
 * withheld until the page can say what its connection keeps of them, and none is shown.
 */
export const detailsKnownOf = (
  state: Pick<GraphSnapshot, 'request'>,
  resource: { readonly pluginID: string; readonly route: { readonly connection: string } },
): boolean =>
  resource.pluginID === state.request.plugin &&
  resource.route.connection === state.request.connection;

/** What the host keeps of the labels and the facts of the resources of a kind: nothing is said when the history is not ready for the connection, or the host does not follow the kind. */
export function typeDetailsOf(state: GraphSnapshot, type: string): GraphHistoryDetails | undefined {
  return state.access.kind === 'ready'
    ? state.access.recording.types.find((entry) => entry.type === type)?.details
    : undefined;
}

/** The name the page gives the connection it is about. */
export const connectionName = (state: GraphSnapshot): string =>
  state.connections.kind === 'ready'
    ? (state.connections.current?.name ?? ACCESS.unnamed)
    : ACCESS.unnamed;

/** What decides the mark of the inspector: the history holds no state of the resource at the time shown (a relationship only names it), its population was not observed, or the resource was removed (when). */
export type InspectorNoticeInput = {
  readonly unresolved: boolean;
  readonly unobserved: boolean;
  readonly removed: RecordedWhen | undefined;
};

/** A time of the history as the page says it, in a row (`row`) or in a sentence: the moment, or, when the host noticed it only after a gap in what it observed, the stretch it lies in. */
export function whenText(when: RecordedWhen, say: Say, place: 'row' | 'sentence'): string {
  if (when.after === '') {
    return say.moment(when.at);
  }

  const [from, to] = [say.moment(when.after), say.moment(when.at)];
  return place === 'row' ? INSPECTOR.betweenValue(from, to) : INSPECTOR.between(from, to);
}

/** The mark the inspector gives for a resource that is gone, last known or only referred to: a glyph with a name, which is the whole of its tip, and its sentence for assistive technology. */
export function inspectorMark(input: InspectorNoticeInput, say: Say): BadgeProps | undefined {
  if (input.unresolved) {
    return { icon: 'circle-dashed', ...INSPECTOR.marks.unresolved };
  }

  if (input.unobserved) {
    return { icon: 'eye-off', tone: 'warning', ...INSPECTOR.marks.lastSeen };
  }

  if (input.removed !== undefined) {
    return {
      icon: 'circle-minus',
      ...INSPECTOR.marks.removed(
        whenText(input.removed, say, 'row'),
        whenText(input.removed, say, 'sentence'),
      ),
    };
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

  return {
    moment: (instant) => momentText(instant, clock, now),
    ago: (instant) => agoLong(instant, upTo(instant)),
    agoShort: (instant) => agoShort(instant, upTo(instant)),
  };
}

// ---- The finder ----

/** What a match of the finder says besides its name: whether its row is struck (it did not exist at the time that was read), the mark of how it stands now compared with that time, and the sentence of its row's tip. A resource that did not exist then says when it was removed (`time`), and one that existed then and does not now has the mark for it. */
export function foundRowOf(
  found: Found,
  say: Say,
): {
  readonly removed: boolean;
  readonly mark: BadgeProps | undefined;
  readonly time: string | undefined;
  readonly tip: string | undefined;
} {
  if (found.removed !== undefined) {
    const words = FINDER.removedMark(found.state, whenText(found.removed, say, 'sentence'));
    const icon: IconName =
      found.state === 'live' ? 'undo' : found.state === 'historical' ? 'repeat' : 'circle-minus';
    return {
      removed: true,
      mark: { icon, ...words },
      time: whenText(found.removed, say, 'row'),
      tip: words.label,
    };
  }

  if (found.state === 'live') {
    return { removed: false, mark: undefined, time: undefined, tip: undefined };
  }

  const words = FINDER.sinceMark(found.state);
  return {
    removed: false,
    mark: { icon: found.state === 'historical' ? 'repeat' : 'circle-minus', ...words },
    time: undefined,
    tip: words.label,
  };
}

/** What the finder says of how far to trust its list, as marks over it: part of the kind that was not observed at the time read, a time before the history starts, and a page that the history's bound on its work ended, so that it may hold fewer matches than there are. */
export function finderMarksOf(
  results: FinderResults,
  say: Say,
  at: string | undefined,
): readonly BadgeProps[] {
  if (results.kind !== 'ready') {
    return [];
  }

  const marks: BadgeProps[] = [];
  if (results.coverage.beforeHistoryStart) {
    // A find at a time before the history starts finds nothing at all. A find that includes the removed resources reaches back from any time, and says it leaves out the ones that were removed before the history started.
    const start = parseInstant(results.coverage.historyStart);
    const asked = at === undefined ? undefined : parseInstant(at);
    const before = start !== undefined && asked !== undefined && asked < start;
    marks.push({
      icon: 'history',
      ...(before ? FINDER.marks.beforeStart : FINDER.marks.removedBeforeStart)(
        say.moment(results.coverage.historyStart),
      ),
    });
  }

  if (results.coverage.partial) {
    marks.push({ icon: 'circle-half', tone: 'warning', ...FINDER.marks.partial });
  }

  if (results.scanCut && results.more.kind !== 'looking') {
    marks.push({ icon: 'status-warning', tone: 'warning', ...FINDER.marks.scan(results.pages) });
  }

  return marks;
}
