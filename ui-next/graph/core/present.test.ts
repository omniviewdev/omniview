import type { TimeBand } from '@omniviewdev/kit';
import type { GraphHistoryCoverage, GraphHistoryOlderDetails } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { paramsOf } from '../route';
import { address, changePage, changes, COMPLETE, coverageResult, drawn, edge, info, neighbourhood, node, nodeChange, opened, PLUGIN, recording, REQUEST, scanned, settle, version, versions } from '../testing';
import { MAX_NODES } from './model';
import { bannersOf, canvasLabelOf, canvasOf, compareBannersOf, failureRows, finderNotesOf, foundWordsOf, inspectorNotice, olderDetailsLine, presetOptionsOf, problemLine, recordedOf, sayOf, statusLineOf, typeDetailsOf, whenText, whereAt, type Say } from './present';
import type { FinderMore, FinderResults, Found } from './types';

// What the page says in each of its states, over a model that is driven into the state.

const say: Say = { moment: (instant) => `@${instant}`, ago: (instant) => `ago(${instant})`, agoShort: (instant) => `short(${instant})` };

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const READ = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1), node('sprockets', 's2', 1, 'removed')], [edge(0, 1), edge(0, 2)]);
const NOT_FOUND = { type: 'omniview:resource/not-found', title: 'Not found', status: 404, detail: 'The host has no history of this resource.' };
// An hour before the fake clock of the model's tests, so inside the week the axis shows.
const AT = '1699996400000000';
const PAST = { ...paramsOf(REQUEST), at: AT };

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
    expect(whereAt(bands, '350')).toEqual({ state: 'not-observed', span: { from: '300', to: '400' }, lastKnown: '300' });
  });

  it('holds a stretch from its start up to, and not including, its end', () => {
    expect(whereAt(bands, '100').state).toBe('observed');
    expect(whereAt(bands, '200').state).toBe('partial');
    expect(whereAt(bands, '300').state).toBe('not-observed');
    expect(whereAt(bands, '400').state).toBe('unknown');
  });
});

describe('the banners', () => {
  it('are none for a complete graph read now', async () => {
    const made = await drawn(READ);

    expect(bannersOf(made.model.getSnapshot(), say)).toEqual([]);
  });

  it('say a link was not read, in words, and name the time of a past graph with the way back to live', async () => {
    const made = await drawn(READ, { params: { ...PAST, depth: '12' } });
    const banners = bannersOf(made.model.getSnapshot(), say);

    expect(banners.map((banner) => banner.id)).toEqual(['ignored', 'past']);
    expect(banners[0]?.message).toBe('The link named a number of steps that Omniview couldn’t read, so it was left out.');
    expect(banners[1]).toMatchObject({ tone: 'info', title: `As it was at @${AT}`, actions: [{ id: 'live', label: 'Back to live' }] });
  });

  it('say the last known state is shown for a time inside a gap, from when, and that nothing is known of what changed', async () => {
    const at = BigInt(AT);
    const made = await drawn(READ, { params: PAST });
    made.host.calls.coverage.at(-1)?.resolve(coverageResult([{ population: { environment: 'env', type: 'widgets', scope: 'region=checkout' }, firstObserved: '1', observedSince: '', gaps: [{ from: String(at - 1000n), to: String(at + 1000n) }] }]));
    await settle();
    const banner = bannersOf(made.model.getSnapshot(), say).find((candidate) => candidate.id === 'gap');

    expect(banner).toMatchObject({ tone: 'warning', title: 'Nothing was watching at this time' });
    expect(banner?.message).toBe(`The last known state is shown, from @${String(at - 1000n)}. Nothing was observed from @${String(at - 1000n)} to @${String(at + 1000n)}, so what changed in between is not known.`);
  });

  it('say history starts later, with the way to its start, for a time before it', async () => {
    const made = await drawn(neighbourhood([], [], { beforeHistoryStart: true, historyStart: '5000' }), { params: PAST });
    const banner = bannersOf(made.model.getSnapshot(), say).find((candidate) => candidate.id === 'before-start');

    expect(banner).toMatchObject({ tone: 'info', title: 'History starts on @1000000', actions: [{ id: 'start-of-history', label: 'Go to start of history' }] });
  });

  it('say the last read failed, how old the graph is, and the host’s words, and offer to ask again', async () => {
    const made = await drawn(READ);
    made.timers.tick(6);
    made.host.calls.neighbourhood[1]?.reject({ type: 'omniview:internal', title: 'Busy', status: 503, detail: 'Too many reads are running.' });
    await settle();
    const banner = bannersOf(made.model.getSnapshot(), say).find((candidate) => candidate.id === 'stale');

    expect(banner?.title).toBe('The latest read failed');
    expect(banner?.message).toContain('Too many reads are running.');
    expect(banner?.actions).toEqual([{ id: 'retry-graph', label: 'Try again' }]);
  });

  it('name the kinds that were not observed, as unknown and not absent, and say when there are others', async () => {
    const partial = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)], [edge(0, 1)], {
      partial: true,
      unobservedTotal: 3,
      unobserved: [{ environment: 'env', type: 'sprockets', scope: '' }],
    });
    const made = await drawn(partial);
    const banner = bannersOf(made.model.getSnapshot(), say).find((candidate) => candidate.id === 'partial');

    expect(banner).toMatchObject({ tone: 'warning', title: 'Part of this view was not observed.' });
    expect(banner?.message).toBe('sprockets and others were not observed at this time. They are drawn as last seen and may have changed: unknown, not absent.');
  });

  it('say what was left out and why, with fewer steps offered while there are steps to take away', async () => {
    const made = await drawn(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {}, ['nodes']));
    const banner = bannersOf(made.model.getSnapshot(), say).find((candidate) => candidate.id === 'truncated');

    expect(banner?.title).toBe('Showing 1 resource.');
    expect(banner?.message).toContain('The graph has more resources than one read holds.');
    expect(banner?.actions).toEqual([{ id: 'fewer-steps', label: 'Show 1 step' }]);

    made.model.setDepth(1);
    made.host.calls.neighbourhood.at(-1)?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {}, ['nodes']));
    await settle();
    expect(bannersOf(made.model.getSnapshot(), say).find((candidate) => candidate.id === 'truncated')?.actions).toEqual([]);
  });

  it('says a graph that stops at the steps that were asked for is complete up to them, as information, and offers one more step', async () => {
    const made = await drawn(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {}, ['depth']));
    const banners = bannersOf(made.model.getSnapshot(), say);

    expect(banners.find((candidate) => candidate.id === 'truncated')).toBeUndefined();
    expect(banners.find((candidate) => candidate.id === 'more-steps')).toEqual({
      id: 'more-steps',
      tone: 'info',
      title: 'More beyond 2 steps',
      message: 'Everything within these steps is shown. Some resources are connected further out.',
      actions: [{ id: 'more-steps', label: 'Show 3 steps' }],
    });

    made.model.setDepth(5);
    made.host.calls.neighbourhood.at(-1)?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {}, ['depth']));
    await settle();
    expect(bannersOf(made.model.getSnapshot(), say).find((candidate) => candidate.id === 'more-steps')?.actions).toEqual([]);
  });

  it('keeps the warning when a limit cut the read as well as the steps', async () => {
    const made = await drawn(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {}, ['depth', 'nodes']));
    const banners = bannersOf(made.model.getSnapshot(), say);

    expect(banners.find((candidate) => candidate.id === 'truncated')).toMatchObject({ tone: 'warning', title: 'Showing 1 resource.' });
    expect(banners.find((candidate) => candidate.id === 'more-steps')).toBeUndefined();
  });

  it('say the changes of the range could not be read, rather than draw no bars', async () => {
    const made = await drawn(READ);
    made.host.calls.changes[0]?.reject(new Error('boom'));
    await settle();

    expect(bannersOf(made.model.getSnapshot(), say).find((candidate) => candidate.id === 'changes-failed')).toMatchObject({ tone: 'warning', actions: [{ id: 'retry-changes', label: 'Try again' }] });
  });
});

describe('the canvas', () => {
  it('asks for a resource when none is chosen, and reads while the graph is read', async () => {
    const none = await opened({ params: { plugin: PLUGIN, connection: 'north' } });
    expect(canvasOf(none.model.getSnapshot(), say)).toMatchObject({ kind: 'empty', title: 'Find a resource' });

    const reading = await opened();
    expect(canvasOf(reading.model.getSnapshot(), say)).toEqual({ kind: 'loading' });
  });

  it('is failed, with the host’s sentence, for a read that failed: never an empty graph', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.reject({ type: 'omniview:internal', title: 'Timed out', status: 504, detail: 'The read took longer than 5 s and was stopped.' });
    await settle();

    expect(canvasOf(made.model.getSnapshot(), say)).toEqual({ kind: 'failed', title: 'Graph history couldn’t be read', message: 'The read took longer than 5 s and was stopped.' });
  });

  it('says the history has no record of the resource, now or at the time, and which empty it is', async () => {
    const now = await opened();
    now.host.calls.neighbourhood[0]?.reject(NOT_FOUND);
    await settle();
    expect(canvasOf(now.model.getSnapshot(), say)).toMatchObject({ kind: 'empty', title: 'No history of this resource', hint: expect.stringContaining('recorded nothing') as string });

    const past = await opened({ params: PAST });
    past.host.calls.neighbourhood[0]?.reject(NOT_FOUND);
    await settle();
    expect(canvasOf(past.model.getSnapshot(), say)).toMatchObject({ kind: 'empty', hint: expect.stringContaining('no record of it at this time') as string });
  });

  it('says history starts later for a time before it, and is ready for a read that holds resources', async () => {
    const before = await drawn(neighbourhood([], [], { beforeHistoryStart: true }), { params: PAST });
    expect(canvasOf(before.model.getSnapshot(), say)).toEqual({ kind: 'empty', title: 'No history for this time', hint: 'History starts on @1000000. Move the time forward to then or later.' });

    const ready = await drawn(READ);
    expect(canvasOf(ready.model.getSnapshot(), say)).toEqual({ kind: 'ready' });
  });

  it('is named by what is drawn, around what, and when', async () => {
    const live = await drawn(READ);
    expect(canvasLabelOf(live.model.getSnapshot(), say)).toBe('Graph, 3 resources and 2 relationships, centred on w1. 2 steps. Showing now.');

    const past = await drawn(READ, { params: PAST });
    expect(canvasLabelOf(past.model.getSnapshot(), say)).toContain(`As it was at @${AT}.`);
  });
});

describe('the status line', () => {
  it('is empty until a graph is read, and then counts what was read, what is drawn and how far it reaches', async () => {
    const reading = await opened();
    expect(statusLineOf(reading.model.getSnapshot(), say)).toEqual({ start: [], end: [] });

    const made = await drawn(READ);
    const line = statusLineOf(made.model.getSnapshot(), say);
    expect(line.start.slice(0, 3)).toEqual([{ value: '3', label: 'resources' }, { value: '2', label: 'relationships' }, { text: '2 steps from w1' }]);
    expect(line.end.map((item) => ('text' in item ? item.text : ''))).toEqual([`Nothing left out (limit ${String(MAX_NODES)})`, expect.stringMatching(/^Updated short\(/) as string, expect.stringMatching(/^Read in \d+ ms$/) as string]);
  });

  it('does not end its line of steps with a name that is not there when the read holds no resource', async () => {
    const made = await drawn(neighbourhood([]));
    const line = statusLineOf(made.model.getSnapshot(), say);

    expect(line.start.slice(0, 2)).toEqual([{ value: '0', label: 'resources' }, { value: '0', label: 'relationships' }]);
    expect(line.start.some((item) => 'text' in item && item.text.includes('step'))).toBe(false);
  });

  it('says what a filter leaves out, and that the read itself was cut by its limit', async () => {
    const made = await drawn(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)], [edge(0, 1)], {}, ['nodes']));
    made.model.toggleKind('sprockets');
    const line = statusLineOf(made.model.getSnapshot(), say);

    expect(line.start).toContainEqual({ text: '1 of 2 shown', tone: 'warning' });
    expect(line.end[0]).toEqual({ text: `Some are left out (limit ${String(MAX_NODES)} reached)`, tone: 'warning' });
  });

  it('names what cut the read, and does not call the steps that were asked for a limit', async () => {
    const only = [node('widgets', 'w1', 0, 'live', CHECKOUT)];
    const steps = await drawn(neighbourhood(only, [], {}, ['depth']));
    expect(statusLineOf(steps.model.getSnapshot(), say).end[0]).toEqual({ text: 'Complete to 2 steps, more beyond', tone: 'muted' });
    const rows = await drawn(neighbourhood(only, [], {}, ['rows']));
    expect(statusLineOf(rows.model.getSnapshot(), say).end[0]).toEqual({ text: 'The read reached its limit', tone: 'warning' });
    const both = await drawn(neighbourhood(only, [], {}, ['depth', 'scan']));
    expect(statusLineOf(both.model.getSnapshot(), say).end[0]).toEqual({ text: 'The read stopped at its time limit', tone: 'warning' });
  });

  it('says it is updating while a read again is in flight, and as of the time for a past graph', async () => {
    const live = await drawn(READ);
    live.timers.tick(6);
    expect(statusLineOf(live.model.getSnapshot(), say).end.map((item) => ('text' in item ? item.text : ''))).toContain('Updating…');

    const past = await drawn(READ, { params: PAST });
    expect(statusLineOf(past.model.getSnapshot(), say).end.map((item) => ('text' in item ? item.text : ''))).toContain(`As of @${AT}`);
  });

  it('tells observed with no changes from nothing observed, and never says no changes for a range that was cut', async () => {
    const made = await drawn(READ);
    made.host.calls.changes[0]?.resolve({ nodes: [], edges: [], next: '', coverage: { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '1', beforeHistoryStart: false }, truncation: { truncated: false, causes: [] } });
    made.host.calls.coverage.at(-1)?.resolve(coverageResult([{ population: { environment: 'env', type: 'widgets', scope: 'region=checkout' }, firstObserved: '1', observedSince: '', gaps: [] }]));
    await settle();
    expect(statusLineOf(made.model.getSnapshot(), say).start).toContainEqual({ text: 'Observed, and no changes in this range', tone: 'muted' });

    const cut = await drawn(READ);
    for (let page = 0; page < 4; page += 1) {
      cut.host.calls.changes[page]?.resolve({ nodes: [], edges: [], next: 'more', coverage: { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '1', beforeHistoryStart: false }, truncation: { truncated: true, causes: ['rows'] } });
      await settle();
    }

    expect(statusLineOf(cut.model.getSnapshot(), say).start.map((item) => ('text' in item ? item.text : ''))).not.toContain('Observed, and no changes in this range');
  });
});

describe('the facts of a failure', () => {
  it('say what failed, why in the host’s words, which connection and which request', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.reject({ type: 'omniview:internal', title: 'Timed out', status: 504, detail: 'The read took longer than 5 s.', requestId: 'req_8f3a91c2' });
    await settle();

    expect(failureRows(made.model.getSnapshot(), 'graph', 'North')).toEqual([
      { label: 'What failed', value: 'Reading the neighbourhood of w1, 2 steps' },
      { label: 'Why', value: 'The read took longer than 5 s.' },
      { label: 'Connection', value: 'North' },
      { label: 'Request', value: 'req_8f3a91c2', mono: true },
    ]);
  });

  it('are none when nothing failed, and the title stands in for a sentence the host did not give', async () => {
    const made = await drawn(READ);
    expect(failureRows(made.model.getSnapshot(), 'graph', 'North')).toEqual([]);
    expect(problemLine({ kind: 'other', title: 'Timed out', detail: '', requestId: undefined })).toBe('Timed out');
  });
});

describe('what is recorded', () => {
  it('lists the kinds the host decided about, by name and in order, with what is kept of the resources of each, and the relationships it leaves out', async () => {
    const made = await opened({}, info({ recording: recording() }));

    expect(recordedOf(made.model.getSnapshot())).toEqual({
      kinds: [
        { id: 'gadgets', label: 'gadgets', state: 'unsupportedScope', partial: false, details: undefined, detail: undefined },
        { id: 'sprockets', label: 'sprockets', state: 'recording', partial: true, details: 'undeclared', detail: 'Recorded as its resources are met · Labels, and details as of the last recorded change' },
        { id: 'widgets', label: 'widgets', state: 'recording', partial: false, details: 'recorded', detail: 'Labels and details' },
      ],
      unrecorded: ['selects'],
    });
  });

  it('says a sensitive kind keeps its identity and relationships only', async () => {
    const made = await opened({}, info({ recording: recording({ types: [{ type: 'secrets', state: 'recording', partial: false, details: 'sensitive' }] }) }));
    expect(recordedOf(made.model.getSnapshot())?.kinds[0]?.detail).toBe('Identity and relationships only');
    expect(typeDetailsOf(made.model.getSnapshot(), 'secrets')).toBe('sensitive');
    expect(typeDetailsOf(made.model.getSnapshot(), 'widgets')).toBeUndefined();
  });

  it('is nothing while the history is not ready for the connection', () => {
    expect(recordedOf({ access: { kind: 'off' } } as never)).toBeUndefined();
    expect(typeDetailsOf({ access: { kind: 'off' } } as never, 'widgets')).toBeUndefined();
  });

  it('carries what stands of the older details of a kind from what the host says of it', async () => {
    const older: GraphHistoryOlderDetails = { type: 'secrets', name: 'Secrets', state: 'awaiting', stopped: '100', decided: '', before: '', removed: 0, finished: '', compacted: false, also: [], previous: false };
    const made = await opened({}, info({ recording: recording({ types: [{ type: 'secrets', state: 'recording', partial: false, details: 'sensitive', olderDetails: older }, { type: 'widgets', state: 'recording', partial: false, details: 'recorded' }] }) }));

    const kinds = recordedOf(made.model.getSnapshot())?.kinds ?? [];
    expect(kinds.find((kind) => kind.id === 'secrets')?.older).toEqual(older);
    expect(kinds.find((kind) => kind.id === 'widgets')?.older).toBeUndefined();
  });
});

describe('the line about the older details of a kind', () => {
  const older = (state: GraphHistoryOlderDetails['state'], rest: Partial<GraphHistoryOlderDetails> = {}): GraphHistoryOlderDetails => ({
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
  const line = (value: GraphHistoryOlderDetails | undefined): string | undefined => olderDetailsLine({ label: 'secrets', older: value }, say);

  it('is nothing for a kind that has none', () => {
    expect(line(undefined)).toBeUndefined();
  });

  it('says that older details are still in the history while nobody has chosen, and where to choose', () => {
    expect(line(older('awaiting'))).toBe('Older details of secrets are still in the history. Choose in Settings, under Resource history, whether to remove them.');
  });

  it('says older details may still be there, and that the host cannot tell, when the history was written before it kept a record of how it recorded the kind', () => {
    const { recorded: _known, ...unknown } = older('awaiting', { stopped: '' });
    expect(line(unknown)).toBe('Older details of secrets may still be in the history: Omniview cannot tell. Choose in Settings, under Resource history, whether to remove them.');
  });

  it('says which details by when the host stopped recording them, and what became of them', () => {
    expect(line(older('kept'))).toBe('Details of secrets recorded before @100 are kept, by your choice.');
    expect(line(older('kept', { removed: 1 }))).toBe('Details of secrets recorded before @100 are kept, by your choice, except 1 version that lost its details before the removal was stopped.');
    expect(line(older('kept', { removed: 4200 }))).toBe('Details of secrets recorded before @100 are kept, by your choice, except 4200 versions that lost their details before the removal was stopped.');
    expect(line(older('removing'))).toBe('Details of secrets recorded before @100 are being removed.');
    expect(line(older('removed', { finished: '300' }))).toBe('Details of secrets recorded before @100 were removed on @300.');
  });

  it('names the instant the removal began when the host cannot say when it stopped recording, and says so when it knows neither', () => {
    expect(line(older('removed', { stopped: '', before: '200', finished: '300' }))).toBe('Details of secrets recorded before @200 were removed on @300.');
    expect(line(older('kept', { stopped: '', before: '' }))).toBe('Details of secrets recorded before Omniview kept a record of it are kept, by your choice.');
  });
});

describe('the inspector’s notice', () => {
  it('says the last known state is shown for a resource that was not observed, and when a removed resource went', () => {
    expect(inspectorNotice({ unresolved: false, unobserved: true, removed: undefined }, say)).toMatchObject({ tone: 'warning', title: 'Last known state' });
    expect(inspectorNotice({ unresolved: false, unobserved: false, removed: { at: '77', after: '' } }, say)).toEqual({ tone: 'info', title: 'Removed', message: 'This resource no longer exists. It was removed @77.' });
    expect(inspectorNotice({ unresolved: false, unobserved: false, removed: undefined }, say)).toBeUndefined();
  });

  it('says a resource that only a relationship names is not recorded at the time shown, and not that it was removed or not observed', () => {
    expect(inspectorNotice({ unresolved: true, unobserved: false, removed: undefined }, say)).toMatchObject({ tone: 'info', title: 'Not recorded at this time' });
    expect(inspectorNotice({ unresolved: true, unobserved: true, removed: { at: '77', after: '' } }, say)).toMatchObject({ title: 'Not recorded at this time' });
  });

  it('says a resource that was removed during a gap in what was observed went some time between the start of the gap and the moment the history noticed', () => {
    expect(inspectorNotice({ unresolved: false, unobserved: false, removed: { at: '77', after: '55' } }, say)).toEqual({ tone: 'info', title: 'Removed', message: 'This resource no longer exists. It was removed some time between @55 and @77.' });
  });
});

describe('a time of the history', () => {
  it('is the moment the host saw it, and the stretch between the start of a gap and the moment it noticed for what it noticed after one', () => {
    expect(whenText({ at: '77', after: '' }, say, 'row')).toBe('@77');
    expect(whenText({ at: '77', after: '55' }, say, 'row')).toBe('Some time between @55 and @77');
    expect(whenText({ at: '77', after: '55' }, say, 'sentence')).toBe('some time between @55 and @77');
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

describe('the steps and the presets the page says', () => {
  it('says the steps that were chosen, and that nothing was joined to a resource that has nothing joined to it, now and at a time', async () => {
    const alone = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]);
    const now = await drawn(alone);
    expect(statusLineOf(now.model.getSnapshot(), say).start).toContainEqual({ text: '2 steps from w1' });
    expect(statusLineOf(now.model.getSnapshot(), say).start).toContainEqual({ text: 'Nothing is joined to it', tone: 'muted' });

    const past = await drawn(alone, { params: PAST });
    expect(statusLineOf(past.model.getSnapshot(), say).start).toContainEqual({ text: 'Nothing was joined to it at this time', tone: 'muted' });
  });

  it('does not say nothing was joined to a resource that has something joined to it', async () => {
    const made = await drawn(READ);
    expect(statusLineOf(made.model.getSnapshot(), say).start.some((item) => 'text' in item && item.text.includes('joined'))).toBe(false);
  });

  it('puts the age of the history in the button of all of it while that is less than a week, and offers no button that would show the same', async () => {
    const nowMicros = 1_700_000_000_000n * 1000n;
    const young = await opened({}, info({ historyStart: String(nowMicros - 10n * 60_000_000n) }));
    expect(presetOptionsOf(young.model.getSnapshot())).toEqual([{ value: 'all', label: 'All · 10 min' }]);
    const days = await opened({}, info({ historyStart: String(nowMicros - 3n * 86_400_000_000n - 4n * 3_600_000_000n) }));
    expect(presetOptionsOf(days.model.getSnapshot())).toEqual([{ value: '24h', label: '24 h' }, { value: 'all', label: 'All · 3 d 4 h' }]);
    const old = await opened({}, info());
    expect(presetOptionsOf(old.model.getSnapshot())).toEqual([{ value: '24h', label: '24 h' }, { value: '7d', label: '7 d' }, { value: 'all', label: 'All' }]);
  });
});

describe('what the finder says of how far to trust its list', () => {
  const ready = (coverage: Partial<GraphHistoryCoverage>, scanCut = false, pages = 1, more: FinderMore = { kind: 'available' }): FinderResults => ({ kind: 'ready', found: [], more, coverage: { ...COMPLETE, ...coverage }, scanCut, pages });

  it('says nothing of a list that was read completely, or while there is none', () => {
    expect(finderNotesOf(ready({}), say, undefined)).toEqual([]);
    expect(finderNotesOf({ kind: 'loading' }, say, undefined)).toEqual([]);
  });

  it('says that part of the kind was not observed, that the history starts after the time read, and that the history stopped before it had looked through everything', () => {
    expect(finderNotesOf(ready({ partial: true }), say, undefined).map((note) => [note.id, note.tone])).toEqual([['partial', 'warning']]);
    expect(finderNotesOf(ready({ beforeHistoryStart: true, historyStart: '1700000000000000' }), say, '1600000000000000')).toEqual([{ id: 'before-start', tone: 'info', message: 'History starts on @1700000000000000. Nothing is known of earlier times, so no resource is found.' }]);
    expect(finderNotesOf(ready({}, true), say, undefined).map((note) => [note.id, note.tone])).toEqual([['scan', 'warning']]);
  });

  it('says, of a search that includes the removed resources over a history that was trimmed, that the ones removed before it started are not found, and not that no resource is', () => {
    const trimmed = ready({ beforeHistoryStart: true, historyStart: '1700000000000000' });
    const said = { id: 'before-start', tone: 'info', message: 'History starts on @1700000000000000. A resource that was removed before then is not found.' };

    expect(finderNotesOf(trimmed, say, undefined)).toEqual([said]);
    expect(finderNotesOf(trimmed, say, '1800000000000000')).toEqual([said]);
  });

  it('says how many pages it read when it stopped, and nothing of being cut while it is still looking', () => {
    expect(finderNotesOf(ready({}, true, 8), say, undefined).map((note) => note.message)).toEqual(['The search read 8 pages and stopped before it had looked through all of them.']);
    expect(finderNotesOf(ready({}, true, 3, { kind: 'looking', pages: 3 }), say, undefined)).toEqual([]);
  });
});

describe('what a match of the finder says besides its name', () => {
  const found = (state: Found['state'], removed?: Found['removed']): Found => ({ address: address('widgets', 'w1', [['region', 'checkout']]), addressKey: 'key', state, removed });

  it('says where it is, and nothing more, for a resource that exists, and that it was removed since for one that existed then and does not now', () => {
    expect(foundWordsOf(found('live'), 'checkout', say)).toEqual({ detail: 'checkout', meta: undefined, tip: undefined });
    expect(foundWordsOf(found('live'), '', say)).toEqual({ detail: undefined, meta: undefined, tip: undefined });
    expect(foundWordsOf(found('removed'), 'checkout', say)).toMatchObject({ detail: 'checkout', meta: 'removed since', tip: 'No longer exists' });
    expect(foundWordsOf(found('historical'), 'checkout', say)).toMatchObject({ meta: 'replaced since' });
  });

  it('says when a resource that did not exist then was removed, and how its name stands now', () => {
    expect(foundWordsOf(found('removed', { at: '300', after: '' }), 'checkout', say)).toEqual({ detail: 'checkout · Removed @300', meta: 'removed', tip: 'Removed @300. It doesn’t exist now.' });
    expect(foundWordsOf(found('live', { at: '300', after: '' }), '', say)).toEqual({ detail: 'Removed @300', meta: 'removed, back now', tip: 'Removed @300. It exists now as the same object.' });
    expect(foundWordsOf(found('historical', { at: '300', after: '' }), '', say).meta).toBe('removed, replaced');
  });

  it('says the removal happened some time between two moments when the history noticed it after a gap', () => {
    expect(foundWordsOf(found('removed', { at: '300', after: '200' }), 'checkout', say).detail).toBe('checkout · Removed some time between @200 and @300');
  });
});

describe('what the page says of a resource that is gone', () => {
  const GONE = neighbourhood([node('widgets', 'w1', 0, 'removed', CHECKOUT), node('sprockets', 's1', 1)], [edge(0, 1)]);

  it('says nothing of when while that is read, then when it was removed, and that it could not be read when it could not', async () => {
    const made = await drawn(GONE, { params: PAST });
    expect(bannersOf(made.model.getSnapshot(), say).map((banner) => banner.id)).toEqual(['past']);

    made.host.calls.history[0]?.resolve(versions([version('1699980000000000', '1699990000000000', { endReason: 'removed' })]));
    await settle();
    expect(bannersOf(made.model.getSnapshot(), say).find((banner) => banner.id === 'gone')).toEqual({
      id: 'gone',
      tone: 'info',
      title: 'This resource was removed',
      message: 'It was removed @1699990000000000. What is drawn is what was recorded of it: it can’t be opened live.',
      actions: [],
    });

    const failed = await drawn(GONE, { params: PAST });
    failed.host.calls.history[0]?.reject(new Error('boom'));
    await settle();
    expect(bannersOf(failed.model.getSnapshot(), say).find((banner) => banner.id === 'gone')?.message).toBe('It no longer exists. What is drawn is what was recorded of it. When it was removed couldn’t be read.');
  });

  it('says it was removed some time between two moments when the history noticed that after a gap', async () => {
    const made = await drawn(GONE, { params: PAST });
    made.host.calls.history[0]?.resolve(versions([version('1699980000000000', '1699990000000000', { endReason: 'removed', toGap: '1699985000000000' })]));
    await settle();

    expect(bannersOf(made.model.getSnapshot(), say).find((banner) => banner.id === 'gone')?.message).toMatch(/^It was removed some time between @1699985000000000 and @1699990000000000\./u);
  });

  it('says a name that holds another object now is another object, and reads nothing of when', async () => {
    const made = await drawn(neighbourhood([node('widgets', 'w1', 0, 'historical', CHECKOUT)]), { params: PAST });

    expect(bannersOf(made.model.getSnapshot(), say).find((banner) => banner.id === 'replaced')).toMatchObject({ tone: 'info', title: 'This name holds another object now' });
    expect(made.host.calls.history).toHaveLength(0);
  });

  it('says a resource that a relationship only names is only referred to at that time, and not that it was removed: the history holds no state of it, and reads nothing of when', async () => {
    const made = await drawn(neighbourhood([node('widgets', 'w1', 0, 'removed', CHECKOUT, true), node('sprockets', 's1', 1)], [edge(0, 1)]), { params: PAST });

    const banners = bannersOf(made.model.getSnapshot(), say);
    expect(banners.map((banner) => banner.id)).toEqual(['past', 'unresolved']);
    expect(banners.find((banner) => banner.id === 'unresolved')).toMatchObject({ tone: 'info', title: 'Only referred to at this time' });
    expect(made.host.calls.history).toHaveLength(0);
  });

  it('says nothing for a resource that exists', async () => {
    const made = await drawn(READ, { params: PAST });

    expect(bannersOf(made.model.getSnapshot(), say).map((banner) => banner.id)).toEqual(['past']);
  });
});

describe('what is said when the history did not read every gap of a range', () => {
  it('warns that the bars of the axis may place a change later than it happened, and says nothing of a read that was complete', async () => {
    const complete = await drawn(READ);
    complete.host.calls.changes[0]?.resolve(changes(['1699999000000000']));
    await settle();
    expect(bannersOf(complete.model.getSnapshot(), say).map((banner) => banner.id)).not.toContain('changes-scan');

    const cut = await drawn(READ);
    cut.host.calls.changes[0]?.resolve(scanned(changes(['1699999000000000'])));
    await settle();
    expect(bannersOf(cut.model.getSnapshot(), say).map((banner) => banner.id)).toContain('changes-scan');
  });
});

describe('the banners of a comparison', () => {
  const FROM = '1699990000000000';
  const TO = '1699999000000000';
  const BASE = paramsOf({ ...REQUEST, at: FROM, compare: TO });
  const PAIR = [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)];
  const JOINED = [edge(0, 1)];
  const UNOBSERVED = { partial: true, unobserved: [{ environment: 'env', type: 'sprockets', scope: '' }], unobservedTotal: 1 } as const;
  const BEFORE_START = { beforeHistoryStart: true, historyStart: '5000' } as const;
  const AFTER_A_GAP = changePage([nodeChange('modified', '1699995000000000', 'widgets', 'w1', '1699994000000000', CHECKOUT)]);

  type Read = { readonly then?: ReturnType<typeof neighbourhood>; readonly now?: ReturnType<typeof neighbourhood>; readonly changes?: ReturnType<typeof changePage>; readonly params?: Record<string, string> };

  /** The page on a comparison of two times, answered with what the test gives. */
  async function compared(read: Read = {}) {
    const made = await opened({ params: { ...BASE, ...read.params } });
    made.host.calls.neighbourhood[0]?.resolve(read.then ?? neighbourhood(PAIR, JOINED));
    made.host.calls.neighbourhood[1]?.resolve(read.now ?? neighbourhood(PAIR, JOINED));
    made.host.calls.changes.filter((call) => call.request.from === FROM).at(-1)?.resolve(read.changes ?? changePage());
    await settle();
    return made;
  }

  const idsOf = (made: Awaited<ReturnType<typeof compared>>) => compareBannersOf(made.model.getSnapshot(), say).map((banner) => banner.id);
  const toneOf = (made: Awaited<ReturnType<typeof compared>>) => compareBannersOf(made.model.getSnapshot(), say).map((banner) => banner.tone);

  it('are none for a complete comparison, and say what is compared in a note of its own that is not one of them', async () => {
    expect(idsOf(await compared())).toEqual([]);
  });

  it('say one piece of information at a time, the one that matters most to how the marks are read, and the next when the one before it no longer holds', async () => {
    // Everything that is information at once: the link named a number of steps that could not be read, resources are drawn with no mark, a time is before the history starts, a change has no time of its own, and the graph goes on beyond its steps.
    const everything: Read = {
      params: { depth: '12' },
      then: neighbourhood(PAIR, JOINED, BEFORE_START, ['depth']),
      now: neighbourhood([PAIR[0] ?? node('widgets', 'w1', 0), node('sprockets', 's2', 1)], JOINED, UNOBSERVED),
      changes: AFTER_A_GAP,
    };
    const all = await compared(everything);
    expect(idsOf(all)).toEqual(['ignored']);

    // Without the link's words: what is drawn with no mark, because what it is was not observed, is unknown and not absent.
    expect(idsOf(await compared({ ...everything, params: {} }))).toEqual(['compare-unknown']);
    // Without that: a time nothing is known of.
    expect(idsOf(await compared({ ...everything, params: {}, now: neighbourhood(PAIR, JOINED) }))).toEqual(['compare-before-start']);
    // Without that: a change that has no time of its own.
    expect(idsOf(await compared({ ...everything, params: {}, then: neighbourhood(PAIR, JOINED, {}, ['depth']), now: neighbourhood(PAIR, JOINED) }))).toEqual(['compare-undated']);
    // Without that: the graph goes on beyond the steps that were asked for.
    expect(idsOf(await compared({ ...everything, params: {}, then: neighbourhood(PAIR, JOINED, {}, ['depth']), now: neighbourhood(PAIR, JOINED), changes: changePage() }))).toEqual(['more-steps']);
  });

  it('say every warning, whatever information is said beside them, and the warnings first', async () => {
    const made = await compared({ params: { depth: '12' }, then: neighbourhood(PAIR, JOINED, {}, ['nodes', 'depth']), now: neighbourhood([PAIR[0] ?? node('widgets', 'w1', 0), node('sprockets', 's2', 1)], JOINED, UNOBSERVED) });
    made.host.calls.coverage.at(-1)?.reject(new Error('boom'));
    await settle();

    expect(idsOf(made)).toEqual(['truncated', 'compare-coverage-failed', 'ignored']);
    expect(toneOf(made)).toEqual(['warning', 'warning', 'info']);
    // At most one is information, whatever the number of warnings.
    expect(toneOf(made).filter((tone) => tone === 'info')).toHaveLength(1);
  });

  it('say a gap in the window as a warning that holds the sentence about changes with no time of their own, and not as information a second time', async () => {
    const made = await compared({ changes: AFTER_A_GAP });
    made.host.calls.coverage.at(-1)?.resolve(coverageResult([{ population: { environment: 'env', type: 'widgets', scope: 'region=checkout' }, firstObserved: '1', observedSince: '', gaps: [{ from: '1699993000000000', to: '1699994000000000' }] }]));
    await settle();

    expect(idsOf(made)).toEqual(['compare-gaps']);
    expect(compareBannersOf(made.model.getSnapshot(), say)[0]?.message).toMatch(/was not observed\. What changed in it is unknown, not absent\. A change that was found after a gap has no time of its own/u);
  });
});
