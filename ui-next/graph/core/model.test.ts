import { describe, expect, it, vi } from 'vitest';
import { address, changes, COMPLETE, connection, coverageResult, edge, info, match, matches, neighbourhood, node, off, PLUGIN, recording, scanned, version, versions, world } from '../testing';
import { addressKeyOf } from '../route';
import { resourceKeyOf } from '@omniviewdev/runtime/ui/v1';
import { CHANGES_PAGES, FIND_MOST, FIND_PAGE, FIND_REST_MS, FOLLOW_MS, MAX_NODES, TICK_MS } from './model';

// Every transition of the Graph page's model, over a host whose each answer the test gives: the reads it starts and with what, what it draws while they run and after, and what a person's choice does to the route and to the memory of the tab.

// The answers reach the model through promise chains: a few turns of the microtask queue deliver them, with no clock involved.
const settle = async (): Promise<void> => {
  for (let turn = 0; turn < 24; turn += 1) {
    await Promise.resolve();
  }
};

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = address('widgets', 'w1', CHECKOUT);
const READ = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1), node('sprockets', 's2', 1, 'removed')], [edge(0, 1), edge(0, 2)]);
const NOT_FOUND = { type: 'omniview:resource/not-found', title: 'Not found', status: 404, detail: 'The host has no history of this resource.' };

type World = ReturnType<typeof world>;

/** A page that is attached and has been answered what the connection records, so that its first neighbourhood read is in flight. */
async function opened(options: Parameters<typeof world>[0] = {}, answer = info()): Promise<World & { readonly detach: () => void }> {
  const made = world(options);
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(answer);
  await settle();
  return { ...made, detach };
}

/** The same, and the neighbourhood answered. */
async function drawn(options: Parameters<typeof world>[0] = {}): Promise<World & { readonly detach: () => void }> {
  const made = await opened(options);
  made.host.calls.neighbourhood[0]?.resolve(READ);
  await settle();
  return made;
}

describe('the access to a connection’s history', () => {
  it('is asked before anything else, and nothing of a graph is drawn until it is answered', () => {
    const made = world();
    made.attach();

    expect(made.host.calls.info.map((call) => call.request)).toEqual([{ pluginID: PLUGIN, route: { connection: 'north' } }]);
    expect(made.host.calls.neighbourhood).toHaveLength(0);
    expect(made.model.getSnapshot().access).toEqual({ kind: 'loading' });
    expect(made.model.getSnapshot().graph).toEqual({ kind: 'idle' });
  });

  it('reads the neighbourhood when it is on, a step count in each direction from the setting, as of now, bounded', async () => {
    const made = await opened();

    expect(made.model.getSnapshot().access.kind).toBe('ready');
    expect(made.model.getSnapshot().depth).toBe(2);
    expect(made.host.calls.neighbourhood.map((call) => call.request)).toEqual([
      { target: { pluginID: PLUGIN, route: { connection: 'north' }, reference: { address: CENTRE } }, at: '', up: 2, down: 2, relationships: [], maxNodes: MAX_NODES },
    ]);
    expect(made.model.getSnapshot().graph.kind).toBe('loading');
  });

  it('is off, not an empty graph, when recording is off for the connection, and reads nothing of it', async () => {
    const made = await opened({}, off());

    expect(made.model.getSnapshot().access).toEqual({ kind: 'off' });
    expect(made.host.calls.neighbourhood).toHaveLength(0);
    expect(made.host.calls.changes).toHaveLength(0);
    expect(made.host.calls.coverage).toHaveLength(0);
  });

  it('is unavailable when the history cannot be opened, and when this build has none', async () => {
    const file = await opened({}, { ...off(), reason: 'file' });
    expect(file.model.getSnapshot().access).toEqual({ kind: 'unavailable', reason: 'file' });

    // graph-history: remove at publication
    const absent = await opened({}, { ...off(), reason: 'notInBuild' });
    expect(absent.model.getSnapshot().access).toEqual({ kind: 'unavailable', reason: 'notInBuild' });
  });

  it('is not connected when the connection is not, and starting while the host has not named its environment', async () => {
    const away = await opened({}, info({ recording: recording({ connected: false }) }));
    expect(away.model.getSnapshot().access.kind).toBe('not-connected');
    expect(away.host.calls.neighbourhood).toHaveLength(0);

    const starting = await opened({}, info({ recording: recording({ environment: false }) }));
    expect(starting.model.getSnapshot().access.kind).toBe('starting');
    expect(starting.host.calls.neighbourhood).toHaveLength(0);
  });

  it('asks again every few seconds while the history is starting, and reads the graph when it has started', async () => {
    const made = await opened({}, info({ recording: recording({ environment: false }) }));
    made.timers.tick(1);

    expect(made.host.calls.info).toHaveLength(2);
    made.host.calls.info[1]?.resolve(info());
    await settle();

    expect(made.model.getSnapshot().access.kind).toBe('ready');
    expect(made.host.calls.neighbourhood).toHaveLength(1);
    // Once started, the ticks do not ask again.
    made.timers.tick(1);
    expect(made.host.calls.info).toHaveLength(2);
  });

  it('is unrecordable, not starting, when every kind the host planned is one it will not record: waiting would be a dead end', async () => {
    const refused = recording({
      environment: false,
      types: [
        { type: 'widgets', state: 'unsupportedScope', partial: false },
        { type: 'sprockets', state: 'noEnvironment', partial: false },
        { type: 'gadgets', state: 'overLimit', partial: false },
      ],
    });
    const made = await opened({}, info({ recording: refused }));
    expect(made.model.getSnapshot().access).toEqual({ kind: 'unrecordable', recording: refused });
    expect(made.host.calls.neighbourhood).toHaveLength(0);

    // A kind that may still start keeps the page waiting, and so does a host that has planned none.
    const waiting = await opened({}, info({ recording: recording({ environment: false, types: [{ type: 'widgets', state: 'unsupportedScope', partial: false }, { type: 'sprockets', state: 'starting', partial: false }] }) }));
    expect(waiting.model.getSnapshot().access.kind).toBe('starting');
    const none = await opened({}, info({ recording: recording({ environment: false, types: [] }) }));
    expect(none.model.getSnapshot().access.kind).toBe('starting');
  });

  it('asks again while no kind can be recorded, and reads the graph when one can, and reads the names of the kinds it lists', async () => {
    const made = await opened({}, info({ recording: recording({ environment: false, types: [{ type: 'widgets', state: 'unsupportedScope', partial: false }] }) }));
    expect(made.host.calls.info).toHaveLength(1);
    expect(made.kinds.calls).toHaveLength(1);
    made.timers.tick(1);
    expect(made.host.calls.info).toHaveLength(2);
    made.host.calls.info[1]?.resolve(info());
    await settle();

    expect(made.model.getSnapshot().access.kind).toBe('ready');
    expect(made.host.calls.neighbourhood).toHaveLength(1);
  });

  it('is failed, in the host’s words, when the read fails, and asks again only when told to', async () => {
    const made = world();
    made.attach();
    made.host.calls.info[0]?.reject({ type: 'omniview:internal', title: 'Resource history is busy', status: 503, detail: 'Too many reads are running.' });
    await settle();

    expect(made.model.getSnapshot().access).toMatchObject({ kind: 'failed', problem: { title: 'Resource history is busy', detail: 'Too many reads are running.' } });
    made.timers.tick(20);
    expect(made.host.calls.info).toHaveLength(1);

    made.model.retry('access');
    expect(made.host.calls.info).toHaveLength(2);
    expect(made.model.getSnapshot().access.kind).toBe('loading');
  });

  it('is asked again when the connection connects or recording is turned on, and keeps the last answer drawn until the new one comes', async () => {
    const made = await opened();
    made.recorded.set({ phase: 'ready', recorded: [] });

    expect(made.host.calls.info).toHaveLength(2);
    expect(made.model.getSnapshot().access.kind).toBe('ready');
  });
});

describe('which connection the page is about', () => {
  it('is the one named by the route, and the route is not written for it', async () => {
    const made = await opened();

    expect(made.model.getSnapshot().request.connection).toBe('north');
    expect(made.routes).toEqual([]);
  });

  it('is the only one that records and is connected, when the route names none, and the route is told', () => {
    const made = world({ params: {} });
    made.attach();

    expect(made.routes).toEqual([{ params: { plugin: PLUGIN, connection: 'north' }, how: 'replace' }]);
    expect(made.host.calls.info).toHaveLength(1);
  });

  it('is to be chosen when several record and are connected', () => {
    const made = world({ params: {}, connections: [connection('north'), connection('south')], recorded: [{ plugin: PLUGIN, connection: 'north' }, { plugin: PLUGIN, connection: 'south' }] });
    made.attach();

    expect(made.model.getSnapshot().access).toEqual({ kind: 'choose' });
    expect(made.host.calls.info).toHaveLength(0);

    made.model.chooseConnection(PLUGIN, 'south');
    expect(made.routes.at(-1)).toEqual({ params: { plugin: PLUGIN, connection: 'south' }, how: 'push' });
    expect(made.host.calls.info.map((call) => call.request.route)).toEqual([{ connection: 'south' }]);
  });

  it('says why none can be offered: nothing records, or what does is not connected, or the connections could not be listed', () => {
    const nothing = world({ params: {}, recorded: [] });
    nothing.attach();
    expect(nothing.model.getSnapshot().access).toEqual({ kind: 'none', why: 'nothing-recorded' });

    const away = world({ params: {}, connections: [connection('north', 'disconnected')] });
    away.attach();
    expect(away.model.getSnapshot().access).toEqual({ kind: 'none', why: 'none-connected' });

    const unreadable = world({ params: {} });
    unreadable.connections.set({ failed: true, connections: [] });
    unreadable.attach();
    expect(unreadable.model.getSnapshot().access).toEqual({ kind: 'none', why: 'unreadable' });
  });

  it('is waited for while the window has not listed its connections, and then adopted when it has', () => {
    const made = world({ params: {} });
    made.connections.set({ loaded: false, connections: [] });
    made.attach();
    expect(made.model.getSnapshot().access).toEqual({ kind: 'loading' });

    made.connections.set({ loaded: true, connections: [connection('north')] });
    expect(made.model.getSnapshot().request.connection).toBe('north');
    expect(made.host.calls.info).toHaveLength(1);
  });

  it('forgets what was read for a connection when another is chosen, and ends the reads that were in flight for it', async () => {
    const made = await drawn({ connections: [connection('north'), connection('south')], recorded: [{ plugin: PLUGIN, connection: 'north' }, { plugin: PLUGIN, connection: 'south' }] });
    made.model.select({ kind: 'node', id: resourceKeyOf(CENTRE) });
    made.model.chooseConnection(PLUGIN, 'south');

    expect(made.model.getSnapshot().graph).toEqual({ kind: 'idle' });
    expect(made.model.getSnapshot().selection).toBeUndefined();
    expect(made.model.getSnapshot().request.resource).toBeUndefined();
    expect(made.host.calls.coverage.every((call) => call.cancelled())).toBe(true);
    expect(made.host.calls.changes.every((call) => call.cancelled())).toBe(true);
  });
});

describe('the route', () => {
  it('is adopted when it changes some other way, and what the model wrote is not read back as a change', async () => {
    const made = await drawn();
    const other = address('widgets', 'w2', CHECKOUT);
    made.model.setRoute({ plugin: PLUGIN, connection: 'north', resource: addressKeyOf(other) });

    expect(made.host.calls.neighbourhood).toHaveLength(2);
    expect(made.host.calls.neighbourhood[0]?.cancelled()).toBe(false);
    expect(made.host.calls.neighbourhood[1]?.request.target.reference?.address).toEqual(other);
    expect(made.routes).toEqual([]);

    // The same route again is nothing.
    made.model.setRoute({ plugin: PLUGIN, connection: 'north', resource: addressKeyOf(other) });
    expect(made.host.calls.neighbourhood).toHaveLength(2);
  });

  it('reports a parameter it could not read, and keeps what it could', () => {
    const made = world({ params: { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE), at: 'yesterday', depth: '12' } });

    expect(made.model.getSnapshot().ignored).toEqual(['at', 'depth']);
    expect(made.model.getSnapshot().request).toMatchObject({ connection: 'north', at: undefined, depth: undefined });
  });

  it('carries the depth the route names over the setting, and the instant', async () => {
    const at = '1764931338000000';
    const made = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE), at, depth: '4' } });

    expect(made.host.calls.neighbourhood[0]?.request).toMatchObject({ at, up: 4, down: 4 });
    expect(made.model.getSnapshot().depth).toBe(4);
  });

  it('is written when the person centres on another resource (a new entry in history), moves the time, or changes the steps (the entry stays)', async () => {
    const made = await drawn();
    const other = address('widgets', 'w2', CHECKOUT);
    made.model.centreOn(other);
    made.model.setInstant('1764931338000000');
    made.model.setDepth(3);
    made.model.setInstant('live');

    expect(made.routes.map((route) => [route.how, route.params.at ?? null, route.params.depth ?? null, route.params.resource === addressKeyOf(other)])).toEqual([
      ['push', null, null, true],
      ['replace', '1764931338000000', null, true],
      ['replace', '1764931338000000', '3', true],
      ['replace', null, '3', true],
    ]);
  });

  it('keeps the steps from 1 to 5', async () => {
    const made = await drawn();
    made.model.setDepth(9);
    expect(made.model.getSnapshot().depth).toBe(5);
    made.model.setDepth(0);
    expect(made.model.getSnapshot().depth).toBe(1);
  });
});

describe('the graph', () => {
  it('is drawn from what was read, with the time and how long it took', async () => {
    const made = await opened();
    made.advance(41);
    made.host.calls.neighbourhood[0]?.resolve(READ);
    await settle();

    const { graph, scene } = made.model.getSnapshot();
    expect(graph).toMatchObject({ kind: 'ready', refreshing: false, stale: undefined, data: { at: undefined, readMs: 41 } });
    expect(scene?.nodes).toHaveLength(3);
  });

  it('shows loading, not the last graph, when the time is moved, and never delivers the answer of the read it left', async () => {
    const made = await drawn();
    made.model.setInstant('1764931338000000');
    expect(made.model.getSnapshot().graph.kind).toBe('loading');

    expect(made.host.calls.neighbourhood[1]?.request.at).toBe('1764931338000000');
    const early = made.host.calls.neighbourhood[1];
    made.model.setInstant('1764931339000000');
    // The read that was left answers after all; the one that was asked for is what is drawn.
    early?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]));
    made.host.calls.neighbourhood[2]?.resolve(READ);
    await settle();

    expect(early?.cancelled()).toBe(true);
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);
    expect(made.model.getSnapshot().graph).toMatchObject({ data: { at: '1764931339000000' } });
  });

  it('is absent, not failed, when the host has no history of the resource, and failed with a way to ask again for anything else', async () => {
    const absent = await opened();
    absent.host.calls.neighbourhood[0]?.reject(NOT_FOUND);
    await settle();
    expect(absent.model.getSnapshot().graph).toMatchObject({ kind: 'absent', problem: { kind: 'not-found' } });

    const failed = await opened();
    failed.host.calls.neighbourhood[0]?.reject(new Error('boom'));
    await settle();
    expect(failed.model.getSnapshot().graph).toMatchObject({ kind: 'failed', problem: { kind: 'other' } });
    // Nothing asks again by itself, however long the page stays.
    failed.timers.tick(20);
    expect(failed.host.calls.neighbourhood).toHaveLength(1);

    failed.model.retry('graph');
    expect(failed.host.calls.neighbourhood).toHaveLength(2);
    expect(failed.model.getSnapshot().graph.kind).toBe('loading');
  });

  it('is nothing to read while no resource is chosen', async () => {
    const made = await opened({ params: { plugin: PLUGIN, connection: 'north' } });

    expect(made.host.calls.neighbourhood).toHaveLength(0);
    expect(made.host.calls.changes).toHaveLength(0);
    expect(made.model.getSnapshot().graph).toEqual({ kind: 'idle' });
  });
});

describe('following live', () => {
  it('reads the graph again no sooner than every 30 seconds, drawing the last one until the new one comes', async () => {
    expect(FOLLOW_MS / TICK_MS).toBe(6);
    const made = await drawn();
    made.timers.tick(5);
    expect(made.host.calls.neighbourhood).toHaveLength(1);

    made.timers.tick(1);
    expect(made.host.calls.neighbourhood).toHaveLength(2);
    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', refreshing: true });
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);

    made.host.calls.neighbourhood[1]?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]));
    await settle();
    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', refreshing: false });
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(1);
  });

  it('keeps what was drawn and says the last read failed, when a read again fails', async () => {
    const made = await drawn();
    made.timers.tick(6);
    made.host.calls.neighbourhood[1]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', refreshing: false, stale: { kind: 'other' } });
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);
  });

  it('does not read again while a read is in flight, nor for a time in the past', async () => {
    const live = await drawn();
    live.timers.tick(6);
    live.timers.tick(6);
    expect(live.host.calls.neighbourhood).toHaveLength(2);

    const past = await drawn({ params: { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE), at: '1764931338000000' } });
    past.timers.tick(12);
    expect(past.host.calls.neighbourhood).toHaveLength(1);
    expect(past.model.getSnapshot().following).toBe(false);
    expect(live.model.getSnapshot().following).toBe(true);
  });

  it('runs no timer, and no read, once the page is hidden', async () => {
    const made = await opened();
    made.detach();

    expect(made.timers.live()).toBe(0);
    expect(made.host.calls.neighbourhood[0]?.cancelled()).toBe(true);
  });

  it('reads again when the page is shown again, drawing the last answer until the new one comes', async () => {
    const made = await drawn();
    made.detach();
    made.attach();

    expect(made.host.calls.neighbourhood).toHaveLength(2);
    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', refreshing: true });
  });
});

describe('the axis', () => {
  it('reads the changes of the last week around the resource, and the coverage of the populations it draws', async () => {
    const made = await drawn();

    expect(made.host.calls.changes).toHaveLength(1);
    expect(made.host.calls.changes[0]?.request).toMatchObject({ up: 2, down: 2, limit: 1000, cursor: '' });
    expect(made.model.getSnapshot().axis.changes).toBe('loading');
    expect(made.host.calls.coverage.at(-1)?.request.units).toEqual([{ type: 'widgets', scope: [{ dimension: 'region', value: 'checkout' }] }, { type: 'sprockets', scope: [] }]);
  });

  it('draws bars from the changes, in buckets of the rule, and the bands from the coverage', async () => {
    const made = await drawn();
    const range = made.model.getSnapshot().axis.range;
    const inside = BigInt(range.to) - 3_600_000_000n;
    made.host.calls.changes[0]?.resolve(changes([String(inside), String(inside + 1n)]));
    made.host.calls.coverage.at(-1)?.resolve(coverageResult([{ population: { environment: 'env', type: 'widgets', scope: 'region=checkout' }, observedSince: '', gaps: [] }]));
    await settle();

    const { axis } = made.model.getSnapshot();
    expect(axis.bucketMinutes).toBe(60);
    expect(axis.changes).toBe('ready');
    expect(axis.density?.reduce((sum, bar) => sum + bar.count, 0)).toBe(2);
    expect(axis.coverage).toBe('ready');
    expect(axis.bands?.some((band) => band.kind === 'observed')).toBe(true);
    expect(axis.changeTimes).toHaveLength(2);
  });

  it('reads the next pages of changes up to a bound, and says it left some out', async () => {
    const made = await drawn();
    for (let page = 0; page < CHANGES_PAGES; page += 1) {
      made.host.calls.changes[page]?.resolve(changes([String(1_000 + page)], `cursor-${String(page)}`));
      await settle();
    }

    expect(made.host.calls.changes.map((call) => call.request.cursor)).toEqual(['', 'cursor-0', 'cursor-1', 'cursor-2']);
    expect(made.model.getSnapshot().axis).toMatchObject({ changes: 'ready', changesCut: true });
  });

  it('never draws a failed read as no changes or as observed time, and asks again when told to', async () => {
    const made = await drawn();
    made.host.calls.changes[0]?.reject(new Error('boom'));
    made.host.calls.coverage.at(-1)?.reject(new Error('boom'));
    await settle();

    const { axis } = made.model.getSnapshot();
    expect(axis).toMatchObject({ changes: 'failed', coverage: 'failed', density: undefined, bands: undefined });
    made.model.retry('changes');
    made.model.retry('coverage');
    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.model.getSnapshot().axis).toMatchObject({ changes: 'loading', coverage: 'loading' });
  });

  it('says there are too many gaps to draw when the coverage was cut, and draws no bands', async () => {
    const made = await drawn();
    made.host.calls.coverage.at(-1)?.resolve(coverageResult([{ population: { environment: 'env', type: 'widgets', scope: '' }, observedSince: '', gaps: [] }], true));
    await settle();

    expect(made.model.getSnapshot().axis).toMatchObject({ coverage: 'too-many-gaps', bands: undefined });
  });

  it('reads another range when the preset changes, and keeps the preset in the tab’s memory', async () => {
    const made = await drawn();
    const before = made.host.calls.changes[0]?.request;
    made.model.setPreset('24h');

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request.from).not.toBe(before?.from);
    expect(made.model.getSnapshot().ui.preset).toBe('24h');
    expect(made.memory.writes.at(-1)).toMatchObject({ preset: '24h' });
  });

  it('reads the coverage of the resource’s own population when the graph could not be read, so that the axis can move the time', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.reject(NOT_FOUND);
    await settle();

    expect(made.host.calls.coverage.at(-1)?.request.units).toEqual([{ type: 'widgets', scope: [{ dimension: 'region', value: 'checkout' }] }]);
    expect(made.host.calls.changes).toHaveLength(1);
  });
});

describe('the selection and the inspector', () => {
  it('names the resource drawn, reads its versions at the instant, and dismisses a selection that is no longer drawn', async () => {
    const made = await drawn();
    made.model.select({ kind: 'node', id: resourceKeyOf(address('sprockets', 's1')) });

    expect(made.model.getSnapshot().inspector?.kind).toBe('node');
    expect(made.host.calls.history).toHaveLength(1);
    expect(made.host.calls.history[0]?.request).toMatchObject({ limit: 1 });
    expect(made.host.calls.history[0]?.request.to).toBeUndefined();
    expect(made.model.getSnapshot().details).toEqual({ kind: 'loading' });

    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();
    expect(made.model.getSnapshot().details).toMatchObject({ kind: 'ready' });

    // Another read has no such resource: the selection is dropped, and so is what was read for it.
    made.model.setInstant('1764931338000000');
    made.host.calls.neighbourhood[1]?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]));
    await settle();
    expect(made.model.getSnapshot().selection).toBeUndefined();
    expect(made.model.getSnapshot().details).toBeUndefined();
  });

  it('reads the newest version too for a resource that is gone, for when it was removed, and the version at the instant for a past time', async () => {
    const made = await drawn({ params: { plugin: PLUGIN, connection: 'north', resource: addressKeyOf(CENTRE), at: '1764931338000000' } });
    made.host.calls.neighbourhood[0]?.resolve(READ);
    await settle();
    made.model.select({ kind: 'node', id: resourceKeyOf(address('sprockets', 's2')) });

    expect(made.host.calls.history.map((call) => call.request.to ?? null)).toEqual(['1764931338000001', null]);
  });

  it('says what could not be read about a resource, and asks again when told to', async () => {
    const made = await drawn();
    made.model.select({ kind: 'node', id: resourceKeyOf(CENTRE) });
    made.host.calls.history[0]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().details).toEqual({ kind: 'failed' });
    made.model.retry('details');
    expect(made.host.calls.history).toHaveLength(2);
  });

  it('is kept in the tab’s memory, and restored with it when the page comes back', async () => {
    const first = await drawn();
    first.model.select({ kind: 'node', id: resourceKeyOf(CENTRE) });
    first.model.toggleKind('sprockets');
    first.model.setView('list');
    first.model.setZone('utc');
    first.model.setAxisHidden(true);
    first.model.setShowRemoved(false);
    first.model.toggleRelationship('uses');

    const again = world({ memory: first.memory.read() });
    expect(again.model.getSnapshot().ui).toMatchObject({ view: 'list', zone: 'utc', axisHidden: true, showRemoved: false, hiddenKinds: ['sprockets'], hiddenRelationships: ['uses'] });
    expect(again.model.getSnapshot().selection).toBeUndefined();
  });

  it('starts from the defaults when the memory is not what the model wrote', () => {
    const made = world({ memory: { view: 3, hiddenKinds: 'x', preset: 'forever', selection: { kind: 'planet' } } });

    expect(made.model.getSnapshot().ui).toEqual({ view: 'graph', hiddenKinds: [], hiddenRelationships: [], showRemoved: true, axisHidden: false, zone: 'local', preset: '7d', finderType: undefined });
  });

  it('draws the graph without a kind that is turned off, without reading again', async () => {
    const made = await drawn();
    made.model.toggleKind('sprockets');

    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(1);
    expect(made.host.calls.neighbourhood).toHaveLength(1);
    made.model.toggleKind('sprockets');
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);
  });
});

describe('the finder', () => {
  const TARGET = { pluginID: PLUGIN, route: { connection: 'north' } };
  const AT = '1699996400000000';

  /** The page with a kind chosen: the first page of its find is in flight. */
  async function finding(options: Parameters<typeof world>[0] = {}) {
    const made = await opened(options);
    made.model.setFinderType('widgets');
    return made;
  }

  it('offers the kinds the history records, named as the plugin names them, and none that it cannot', async () => {
    const made = await opened();
    made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget'], ['sprockets', 'Sprocket']]));
    await settle();

    expect(made.model.getSnapshot().finder.types).toEqual([
      { id: 'sprockets', label: 'Sprocket', partial: true },
      { id: 'widgets', label: 'Widget', partial: false },
    ]);
  });

  it('asks the history for the resources of a chosen kind, now, and for the start of the name typed after the typing has rested', async () => {
    const made = await finding();
    expect(made.host.calls.find.map((call) => call.request)).toEqual([{ target: TARGET, type: 'widgets', prefix: '', at: '', limit: FIND_PAGE, cursor: '' }]);
    made.model.setFinderText('che');
    made.model.setFinderText('chec');
    expect(made.host.calls.find).toHaveLength(1);
    expect(made.model.getSnapshot().finder.text).toBe('chec');

    made.timers.rest();
    expect(made.host.calls.find.map((call) => call.request.prefix)).toEqual(['', 'chec']);
    expect(FIND_REST_MS).toBe(250);

    made.host.calls.find[1]?.resolve(matches([match('widgets', 'w1', CHECKOUT)]));
    await settle();
    expect(made.model.getSnapshot().finder.results).toEqual({ kind: 'ready', found: [{ address: CENTRE, addressKey: addressKeyOf(CENTRE), state: 'live' }], more: { kind: 'end' }, coverage: COMPLETE, scanCut: false });
  });

  it('reads as of the time the page shows, again when the time moves, and now when the page follows live', async () => {
    const made = await finding({ params: { plugin: PLUGIN, connection: 'north', at: AT } });
    expect(made.host.calls.find.map((call) => call.request.at)).toEqual([AT]);

    made.model.setInstant('live');
    expect(made.host.calls.find.map((call) => call.request.at)).toEqual([AT, '']);
    made.model.setInstant('1699990000000000');
    expect(made.host.calls.find.map((call) => call.request.at)).toEqual([AT, '', '1699990000000000']);
  });

  it('lists a page, and adds the next to it when the person asks, with the cursor the history gave and one page at a time', async () => {
    const made = await finding();
    made.host.calls.find[0]?.resolve(matches([match('widgets', 'a'), match('widgets', 'b')], 'c1'));
    await settle();
    expect(made.model.getSnapshot().finder.results).toMatchObject({ kind: 'ready', found: [{ address: { id: 'a' } }, { address: { id: 'b' } }], more: { kind: 'available' } });

    made.model.findMore();
    made.model.findMore();
    expect(made.host.calls.find).toHaveLength(2);
    expect(made.host.calls.find[1]?.request).toEqual({ target: TARGET, type: 'widgets', prefix: '', at: '', limit: FIND_PAGE, cursor: 'c1' });
    expect(made.model.getSnapshot().finder.results).toMatchObject({ kind: 'ready', found: [{ address: { id: 'a' } }, { address: { id: 'b' } }], more: { kind: 'reading' } });

    made.host.calls.find[1]?.resolve(matches([match('widgets', 'c')]));
    await settle();
    expect(made.model.getSnapshot().finder.results).toMatchObject({ kind: 'ready', found: [{ address: { id: 'a' } }, { address: { id: 'b' } }, { address: { id: 'c' } }], more: { kind: 'end' } });
  });

  it('does not take an empty page that the history’s bound on its work ended for the end of the list', async () => {
    const made = await finding();
    made.host.calls.find[0]?.resolve(matches([], 'c1', {}, ['scan']));
    await settle();

    expect(made.model.getSnapshot().finder.results).toMatchObject({ kind: 'ready', found: [], more: { kind: 'available' }, scanCut: true });
  });

  it('keeps the list when the next page fails, says so, and asks for the same page again on retry', async () => {
    const made = await finding();
    made.host.calls.find[0]?.resolve(matches([match('widgets', 'a')], 'c1'));
    await settle();
    made.model.findMore();
    made.host.calls.find[1]?.reject(new Error('boom'));
    await settle();
    expect(made.model.getSnapshot().finder.results).toMatchObject({ kind: 'ready', found: [{ address: { id: 'a' } }], more: { kind: 'failed' } });

    made.model.retry('finder');
    expect(made.host.calls.find).toHaveLength(3);
    expect(made.host.calls.find[2]?.request.cursor).toBe('c1');
  });

  it('starts the list again for another name, and drops the page that was being read for the first', async () => {
    const made = await finding();
    made.host.calls.find[0]?.resolve(matches([match('widgets', 'a')], 'c1'));
    await settle();
    made.model.findMore();
    made.model.setFinderText('b');
    made.timers.rest();
    expect(made.host.calls.find.map((call) => [call.request.prefix, call.request.cursor])).toEqual([['', ''], ['', 'c1'], ['b', '']]);
    expect(made.model.getSnapshot().finder.results.kind).toBe('loading');

    made.host.calls.find[1]?.resolve(matches([match('widgets', 'c')]));
    await settle();
    expect(made.model.getSnapshot().finder.results.kind).toBe('loading');
    made.host.calls.find[2]?.resolve(matches([match('widgets', 'b1')]));
    await settle();
    expect(made.model.getSnapshot().finder.results).toMatchObject({ kind: 'ready', found: [{ address: { id: 'b1' } }] });
  });

  it('offers no more pages once the list holds as many matches as it lists at most', async () => {
    const made = await finding();
    const pages = FIND_MOST / FIND_PAGE;
    for (let page = 0; page < pages; page += 1) {
      made.host.calls.find[page]?.resolve(matches(Array.from({ length: FIND_PAGE }, (_, index) => match('widgets', `w-${String(page * FIND_PAGE + index)}`)), `c${String(page)}`));
      await settle();
      if (page < pages - 1) {
        made.model.findMore();
      }
    }

    const { results } = made.model.getSnapshot().finder;
    expect(results).toMatchObject({ kind: 'ready', more: { kind: 'limit' } });
    expect(results.kind === 'ready' ? results.found.length : 0).toBe(FIND_MOST);
    made.model.findMore();
    expect(made.host.calls.find).toHaveLength(pages);
  });

  it('keeps how each match stands now, and what the history said of how far to trust the list', async () => {
    const made = await finding({ params: { plugin: PLUGIN, connection: 'north', at: AT } });
    made.host.calls.find[0]?.resolve(matches([match('widgets', 'a', [], 'removed'), match('widgets', 'b', [], 'historical'), match('widgets', 'c')], '', { partial: true, unobserved: [], unobservedTotal: 1 }));
    await settle();

    expect(made.model.getSnapshot().finder.results).toMatchObject({ kind: 'ready', found: [{ state: 'removed' }, { state: 'historical' }, { state: 'live' }], coverage: { partial: true } });
  });

  it('drops the answer of a search that was left, and says a search failed in the page', async () => {
    const made = await opened();
    made.model.setFinderType('widgets');
    made.model.setFinderType('sprockets');
    made.host.calls.find[0]?.resolve(matches([match('widgets', 'w1', CHECKOUT)]));
    await settle();
    expect(made.model.getSnapshot().finder.results.kind).toBe('loading');

    made.host.calls.find[1]?.reject(new Error('boom'));
    await settle();
    expect(made.model.getSnapshot().finder.results.kind).toBe('failed');
  });

  it('does not offer a kind the history does not record, even when the tab remembers it', async () => {
    const made = await opened({ memory: { finderType: 'gadgets' } });

    expect(made.model.getSnapshot().finder.type).toBeUndefined();
    expect(made.host.calls.find).toHaveLength(0);
  });
});

describe('turning history on from the page', () => {
  it('writes the setting for the connection, and reads what the connection records again', async () => {
    const made = await opened({ recorded: [] }, off());
    expect(made.model.getSnapshot().access.kind).toBe('off');

    const done = made.model.turnOn();
    expect(made.model.getSnapshot().turningOn).toEqual({ busy: true, failed: false });
    await done;

    expect(made.recorded.written).toEqual([{ plugin: PLUGIN, connection: 'north', on: true }]);
    expect(made.model.getSnapshot().turningOn).toEqual({ busy: false, failed: false });
    expect(made.host.calls.info.length).toBeGreaterThan(1);
    expect(made.host.calls.info.at(-1)?.cancelled()).toBe(false);
  });

  it('says it did not work when the setting could not be written, and is not busy any more', async () => {
    const made = await opened({ recorded: [] }, off());
    made.recorded.source.record = vi.fn().mockRejectedValue(new Error('the setting could not be written'));
    await made.model.turnOn();

    expect(made.model.getSnapshot().turningOn).toEqual({ busy: false, failed: true });
  });

  it('is one write at a time', async () => {
    const made = await opened({ recorded: [] }, off());
    const one = made.model.turnOn();
    const two = made.model.turnOn();
    await Promise.all([one, two]);

    expect(made.recorded.written).toHaveLength(1);
  });
});

describe('the range of the axis', () => {
  const nowMicros = 1_700_000_000_000n * 1000n;

  it('shows a history ten minutes old from its start, with a lead-in, whichever preset the person chose, and offers only the preset that says so', async () => {
    const start = nowMicros - 10n * 60_000_000n;
    const made = await opened({}, info({ historyStart: String(start) }));
    const snapshot = made.model.getSnapshot();

    expect(snapshot.axis.range).toEqual({ from: String(start - 60_000_000n), to: String(nowMicros) });
    expect(snapshot.axis.bucketMinutes).toBe(1);
    expect(snapshot.axis.presets).toEqual(['all']);
    expect(snapshot.axis.preset).toBe('all');
    // What the person chose is kept for when the history is older.
    expect(snapshot.ui.preset).toBe('7d');
  });

  it('keeps the whole week and every preset for a history that is older than a week', async () => {
    const made = await opened({}, info());
    const { axis } = made.model.getSnapshot();

    expect(axis.range.from).toBe(String(nowMicros - 7n * 86_400_000_000n));
    expect(axis.presets).toEqual(['24h', '7d', 'all']);
    expect(axis.preset).toBe('7d');
  });
});

describe('the gaps in what the history observed, in what is read', () => {
  it('keeps when a version began as the history says it: after a gap when it was found after one, and that the read named the bound on its work', async () => {
    const made = await drawn();
    made.model.select({ kind: 'node', id: resourceKeyOf(address('sprockets', 's1')) });
    made.host.calls.history[0]?.resolve(scanned(versions([version('2000', '', { fromGap: '1500' })])));
    await settle();

    expect(made.model.getSnapshot().details).toMatchObject({ kind: 'ready', scanCut: true, recorded: { began: { at: '2000', after: '1500' } } });
  });

  it('says when the read of the changes named the bound on its work, so that the bars may place a change later than it happened', async () => {
    const made = await drawn();
    made.host.calls.changes[0]?.resolve(changes(['1699999000000000']));
    await settle();
    expect(made.model.getSnapshot().axis).toMatchObject({ changes: 'ready', changesScanCut: false });

    const cut = await drawn();
    cut.host.calls.changes[0]?.resolve(scanned(changes(['1699999000000000'])));
    await settle();
    expect(cut.model.getSnapshot().axis).toMatchObject({ changes: 'ready', changesScanCut: true });
  });
});
