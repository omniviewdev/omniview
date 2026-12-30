import { PENDING_DELAY_MS } from '@omniviewdev/kit';
import type { BadgeProps, StatusSummaryItem, TimeBand } from '@omniviewdev/kit';
import type { GraphCoverage, GraphHistoryOlderDetails } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { paramsOf } from '../route';
import {
  address,
  changePage,
  changes,
  COMPLETE,
  coverageResult,
  drawn,
  edge,
  info,
  neighbourhood,
  node,
  nodeChange,
  opened,
  PLUGIN,
  recording,
  refuse,
  REQUEST,
  scanned,
  settle,
  version,
  versions,
} from '../testing';
import {
  bannersOf,
  canvasLabelOf,
  canvasOf,
  compareBannersOf,
  compareMarksOf,
  failureRows,
  finderMarksOf,
  foundRowOf,
  inspectorMark,
  kindStateMark,
  olderDetailsLine,
  olderDetailsMark,
  presetOptionsOf,
  problemLine,
  recordedMarksOf,
  recordedOf,
  sayOf,
  statusLineOf,
  typeDetailsOf,
  whenText,
  whereAt,
  type Say,
} from './present';
import type { FinderMore, FinderResults, Found } from './types';

// What the page says in each of its states, over a model that is driven into the state. It says it in marks, never in sentences: a banner is a time or a few words and the way out, a state is a glyph or a count with a name, and the sentence of each is its description or its tip.

const say: Say = {
  moment: (instant) => `@${instant}`,
  ago: (instant) => `ago(${instant})`,
  agoShort: (instant) => `short(${instant})`,
};

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const READ = neighbourhood(
  [
    node('widgets', 'w1', 0, 'live', CHECKOUT),
    node('sprockets', 's1', 1),
    node('sprockets', 's2', 1, 'removed'),
  ],
  [edge(0, 1), edge(0, 2)],
);
const NOT_FOUND = {
  type: 'omniview:resource/not-found',
  title: 'Not found',
  status: 404,
  detail: 'The host has no history of this resource.',
};
/** What the host's signal names when it is about the connection of the model's tests. */
// An hour before the fake clock of the model's tests, so inside the week the axis shows.
const AT = '1699996400000000';
const PAST = { ...paramsOf(REQUEST), at: AT };

/** The marks of a status line: the badges, in order. */
const marksOf = (line: readonly StatusSummaryItem[]): readonly BadgeProps[] =>
  line.flatMap((item) => ('badge' in item ? [item.badge] : []));
const labelsOf = (line: readonly StatusSummaryItem[]): readonly string[] =>
  marksOf(line).map((mark) => mark.label);

describe('what the bands say of a time', () => {
  const bands: readonly TimeBand[] = [
    { kind: 'before-start', span: { from: '0', to: '100' } },
    { kind: 'observed', span: { from: '100', to: '200' } },
    { kind: 'partial', span: { from: '200', to: '300' }, note: 'Sprockets' },
    { kind: 'not-observed', span: { from: '300', to: '400' } },
  ];

  it('is live with no time, unknown without bands or for a time no band holds, and the stretch that holds the time otherwise', () => {
    expect(whereAt(bands, undefined)).toEqual({ state: 'live' });
    expect(whereAt(undefined, '150')).toEqual({ state: 'unknown' });
    expect(whereAt(bands, 'nonsense')).toEqual({ state: 'unknown' });
    expect(whereAt(bands, '999')).toEqual({ state: 'unknown' });
    expect(whereAt(bands, '50')).toEqual({ state: 'before-start', span: { from: '0', to: '100' } });
    expect(whereAt(bands, '150')).toEqual({ state: 'observed' });
    expect(whereAt(bands, '250')).toEqual({ state: 'partial', note: 'Sprockets' });
    expect(whereAt(bands, '350')).toEqual({
      state: 'not-observed',
      span: { from: '300', to: '400' },
      lastKnown: '300',
    });
  });

  it('holds a stretch from its start up to, and not including, its end', () => {
    expect(whereAt(bands, '100').state).toBe('observed');
    expect(whereAt(bands, '200').state).toBe('partial');
    expect(whereAt(bands, '300').state).toBe('not-observed');
    expect(whereAt(bands, '400').state).toBe('unknown');
  });
});

describe('the one banner', () => {
  it('is none for a complete graph read now', async () => {
    const made = await drawn(READ);

    expect(bannersOf(made.model.getSnapshot(), say)).toEqual([]);
  });

  it('is the time of a past graph and the way back to live: a title and one button, and its sentence is its description', async () => {
    const made = await drawn(READ, { params: PAST });

    expect(bannersOf(made.model.getSnapshot(), say)).toEqual([
      {
        id: 'past',
        tone: 'info',
        title: `@${AT}`,
        description: 'This is a past state of the graph, not what is there now.',
        actions: [{ id: 'live', label: 'Back to live' }],
      },
    ]);
  });

  it('is a warning, with an eye-off glyph before the time, for a time inside a stretch nobody observed; the sentence says what is shown and that what changed is not known', async () => {
    const made = await drawn(READ, { params: PAST });
    made.host.calls.coverage
      .at(-1)
      ?.resolve(
        coverageResult([
          {
            population: { type: 'widgets', scope: 'region=checkout' },
            firstObserved: '1',
            observedSince: '',
            gaps: [{ from: '1699995000000000', to: '1699997000000000' }],
          },
        ]),
      );
    await settle();
    const [banner] = bannersOf(made.model.getSnapshot(), say);

    expect(banner).toMatchObject({
      id: 'past',
      tone: 'warning',
      icon: 'eye-off',
      title: `@${AT}`,
      actions: [{ id: 'live', label: 'Back to live' }],
    });
    expect(banner?.description).toContain('The last known state is shown, from @1699995000000000.');
    expect(banner?.description).toContain('what changed in between is not known');
  });

  it('is a warning, with a history glyph before the time, for a time before the history starts', async () => {
    const made = await drawn(
      neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {
        beforeHistoryStart: true,
        historyStart: '5000',
      }),
      { params: PAST },
    );
    const [banner] = bannersOf(made.model.getSnapshot(), say);

    expect(banner).toMatchObject({ id: 'past', tone: 'warning', icon: 'history', title: `@${AT}` });
    expect(banner?.description).toContain('History starts on @1000000.');
  });

  it('is a warning, with a half-filled glyph before the time, for a time at which only a part was observed, and the description names the kinds', async () => {
    const partial = neighbourhood(
      [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
      [edge(0, 1)],
      { partial: true, unobservedTotal: 1, unobserved: [{ type: 'sprockets', scope: '' }] },
    );
    const made = await drawn(partial, { params: PAST });
    const [banner] = bannersOf(made.model.getSnapshot(), say);

    expect(banner).toMatchObject({ id: 'past', tone: 'warning', icon: 'circle-half' });
    expect(banner?.description).toContain('sprockets');
  });

  it('stays plain information, with no glyph of its own, for a time that was fully observed', async () => {
    const made = await drawn(READ, { params: PAST });
    made.host.calls.coverage
      .at(-1)
      ?.resolve(
        coverageResult([
          {
            population: { type: 'widgets', scope: 'region=checkout' },
            firstObserved: '1',
            observedSince: '',
            gaps: [],
          },
        ]),
      );
    await settle();
    const [banner] = bannersOf(made.model.getSnapshot(), say);

    expect(banner?.tone).toBe('info');
    expect(banner?.icon).toBeUndefined();
  });

  it('is never a second one: a link that was not read stands behind the past time, and is the banner when the time is now', async () => {
    const past = await drawn(READ, { params: { ...PAST, depth: '12' } });
    expect(bannersOf(past.model.getSnapshot(), say).map((banner) => banner.id)).toEqual(['past']);

    const now = await drawn(READ, { params: { ...paramsOf(REQUEST), depth: '12' } });
    expect(bannersOf(now.model.getSnapshot(), say)).toEqual([
      {
        id: 'ignored',
        tone: 'info',
        title: 'Link partly read',
        description:
          'The link named a number of steps that Omniview couldn’t read, so it was left out.',
        actions: [],
      },
    ]);
  });

  it('is a failed read before the time: when the graph is as of and the host’s words are the description, and it offers to ask again', async () => {
    const made = await drawn(READ);
    made.signal({ data: true });
    made.host.calls.neighbourhood[1]?.reject({
      type: 'omniview:internal',
      title: 'Busy',
      status: 503,
      detail: 'Too many reads are running.',
    });
    await settle();
    const banners = bannersOf(made.model.getSnapshot(), say);

    expect(banners).toHaveLength(1);
    expect(banners[0]).toMatchObject({
      id: 'stale',
      tone: 'warning',
      title: 'Read failed',
      actions: [{ id: 'retry-graph', label: 'Try again' }],
    });
    expect(banners[0]?.description).toContain('Too many reads are running.');
  });

  it('says the changes of the range could not be read, rather than draw no bars, and that is the banner even for a past time', async () => {
    const made = await drawn(READ, { params: PAST });
    made.host.calls.changes[0]?.reject(new Error('boom'));
    await settle();

    expect(bannersOf(made.model.getSnapshot(), say)).toMatchObject([
      {
        id: 'changes-failed',
        tone: 'warning',
        title: 'Changes not read',
        actions: [{ id: 'retry-changes', label: 'Try again' }],
      },
    ]);
  });

  it('is not said for what the page marks instead: a gap, a start of history, what was not observed, a limit and the steps are never a banner', async () => {
    const hard = neighbourhood(
      [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
      [edge(0, 1)],
      { partial: true, unobserved: [{ type: 'sprockets', scope: '' }], unobservedTotal: 1 },
      ['depth', 'nodes'],
    );
    const made = await drawn(hard);

    expect(bannersOf(made.model.getSnapshot(), say)).toEqual([]);
  });
});

describe('the canvas', () => {
  it('asks for a resource when none is chosen, and reads while the graph is read', async () => {
    const none = await opened({ params: { plugin: PLUGIN, connection: 'north' } });
    expect(canvasOf(none.model.getSnapshot(), say)).toEqual({
      kind: 'empty',
      icon: 'waypoints',
      title: 'Find a resource',
      action: undefined,
    });

    const reading = await opened();
    expect(canvasOf(reading.model.getSnapshot(), say)).toEqual({ kind: 'loading' });
  });

  it('is failed, with a title and no sentence, for a read that failed: never an empty graph', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.reject({
      type: 'omniview:internal',
      title: 'Timed out',
      status: 504,
      detail: 'The read took longer than 5 s and was stopped.',
    });
    await settle();

    expect(canvasOf(made.model.getSnapshot(), say)).toEqual({
      kind: 'failed',
      title: 'Read failed',
    });
  });

  it('says the history has no record of the resource by a dashed glyph and a title, with the way back to live only for a time that is not now', async () => {
    const now = await opened();
    await refuse(now.host, now.host.calls.neighbourhood[0], NOT_FOUND);
    expect(canvasOf(now.model.getSnapshot(), say)).toEqual({
      kind: 'empty',
      icon: 'circle-dashed',
      title: 'Not recorded',
      action: undefined,
    });

    const past = await opened({ params: PAST });
    await refuse(past.host, past.host.calls.neighbourhood[0], NOT_FOUND);
    expect(canvasOf(past.model.getSnapshot(), say)).toEqual({
      kind: 'empty',
      icon: 'circle-dashed',
      title: 'Not recorded',
      action: 'live',
    });
  });

  it('says history starts later for a time before it, with the way to its start, and is ready for a read that holds resources', async () => {
    const before = await drawn(neighbourhood([], [], { beforeHistoryStart: true }), {
      params: PAST,
    });
    expect(canvasOf(before.model.getSnapshot(), say)).toEqual({
      kind: 'empty',
      icon: 'history',
      title: 'History starts @1000000',
      action: 'start-of-history',
    });

    const ready = await drawn(READ);
    expect(canvasOf(ready.model.getSnapshot(), say)).toEqual({ kind: 'ready' });
  });

  it('is named by what is drawn, around what (the kind and the name of the centre), and when', async () => {
    const live = await drawn(READ);
    expect(canvasLabelOf(live.model.getSnapshot(), say)).toBe(
      'Graph, 3 resources and 2 relationships, centred on widgets w1. 2 steps. Showing now.',
    );

    const past = await drawn(READ, { params: PAST });
    expect(canvasLabelOf(past.model.getSnapshot(), say)).toContain(`As it was at @${AT}.`);
  });
});

describe('the status line', () => {
  it('is empty until a graph is read, and then counts what was read and says no sentence: no steps, no limit, no time and no duration', async () => {
    const reading = await opened();
    expect(statusLineOf(reading.model.getSnapshot(), say)).toEqual([]);

    const made = await drawn(READ);
    const line = statusLineOf(made.model.getSnapshot(), say);
    expect(line).toEqual([
      { value: '3', label: 'resources' },
      { value: '2', label: 'relationships' },
    ]);
    expect(line.some((item) => 'text' in item)).toBe(false);
  });

  it('counts the resources of a read that was cut as at least that many, in a warning tone, with a mark whose tip names the cause', async () => {
    const made = await drawn(
      neighbourhood(
        [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
        [edge(0, 1)],
        {},
        ['nodes'],
      ),
    );
    const line = statusLineOf(made.model.getSnapshot(), say);

    expect(line[0]).toEqual({ value: '2+', label: 'resources', tone: 'warning' });
    expect(marksOf(line)).toEqual([
      {
        icon: 'status-warning',
        tone: 'warning',
        label: 'Node limit',
        description: expect.stringContaining(
          'The graph has more resources than one read holds.',
        ) as string,
      },
    ]);
  });

  it('counts what a filter leaves out as a share of what was read', async () => {
    const made = await drawn(
      neighbourhood(
        [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
        [edge(0, 1)],
      ),
    );
    made.model.toggleKind('sprockets');

    expect(statusLineOf(made.model.getSnapshot(), say)).toContainEqual({
      value: '1/2',
      label: 'shown',
      tone: 'warning',
    });
  });

  it('names what cut the read in the tip of its mark, and does not call the steps that were asked for a limit', async () => {
    const only = [node('widgets', 'w1', 0, 'live', CHECKOUT)];
    const steps = await drawn(neighbourhood(only, [], {}, ['depth']));
    expect(marksOf(statusLineOf(steps.model.getSnapshot(), say))).toEqual([
      {
        icon: 'plus',
        label: 'More beyond',
        description:
          'Everything within 2 steps is shown. Some resources are connected further out.',
      },
    ]);
    const rows = await drawn(neighbourhood(only, [], {}, ['rows']));
    expect(marksOf(statusLineOf(rows.model.getSnapshot(), say))[0]).toMatchObject({
      icon: 'status-warning',
      label: 'Row limit',
      description: expect.stringContaining('The read reached its limit.') as string,
    });
    const both = await drawn(neighbourhood(only, [], {}, ['depth', 'scan']));
    expect(marksOf(statusLineOf(both.model.getSnapshot(), say))[0]).toMatchObject({
      description: expect.stringContaining('time limit') as string,
    });
  });

  it('counts the relationships of a read whose relationships were cut as at least that many', async () => {
    const made = await drawn(
      neighbourhood(
        [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
        [edge(0, 1)],
        {},
        ['edges'],
      ),
    );

    expect(statusLineOf(made.model.getSnapshot(), say)[1]).toEqual({
      value: '1+',
      label: 'relationship',
      tone: 'warning',
    });
  });

  it('says it is updating by a turning glyph once a comparison with now has been read again for a while, and never for a read that is quick', async () => {
    const made = await opened({ params: { ...paramsOf(REQUEST), at: AT, compare: 'live' } });
    made.host.calls.neighbourhood[0]?.resolve(READ);
    made.host.calls.neighbourhood[1]?.resolve(READ);
    made.host.calls.changes
      .filter((call) => call.request.limit === 0)
      .at(-1)
      ?.resolve(changePage());
    await settle();
    made.signal({ data: true });
    await settle();
    expect(
      marksOf(statusLineOf(made.model.getSnapshot(), say)).map((mark) => mark.label),
      'a read that has just begun is not announced',
    ).not.toContain('Updating');
    made.advance(PENDING_DELAY_MS);
    expect(marksOf(statusLineOf(made.model.getSnapshot(), say))).toContainEqual({
      icon: 'loader-circle',
      spin: true,
      tone: 'info',
      label: 'Updating',
      description: 'The graph is being read again.',
    });
  });

  it('says nothing of the time for a past graph: the banner and the axis do', async () => {
    const past = await drawn(READ, { params: PAST });
    expect(statusLineOf(past.model.getSnapshot(), say).some((item) => 'text' in item)).toBe(false);
    expect(labelsOf(statusLineOf(past.model.getSnapshot(), say))).toEqual([]);
  });

  it('tells observed with no changes from nothing observed, and never says no changes for a range that was cut', async () => {
    const made = await drawn(READ);
    made.host.calls.changes[0]?.resolve({
      nodes: [],
      edges: [],
      next: '',
      coverage: {
        partial: false,
        unobserved: [],
        unobservedTotal: 0,
        historyStart: '1',
        beforeHistoryStart: false,
        skipped: [],
      },
      truncation: { truncated: false, causes: [] },
    });
    made.host.calls.coverage
      .at(-1)
      ?.resolve(
        coverageResult([
          {
            population: { type: 'widgets', scope: 'region=checkout' },
            firstObserved: '1',
            observedSince: '',
            gaps: [],
          },
        ]),
      );
    await settle();
    expect(marksOf(statusLineOf(made.model.getSnapshot(), say))).toContainEqual({
      icon: 'circle-check',
      label: 'No changes',
      description: 'Observed, and no changes in this range.',
    });

    const cut = await drawn(READ);
    for (let page = 0; page < 4; page += 1) {
      cut.host.calls.changes[page]?.resolve({
        nodes: [],
        edges: [],
        next: 'more',
        coverage: {
          partial: false,
          unobserved: [],
          unobservedTotal: 0,
          historyStart: '1',
          beforeHistoryStart: false,
          skipped: [],
        },
        truncation: { truncated: true, causes: ['rows'] },
      });
      await settle();
    }

    expect(labelsOf(statusLineOf(cut.model.getSnapshot(), say))).not.toContain('No changes');
    expect(labelsOf(statusLineOf(cut.model.getSnapshot(), say))).toContain('Bars partial');
  });

  it('marks a read that left a connection out as partly observed, with no kinds to name', async () => {
    const left = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {
      skipped: [{ plugin: 'checkout', connection: 'c2', reason: 'notObserved' }],
    });
    const made = await drawn(left);

    expect(marksOf(statusLineOf(made.model.getSnapshot(), say))).toEqual([
      {
        icon: 'circle-half',
        tone: 'warning',
        label: 'Partly observed',
        description: 'Partly observed',
      },
    ]);
  });

  it('marks the kinds that were not observed as partly observed, with their names in the tip, as unknown and not absent, and says when there are others', async () => {
    const partial = neighbourhood(
      [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
      [edge(0, 1)],
      { partial: true, unobservedTotal: 3, unobserved: [{ type: 'sprockets', scope: '' }] },
    );
    const made = await drawn(partial);

    expect(marksOf(statusLineOf(made.model.getSnapshot(), say))).toEqual([
      {
        icon: 'circle-half',
        tone: 'warning',
        label: 'Not observed: sprockets …',
        description: expect.stringContaining(
          'sprockets and others were not observed at this time.',
        ) as string,
      },
    ]);
  });

  it('marks a time before the history starts, by the start and a glyph for history', async () => {
    const made = await drawn(
      neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {
        beforeHistoryStart: true,
        historyStart: '5000',
      }),
      { params: PAST },
    );

    expect(marksOf(statusLineOf(made.model.getSnapshot(), say))).toContainEqual({
      icon: 'history',
      label: 'History starts @1000000',
      description: 'Nothing is known about earlier times.',
    });
  });

  it('warns that the bars of the axis may place a change later than it happened, and says nothing of a read that was complete', async () => {
    const complete = await drawn(READ);
    complete.host.calls.changes[0]?.resolve(changes(['1699999000000000']));
    await settle();
    expect(labelsOf(statusLineOf(complete.model.getSnapshot(), say))).not.toContain(
      'Times approximate',
    );

    const cut = await drawn(READ);
    cut.host.calls.changes[0]?.resolve(scanned(changes(['1699999000000000'])));
    await settle();
    expect(labelsOf(statusLineOf(cut.model.getSnapshot(), say))).toContain('Times approximate');
  });
});

describe('the marks of a resource that is gone', () => {
  const GONE = neighbourhood(
    [node('widgets', 'w1', 0, 'removed', CHECKOUT), node('sprockets', 's1', 1)],
    [edge(0, 1)],
  );

  it('says nothing of when while that is read, then when it was removed, and that it could not be read when it could not', async () => {
    const made = await drawn(GONE, { params: PAST });
    expect(labelsOf(statusLineOf(made.model.getSnapshot(), say))).toEqual([]);

    made.host.calls.history[0]?.resolve(
      versions([version('1699980000000000', '1699990000000000', { endReason: 'removed' })]),
    );
    await settle();
    expect(marksOf(statusLineOf(made.model.getSnapshot(), say))).toEqual([
      {
        icon: 'circle-minus',
        label: 'Removed @1699990000000000',
        description:
          'It was removed @1699990000000000. What is drawn is what was recorded of it: it can’t be opened live.',
      },
    ]);

    const failed = await drawn(GONE, { params: PAST });
    failed.host.calls.history[0]?.reject(new Error('boom'));
    await settle();
    expect(marksOf(statusLineOf(failed.model.getSnapshot(), say))).toEqual([
      {
        icon: 'circle-minus',
        label: 'Removed',
        description:
          'It no longer exists. What is drawn is what was recorded of it. When it was removed couldn’t be read.',
      },
    ]);
  });

  it('says it was removed some time between two moments when the history noticed that after a gap', async () => {
    const made = await drawn(GONE, { params: PAST });
    made.host.calls.history[0]?.resolve(
      versions([
        version('1699980000000000', '1699990000000000', {
          endReason: 'removed',
          toGap: '1699985000000000',
        }),
      ]),
    );
    await settle();

    expect(marksOf(statusLineOf(made.model.getSnapshot(), say))[0]?.description).toMatch(
      /^It was removed some time between @1699985000000000 and @1699990000000000\./u,
    );
  });

  it('says a name that holds another object now is another object, and reads nothing of when', async () => {
    const made = await drawn(neighbourhood([node('widgets', 'w1', 0, 'historical', CHECKOUT)]), {
      params: PAST,
    });

    expect(marksOf(statusLineOf(made.model.getSnapshot(), say))).toEqual([
      {
        icon: 'repeat',
        label: 'Replaced',
        description: expect.stringContaining('its name is another object now') as string,
      },
    ]);
    expect(made.host.calls.history).toHaveLength(0);
  });

  it('says a resource that a relationship only names is only referred to at that time, and not that it was removed: the history holds no state of it, and reads nothing of when', async () => {
    const made = await drawn(
      neighbourhood(
        [node('widgets', 'w1', 0, 'removed', CHECKOUT, true), node('sprockets', 's1', 1)],
        [edge(0, 1)],
      ),
      { params: PAST },
    );

    expect(marksOf(statusLineOf(made.model.getSnapshot(), say))).toEqual([
      {
        icon: 'circle-dashed',
        label: 'Only referenced',
        description: expect.stringContaining('holds no state of it') as string,
      },
    ]);
    expect(made.host.calls.history).toHaveLength(0);
  });

  it('says nothing for a resource that exists', async () => {
    const made = await drawn(READ, { params: PAST });

    expect(labelsOf(statusLineOf(made.model.getSnapshot(), say))).toEqual([]);
  });
});

describe('the facts of a failure', () => {
  it('say what failed, why in the host’s words, which connection and which request', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.reject({
      type: 'omniview:internal',
      title: 'Timed out',
      status: 504,
      detail: 'The read took longer than 5 s.',
      requestId: 'req_8f3a91c2',
    });
    await settle();

    expect(failureRows(made.model.getSnapshot(), 'graph', 'North')).toEqual([
      { label: 'What failed', value: 'Reading the neighbourhood of w1, 2 steps' },
      { label: 'Why', value: 'The read took longer than 5 s.' },
      { label: 'Connection', value: 'North' },
      { label: 'Request', value: 'req_8f3a91c2', code: true },
    ]);
  });

  it('are none when nothing failed, and the title stands in for a sentence the host did not give', async () => {
    const made = await drawn(READ);
    expect(failureRows(made.model.getSnapshot(), 'graph', 'North')).toEqual([]);
    expect(
      problemLine({ kind: 'other', title: 'Timed out', detail: '', requestId: undefined }),
    ).toBe('Timed out');
  });
});

describe('what is recorded', () => {
  it('lists the kinds the host decided about, by name and in order, with what is kept of the resources of each, and the relationships it leaves out', async () => {
    const made = await opened({}, info({ recording: recording() }));

    expect(recordedOf(made.model.getSnapshot())).toEqual({
      kinds: [
        {
          id: 'gadgets',
          label: 'gadgets',
          state: 'unsupportedScope',
          partial: false,
          details: undefined,
          older: undefined,
        },
        {
          id: 'sprockets',
          label: 'sprockets',
          state: 'recording',
          partial: true,
          details: 'undeclared',
          older: undefined,
        },
        {
          id: 'widgets',
          label: 'widgets',
          state: 'recording',
          partial: false,
          details: 'recorded',
          older: undefined,
        },
      ],
      unrecorded: ['selects'],
    });
  });

  it('marks each kind by a glyph for what the host does with it, and by one for each thing that is not the common case, with the sentence as its tip', async () => {
    const made = await opened({}, info({ recording: recording() }));
    const [gadgets, sprockets, widgets] = recordedOf(made.model.getSnapshot())?.kinds ?? [];

    expect(recordedMarksOf(gadgets, say)).toEqual([
      { icon: 'eye-off', label: 'No scope listing', description: expect.any(String) as string },
    ]);
    expect(recordedMarksOf(sprockets, say)).toEqual([
      {
        icon: 'dot',
        tone: 'success',
        label: 'Recording',
        description: expect.any(String) as string,
      },
      { icon: 'circle-half', label: 'Recorded as met', description: expect.any(String) as string },
      { icon: 'circle-half', label: 'As last changed', description: expect.any(String) as string },
    ]);
    expect(recordedMarksOf(widgets, say)).toEqual([
      {
        icon: 'dot',
        tone: 'success',
        label: 'Recording',
        description: expect.any(String) as string,
      },
    ]);
  });

  it('marks a sensitive kind by a shield: it keeps its identity and relationships only', async () => {
    const made = await opened(
      {},
      info({
        recording: recording({
          types: [{ type: 'secrets', state: 'recording', partial: false, details: 'sensitive' }],
        }),
      }),
    );
    const [secrets] = recordedOf(made.model.getSnapshot())?.kinds ?? [];

    expect(recordedMarksOf(secrets, say)).toContainEqual({
      icon: 'shield',
      label: 'Sensitive',
      description: 'Identity and relationships only',
    });
    expect(typeDetailsOf(made.model.getSnapshot(), 'secrets')).toBe('sensitive');
    expect(typeDetailsOf(made.model.getSnapshot(), 'widgets')).toBeUndefined();
  });

  it('is nothing while the history is not ready for the connection', () => {
    expect(recordedOf({ access: { kind: 'off' } } as never)).toBeUndefined();
    expect(typeDetailsOf({ access: { kind: 'off' } } as never, 'widgets')).toBeUndefined();
  });

  it('carries what stands of the older details of a kind from what the host says of it', async () => {
    const older: GraphHistoryOlderDetails = {
      type: 'secrets',
      name: 'Secrets',
      state: 'awaiting',
      stopped: '100',
      decided: '',
      before: '',
      removed: 0,
      finished: '',
      compacted: false,
      also: [],
      previous: false,
    };
    const made = await opened(
      {},
      info({
        recording: recording({
          types: [
            {
              type: 'secrets',
              state: 'recording',
              partial: false,
              details: 'sensitive',
              olderDetails: older,
            },
            { type: 'widgets', state: 'recording', partial: false, details: 'recorded' },
          ],
        }),
      }),
    );

    const kinds = recordedOf(made.model.getSnapshot())?.kinds ?? [];
    expect(kinds.find((kind) => kind.id === 'secrets')?.older).toEqual(older);
    expect(kinds.find((kind) => kind.id === 'widgets')?.older).toBeUndefined();
  });
});

describe('the older details of a kind', () => {
  const older = (
    state: GraphHistoryOlderDetails['state'],
    rest: Partial<GraphHistoryOlderDetails> = {},
  ): GraphHistoryOlderDetails => ({
    type: 'secrets',
    name: 'Secrets',
    state,
    recorded: 'recorded',
    stopped: '100',
    decided: '',
    before: '',
    removed: 0,
    finished: '',
    compacted: false,
    also: [],
    previous: false,
    ...rest,
  });
  const line = (value: GraphHistoryOlderDetails | undefined): string | undefined =>
    olderDetailsLine({ label: 'secrets', older: value }, say);
  const mark = (value: GraphHistoryOlderDetails | undefined): BadgeProps | undefined =>
    olderDetailsMark({ label: 'secrets', older: value }, say);

  it('is nothing for a kind that has none', () => {
    expect(line(undefined)).toBeUndefined();
    expect(mark(undefined)).toBeUndefined();
  });

  it('is a warning glyph while older details are still in the history and nobody has chosen, and says where to choose as its tip', () => {
    expect(line(older('awaiting'))).toBe(
      'Older details of secrets are still in the history. Choose in Settings, under Resource history, whether to remove them.',
    );
    expect(mark(older('awaiting'))).toEqual({
      icon: 'status-warning',
      tone: 'warning',
      label: 'Older details',
      description: line(older('awaiting')),
    });
  });

  it('says older details may still be there, and that the host cannot tell, when the history was written before it kept a record of how it recorded the kind', () => {
    const { recorded: _known, ...unknown } = older('awaiting', { stopped: '' });
    expect(line(unknown)).toBe(
      'Older details of secrets may still be in the history: Omniview cannot tell. Choose in Settings, under Resource history, whether to remove them.',
    );
  });

  it('draws what became of them by a glyph for each state, and says which details by when the host stopped recording them', () => {
    expect(line(older('kept'))).toBe(
      'Details of secrets recorded before @100 are kept, by your choice.',
    );
    expect(line(older('kept', { removed: 1 }))).toBe(
      'Details of secrets recorded before @100 are kept, by your choice, except 1 version that lost its details before the removal was stopped.',
    );
    expect(line(older('kept', { removed: 4200 }))).toBe(
      'Details of secrets recorded before @100 are kept, by your choice, except 4200 versions that lost their details before the removal was stopped.',
    );
    expect(line(older('removing'))).toBe(
      'Details of secrets recorded before @100 are being removed.',
    );
    expect(line(older('removed', { finished: '300' }))).toBe(
      'Details of secrets recorded before @100 were removed on @300.',
    );
    expect(mark(older('kept'))).toMatchObject({ icon: 'archive', label: 'Kept' });
    expect(mark(older('removing'))).toMatchObject({
      icon: 'loader-circle',
      spin: true,
      tone: 'info',
      label: 'Removing',
    });
    expect(mark(older('removed', { finished: '300' }))).toMatchObject({
      icon: 'status-success',
      tone: 'success',
      label: 'Removed',
    });
  });

  it('names the instant the removal began when the host cannot say when it stopped recording, and says so when it knows neither', () => {
    expect(line(older('removed', { stopped: '', before: '200', finished: '300' }))).toBe(
      'Details of secrets recorded before @200 were removed on @300.',
    );
    expect(line(older('kept', { stopped: '', before: '' }))).toBe(
      'Details of secrets recorded before Omniview kept a record of it are kept, by your choice.',
    );
  });
});

describe('the inspector’s mark', () => {
  it('is a crossed eye for a resource that was not observed, and a minus for a removed one with its time in the tip', () => {
    expect(
      inspectorMark({ unresolved: false, unobserved: true, removed: undefined }, say),
    ).toMatchObject({ icon: 'eye-off', tone: 'warning', label: 'Last known' });
    expect(
      inspectorMark(
        { unresolved: false, unobserved: false, removed: { at: '77', after: '' } },
        say,
      ),
    ).toEqual({
      icon: 'circle-minus',
      label: 'Removed @77',
      description: 'This resource no longer exists. It was removed @77.',
    });
    expect(
      inspectorMark({ unresolved: false, unobserved: false, removed: undefined }, say),
    ).toBeUndefined();
  });

  it('is a dashed circle for a resource that only a relationship names: not recorded at the time shown, and not removed or not observed', () => {
    expect(
      inspectorMark({ unresolved: true, unobserved: false, removed: undefined }, say),
    ).toMatchObject({ icon: 'circle-dashed', label: 'Only referenced' });
    expect(
      inspectorMark({ unresolved: true, unobserved: true, removed: { at: '77', after: '' } }, say),
    ).toMatchObject({ icon: 'circle-dashed', label: 'Only referenced' });
  });

  it('says a resource that was removed during a gap in what was observed went some time between the start of the gap and the moment the history noticed', () => {
    expect(
      inspectorMark(
        { unresolved: false, unobserved: false, removed: { at: '77', after: '55' } },
        say,
      )?.description,
    ).toBe('This resource no longer exists. It was removed some time between @55 and @77.');
  });
});

describe('a time of the history', () => {
  it('is the moment the host saw it, and the stretch between the start of a gap and the moment it noticed for what it noticed after one', () => {
    expect(whenText({ at: '77', after: '' }, say, 'row')).toBe('@77');
    expect(whenText({ at: '77', after: '55' }, say, 'row')).toBe('~ @55 – @77');
    expect(whenText({ at: '77', after: '55' }, say, 'sentence')).toBe(
      'some time between @55 and @77',
    );
  });
});

describe('the page’s way of saying a time', () => {
  const now = '1700000000000000';

  it('says a time in the zone chosen, and how long ago an instant was from the page’s clock', () => {
    const saying = sayOf('utc', undefined, now);

    expect(saying.moment('1699999000000000')).toBe('Nov 14, 21:56:40');
    expect(saying.agoShort('1699999990000000')).toBe('10 s ago');
    expect(saying.ago('1699996400000000')).toBe('1 hour ago');
  });

  it('measures a read that finished after the last tick of the clock from itself: no time ago, never nothing', () => {
    const saying = sayOf('utc', undefined, now);

    expect(saying.agoShort('1700000003000000')).toBe('0 s ago');
    expect(saying.ago('1700000003000000')).toBe('just now');
  });
});

describe('the presets the page says', () => {
  it('puts the age of the history in the button of all of it while that is less than a week, and offers no button that would show the same', async () => {
    const nowMicros = 1_700_000_000_000n * 1000n;
    const young = await opened({}, info({ historyStart: String(nowMicros - 10n * 60_000_000n) }));
    expect(presetOptionsOf(young.model.getSnapshot())).toEqual([
      { value: 'all', label: 'All · 10 min' },
    ]);
    const days = await opened(
      {},
      info({ historyStart: String(nowMicros - 3n * 86_400_000_000n - 4n * 3_600_000_000n) }),
    );
    expect(presetOptionsOf(days.model.getSnapshot())).toEqual([
      { value: '24h', label: '24 h' },
      { value: 'all', label: 'All · 3 d 4 h' },
    ]);
    const old = await opened({}, info());
    expect(presetOptionsOf(old.model.getSnapshot())).toEqual([
      { value: '24h', label: '24 h' },
      { value: '7d', label: '7 d' },
      { value: 'all', label: 'All' },
    ]);
  });
});

describe('the marks of the finder', () => {
  const ready = (
    coverage: Partial<GraphCoverage>,
    scanCut = false,
    pages = 1,
    more: FinderMore = { kind: 'available' },
  ): FinderResults => ({
    kind: 'ready',
    found: [],
    more,
    coverage: { ...COMPLETE, ...coverage },
    scanCut,
    pages,
  });

  it('are none for a list that was read completely, or while there is none', () => {
    expect(finderMarksOf(ready({}), say, undefined)).toEqual([]);
    expect(finderMarksOf({ kind: 'loading' }, say, undefined)).toEqual([]);
  });

  it('say that part of the kind was not observed, that the history starts after the time read, and that the history stopped before it had looked through everything, each by a glyph and a name', () => {
    expect(finderMarksOf(ready({ partial: true }), say, undefined)).toMatchObject([
      { icon: 'circle-half', tone: 'warning', label: 'Partly observed' },
    ]);
    expect(
      finderMarksOf(
        ready({ beforeHistoryStart: true, historyStart: '1700000000000000' }),
        say,
        '1600000000000000',
      ),
    ).toEqual([
      {
        icon: 'history',
        label: 'History starts @1700000000000000',
        description: 'Nothing is known of earlier times, so no resource is found.',
      },
    ]);
    expect(finderMarksOf(ready({}, true), say, undefined)).toMatchObject([
      { icon: 'status-warning', tone: 'warning', label: 'Cut short' },
    ]);
  });

  it('says, of a search that includes the removed resources over a history that was trimmed, that the ones removed before it started are not found, and not that no resource is', () => {
    const trimmed = ready({ beforeHistoryStart: true, historyStart: '1700000000000000' });
    const said = [
      {
        icon: 'history',
        label: 'History starts @1700000000000000',
        description: 'A resource that was removed before then is not found.',
      },
    ];

    expect(finderMarksOf(trimmed, say, undefined)).toEqual(said);
    expect(finderMarksOf(trimmed, say, '1800000000000000')).toEqual(said);
  });

  it('says how many pages it read when it stopped, and nothing of being cut while it is still looking', () => {
    expect(
      finderMarksOf(ready({}, true, 8), say, undefined).map((mark) => mark.description),
    ).toEqual(['The search read 8 pages and stopped before it had looked through all of them.']);
    expect(
      finderMarksOf(ready({}, true, 3, { kind: 'looking', pages: 3 }), say, undefined),
    ).toEqual([]);
  });

  it('draws a kind the host is not reading as the mark that kind has in the list of what is recorded, with the same glyph, name and tip, and no mark over a list that waits', () => {
    for (const state of ['starting', 'interrupted', 'stopped', 'incomplete'] as const) {
      const row = {
        id: 'widgets',
        label: 'Widget',
        state,
        partial: false,
        details: undefined,
        older: undefined,
      };
      expect(kindStateMark(state), state).toEqual(recordedMarksOf(row, say)[0]);
    }

    expect(kindStateMark('starting')).toMatchObject({
      icon: 'loader-circle',
      spin: true,
      label: 'Starting',
      description: 'Starting',
    });
    expect(finderMarksOf({ kind: 'waiting', state: 'starting' }, say, undefined)).toEqual([]);
  });
});

describe('what a match of the finder says besides its name', () => {
  const found = (state: Found['state'], removed?: Found['removed']): Found => ({
    address: address('widgets', 'w1', [['region', 'checkout']]),
    addressKey: 'key',
    state,
    removed,
  });

  it('says nothing for a resource that exists, and marks one that existed then and does not now as removed or replaced since', () => {
    expect(foundRowOf(found('live'), say)).toEqual({
      removed: false,
      mark: undefined,
      time: undefined,
      tip: undefined,
    });
    expect(foundRowOf(found('removed'), say)).toMatchObject({
      removed: false,
      mark: {
        icon: 'circle-minus',
        label: 'Removed since',
        description: expect.any(String) as string,
      },
      tip: 'Removed since',
    });
    expect(foundRowOf(found('historical'), say)).toMatchObject({
      removed: false,
      mark: { icon: 'repeat', label: 'Replaced since' },
    });
  });

  it('strikes a resource that did not exist then, with the time it was removed and a glyph for how its name stands now', () => {
    expect(foundRowOf(found('removed', { at: '300', after: '' }), say)).toEqual({
      removed: true,
      mark: { icon: 'circle-minus', label: 'Removed', description: expect.any(String) as string },
      time: '@300',
      tip: 'Removed',
    });
    expect(foundRowOf(found('live', { at: '300', after: '' }), say)).toMatchObject({
      removed: true,
      mark: { icon: 'undo', label: 'Back now', description: expect.any(String) as string },
    });
    expect(foundRowOf(found('historical', { at: '300', after: '' }), say).mark).toMatchObject({
      icon: 'repeat',
      label: 'Replaced',
    });
  });

  it('says the removal happened between two moments when the history noticed it after a gap', () => {
    expect(foundRowOf(found('removed', { at: '300', after: '200' }), say).time).toBe(
      '~ @200 – @300',
    );
  });
});

describe('the banner and the marks of a comparison', () => {
  const FROM = '1699990000000000';
  const TO = '1699999000000000';
  const BASE = paramsOf({ ...REQUEST, at: FROM, compare: TO });
  const PAIR = [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)];
  const JOINED = [edge(0, 1)];
  const UNOBSERVED = {
    partial: true,
    unobserved: [{ type: 'sprockets', scope: '' }],
    unobservedTotal: 1,
  } as const;
  const BEFORE_START = { beforeHistoryStart: true, historyStart: '5000' } as const;
  const AFTER_A_GAP = changePage([
    nodeChange('modified', '1699995000000000', 'widgets', 'w1', '1699994000000000', CHECKOUT),
  ]);

  type Read = {
    readonly then?: ReturnType<typeof neighbourhood>;
    readonly now?: ReturnType<typeof neighbourhood>;
    readonly changes?: ReturnType<typeof changePage>;
    readonly params?: Record<string, string>;
  };

  /** The page on a comparison of two times, answered with what the test gives. */
  async function compared(read: Read = {}) {
    const made = await opened({ params: { ...BASE, ...read.params } });
    made.host.calls.neighbourhood[0]?.resolve(read.then ?? neighbourhood(PAIR, JOINED));
    made.host.calls.neighbourhood[1]?.resolve(read.now ?? neighbourhood(PAIR, JOINED));
    made.host.calls.changes
      .filter((call) => call.request.from === FROM)
      .at(-1)
      ?.resolve(read.changes ?? changePage());
    await settle();
    return made;
  }

  type Compared = Awaited<ReturnType<typeof compared>>;
  const idsOf = (made: Compared) =>
    compareBannersOf(made.model.getSnapshot(), say).map((banner) => banner.id);
  const marksOfComparison = (made: Compared) => compareMarksOf(made.model.getSnapshot(), say);

  it('are none for a complete comparison: no banner, no mark and no note', async () => {
    const made = await compared();

    expect(idsOf(made)).toEqual([]);
    expect(marksOfComparison(made)).toEqual([]);
  });

  it('is one banner whatever else holds: a failed read of the coverage, else the link, and what the comparison could not see is a mark beside the counts', async () => {
    const made = await compared({
      params: { depth: '12' },
      then: neighbourhood(PAIR, JOINED, {}, ['nodes', 'depth']),
      now: neighbourhood(
        [PAIR[0] ?? node('widgets', 'w1', 0), node('sprockets', 's2', 1)],
        JOINED,
        UNOBSERVED,
      ),
    });
    expect(idsOf(made)).toEqual(['ignored']);

    made.host.calls.coverage.at(-1)?.reject(new Error('boom'));
    await settle();
    expect(compareBannersOf(made.model.getSnapshot(), say)).toMatchObject([
      {
        id: 'compare-coverage-failed',
        tone: 'warning',
        title: 'Coverage not read',
        actions: [{ id: 'retry-coverage', label: 'Try again' }],
      },
    ]);
  });

  it('marks every limit and every unknown at once, each by a glyph and a name: a cut read, resources drawn with no mark, a time before the history starts, a change with no time of its own', async () => {
    const made = await compared({
      then: neighbourhood(PAIR, JOINED, BEFORE_START, ['nodes']),
      now: neighbourhood(
        [PAIR[0] ?? node('widgets', 'w1', 0), node('sprockets', 's2', 1)],
        JOINED,
        UNOBSERVED,
      ),
      changes: AFTER_A_GAP,
    });

    expect(marksOfComparison(made).map((mark) => [mark.icon, mark.label])).toEqual([
      ['status-warning', 'Node limit'],
      ['circle-dashed', 'Times unknown'],
      ['circle-dashed', 'Not known'],
      ['history', 'History starts @1000000'],
    ]);
    expect(marksOfComparison(made).find((mark) => mark.label === 'Not known')?.count).toBe(2);
  });

  it('marks a gap in the window by its count, and puts the sentence about changes with no time of their own in its tip and not in a second mark', async () => {
    const made = await compared({ changes: AFTER_A_GAP });
    made.host.calls.coverage
      .at(-1)
      ?.resolve(
        coverageResult([
          {
            population: { type: 'widgets', scope: 'region=checkout' },
            firstObserved: '1',
            observedSince: '',
            gaps: [{ from: '1699993000000000', to: '1699994000000000' }],
          },
        ]),
      );
    await settle();

    expect(marksOfComparison(made)).toHaveLength(1);
    expect(marksOfComparison(made)[0]).toMatchObject({
      icon: 'eye-off',
      tone: 'warning',
      count: 1,
      label: 'Gaps in window',
    });
    expect(marksOfComparison(made)[0]?.description).toMatch(
      /was not observed\. What changed in it is unknown, not absent\. A change that was found after a gap has no time of its own/u,
    );
  });

  it('marks the graph going on beyond the steps that were asked for as more beyond, and not as a limit', async () => {
    const made = await compared({ then: neighbourhood(PAIR, JOINED, {}, ['depth']) });

    expect(marksOfComparison(made).map((mark) => [mark.icon, mark.label])).toEqual([
      ['plus', 'More beyond'],
    ]);
  });
});
