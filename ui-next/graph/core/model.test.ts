import { graphLenses } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it, vi } from 'vitest';
import {
  actionRun,
  address,
  changePage,
  changes,
  COMPLETE,
  connection,
  coverageResult,
  edge,
  HOST_FACTS,
  info,
  keyOf,
  match,
  matches,
  neighbourhood,
  node,
  nodeChange,
  off,
  PLUGIN,
  recording,
  refuse,
  scanned,
  STATUS_SINCE,
  version,
  versions,
  world,
} from '../testing';
import { recordedState } from '../../shell/settings/model/testing';
import {
  CHANGES_PAGES,
  FIND_MOST,
  FIND_PAGE,
  FIND_REST_MS,
  FIND_ROUND_PAGES,
  HISTORY_PAGE,
  MAX_NODES,
} from './model';

// Every transition of the Graph page's model, over a host whose each answer the test gives: the reads it starts and with what, what it draws while they run and after, and what a person's choice does to the route and to the memory of the tab.

// The answers reach the model through promise chains: a few turns of the microtask queue deliver them, with no clock involved.
const settle = async (): Promise<void> => {
  for (let turn = 0; turn < 24; turn += 1) {
    await Promise.resolve();
  }
};

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = address('widgets', 'w1', CHECKOUT);
/** What the host's signal names when it is about the connection the page shows, and ten minutes in milliseconds: the page must read nothing by the clock in all of that time. */
const TEN_MINUTES = 10 * 60 * 1000;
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

type World = ReturnType<typeof world>;

function centreWith(incarnation: string, state: 'live' | 'removed' | 'historical') {
  const centre = node('widgets', 'w1', 0, state, CHECKOUT);
  return neighbourhood([
    { ...centre, resource: { ...centre.resource, reference: { address: CENTRE, incarnation } } },
  ]);
}

/** At each end of the window the hub refuses any incarnation other than the one that stood there. */
function answerAcrossRecreation(made: World): void {
  const replacement = '1699995000000000';
  for (const call of made.host.calls.history) {
    const then = call.request.to !== undefined && call.request.to <= replacement;
    const at = then
      ? version('1699980000000000', replacement, { incarnation: 'old', endReason: 'recreated' })
      : version(replacement, '', { incarnation: 'new' });
    const wanted = call.request.target.reference?.incarnation;
    if (wanted !== undefined && wanted !== at.incarnation) {
      call.reject(NOT_FOUND);
    } else {
      call.resolve(versions([at]));
    }
  }
}

/** A page that is attached and has been answered what the connection records, so that its first neighbourhood read is in flight. */
async function opened(
  options: Parameters<typeof world>[0] = {},
  answer = info(),
): Promise<World & { readonly detach: () => void }> {
  const made = world(options);
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(answer);
  await settle();
  return { ...made, detach };
}

/** The same, and the neighbourhood answered. */
async function drawn(
  options: Parameters<typeof world>[0] = {},
): Promise<World & { readonly detach: () => void }> {
  const made = await opened(options);
  made.host.calls.neighbourhood[0]?.resolve(READ);
  await settle();
  return made;
}

describe('the access to a connection’s history', () => {
  it('is asked before anything else, and nothing of a graph is drawn until it is answered', () => {
    const made = world();
    made.attach();

    expect(made.host.calls.info.map((call) => call.request)).toEqual([
      { pluginID: PLUGIN, route: { connection: 'north' } },
    ]);
    expect(made.host.calls.neighbourhood).toHaveLength(0);
    expect(made.model.getSnapshot().access).toEqual({ kind: 'loading' });
    expect(made.model.getSnapshot().graph).toEqual({ kind: 'idle' });
  });

  it('reads the neighbourhood when it is on, a step count in each direction from the setting, as of now, bounded', async () => {
    const made = await opened();

    expect(made.model.getSnapshot().access.kind).toBe('ready');
    expect(made.model.getSnapshot().depth).toBe(2);
    expect(made.host.calls.neighbourhood.map((call) => call.request)).toEqual([
      {
        target: {
          pluginID: PLUGIN,
          route: { connection: 'north' },
          reference: { address: CENTRE },
        },
        at: '',
        up: 2,
        down: 2,
        relationships: [],
        attributes: ['displayName'],
        maxNodes: MAX_NODES,
      },
    ]);
    expect(made.model.getSnapshot().graph.kind).toBe('loading');
  });

  it('redraws a lens change with the same facts without reading again, and restores rings when cleared', async () => {
    const made = await opened();
    const calls = made.host.calls.neighbourhood;
    calls[0]?.resolve(
      neighbourhood(
        [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', -1)],
        [edge(1, 0)],
      ),
    );
    await settle();
    const upstream = keyOf(address('sprockets', 's1'));
    const step = () =>
      made.model.getSnapshot().scene?.nodes.find(({ id }) => id === upstream)?.step;
    expect(step()).toBe(1);
    expect(made.model.getSnapshot().graphLensChoices).toContain(graphLenses.ownership);

    made.model.setProjection(undefined, false, 'flow');
    expect(step(), 'a flow can use type defaults without choosing a preset').toBe(-1);
    expect(calls, 'and asks once for the facts that it says itself').toHaveLength(2);
    made.model.setProjection(graphLenses.ownership, false);
    expect(step()).toBe(-1);
    expect(made.model.getSnapshot().scene?.spine).toEqual(['hierarchy']);
    made.model.setProjection(graphLenses.dependencies, false);
    expect(made.model.getSnapshot().scene?.direction).toBe('down');
    expect(calls, 'a lens that needs no other facts is drawn from what is held').toHaveLength(2);
    made.model.setProjection(undefined, false);
    expect(step()).toBe(1);
    expect(calls[2]?.request.attributes, 'rings ask only for what a resource is called').toEqual([
      'displayName',
    ]);
    expect(calls).toHaveLength(3);
  });

  it('replaces an in-flight read when the projected facts change, even at a fixed instant', async () => {
    const made = await opened({
      params: {
        plugin: PLUGIN,
        connection: 'north',
        resource: keyOf(CENTRE),
        at: '1699995000000000',
      },
    });
    const calls = made.host.calls.neighbourhood;
    made.model.setProjection(undefined, true);
    expect(calls[0]?.cancelled()).toBe(true);
    expect(calls[1]?.request.attributes).toEqual(['status', 'statusRole', 'displayName']);
    made.model.setProjection(
      { ...graphLenses.ownership, groupBy: [{ by: 'fact', name: 'region' }] },
      true,
    );
    expect(calls[1]?.cancelled()).toBe(true);
    expect(calls[2]?.request.attributes).toEqual([
      'status',
      'statusRole',
      'region',
      ...HOST_FACTS,
      STATUS_SINCE,
    ]);

    const projected = neighbourhood([
      { ...node('widgets', 'w1', 0, 'live', CHECKOUT), attributes: { region: 'east' } },
    ]);
    calls[2]?.resolve(projected);
    await settle();
    calls[1]?.resolve(READ);
    calls[0]?.resolve(READ);
    await settle();
    expect(made.model.getSnapshot().graph).toMatchObject({
      kind: 'ready',
      data: { read: projected },
    });

    made.model.setProjection(undefined, false);
    expect(calls).toHaveLength(4);
    expect(calls[3]?.request.attributes).toEqual(['displayName']);
  });

  it('is off, not an empty graph, when recording is off for the connection, and reads nothing of it', async () => {
    const made = await opened({}, off());

    expect(made.model.getSnapshot().access).toEqual({ kind: 'off', whole: false });
    expect(made.host.calls.neighbourhood).toHaveLength(0);
    expect(made.host.calls.changes).toHaveLength(0);
    expect(made.host.calls.coverage).toHaveLength(0);
  });

  it('is off for the whole history, and offers nothing to turn on for the connection, when the switch of the history is off', async () => {
    const made = await opened({ historyOn: false }, off());

    expect(made.model.getSnapshot().access).toEqual({ kind: 'off', whole: true });
    await made.model.turnOn();
    expect(made.recorded.written).toEqual([]);
    expect(made.model.getSnapshot().turningOn).toEqual({ busy: false, failed: false });
  });

  it('is unavailable when the history cannot be opened, and when this build has none', async () => {
    const file = await opened({}, { ...off(), reason: 'file' });
    expect(file.model.getSnapshot().access).toEqual({ kind: 'unavailable', reason: 'file' });

    const absent = await opened({}, { ...off(), reason: 'notInBuild' });
    expect(absent.model.getSnapshot().access).toEqual({
      kind: 'unavailable',
      reason: 'notInBuild',
    });
  });

  it('is not connected when the connection is not, and starting while the host has not named its environment', async () => {
    const away = await opened({}, info({ recording: recording({ connected: false }) }));
    expect(away.model.getSnapshot().access.kind).toBe('not-connected');
    expect(away.host.calls.neighbourhood).toHaveLength(0);

    const starting = await opened({}, info({ recording: recording({ environment: false }) }));
    expect(starting.model.getSnapshot().access.kind).toBe('starting');
    expect(starting.host.calls.neighbourhood).toHaveLength(0);
  });

  it('starts the connection it is not connected to through the window’s store, and asks the host what it records again when the start is over', async () => {
    // Held: a person disconnected it, so only their press starts it.
    const away = await opened(
      { connections: [{ ...connection('north', 'disconnected'), held: true }] },
      info({ recording: recording({ connected: false }) }),
    );
    expect(away.connections.starts).toHaveLength(0);

    const started = away.model.connect();
    expect(away.connections.starts.map(({ plugin, key }) => ({ plugin, key }))).toEqual([
      { plugin: PLUGIN, key: 'north' },
    ]);
    expect(away.host.calls.info, 'nothing asks again until the start is over').toHaveLength(1);

    away.connections.starts[0]?.end({ status: 'connected' });
    await started;
    expect(away.host.calls.info).toHaveLength(2);
    away.host.calls.info[1]?.resolve(info());
    await settle();
    expect(away.model.getSnapshot().access.kind).toBe('ready');
  });

  it('starts a stopped connection once when the page is opened on it, as a tab restored or moved to a window of its own is, and not as a press does', async () => {
    const made = world({ connections: [connection('north', 'disconnected')] });
    made.connections.set({ loaded: false });
    made.attach();
    expect(made.connections.unasked, 'the list is not read yet').toHaveLength(0);

    made.connections.set({ loaded: true });
    expect(made.connections.unasked.map(({ plugin, key }) => ({ plugin, key }))).toEqual([
      { plugin: PLUGIN, key: 'north' },
    ]);
    expect(
      made.connections.starts,
      'a press signs in and ends a hold: nobody pressed',
    ).toHaveLength(0);

    // A start that fails, and a connection that stops again, are left to the person.
    made.connections.unasked[0]?.end({ status: 'failed', state: 'failed', reason: 'No.' });
    await settle();
    made.connections.set({ connections: [connection('north', 'connected')] });
    made.connections.set({ connections: [connection('north', 'disconnected')] });
    expect(made.connections.unasked).toHaveLength(1);
    expect(made.connections.starts).toHaveLength(0);
  });

  it('starts nothing that a person disconnected, that runs, or that the host does not record', () => {
    for (const given of [
      { connections: [{ ...connection('north', 'disconnected'), held: true as const }] },
      { connections: [connection('north', 'connected')] },
      { connections: [connection('north', 'unauthorized')] },
      { connections: [connection('north', 'disconnected')], recorded: [] },
      { connections: [connection('north', 'disconnected')], historyOn: false },
    ]) {
      const made = world(given);
      made.attach();
      expect(
        [...made.connections.starts, ...made.connections.unasked],
        JSON.stringify(given),
      ).toHaveLength(0);
    }
  });

  it('says that a start is running, and why one failed, in the choice it is about', async () => {
    const made = await opened(
      { connections: [connection('north', 'disconnected')] },
      info({ recording: recording({ connected: false }) }),
    );
    expect(made.model.getSnapshot().connections).toMatchObject({
      kind: 'ready',
      current: { connected: false, connecting: false, failure: undefined },
    });

    made.connections.set({ connections: [{ ...connection('north', 'connecting') }] });
    expect(made.model.getSnapshot().connections).toMatchObject({
      current: { connecting: true, failure: undefined },
    });

    made.connections.set({
      connections: [
        { ...connection('north', 'unreachable'), reason: 'The server did not answer.' },
      ],
    });
    expect(made.model.getSnapshot().connections).toMatchObject({
      current: { connecting: false, failure: 'The server did not answer.' },
    });
  });

  it('says the history is being cleared, and not that it is starting, while the host says a person chose to clear it, and asks again when the host says that what it records changed, until it is open', async () => {
    const made = await opened(
      {},
      info({
        recording: recording({ environment: false, clearing: true, cleared: '1772366400000000' }),
      }),
    );
    expect(made.model.getSnapshot().access.kind).toBe('clearing');
    expect(made.host.calls.neighbourhood).toHaveLength(0);
    made.advance(TEN_MINUTES);
    expect(made.host.calls.info, 'nothing asks by the clock').toHaveLength(1);

    made.signal({ recording: true });
    expect(
      made.host.calls.info,
      'the host says that what it records changed: the access is asked again',
    ).toHaveLength(2);
    made.host.calls.info[1]?.resolve(info());
    await settle();

    expect(made.model.getSnapshot().access.kind).toBe('ready');
    expect(made.host.calls.neighbourhood).toHaveLength(1);
  });

  it('asks again when the host says that what it records changed while the history is starting, and reads the graph when it has started', async () => {
    const made = await opened({}, info({ recording: recording({ environment: false }) }));
    made.advance(TEN_MINUTES);
    expect(made.host.calls.info, 'nothing asks by the clock').toHaveLength(1);

    made.signal({ recording: true });
    expect(made.host.calls.info).toHaveLength(2);
    made.host.calls.info[1]?.resolve(info());
    await settle();

    expect(made.model.getSnapshot().access.kind).toBe('ready');
    expect(made.host.calls.neighbourhood).toHaveLength(1);
    // Once started, nothing asks again until the host says so.
    made.advance(TEN_MINUTES);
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
    const waiting = await opened(
      {},
      info({
        recording: recording({
          environment: false,
          types: [
            { type: 'widgets', state: 'unsupportedScope', partial: false },
            { type: 'sprockets', state: 'starting', partial: false },
          ],
        }),
      }),
    );
    expect(waiting.model.getSnapshot().access.kind).toBe('starting');
    const none = await opened(
      {},
      info({ recording: recording({ environment: false, types: [] }) }),
    );
    expect(none.model.getSnapshot().access.kind).toBe('starting');
  });

  it('is unrecordable, though the host names an environment, when the connection’s own access lets it follow no kind: what other connections to the same system recorded is not read with it', async () => {
    const stopped = recording({
      environment: true,
      types: [
        { type: 'widgets', state: 'stopped', partial: false },
        { type: 'sprockets', state: 'stopped', partial: false },
        { type: 'gadgets', state: 'unsupportedScope', partial: false },
      ],
    });
    const made = await opened({}, info({ recording: stopped }));
    expect(made.model.getSnapshot().access).toEqual({ kind: 'unrecordable', recording: stopped });
    expect(made.host.calls.neighbourhood).toHaveLength(0);

    // A kind that the host follows, or is about to follow, makes the connection one that records.
    for (const state of ['recording', 'starting', 'interrupted'] as const) {
      const following = await opened(
        {},
        info({
          recording: recording({
            environment: true,
            types: [
              { type: 'widgets', state: 'stopped', partial: false },
              { type: 'sprockets', state, partial: false },
            ],
          }),
        }),
      );
      expect(following.model.getSnapshot().access.kind, state).toBe('ready');
    }
  });

  it('is unrecordable when every kind is stopped or listed only in part, and ready when one is recorded', async () => {
    const partial = recording({
      environment: true,
      types: [
        { type: 'widgets', state: 'incomplete', partial: false },
        { type: 'sprockets', state: 'stopped', partial: false },
      ],
    });
    const unreadable = await opened({}, info({ recording: partial }));
    expect(unreadable.model.getSnapshot().access).toEqual({
      kind: 'unrecordable',
      recording: partial,
    });

    const readable = await opened(
      {},
      info({
        recording: recording({
          environment: true,
          types: [
            { type: 'widgets', state: 'incomplete', partial: false },
            { type: 'sprockets', state: 'recording', partial: false },
          ],
        }),
      }),
    );
    expect(readable.model.getSnapshot().access.kind).toBe('ready');
  });

  it('asks for the access again when the host says that what it records changed, so that a page that was ready does not say Recording over what can no longer be read, and never by the clock', async () => {
    const made = await opened();
    expect(made.model.getSnapshot().access.kind).toBe('ready');
    expect(made.host.calls.info).toHaveLength(1);

    made.advance(TEN_MINUTES);
    expect(made.host.calls.info).toHaveLength(1);
    made.signal({ recording: true });
    expect(made.host.calls.info).toHaveLength(2);
    expect(
      made.model.getSnapshot().access.kind,
      'the last answer stays until the new one comes',
    ).toBe('ready');

    made.host.calls.info[1]?.resolve(
      info({
        recording: recording({
          environment: true,
          types: [
            { type: 'widgets', state: 'stopped', partial: false },
            { type: 'sprockets', state: 'stopped', partial: false },
          ],
        }),
      }),
    );
    await settle();
    expect(made.model.getSnapshot().access.kind).toBe('unrecordable');
  });

  it('does not fail while the host is not recording the kind of the resource: the read waits, asks the host again what it records when the host says that changed, and reads the resource again when the kind is recording', async () => {
    const listing = recording({
      environment: true,
      types: [
        { type: 'widgets', state: 'starting', partial: false },
        { type: 'sprockets', state: 'recording', partial: false },
      ],
    });
    const made = await opened({}, info({ recording: listing }));
    await refuse(made.host, made.host.calls.neighbourhood[0], NOT_FOUND);
    expect(
      made.model.getSnapshot().graph.kind,
      'a kind that is being listed has no record that says nothing was recorded, and what it is refused with is not a failure',
    ).toBe('loading');

    const asked = made.host.calls.info.length;
    made.advance(TEN_MINUTES);
    expect(made.host.calls.info, 'nothing asks by the clock').toHaveLength(asked);
    made.signal({ recording: true });
    expect(
      made.host.calls.info,
      'the access is asked again when the host says the kind changed',
    ).toHaveLength(asked + 1);
    made.host.calls.info[asked]?.resolve(
      info({
        recording: recording({
          environment: true,
          types: [
            { type: 'widgets', state: 'recording', partial: false },
            { type: 'sprockets', state: 'recording', partial: false },
          ],
        }),
      }),
    );
    await settle();
    expect(
      made.host.calls.neighbourhood.length - made.bindings.reads(),
      'the page reads nothing of the graph itself: the host does',
    ).toBe(0);
    made.host.calls.neighbourhood.at(-1)?.resolve(READ);
    await settle();
    expect(made.model.getSnapshot().graph.kind).toBe('ready');
  });

  it('waits for the host to say that a kind can be recorded while none can, and reads the graph when one can, and reads the names of the kinds it lists', async () => {
    const made = await opened(
      {},
      info({
        recording: recording({
          environment: false,
          types: [{ type: 'widgets', state: 'unsupportedScope', partial: false }],
        }),
      }),
    );
    expect(made.host.calls.info).toHaveLength(1);
    expect(made.kinds.calls).toHaveLength(1);
    made.advance(TEN_MINUTES);
    expect(made.host.calls.info).toHaveLength(1);
    made.signal({ recording: true });
    expect(made.host.calls.info).toHaveLength(2);
    made.host.calls.info[1]?.resolve(info());
    await settle();

    expect(made.model.getSnapshot().access.kind).toBe('ready');
    expect(made.host.calls.neighbourhood).toHaveLength(1);
  });

  it('is failed, in the host’s words, when the read fails, and asks again only when told to', async () => {
    const made = world();
    made.attach();
    made.host.calls.info[0]?.reject({
      type: 'omniview:internal',
      title: 'Resource history is busy',
      status: 503,
      detail: 'Too many reads are running.',
    });
    await settle();

    expect(made.model.getSnapshot().access).toMatchObject({
      kind: 'failed',
      problem: { title: 'Resource history is busy', detail: 'Too many reads are running.' },
    });
    made.advance(TEN_MINUTES);
    expect(made.host.calls.info).toHaveLength(1);

    made.model.retry('access');
    expect(made.host.calls.info).toHaveLength(2);
    expect(made.model.getSnapshot().access.kind).toBe('loading');
  });

  it('is asked again when the connection connects or recording is turned on, and keeps the last answer drawn until the new one comes', async () => {
    const made = await opened();
    made.recorded.set(recordedState([]));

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

    expect(made.routes).toEqual([
      { params: { plugin: PLUGIN, connection: 'north' }, how: 'replace' },
    ]);
    expect(made.host.calls.info).toHaveLength(1);
  });

  it('is to be chosen when several record and are connected', () => {
    const made = world({
      params: {},
      connections: [connection('north'), connection('south')],
      recorded: [
        { plugin: PLUGIN, connection: 'north' },
        { plugin: PLUGIN, connection: 'south' },
      ],
    });
    made.attach();

    expect(made.model.getSnapshot().access).toEqual({ kind: 'choose' });
    expect(made.host.calls.info).toHaveLength(0);

    made.model.chooseConnection(PLUGIN, 'south');
    expect(made.routes.at(-1)).toEqual({
      params: { plugin: PLUGIN, connection: 'south' },
      how: 'push',
    });
    expect(made.host.calls.info.map((call) => call.request.route)).toEqual([
      { connection: 'south' },
    ]);
  });

  it('offers every connection that is connected when the mode records all of them with none chosen, and not the one that was left out', () => {
    const made = world({
      params: {},
      connections: [connection('north'), connection('south')],
      recorded: [],
      recordMode: 'all',
    });
    made.attach();
    expect(made.model.getSnapshot().access).toEqual({ kind: 'choose' });

    made.recorded.set(
      recordedState([], { mode: 'all', excluded: [{ plugin: PLUGIN, connection: 'south' }] }),
    );

    expect(
      made.model.getSnapshot().request.connection,
      'north is the only one left to record, and is adopted',
    ).toBe('north');
  });

  it('says in all that nothing is recorded only when every connection was left out, and that none is connected when the window has none', () => {
    const left = world({
      params: {},
      connections: [connection('north')],
      recorded: [],
      recordMode: 'all',
    });
    left.recorded.set(
      recordedState([], { mode: 'all', excluded: [{ plugin: PLUGIN, connection: 'north' }] }),
    );
    left.attach();
    expect(left.model.getSnapshot().access).toEqual({ kind: 'none', why: 'nothing-recorded' });

    const empty = world({ params: {}, connections: [], recorded: [], recordMode: 'all' });
    empty.attach();
    expect(empty.model.getSnapshot().access).toEqual({ kind: 'none', why: 'none-connected' });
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
    const made = await drawn({
      connections: [connection('north'), connection('south')],
      recorded: [
        { plugin: PLUGIN, connection: 'north' },
        { plugin: PLUGIN, connection: 'south' },
      ],
    });
    made.model.select({ kind: 'node', id: keyOf(CENTRE) });
    made.model.chooseConnection(PLUGIN, 'south');

    expect(made.model.getSnapshot().graph).toEqual({ kind: 'idle' });
    expect(made.model.getSnapshot().selection).toBeUndefined();
    expect(made.model.getSnapshot().request.resource).toBeUndefined();
    expect(made.host.calls.coverage.every((call) => call.cancelled())).toBe(true);
    expect(made.host.calls.changes.every((call) => call.cancelled())).toBe(true);
  });
});

describe('the graph of another connection', () => {
  it('leaves this page as it is where the tab does not go there: that graph is a tab of its own', async () => {
    const asked: unknown[] = [];
    const made = await drawn({
      connections: [connection('north'), connection('south')],
      writeRoute: (params) => {
        asked.push(params);
        return false;
      },
    });
    const before = made.model.getSnapshot();
    made.model.chooseConnection(PLUGIN, 'south');
    expect(asked).toEqual([{ plugin: PLUGIN, connection: 'south' }]);
    expect(made.model.getSnapshot()).toBe(before);
    expect(made.host.calls.changes.some((call) => call.cancelled())).toBe(false);
  });
});

describe('the route', () => {
  it('is adopted when it changes some other way, and what the model wrote is not read back as a change', async () => {
    const made = await drawn();
    const other = address('widgets', 'w2', CHECKOUT);
    made.model.setRoute({ plugin: PLUGIN, connection: 'north', resource: keyOf(other) });

    expect(made.host.calls.neighbourhood).toHaveLength(2);
    expect(
      made.bindings.held('neighbourhood'),
      'the binding of the resource that was left is let go of',
    ).toHaveLength(1);
    expect(made.host.calls.neighbourhood[1]?.request.target.reference?.address).toEqual(other);
    expect(made.routes).toEqual([]);

    // The same route again is nothing.
    made.model.setRoute({ plugin: PLUGIN, connection: 'north', resource: keyOf(other) });
    expect(made.host.calls.neighbourhood).toHaveLength(2);
  });

  it('reports a parameter it could not read, and keeps what it could', () => {
    const made = world({
      params: {
        plugin: PLUGIN,
        connection: 'north',
        resource: keyOf(CENTRE),
        at: 'yesterday',
        depth: '12',
      },
    });

    expect(made.model.getSnapshot().ignored).toEqual(['at', 'depth']);
    expect(made.model.getSnapshot().request).toMatchObject({
      connection: 'north',
      at: undefined,
      depth: undefined,
    });
  });

  it('carries the depth the route names over the setting, and the instant', async () => {
    const at = '1764931338000000';
    const made = await opened({
      params: { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), at, depth: '4' },
    });

    expect(made.host.calls.neighbourhood[0]?.request).toMatchObject({ at, up: 4, down: 4 });
    expect(made.model.getSnapshot().depth).toBe(4);
  });

  it('is written when the person centres on another resource (a new entry in history), moves the time, or changes the steps (the entry stays)', async () => {
    const made = await drawn();
    const other = address('widgets', 'w2', CHECKOUT);
    made.model.openFound({
      address: other,
      addressKey: keyOf(other),
      state: 'live',
      removed: undefined,
    });
    made.model.setInstant('1764931338000000');
    made.model.setDepth(3);
    made.model.setInstant('live');

    expect(
      made.routes.map((route) => [
        route.how,
        route.params.at ?? null,
        route.params.depth ?? null,
        route.params.resource === keyOf(other),
      ]),
    ).toEqual([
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
    expect(graph).toMatchObject({
      kind: 'ready',
      stale: undefined,
      data: { at: undefined, readMs: 41 },
    });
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
    await refuse(absent.host, absent.host.calls.neighbourhood[0], NOT_FOUND);
    expect(absent.model.getSnapshot().graph).toMatchObject({
      kind: 'absent',
      problem: { kind: 'not-found' },
    });

    const failed = await opened();
    failed.host.calls.neighbourhood[0]?.reject(new Error('boom'));
    await settle();
    expect(failed.model.getSnapshot().graph).toMatchObject({
      kind: 'failed',
      problem: { kind: 'other' },
    });
    // Nothing asks again by itself, however long the page stays.
    failed.advance(TEN_MINUTES);
    expect(failed.host.calls.neighbourhood).toHaveLength(1);

    failed.model.retry('graph');
    expect(failed.host.calls.neighbourhood).toHaveLength(2);
    failed.host.calls.neighbourhood[1]?.resolve(READ);
    await settle();
    expect(failed.model.getSnapshot().graph.kind).toBe('ready');
  });

  it('is nothing to read while no resource is chosen', async () => {
    const made = await opened({ params: { plugin: PLUGIN, connection: 'north' } });

    expect(made.host.calls.neighbourhood).toHaveLength(0);
    expect(made.host.calls.changes).toHaveLength(0);
    expect(made.model.getSnapshot().graph).toEqual({ kind: 'idle' });
  });
});

describe('the axis', () => {
  it('reads the changes of the last week around the resource, and the coverage of the populations it draws', async () => {
    const made = await drawn();

    expect(made.host.calls.changes).toHaveLength(1);
    expect(made.host.calls.changes[0]?.request).toMatchObject({
      up: 2,
      down: 2,
      limit: 1000,
      cursor: '',
    });
    expect(made.model.getSnapshot().axis.changes).toBe('loading');
    expect(made.host.calls.coverage.at(-1)?.request.units).toEqual([
      { type: 'widgets', scope: [{ dimension: 'region', value: 'checkout' }] },
      { type: 'sprockets', scope: [] },
    ]);
  });

  it('draws bars from the changes, in buckets of the rule, and the bands from the coverage', async () => {
    const made = await drawn();
    const range = made.model.getSnapshot().axis.range;
    const inside = BigInt(range.to) - 3_600_000_000n;
    made.host.calls.changes[0]?.resolve(changes([String(inside), String(inside + 1n)]));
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
      made.host.calls.changes[page]?.resolve(
        changes([String(1_000 + page)], `cursor-${String(page)}`),
      );
      await settle();
    }

    expect(made.host.calls.changes.map((call) => call.request.cursor)).toEqual([
      '',
      'cursor-0',
      'cursor-1',
      'cursor-2',
    ]);
    expect(made.model.getSnapshot().axis).toMatchObject({ changes: 'ready', changesCut: true });
  });

  it('never draws a failed read as no changes or as observed time, and asks again when told to', async () => {
    const made = await drawn();
    made.host.calls.changes[0]?.reject(new Error('boom'));
    made.host.calls.coverage.at(-1)?.reject(new Error('boom'));
    await settle();

    const { axis } = made.model.getSnapshot();
    expect(axis).toMatchObject({
      changes: 'failed',
      coverage: 'failed',
      density: undefined,
      bands: undefined,
    });
    made.model.retry('changes');
    made.model.retry('coverage');
    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.model.getSnapshot().axis).toMatchObject({
      changes: 'loading',
      coverage: 'loading',
    });
  });

  it('says there are too many gaps to draw when the coverage was cut, and draws no bands', async () => {
    const made = await drawn();
    made.host.calls.coverage
      .at(-1)
      ?.resolve(
        coverageResult(
          [
            {
              population: { type: 'widgets', scope: '' },
              firstObserved: '1',
              observedSince: '',
              gaps: [],
            },
          ],
          true,
        ),
      );
    await settle();

    expect(made.model.getSnapshot().axis).toMatchObject({
      coverage: 'too-many-gaps',
      bands: undefined,
    });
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

    expect(made.host.calls.coverage.at(-1)?.request.units).toEqual([
      { type: 'widgets', scope: [{ dimension: 'region', value: 'checkout' }] },
    ]);
    expect(made.host.calls.changes).toHaveLength(1);
  });
});

describe('the selection and the inspector', () => {
  it('names the resource drawn, reads its versions at the instant, and dismisses a selection that is no longer drawn', async () => {
    const made = await drawn();
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });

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
    made.host.calls.neighbourhood[1]?.resolve(
      neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]),
    );
    await settle();
    expect(made.model.getSnapshot().selection).toBeUndefined();
    expect(made.model.getSnapshot().details).toBeUndefined();
  });

  it('reads the newest version too for a resource that is gone, for when it was removed, and the version at the instant for a past time', async () => {
    const made = await drawn({
      params: {
        plugin: PLUGIN,
        connection: 'north',
        resource: keyOf(CENTRE),
        at: '1764931338000000',
      },
    });
    made.host.calls.neighbourhood[0]?.resolve(READ);
    await settle();
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's2')) });

    expect(made.host.calls.history.map((call) => call.request.to ?? null)).toEqual([
      '1764931338000001',
      null,
    ]);
  });

  it('shows the recorded details at the selected instant even when the name now holds another object', async () => {
    const made = await opened({
      params: {
        plugin: PLUGIN,
        connection: 'north',
        resource: keyOf(CENTRE),
        at: '1699990000000000',
      },
    });
    made.host.calls.neighbourhood[0]?.resolve(centreWith('old', 'historical'));
    await settle();
    made.model.select({ kind: 'node', id: keyOf(CENTRE) });
    answerAcrossRecreation(made);
    await settle();

    expect(made.model.getSnapshot().details).toMatchObject({
      kind: 'ready',
      recorded: { began: { at: '1699980000000000' } },
      removed: undefined,
    });
    expect(made.host.calls.history[1]?.request.target.reference).toEqual({ address: CENTRE });
  });

  it('says what could not be read about a resource, and asks again when told to', async () => {
    const made = await drawn();
    made.model.select({ kind: 'node', id: keyOf(CENTRE) });
    made.host.calls.history[0]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().details).toEqual({ kind: 'failed' });
    made.model.retry('details');
    expect(made.host.calls.history).toHaveLength(2);
  });

  it('reads nothing of a resource that a relationship only names: the history holds no state of it at the time shown, and the inspector says so', async () => {
    const made = await opened({
      params: {
        plugin: PLUGIN,
        connection: 'north',
        resource: keyOf(CENTRE),
        at: '1764931338000000',
      },
    });
    made.host.calls.neighbourhood[0]?.resolve(
      neighbourhood(
        [
          node('widgets', 'w1', 0, 'live', CHECKOUT),
          node('sprockets', 's9', 1, 'removed', CHECKOUT, true),
        ],
        [edge(0, 1)],
      ),
    );
    await settle();
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's9', CHECKOUT)) });

    expect(made.model.getSnapshot().inspector?.kind).toBe('node');
    expect(made.model.getSnapshot().details).toBeUndefined();
    expect(made.host.calls.history).toHaveLength(0);
    expect(made.model.getSnapshot().inspector).toMatchObject({
      node: { unresolved: true, state: 'removed' },
    });
  });

  it('is kept in the tab’s memory, and restored with it when the page comes back', async () => {
    const first = await drawn();
    first.model.select({ kind: 'node', id: keyOf(CENTRE) });
    first.model.toggleKind('sprockets');
    first.model.setDisplay('list');
    first.model.setZone('utc');
    first.model.setAxisHidden(true);
    first.model.setShowRemoved(false);
    first.model.toggleRelationship('uses');

    const again = world({ memory: first.memory.read() });
    expect(again.model.getSnapshot().ui).toMatchObject({
      display: 'list',
      zone: 'utc',
      axisHidden: true,
      showRemoved: false,
      hiddenKinds: ['sprockets'],
      hiddenRelationships: ['uses'],
    });
    expect(again.model.getSnapshot().selection).toBeUndefined();
  });

  it('starts from the defaults when the memory is not what the model wrote', () => {
    const made = world({
      memory: {
        display: 3,
        hiddenKinds: 'x',
        preset: 'forever',
        resultView: 'plan',
        selection: { kind: 'planet' },
      },
    });

    expect(made.model.getSnapshot().ui).toEqual(world().model.getSnapshot().ui);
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
    made.kinds.calls[0]?.resolve(
      new Map([
        ['widgets', 'Widget'],
        ['sprockets', 'Sprocket'],
      ]),
    );
    await settle();

    expect(made.model.getSnapshot().finder.types).toEqual([
      { id: 'sprockets', label: 'Sprocket', partial: true },
      { id: 'widgets', label: 'Widget', partial: false },
    ]);
  });

  it('asks the history for the resources of a chosen kind, now, and for the start of the name typed after the typing has rested', async () => {
    const made = await finding();
    expect(made.host.calls.find.map((call) => call.request)).toEqual([
      {
        target: TARGET,
        type: 'widgets',
        prefix: '',
        at: '',
        limit: FIND_PAGE,
        cursor: '',
        attributes: ['displayName'],
        includeRemoved: true,
      },
    ]);
    made.model.setFinderText('che');
    made.model.setFinderText('chec');
    expect(made.host.calls.find).toHaveLength(1);
    expect(made.model.getSnapshot().finder.text).toBe('chec');

    made.timers.rest();
    expect(made.host.calls.find.map((call) => call.request.prefix)).toEqual(['', 'chec']);
    expect(FIND_REST_MS).toBe(250);

    made.host.calls.find[1]?.resolve(matches([match('widgets', 'w1', CHECKOUT)]));
    await settle();
    expect(made.model.getSnapshot().finder.results).toEqual({
      kind: 'ready',
      found: [{ address: CENTRE, addressKey: keyOf(CENTRE), state: 'live', removed: undefined }],
      more: { kind: 'end' },
      coverage: COMPLETE,
      scanCut: false,
      pages: 1,
    });
  });

  it('reads as of the time the page shows, again when the time moves, and now when the page follows live', async () => {
    const made = await finding({ params: { plugin: PLUGIN, connection: 'north', at: AT } });
    expect(made.host.calls.find.map((call) => call.request.at)).toEqual([AT]);

    made.model.setInstant('live');
    expect(made.host.calls.find.map((call) => call.request.at)).toEqual([AT, '']);
    made.model.setInstant('1699990000000000');
    expect(made.host.calls.find.map((call) => call.request.at)).toEqual([
      AT,
      '',
      '1699990000000000',
    ]);
  });

  it('lists a page, and adds the next to it when the person asks, with the cursor the history gave and one page at a time', async () => {
    const made = await finding();
    made.host.calls.find[0]?.resolve(matches([match('widgets', 'a'), match('widgets', 'b')], 'c1'));
    await settle();
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [{ address: { id: 'a' } }, { address: { id: 'b' } }],
      more: { kind: 'available' },
    });

    made.model.findMore();
    made.model.findMore();
    expect(made.host.calls.find).toHaveLength(2);
    expect(made.host.calls.find[1]?.request).toEqual({
      target: TARGET,
      type: 'widgets',
      prefix: '',
      at: '',
      limit: FIND_PAGE,
      cursor: 'c1',
      attributes: ['displayName'],
      includeRemoved: true,
    });
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [{ address: { id: 'a' } }, { address: { id: 'b' } }],
      more: { kind: 'reading' },
    });

    made.host.calls.find[1]?.resolve(matches([match('widgets', 'c')]));
    await settle();
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [{ address: { id: 'a' } }, { address: { id: 'b' } }, { address: { id: 'c' } }],
      more: { kind: 'end' },
    });
  });

  it('waits for the person after a page that the history’s bound on its work did not end: there is more to list, and nothing was left unread', async () => {
    const made = await finding();
    made.host.calls.find[0]?.resolve(matches([match('widgets', 'a')], 'c1'));
    await settle();

    expect(made.host.calls.find).toHaveLength(1);
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      more: { kind: 'available' },
      scanCut: false,
      pages: 1,
    });
  });

  it('reads on by itself when the history’s bound on its work ended a page that holds few matches or none, and says it is still looking: an empty page is not the end of the list', async () => {
    const made = await finding();
    made.host.calls.find[0]?.resolve(matches([], 'c1', {}, ['scan']));
    await settle();

    expect(made.host.calls.find.map((call) => call.request.cursor)).toEqual(['', 'c1']);
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [],
      more: { kind: 'looking', pages: 1 },
      scanCut: true,
    });

    made.host.calls.find[1]?.resolve(matches([match('widgets', 'a')], 'c2', {}, ['scan']));
    await settle();
    expect(made.host.calls.find.map((call) => call.request.cursor)).toEqual(['', 'c1', 'c2']);
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [{ address: { id: 'a' } }],
      more: { kind: 'looking', pages: 2 },
    });

    made.host.calls.find[2]?.resolve(matches([match('widgets', 'b')]));
    await settle();
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [{ address: { id: 'a' } }, { address: { id: 'b' } }],
      more: { kind: 'end' },
      scanCut: false,
      pages: 3,
    });
  });

  it('stops after a stated number of pages, says so, and reads on for as many again when the person asks it to keep looking', async () => {
    const made = await finding();
    for (let page = 0; page < FIND_ROUND_PAGES; page += 1) {
      made.host.calls.find[page]?.resolve(matches([], `c${String(page + 1)}`, {}, ['scan']));
      await settle();
    }

    expect(made.host.calls.find).toHaveLength(FIND_ROUND_PAGES);
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [],
      more: { kind: 'available' },
      scanCut: true,
      pages: FIND_ROUND_PAGES,
    });

    made.model.findMore();
    expect(made.host.calls.find).toHaveLength(FIND_ROUND_PAGES + 1);
    expect(made.host.calls.find.at(-1)?.request.cursor).toBe(`c${String(FIND_ROUND_PAGES)}`);
    made.host.calls.find[FIND_ROUND_PAGES]?.resolve(matches([], 'more', {}, ['scan']));
    await settle();
    expect(made.host.calls.find).toHaveLength(FIND_ROUND_PAGES + 2);
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      more: { kind: 'looking', pages: 1 },
    });
  });

  it('stops reading on by itself once the pages have brought as many matches as a page holds', async () => {
    const made = await finding();
    made.host.calls.find[0]?.resolve(
      matches(
        Array.from({ length: FIND_PAGE - 1 }, (_, index) => match('widgets', `w-${String(index)}`)),
        'c1',
        {},
        ['scan'],
      ),
    );
    await settle();
    expect(made.host.calls.find).toHaveLength(2);

    made.host.calls.find[1]?.resolve(
      matches([match('widgets', 'z-1'), match('widgets', 'z-2')], 'c2', {}, ['scan']),
    );
    await settle();
    expect(made.host.calls.find).toHaveLength(2);
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      more: { kind: 'available' },
      scanCut: true,
    });
  });

  it('finds the resources that were removed for a whole kind and for a name alike, as the one switch of the page says', async () => {
    const made = await finding();

    made.model.setFinderText('c');
    made.timers.rest();

    expect(
      made.host.calls.find.map((call) => [call.request.prefix, call.request.includeRemoved]),
    ).toEqual([
      ['', true],
      ['c', true],
    ]);
  });

  it('searches again when the one switch of the removed resources is turned, and keeps it in the tab’s memory', async () => {
    const made = await finding();
    made.model.setShowRemoved(false);
    expect(made.host.calls.find.map((call) => call.request.includeRemoved)).toEqual([true, false]);
    expect(made.memory.writes.at(-1)).toMatchObject({ showRemoved: false });

    made.model.setFinderText('c');
    made.timers.rest();
    made.model.setShowRemoved(true);
    expect(made.host.calls.find.at(-1)?.request).toMatchObject({
      prefix: 'c',
      attributes: ['displayName'],
      includeRemoved: true,
    });

    const again = world({ memory: made.memory.read() });
    expect(again.model.getSnapshot().ui.showRemoved).toBe(true);
  });

  it('keeps the list when the next page fails, says so, and asks for the same page again on retry', async () => {
    const made = await finding();
    made.host.calls.find[0]?.resolve(matches([match('widgets', 'a')], 'c1'));
    await settle();
    made.model.findMore();
    made.host.calls.find[1]?.reject(new Error('boom'));
    await settle();
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [{ address: { id: 'a' } }],
      more: { kind: 'failed' },
    });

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
    expect(made.host.calls.find.map((call) => [call.request.prefix, call.request.cursor])).toEqual([
      ['', ''],
      ['', 'c1'],
      ['b', ''],
    ]);
    expect(made.model.getSnapshot().finder.results.kind).toBe('loading');

    made.host.calls.find[1]?.resolve(matches([match('widgets', 'c')]));
    await settle();
    expect(made.model.getSnapshot().finder.results.kind).toBe('loading');
    made.host.calls.find[2]?.resolve(matches([match('widgets', 'b1')]));
    await settle();
    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [{ address: { id: 'b1' } }],
    });
  });

  it('offers no more pages once the list holds as many matches as it lists at most', async () => {
    const made = await finding();
    const pages = FIND_MOST / FIND_PAGE;
    for (let page = 0; page < pages; page += 1) {
      made.host.calls.find[page]?.resolve(
        matches(
          Array.from({ length: FIND_PAGE }, (_, index) =>
            match('widgets', `w-${String(page * FIND_PAGE + index)}`),
          ),
          `c${String(page)}`,
        ),
      );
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
    made.host.calls.find[0]?.resolve(
      matches(
        [
          match('widgets', 'a', [], 'removed'),
          match('widgets', 'b', [], 'historical'),
          match('widgets', 'c'),
        ],
        '',
        { partial: true, unobserved: [], unobservedTotal: 1 },
      ),
    );
    await settle();

    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [{ state: 'removed' }, { state: 'historical' }, { state: 'live' }],
      coverage: { partial: true },
    });
  });

  it('keeps when a resource that did not exist at the time read was removed, and the start of the gap when the history noticed it after one', async () => {
    const made = await finding({ params: { plugin: PLUGIN, connection: 'north', at: AT } });
    made.host.calls.find[0]?.resolve(
      matches([
        match('widgets', 'gone', [], 'removed', {
          at: '1699990000000000',
          gap: '1699980000000000',
        }),
        match('widgets', 'seen', [], 'removed', { at: '1699991000000000' }),
        match('widgets', 'kept'),
      ]),
    );
    await settle();

    expect(made.model.getSnapshot().finder.results).toMatchObject({
      kind: 'ready',
      found: [
        { state: 'removed', removed: { at: '1699990000000000', after: '1699980000000000' } },
        { state: 'removed', removed: { at: '1699991000000000', after: '' } },
        { state: 'live', removed: undefined },
      ],
    });
  });

  it('opens a resource that was removed as it was at the last instant it existed, and one that existed at the time read at the time the page shows', async () => {
    const made = await finding();
    made.host.calls.find[0]?.resolve(
      matches([
        match('widgets', 'gone', CHECKOUT, 'removed', { at: '1699990000000000' }),
        match('widgets', 'here', CHECKOUT),
      ]),
    );
    await settle();
    const { results } = made.model.getSnapshot().finder;
    const [gone, here] = results.kind === 'ready' ? results.found : [];
    expect(gone).toBeDefined();

    made.model.openFound(
      gone ?? { address: CENTRE, addressKey: '', state: 'live', removed: undefined },
    );
    expect(made.model.getSnapshot().request).toMatchObject({
      at: '1699989999999999',
      resource: { id: 'gone' },
    });
    expect(made.routes.at(-1)).toMatchObject({ how: 'push', params: { at: '1699989999999999' } });
    expect(made.host.calls.neighbourhood.at(-1)?.request.at).toBe('1699989999999999');

    made.model.openFound(
      here ?? { address: CENTRE, addressKey: '', state: 'live', removed: undefined },
    );
    expect(made.model.getSnapshot().request).toMatchObject({
      at: '1699989999999999',
      resource: { id: 'here' },
    });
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

describe('a resource that is gone', () => {
  const AT = '1699996400000000';
  const PAST = { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), at: AT };
  const GONE = neighbourhood(
    [node('widgets', 'w1', 0, 'removed', CHECKOUT), node('sprockets', 's1', 1)],
    [edge(0, 1)],
  );

  it('reads when the resource the graph is centred on was removed, from the end of its newest version, and reads nothing for one that exists', async () => {
    const live = await drawn();
    expect(live.host.calls.history).toHaveLength(0);
    expect(live.model.getSnapshot().centreGone).toEqual({ kind: 'idle' });

    const made = await opened({ params: PAST });
    made.host.calls.neighbourhood[0]?.resolve(GONE);
    await settle();

    expect(made.host.calls.history.map((call) => call.request)).toEqual([
      {
        target: {
          pluginID: PLUGIN,
          route: { connection: 'north' },
          reference: { address: CENTRE },
        },
        limit: 1,
      },
    ]);
    expect(made.model.getSnapshot().centreGone).toEqual({ kind: 'loading' });
    made.host.calls.history[0]?.resolve(
      versions([
        version('1699980000000000', '1699990000000000', {
          endReason: 'removed',
          toGap: '1699985000000000',
        }),
      ]),
    );
    await settle();
    expect(made.model.getSnapshot().centreGone).toEqual({
      kind: 'ready',
      gone: { when: { at: '1699990000000000', after: '1699985000000000' }, reason: 'removed' },
    });
  });

  it('does not report a read failure if the centre is recreated before the removal read', async () => {
    const made = await opened({ params: PAST });
    made.host.calls.neighbourhood[0]?.resolve(centreWith('old', 'removed'));
    await settle();
    answerAcrossRecreation(made);
    await settle();

    expect(made.model.getSnapshot().centreGone).toEqual({ kind: 'ready', gone: undefined });
  });

  it('says it could not read when the resource was removed when that read fails, and asks again on retry', async () => {
    const made = await opened({ params: PAST });
    made.host.calls.neighbourhood[0]?.resolve(GONE);
    await settle();
    made.host.calls.history[0]?.reject(new Error('boom'));
    await settle();
    expect(made.model.getSnapshot().centreGone).toEqual({ kind: 'failed' });

    made.model.retry('details');
    expect(made.host.calls.history).toHaveLength(2);
    expect(made.model.getSnapshot().centreGone).toEqual({ kind: 'loading' });
  });

  it('reads nothing of when a name that holds another object now ended: its newest version is the other object’s', async () => {
    const made = await opened({ params: PAST });
    made.host.calls.neighbourhood[0]?.resolve(
      neighbourhood([node('widgets', 'w1', 0, 'historical', CHECKOUT)]),
    );
    await settle();

    expect(made.host.calls.history).toHaveLength(0);
    expect(made.model.getSnapshot().centreGone).toEqual({ kind: 'ready', gone: undefined });
  });

  it('reads nothing of when a resource ended that the graph is centred on and a relationship only names: it has no state at that time, so nothing of it was removed', async () => {
    const made = await opened({ params: PAST });
    made.host.calls.neighbourhood[0]?.resolve(
      neighbourhood([node('widgets', 'w1', 0, 'removed', CHECKOUT, true)]),
    );
    await settle();

    expect(made.host.calls.history).toHaveLength(0);
    expect(made.model.getSnapshot().centreGone).toEqual({ kind: 'idle' });
    expect(
      made.model.getSnapshot().scene?.byId.get(made.model.getSnapshot().scene?.centreId ?? '')
        ?.unresolved,
    ).toBe(true);
  });

  it('forgets it when the graph is read for another resource', async () => {
    const made = await opened({ params: PAST });
    made.host.calls.neighbourhood[0]?.resolve(GONE);
    await settle();
    made.host.calls.history[0]?.resolve(
      versions([version('1699980000000000', '1699990000000000', { endReason: 'removed' })]),
    );
    await settle();
    expect(made.model.getSnapshot().centreGone.kind).toBe('ready');

    const other = address('widgets', 'w2', CHECKOUT);
    made.model.openFound({
      address: other,
      addressKey: keyOf(other),
      state: 'live',
      removed: undefined,
    });
    expect(made.model.getSnapshot().centreGone).toEqual({ kind: 'idle' });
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
    made.recorded.source.record = vi
      .fn()
      .mockRejectedValue(new Error('the setting could not be written'));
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

    expect(snapshot.axis.range).toEqual({
      from: String(start - (10n * 60_000_000n) / 50n),
      to: String(nowMicros),
    });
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
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    made.host.calls.history[0]?.resolve(
      scanned(versions([version('2000', '', { fromGap: '1500' })])),
    );
    await settle();

    expect(made.model.getSnapshot().details).toMatchObject({
      kind: 'ready',
      scanCut: true,
      recorded: { began: { at: '2000', after: '1500' } },
    });
  });

  it('says when the read of the changes named the bound on its work, so that the bars may place a change later than it happened', async () => {
    const made = await drawn();
    made.host.calls.changes[0]?.resolve(changes(['1699999000000000']));
    await settle();
    expect(made.model.getSnapshot().axis).toMatchObject({
      changes: 'ready',
      changesScanCut: false,
    });

    const cut = await drawn();
    cut.host.calls.changes[0]?.resolve(scanned(changes(['1699999000000000'])));
    await settle();
    expect(cut.model.getSnapshot().axis).toMatchObject({ changes: 'ready', changesScanCut: true });
  });
});

describe('the History view', () => {
  const ROUTE = { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), view: 'history' };
  const NEWEST = version('3000000000000000', '', { labels: { app: 'checkout', tier: 'web' } });
  const OLDER = version('1000000000000000', '3000000000000000');
  const GAP = {
    population: { type: 'widgets', scope: 'region=checkout' },
    firstObserved: '1',
    observedSince: '',
    gaps: [{ from: '2000000000000000', to: '2500000000000000' }],
  };

  /** A page on the History view with its versions and gaps read. */
  async function listed(): Promise<World & { readonly detach: () => void }> {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve(versions([NEWEST, OLDER]));
    made.host.calls.coverage[0]?.resolve(coverageResult([GAP]));
    await settle();
    return made;
  }

  it('reads the versions of the resource and the gaps of its kind, and nothing of the graph', async () => {
    const made = await opened({ params: ROUTE });

    expect(made.host.calls.neighbourhood).toHaveLength(0);
    expect(made.host.calls.changes).toHaveLength(0);
    expect(made.host.calls.history.map((call) => call.request)).toEqual([
      {
        target: {
          pluginID: PLUGIN,
          route: { connection: 'north' },
          reference: { address: CENTRE },
        },
        limit: HISTORY_PAGE,
        cursor: '',
      },
    ]);
    expect(made.host.calls.coverage).toHaveLength(1);
    expect(made.host.calls.coverage[0]?.request).toMatchObject({
      target: { pluginID: PLUGIN, route: { connection: 'north' } },
      from: '',
      to: '',
    });
    expect(made.model.getSnapshot().history).toMatchObject({
      versions: { kind: 'loading' },
      gaps: { kind: 'loading' },
      list: undefined,
      selected: undefined,
    });
  });

  it('reads the exact last incarnation of a removed resource, even for runs that finished after its removal', async () => {
    const made = await opened({ params: { ...ROUTE, at: '1699950000000000' } });
    expect(made.host.calls.actionRuns).toHaveLength(0);
    const last = version('1699800000000000', '1699900000000000', {
      incarnation: 'removed-uid',
      endReason: 'removed',
    });
    made.host.calls.history[0]?.resolve(versions([last]));
    await settle();

    const read = made.host.calls.actionRuns[0];
    expect(made.model.getSnapshot().history.selected?.entry).toMatchObject({
      kind: 'removal',
      last,
    });
    expect(read?.request).toEqual({
      target: {
        pluginID: PLUGIN,
        route: { connection: 'north' },
        reference: { address: CENTRE, incarnation: 'removed-uid' },
      },
      limit: 50,
      cursor: '',
    });
    const run = actionRun('widget.remove');
    read?.resolve({ runs: [run], next: '', skipped: [] });
    await settle();

    expect(made.model.getSnapshot().history.actions).toMatchObject({ kind: 'ready', runs: [run] });
    expect(made.host.calls.neighbourhood).toHaveLength(0);
  });

  it('drops a late answer when the selection switches incarnations at the same address', async () => {
    const made = await opened({ params: ROUTE });
    const old = version('1699800000000000', '1699900000000000', {
      incarnation: 'old-uid',
      endReason: 'removed',
    });
    made.host.calls.history[0]?.resolve(
      versions([version('1699950000000000', '', { incarnation: 'new-uid' }), old]),
    );
    await settle();

    const stale = made.host.calls.actionRuns[0];
    expect(stale?.request.target.reference?.incarnation).toBe('new-uid');
    made.model.selectVersion(`r:${old.to}`);
    expect(stale?.cancelled()).toBe(true);
    const newest = made.host.calls.actionRuns[1];
    expect(newest?.request.target.reference?.incarnation).toBe('old-uid');
    const run = actionRun('widget.remove');
    newest?.resolve({ runs: [run], next: '', skipped: [] });
    await settle();
    stale?.resolve({ runs: [actionRun('widget.update')], next: '', skipped: [] });
    await settle();

    made.model.selectVersion(`v:${old.from}`);
    expect(made.host.calls.actionRuns).toHaveLength(2);
    expect(made.model.getSnapshot().history.actions).toMatchObject({ kind: 'ready', runs: [run] });
  });

  it('lists the versions with the gaps in line, and selects the version that is current', async () => {
    const { history } = (await listed()).model.getSnapshot();

    expect(history.versions).toMatchObject({
      kind: 'ready',
      more: { kind: 'end' },
      scanCut: false,
    });
    expect(history.gaps).toEqual({
      kind: 'ready',
      spans: [{ from: '2000000000000000', to: '2500000000000000' }],
      cut: false,
    });
    expect(history.list?.rows.filter((row) => row.kind !== 'start').map((row) => row.kind)).toEqual(
      ['change', 'gap', 'change'],
    );
    expect(history.selected?.entry).toMatchObject({ kind: 'version', version: NEWEST });
  });

  it('asks for the next page with the cursor it was given, keeps what it has while it reads, and adds the page', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve({ ...versions([NEWEST]), next: 'page-2' });
    made.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();
    expect(made.model.getSnapshot().history.versions).toMatchObject({
      kind: 'ready',
      more: { kind: 'available' },
    });

    made.model.loadMoreVersions();
    expect(made.host.calls.history[1]?.request).toMatchObject({
      cursor: 'page-2',
      limit: HISTORY_PAGE,
    });
    expect(made.model.getSnapshot().history.versions).toMatchObject({
      kind: 'ready',
      more: { kind: 'reading' },
      versions: [NEWEST],
    });

    made.host.calls.history[1]?.resolve(versions([OLDER]));
    await settle();
    expect(made.model.getSnapshot().history.versions).toMatchObject({
      kind: 'ready',
      more: { kind: 'end' },
      versions: [NEWEST, OLDER],
    });
  });

  it('says a page that could not be read without losing the versions it has, and asks for the same page on retry', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve({ ...versions([NEWEST]), next: 'page-2' });
    await settle();
    made.model.loadMoreVersions();
    made.host.calls.history[1]?.reject(new Error('boom'));
    await settle();
    expect(made.model.getSnapshot().history.versions).toMatchObject({
      kind: 'ready',
      more: { kind: 'failed' },
      versions: [NEWEST],
    });

    made.model.retry('history');
    expect(made.host.calls.history[2]?.request).toMatchObject({ cursor: 'page-2' });
    expect(made.model.getSnapshot().history.versions).toMatchObject({
      kind: 'ready',
      more: { kind: 'reading' },
      versions: [NEWEST],
    });
  });

  it('says a read that failed and a resource the host has no history of apart, and reads again on retry', async () => {
    const failed = await opened({ params: ROUTE });
    failed.host.calls.history[0]?.reject(new Error('boom'));
    await settle();
    expect(failed.model.getSnapshot().history.versions.kind).toBe('failed');
    failed.model.retry('history');
    expect(failed.host.calls.history).toHaveLength(2);
    expect(failed.model.getSnapshot().history.versions.kind).toBe('loading');

    const absent = await opened({ params: ROUTE });
    await refuse(absent.host, absent.host.calls.history[0], NOT_FOUND);
    expect(absent.model.getSnapshot().history.versions.kind).toBe('absent');
  });

  it('does not fail while the host is not recording the kind of the resource: the list waits for it', async () => {
    const listing = recording({
      environment: true,
      types: [
        { type: 'widgets', state: 'starting', partial: false },
        { type: 'sprockets', state: 'recording', partial: false },
      ],
    });
    const made = await opened({ params: ROUTE }, info({ recording: listing }));
    await refuse(made.host, made.host.calls.history[0], NOT_FOUND);

    expect(made.model.getSnapshot().history.versions.kind).toBe('loading');
  });

  it('says the gaps could not be read, which the list does not draw as none, and reads them again on retry', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve(versions([NEWEST]));
    made.host.calls.coverage[0]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().history.gaps).toEqual({ kind: 'failed' });
    expect(made.model.getSnapshot().history.versions.kind).toBe('ready');
    made.model.retry('gaps');
    expect(made.host.calls.coverage).toHaveLength(2);
  });

  it('selects the version the person chooses, falls back when it is not in the list, and has none selected when the pane is closed', async () => {
    const made = await listed();
    made.model.selectVersion('v:1000000000000000');
    expect(made.model.getSnapshot().history.selected?.entry).toMatchObject({
      kind: 'version',
      version: OLDER,
    });

    made.model.selectVersion('v:nonsense');
    expect(made.model.getSnapshot().history.selected?.entry).toMatchObject({
      kind: 'version',
      version: NEWEST,
    });

    made.model.selectVersion(undefined);
    expect(made.model.getSnapshot().history.selectedId).toBeUndefined();
  });

  it('starts the list again for another resource, and keeps nothing of the first', async () => {
    const made = await listed();
    made.model.selectVersion('v:1000000000000000');
    made.model.setRoute({ ...ROUTE, resource: keyOf(address('sprockets', 's1')) });

    expect(made.host.calls.history.at(-1)?.request).toMatchObject({
      cursor: '',
      target: { reference: { address: address('sprockets', 's1') } },
    });
    expect(made.model.getSnapshot().history).toMatchObject({
      versions: { kind: 'loading' },
      list: undefined,
      selected: undefined,
    });
  });

  it('is the History of the resource that is selected on the graph, and the route carries the view', async () => {
    const made = await drawn();
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    made.model.setView('history');

    expect(made.model.getSnapshot().request).toMatchObject({
      view: 'history',
      resource: address('sprockets', 's1'),
    });
    expect(made.routes.at(-1)).toMatchObject({
      how: 'push',
      params: { view: 'history', resource: keyOf(address('sprockets', 's1')) },
    });
    expect(made.host.calls.history.at(-1)?.request).toMatchObject({
      target: { reference: { address: address('sprockets', 's1') } },
      limit: HISTORY_PAGE,
    });
  });

  it('shows the graph at the time that is asked, in Explore, and ends the reads of the list', async () => {
    const made = await opened({ params: ROUTE });
    made.model.showGraphAt('1000000000000000');

    expect(made.model.getSnapshot().request).toMatchObject({
      view: 'explore',
      at: '1000000000000000',
    });
    expect(made.routes.at(-1)).toEqual({
      params: {
        plugin: PLUGIN,
        connection: 'north',
        resource: keyOf(CENTRE),
        at: '1000000000000000',
      },
      how: 'push',
    });
    expect(made.host.calls.neighbourhood.at(-1)?.request).toMatchObject({ at: '1000000000000000' });
    expect(made.host.calls.history[0]?.cancelled()).toBe(true);
    expect(made.model.getSnapshot().history).toMatchObject({
      versions: { kind: 'idle' },
      gaps: { kind: 'idle' },
    });
  });
});

describe('the comparison of two times', () => {
  const A = '1699990000000000';
  const B = '1699999000000000';
  const ROUTE = { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), at: A, compare: B };
  const THEN = neighbourhood(
    [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
    [edge(0, 1)],
  );
  const NOW = neighbourhood(
    [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's2', 1)],
    [edge(0, 1)],
  );
  const windowOf = (made: World) =>
    made.host.calls.changes.filter((call) => call.request.from === A).at(-1);

  /** The page on a comparison, with both neighbourhoods and the changes between them answered. */
  async function compared(
    route: Record<string, string> = ROUTE,
  ): Promise<World & { readonly detach: () => void }> {
    const made = await opened({ params: route });
    made.host.calls.neighbourhood[0]?.resolve(THEN);
    made.host.calls.neighbourhood[1]?.resolve(NOW);
    windowOf(made)?.resolve(
      changePage([nodeChange('modified', '1699995000000000', 'widgets', 'w1', '', CHECKOUT)]),
    );
    await settle();
    return made;
  }

  it('reads the graph at both times and the changes between them, and draws the union of the two with each resource marked', async () => {
    const made = await opened({ params: ROUTE });

    expect(made.host.calls.neighbourhood.map((call) => call.request.at)).toEqual([A, B]);
    expect(windowOf(made)?.request).toMatchObject({ to: B });
    expect(made.model.getSnapshot().compare.view.kind).toBe('loading');

    made.host.calls.neighbourhood[0]?.resolve(THEN);
    made.host.calls.neighbourhood[1]?.resolve(NOW);
    windowOf(made)?.resolve(
      changePage([nodeChange('modified', '1699995000000000', 'widgets', 'w1', '', CHECKOUT)]),
    );
    await settle();
    const { compare, scene } = made.model.getSnapshot();

    expect(compare.view.kind).toBe('ready');
    expect(scene?.nodes.map((drawn) => [drawn.label, drawn.mark])).toEqual([
      ['w1', 'changed'],
      ['s2', 'added'],
      ['s1', 'removed'],
    ]);
    expect(compare.rows?.rows).toHaveLength(1);
  });

  it('reads the later time as now when the route says live, follows it, and reads nothing of the single graph', async () => {
    const made = await opened({ params: { ...ROUTE, compare: 'live' } });

    expect(made.host.calls.neighbourhood.map((call) => call.request.at)).toEqual([A, '']);
    expect(windowOf(made)?.request.to).toBe('');
    expect(made.model.getSnapshot().following).toBe(true);
  });

  it('says the changes were cut when the history had more than the pages it reads, so that nothing drawn without a mark is called unchanged', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.neighbourhood[0]?.resolve(THEN);
    made.host.calls.neighbourhood[1]?.resolve(NOW);
    for (let page = 0; page < CHANGES_PAGES; page += 1) {
      windowOf(made)?.resolve(changePage([], [], `c${String(page)}`));
      await settle();
    }

    const { view } = made.model.getSnapshot().compare;
    expect(view.kind === 'ready' ? view.data.changesCut : undefined).toBe(true);
  });

  it('says a read that failed, and does not draw it as a comparison of nothing; it reads again on retry', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.neighbourhood[0]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().compare.view.kind).toBe('failed');
    expect(made.model.getSnapshot().graph.kind).toBe('failed');
    made.model.retry('graph');
    expect(made.host.calls.neighbourhood).toHaveLength(4);
    expect(made.model.getSnapshot().compare.view.kind).toBe('loading');
  });

  it('turns on with the earliest time of the range and the time the page shows, writes both to the route, and off keeps the later', async () => {
    const made = await drawn();
    made.model.setCompare(true);

    expect(made.routes.at(-1)).toMatchObject({ how: 'push', params: { compare: 'live' } });
    expect(typeof made.routes.at(-1)?.params.at).toBe('string');
    made.model.setCompare(false);
    expect(made.routes.at(-1)?.params.compare).toBeUndefined();
    expect(made.routes.at(-1)?.params.at).toBeUndefined();

    made.model.setWindow(A, B);
    expect(made.routes.at(-1)).toMatchObject({ how: 'replace', params: { at: A, compare: B } });
    made.model.setWindow(A, '1800000000000000');
    expect(made.routes.at(-1)).toMatchObject({
      how: 'replace',
      params: { at: A, compare: 'live' },
    });
  });

  it('reads the two versions of a resource that changed when it is selected, at each of the two times', async () => {
    const made = await compared();
    made.model.select({ kind: 'node', id: keyOf(CENTRE) });

    expect(made.host.calls.history.map((call) => call.request.to ?? null)).toEqual([
      '1699990000000001',
      '1699999000000001',
    ]);
    expect(made.model.getSnapshot().compare.detail.kind).toBe('loading');
    made.host.calls.history.at(-2)?.resolve(versions([version(A)]));
    made.host.calls.history
      .at(-1)
      ?.resolve(versions([version(B, '', { attributes: { phase: 'Running', restarts: 2 } })]));
    await settle();
    expect(made.model.getSnapshot().compare.detail).toMatchObject({ kind: 'ready' });
  });

  it.each(['live', B])(
    'marks a resource whose name holds another object at the later time as replaced, draws it so and compares none of its versions, up to %s',
    async (compare) => {
      const made = await opened({ params: { ...ROUTE, compare } });
      made.host.calls.neighbourhood[0]?.resolve(centreWith('old', 'historical'));
      made.host.calls.neighbourhood[1]?.resolve(centreWith('new', 'live'));
      windowOf(made)?.resolve(
        changePage([nodeChange('modified', '1699995000000000', 'widgets', 'w1', '', CHECKOUT)]),
      );
      await settle();
      made.model.select({ kind: 'node', id: keyOf(CENTRE) });
      await settle();

      const { compare: compared, scene } = made.model.getSnapshot();
      expect(
        compared.view.kind === 'ready'
          ? { replaced: [...compared.view.data.replaced], counts: compared.view.data.counts }
          : undefined,
      ).toEqual({
        replaced: [keyOf(CENTRE)],
        counts: { added: 0, removed: 0, changed: 0, replaced: 1, unknown: 0 },
      });
      expect(scene?.nodes).toMatchObject([
        { id: keyOf(CENTRE), mark: 'changed', stateLabel: 'Replaced' },
      ]);
      expect(compared.detail).toEqual({ kind: 'idle' });
      expect(made.host.calls.history).toHaveLength(0);
    },
  );

  it('selects on the graph what a row of the list of changes stands for, and the row of what is selected is the one that stands for it', async () => {
    const made = await compared();
    const [row] = made.model.getSnapshot().compare.rows?.rows ?? [];
    made.model.selectChange(row?.id ?? '');

    expect(made.model.getSnapshot().selection).toEqual({ kind: 'node', id: keyOf(CENTRE) });
    expect(made.model.getSnapshot().compare.selectedRowId).toBe(row?.id);
  });
});
