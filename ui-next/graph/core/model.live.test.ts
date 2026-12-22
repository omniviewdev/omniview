import { formatUnit } from '@omniviewdev/kit';
import type { GraphWatchDelta } from '@omniviewdev/runtime/models';
import { graphLenses, typeVisualKey, type VisualReader, type VisualStyle } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it, vi } from 'vitest';
import { createGraphDouble, deltaOf, LIVE_STATE, LOADING_STATE, NO_CHANGES } from '../../testing/graphDouble';
import { paramsOf } from '../route';
import { address, catalogOf, changePage, changes, connection, coverageResult, edge, edgeChange, fakeConnections, fakeKinds, fakeMemory, fakeRecorded, fakeTimers, HOST_FACTS, info, keyOf, match, matches, neighbourhood, node, nodeChange, opened, PLUGIN, recording, REQUEST, scanned, settle, STATUS_SINCE, version, versions, world, type World, CHOSE_RINGS } from '../testing';
import { CHANGES_PAGE, CHANGES_PAGES, createGraphModel, FACTS_GAP_MS, FIND_PAGE, FIND_READ, HISTORY_PAGE, UPDATING_AFTER_MS, UPDATING_LEAST_MS } from './model';
import { createWindowMemory } from './windowMemory';

// A page that follows the history reads it when the host says that it changed and on no other cause. The host here is a client that counts every call and answers when the test says; the clock is the test's, and ten minutes of it pass with the host saying
// nothing. What is counted is what the page asks of the history: at most one read of a part at a time, and one more when signals came while it ran, however many.

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = address('widgets', 'w1', CHECKOUT);
const READ = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1), node('sprockets', 's2', 1, 'removed')], [edge(0, 1), edge(0, 2)]);
const BIGGER = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1), node('sprockets', 's2', 1, 'removed'), node('sprockets', 's3', 1)], [edge(0, 1), edge(0, 2), edge(0, 3)]);
const OBSERVED = [{ population: { type: 'widgets', scope: 'region=checkout' }, firstObserved: '1', observedSince: '1', gaps: [] }];
const TEN_MINUTES = 10 * 60 * 1000;
const QUIET = { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '', beforeHistoryStart: false, skipped: [] };
/** The binding of the feed of the resource that is shown, and not of the connection's. */
const ofTheResource = (binding: { readonly request: unknown }): boolean => typeof binding.request === 'object' && binding.request !== null && 'target' in binding.request;

/** The fake clock's start, in milliseconds, and an instant `after` milliseconds from it, as the history writes one (microseconds). */
const START = 1_700_000_000_000;
const instant = (after: number): string => String((START + after) * 1000);

/** An answer with the instant it is complete up to. */
const settledAt = <Read extends Record<string, unknown>>(read: Read, after: number): Read & { readonly settled: string } => ({ ...read, settled: instant(after) });

/** How many calls the page has made to the host's history, by what it read. */
const counts = (made: World): Record<string, number> => Object.fromEntries(Object.entries(made.host.calls).map(([name, list]) => [name, list.length]));

/** A page drawn and its axis read, all as of `settled` milliseconds after the clock started: the neighbourhood, the changes (one, at 500) and the coverage are answered. */
async function followed(options: Parameters<typeof world>[0] = {}, settled = 1_000, read = READ): Promise<World & { readonly detach: () => void }> {
  const made = await opened(options);
  made.host.calls.neighbourhood[0]?.resolve(settledAt(read, settled));
  await settle();
  // The feed is bound once the graph is read, and its first page is covered by no read that began before it: the graph is read once more, with the feed bound.
  made.host.calls.neighbourhood[1]?.resolve(settledAt(read, settled));
  await settle();
  made.host.calls.changes[0]?.resolve(settledAt(changes([instant(500)]), settled));
  made.host.calls.coverage.at(-1)?.resolve(settledAt(coverageResult(OBSERVED), settled));
  await settle();
  return made;
}

/** The read of the changes between the two times of a comparison, apart from the axis's own. */
const windowOf = (made: World) => made.host.calls.changes.filter((call) => call.request.limit === 0).at(-1);

const tells = (made: World, flags: { readonly data?: boolean; readonly recording?: boolean } = { data: true }): void => {
  made.signal(flags);
};

/** The host says the history changed and the graph read for it answers with `read` as of `after` ms: the changes after the ones held are read once it has, since it says whether a resource came or went. */
const refreshed = async (made: World, after: number, read = READ): Promise<void> => {
  tells(made);
  made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(read, after));
  await settle();
};

describe('the resolved visuals of a neighbourhood', () => {
  const centreKey = typeVisualKey(PLUGIN, 'widgets');
  const nextKey = typeVisualKey(PLUGIN, 'sprockets');
  const preset = { ...graphLenses.dependencies, id: 'acme.downstream', label: 'Downstream' };
  const target = { provider: PLUGIN, type: 'sprockets' };

  function page(params = paramsOf(REQUEST)) {
    const host = createGraphDouble();
    const styles = new Map<string, VisualStyle>();
    const listeners = new Map<string, () => void>();
    const subscribed: string[] = [];
    const graphVisuals: VisualReader = {
      get: (key) => styles.get(key),
      subscribe: (key, listener) => {
        subscribed.push(key);
        listeners.set(key, listener);
        return () => {
          listeners.delete(key);
        };
      },
    };
    const clock = fakeTimers();
    const model = createGraphModel({
      history: host.reads, graphVisuals,
      kinds: fakeKinds().port, connections: fakeConnections().source, recorded: fakeRecorded().source,
      writeRoute: vi.fn(), memory: fakeMemory(CHOSE_RINGS), window: createWindowMemory(),
      clock: { now: () => START, tick: () => 0 }, timers: clock.timers,
    }, params);
    host.bindings.drive(model);
    return { model, host, styles, listeners, subscribed, calls: host.calls.neighbourhood, advance: clock.advance };
  }

  it('uses only known types on the next read and draws the recorded facts without a read loop', async () => {
    const { model, host, styles, listeners, subscribed, calls } = page();
    styles.set(centreKey, { id: 1, graph: { lenses: [preset] } });
    styles.set(nextKey, { id: 2, graph: {
      lenses: [{ ...preset, id: 'acme.neighbour' }],
      types: [{ target, when: [{ field: 'owner', op: 'present' }], chips: [{ fact: 'elapsed', format: 'duration', attentionAbove: 1000 }] }],
    } });
    model.setProjection(undefined, true, 'flow');
    const detach = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    expect(listeners.size).toBe(0);
    expect(calls[0]?.request.attributes).toEqual(['status', 'statusRole', ...HOST_FACTS, STATUS_SINCE]);
    calls[0]?.resolve(READ);
    await settle();
    // The types of the answer say which facts their packs hint: they are asked once, and asking does not loop.
    expect(calls).toHaveLength(2);
    expect(calls[1]?.request.attributes).toEqual(['status', 'statusRole', 'owner', 'elapsed', ...HOST_FACTS, STATUS_SINCE]);
    expect(model.getSnapshot().graphLensChoices.map(({ id }) => id)).toContain(preset.id);
    expect(model.getSnapshot().graphLensChoices.map(({ id }) => id)).not.toContain('acme.neighbour');
    const id = keyOf(address('sprockets', 's1'));
    model.select({ kind: 'node', id });
    expect(model.getSnapshot().scene?.nodes.find((item) => item.id === id)?.chips).toBeUndefined();
    expect(calls).toHaveLength(2);

    calls[1]?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), { ...node('sprockets', 's1', 1), attributes: { owner: true, elapsed: 1250 } }], [edge(0, 1)]));
    await settle();
    const drawn = model.getSnapshot();
    expect(drawn.scene?.nodes.find((item) => item.id === id)?.chips).toEqual([{ id: 'elapsed', text: formatUnit(1.25, 'seconds'), tone: 'warning' }]);
    expect(drawn.inspector).toMatchObject({ kind: 'node', node: { id, attributes: { owner: true, elapsed: 1250 } } });
    expect(subscribed).toEqual([centreKey, nextKey]);
    expect(calls).toHaveLength(2);

    // Removing the pack while the next read runs clears the scene immediately and cancels its obsolete projection.
    host.bindings.signal({ data: true });
    styles.delete(nextKey);
    listeners.get(nextKey)?.();
    expect(calls[2]?.cancelled()).toBe(true);
    expect(calls[3]?.request.attributes).toEqual(['status', 'statusRole', ...HOST_FACTS, STATUS_SINCE]);
    expect(model.getSnapshot().scene?.nodes.find((item) => item.id === id)?.chips).toBeUndefined();
    expect(model.getSnapshot().selection).toEqual({ kind: 'node', id });
    calls[3]?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]));
    calls[2]?.resolve(READ);
    await settle();
    expect([...listeners.keys()]).toEqual([centreKey]);
    expect(calls).toHaveLength(4);
    detach();
    expect(listeners.size).toBe(0);
  });

  it('asks once more for the facts that the types of an answer hint, at a fixed instant too, and for no more than that answers', async () => {
    const { model, host, styles, calls } = page({ ...paramsOf(REQUEST), at: instant(-1000) });
    styles.set(nextKey, { id: 2, graph: { types: [{ target, chips: [{ fact: 'owner' }] }] } });
    model.setProjection(undefined, false, 'flow');
    const detach = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    expect(calls[0]?.request.attributes, 'a flow asks for the facts of the host, at a fixed instant too').toEqual(HOST_FACTS);
    calls[0]?.resolve(READ);
    await settle();
    expect(calls).toHaveLength(2);
    expect(calls[1]?.request.attributes).toEqual(['owner', ...HOST_FACTS]);
    calls[1]?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), { ...node('sprockets', 's1', 1), attributes: { owner: 'East' } }], [edge(0, 1)]));
    await settle();
    expect(calls).toHaveLength(2);
    expect(model.getSnapshot().scene?.nodes.find((item) => item.id === keyOf(address('sprockets', 's1')))?.chips).toEqual([{ id: 'owner', text: 'East' }]);
    detach();
  });

  it('learns the types that a read again brings, and asks once for the facts their packs hint', async () => {
    const { model, host, styles, calls, advance } = page();
    styles.set(typeVisualKey(PLUGIN, 'gadgets'), { id: 3, graph: { types: [{ target: { provider: PLUGIN, type: 'gadgets' }, chips: [{ fact: 'owner' }] }] } });
    model.setProjection(undefined, false, 'flow');
    const detach = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    calls[0]?.resolve(settledAt(READ, 1_000));
    await settle();
    expect(calls).toHaveLength(1);

    // A flow carries facts, so a change is read again (once the gap since the last read has gone by) and never applied to what is held.
    host.bindings.more(deltaOf({ nodes: [nodeChange('added', instant(2_000), 'gadgets', 'g1')], edges: [edgeChange('added', instant(2_000), ['sprockets', 's1'], ['gadgets', 'g1'])] }));
    advance(FACTS_GAP_MS);
    expect(calls).toHaveLength(2);
    calls[1]?.resolve(settledAt(neighbourhood([...READ.nodes, node('gadgets', 'g1', 2)], [...READ.edges, edge(1, 3)]), 2_000));
    await settle();
    expect(model.getSnapshot().scene?.nodes.map(({ label }) => label).sort()).toEqual(['g1', 's1', 's2', 'w1']);
    expect(calls, 'and the facts of the type it brought are asked once').toHaveLength(3);
    expect(calls[2]?.request.attributes).toEqual(['owner', ...HOST_FACTS]);
    detach();
  });

  it('keeps a chosen pack preset while the centre changes, and takes it again once a read offers it', async () => {
    const { model, host, styles, calls } = page();
    styles.set(centreKey, { id: 1, graph: { lenses: [preset] } });
    styles.set(typeVisualKey(PLUGIN, 'gadgets'), { id: 3, graph: { lenses: [preset] } });
    const detach = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    calls[0]?.resolve(READ);
    await settle();
    const offered = model.getSnapshot().graphLensChoices.find(({ id }) => id === preset.id);
    expect(offered).toBeDefined();
    model.setProjection(offered, false);
    expect(model.getSnapshot().projection).toEqual({ layout: 'flow', lens: offered, status: false });

    model.setRoute(paramsOf({ ...REQUEST, resource: address('gadgets', 'g1') }));
    expect(model.getSnapshot().projection, 'the preset waits for what the new centre offers').toEqual({ layout: 'flow', lens: undefined, status: false });
    calls.at(-1)?.resolve(neighbourhood([node('gadgets', 'g1', 0, 'live')]));
    await settle();
    expect(model.getSnapshot().projection.lens?.id).toBe(preset.id);
    detach();
  });

  it('follows only the centre in rings, replaces a chosen preset on reload and releases keys while hidden', async () => {
    const { model, host, styles, listeners, subscribed, calls } = page({ ...paramsOf(REQUEST), at: instant(-1000) });
    styles.set(centreKey, { id: 1, graph: { lenses: [preset] } });
    styles.set(nextKey, { id: 2, graph: { types: [{ target, form: 'dot' }] } });
    const detach = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    calls[0]?.resolve(neighbourhood([...READ.nodes, node('unknown', 'unread', 1, 'live', [], true)], READ.edges));
    await settle();
    expect([...listeners.keys()]).toEqual([centreKey]);
    const id = keyOf(address('sprockets', 's1'));
    expect(model.getSnapshot().scene?.nodes.find((item) => item.id === id)?.form).toBeUndefined();
    model.setProjection(model.getSnapshot().graphLensChoices.find((choice) => choice.id === preset.id), false);
    expect(subscribed).toEqual([centreKey, nextKey]);
    expect(model.getSnapshot().scene?.nodes.find((item) => item.id === id)?.form).toBe('dot');
    expect(model.getSnapshot().scene?.direction).toBe('down');

    styles.set(centreKey, { id: 3, graph: { lenses: [{ ...preset, direction: 'right' }] } });
    listeners.get(centreKey)?.();
    expect(model.getSnapshot().scene?.direction).toBe('right');
    expect(calls, 'choosing a flow asked once for the facts of the host, and a lens that changed asks for no other').toHaveLength(2);
    expect(calls[1]?.request.attributes).toEqual(HOST_FACTS);
    detach();
    expect(listeners.size).toBe(0);
    styles.clear();
    const stop = model.attach();
    expect(model.getSnapshot().graphLensChoices).not.toContainEqual(expect.objectContaining({ id: preset.id }));
    expect(model.getSnapshot().scene?.nodes.find((item) => item.id === id)?.form).toBeUndefined();
    expect(calls[1]?.cancelled(), 'a hidden tab cancels the read that was running').toBe(true);
    expect(calls, 'and resumes it when shown').toHaveLength(3);
    expect(calls[2]?.request.attributes).toEqual(HOST_FACTS);

    // Enabling a pack at a fixed instant asks once for the new facts, which replaces the read that runs. A hidden tab cancels that read and resumes it when shown.
    styles.set(nextKey, { id: 4, graph: { types: [{ target, chips: [{ fact: 'owner' }] }] } });
    listeners.get(nextKey)?.();
    expect(calls[2]?.cancelled()).toBe(true);
    expect(calls[3]?.request.attributes).toEqual(['owner', ...HOST_FACTS]);
    stop();
    expect(calls[3]?.cancelled()).toBe(true);
    const close = model.attach();
    expect(calls[4]?.request.attributes).toEqual(['owner', ...HOST_FACTS]);
    calls[4]?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), { ...node('sprockets', 's1', 1), attributes: { owner: 'East' } }], [edge(0, 1)]));
    await settle();
    expect(model.getSnapshot().scene?.nodes.find((item) => item.id === id)?.chips).toEqual([{ id: 'owner', text: 'East' }]);
    expect(calls).toHaveLength(5);
    model.setView('query');
    expect(listeners.size).toBe(0);
    close();
  });

  it('uses the union of known types at both ends of a comparison and forgets them when the centre changes', async () => {
    const { model, host, styles, listeners, calls } = page({ ...paramsOf(REQUEST), at: instant(-1000), compare: 'live' });
    const facts = Array.from({ length: 16 }, (_, index) => `field${index}`);
    styles.set(nextKey, { id: 1, graph: { types: facts.map((fact) => ({ target, chips: [{ fact }] })) } });
    model.setProjection(undefined, true, 'flow');
    const detach = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    calls[0]?.resolve(READ);
    calls[1]?.resolve(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]));
    host.calls.changes.find(({ request }) => request.limit === 0)?.resolve(changePage());
    await settle();
    // What the two answers say of their types is asked for once, at both ends.
    const bounded = ['status', 'statusRole', ...facts.slice(0, 14)];
    expect(calls).toHaveLength(4);
    expect(calls[2]?.request.attributes).toEqual(bounded);
    expect(calls[3]?.request.attributes).toEqual(bounded);
    expect(host.calls.changes.at(-1)?.request).not.toHaveProperty('attributes');

    model.setRoute(paramsOf({ ...REQUEST, resource: address('gadgets', 'g1') }));
    expect(calls[2]?.cancelled()).toBe(true);
    expect(calls[3]?.cancelled()).toBe(true);
    expect(calls[4]?.request.attributes).toEqual(['status', 'statusRole', ...HOST_FACTS, STATUS_SINCE]);
    expect(listeners.size).toBe(0);
    detach();
  });
});

describe('a page that the host tells nothing', () => {
  it('reads nothing in ten minutes of Explore: not the graph, the axis, the details of what is selected, nor what the host records', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();

    const before = counts(made);
    made.advance(TEN_MINUTES);

    expect(counts(made)).toEqual(before);
    expect(made.timers.pending(), 'no timer waits to read').toBe(0);
  });

  it('reads nothing in ten minutes of a comparison that ends now, nor of one that ends at a time', async () => {
    const ROUTE = { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), at: instant(-3_600_000) };
    for (const compare of ['live', instant(-1_800_000)]) {
      const made = await opened({ params: { ...ROUTE, compare } });
      made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 0));
      made.host.calls.neighbourhood[1]?.resolve(settledAt(READ, 1_000));
      windowOf(made)?.resolve(settledAt(changePage(), 1_000));
      await settle();

      const before = counts(made);
      made.advance(TEN_MINUTES);
      expect(counts(made), compare).toEqual(before);
    }
  });

  it('reads nothing in ten minutes of the History view, nor of the Query view', async () => {
    const listed = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), view: 'history' } });
    listed.host.calls.history[0]?.resolve(versions([version('1000')]));
    listed.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();
    const before = counts(listed);
    listed.advance(TEN_MINUTES);
    expect(counts(listed)).toEqual(before);

    const inQuery = await opened({ params: { plugin: PLUGIN, connection: 'north', view: 'query' } });
    inQuery.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    const held = counts(inQuery);
    inQuery.advance(TEN_MINUTES);
    expect(counts(inQuery)).toEqual(held);
  });

  it('reads nothing of the past by itself, and nothing for a signal either', async () => {
    const made = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), at: instant(-3_600_000) } });
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 0));
    made.host.calls.changes[0]?.resolve(settledAt(changes([]), 0));
    made.host.calls.coverage.at(-1)?.resolve(settledAt(coverageResult(OBSERVED), 0));
    await settle();

    const before = counts(made);
    tells(made);
    tells(made);
    made.advance(TEN_MINUTES);
    expect(counts(made)).toEqual(before);
    expect(made.model.getSnapshot().following).toBe(false);
  });
});

describe('a signal that the history changed', () => {
  it('reads the graph, the coverage and the versions of what is selected again, once each, and the changes once the graph has answered, drawing the last until the new come', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();
    const before = counts(made);

    tells(made);

    expect(counts(made), 'the changes wait for the graph, which says whether a resource came or went').toEqual({ ...before, neighbourhood: before.neighbourhood + 1, coverage: before.coverage + 1, history: before.history + 1 });
    expect(made.model.getSnapshot().scene?.nodes, 'the last graph stays drawn').toHaveLength(3);
    expect(made.model.getSnapshot().details, 'and what was said of the resource').toMatchObject({ kind: 'ready' });

    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(BIGGER, 4_000));
    await settle();
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(4);
    expect(made.host.calls.changes, 'a resource came: one read of the whole range').toHaveLength(before.changes + 1);
    expect(made.host.calls.changes.at(-1)?.request.from).not.toBe(instant(1_000));
    expect(made.host.calls.changes.at(-1)?.request.to).not.toBe('');
  });

  it('reads the changes after the instant the ones it holds are complete up to, and joins them: the bars of the range are not read again', async () => {
    const made = await followed();
    expect(made.host.calls.changes[0]?.request).toMatchObject({ limit: CHANGES_PAGE, cursor: '' });

    await refreshed(made, 4_000);

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request).toMatchObject({ from: instant(1_000), to: '', limit: CHANGES_PAGE, cursor: '' });
    made.host.calls.changes[1]?.resolve(settledAt(changes([instant(2_000), instant(3_000)]), 4_000));
    await settle();

    expect(made.model.getSnapshot().axis.changeTimes).toEqual([BigInt(instant(500)), BigInt(instant(2_000)), BigInt(instant(3_000))]);
    expect(made.model.getSnapshot().axis.changes).toBe('ready');

    await refreshed(made, 5_000);
    expect(made.host.calls.changes[2]?.request).toMatchObject({ from: instant(4_000) });
  });

  it('replaces what it held after the instant it was complete up to: a change it saw before it was settled is the new read’s to say, and is held once', async () => {
    const made = await followed();
    // The first read held a change at 500 and, past what was settled, one at 1,500.
    made.advance(0);
    await refreshed(made, 2_000);
    made.host.calls.changes[1]?.resolve(settledAt(changes([instant(1_500)]), 2_000));
    await settle();
    await refreshed(made, 3_000);
    made.host.calls.changes[2]?.resolve(settledAt(changes([instant(1_500), instant(2_500)]), 3_000));
    await settle();

    expect(made.model.getSnapshot().axis.changeTimes).toEqual([BigInt(instant(500)), BigInt(instant(1_500)), BigInt(instant(2_500))]);
  });

  it('is one more read, however many came while one was in flight: nothing piles up', async () => {
    const made = await followed();
    tells(made);
    const slow = made.host.calls.neighbourhood.at(-1);
    expect(made.host.calls.neighbourhood).toHaveLength(3);

    for (let signal = 0; signal < 25; signal += 1) {
      tells(made);
    }

    expect(made.host.calls.neighbourhood, 'one read at a time').toHaveLength(3);
    expect(made.host.calls.coverage.filter((call) => !call.cancelled())).toHaveLength(2);
    expect(slow?.cancelled()).toBe(false);

    slow?.resolve(settledAt(READ, 2_000));
    await settle();
    expect(made.host.calls.neighbourhood, 'and one more for all that came').toHaveLength(4);

    made.host.calls.neighbourhood[3]?.resolve(settledAt(READ, 3_000));
    await settle();
    expect(made.host.calls.neighbourhood, 'nothing came since').toHaveLength(4);
  });

  it('reads the changes once the graph has answered, however slow it is, and for all the signals that came meanwhile: the coverage and the versions do not wait for it', async () => {
    const made = await followed();
    tells(made);
    tells(made);
    tells(made);

    expect(made.host.calls.coverage.filter((call) => !call.cancelled()), 'the coverage is read again at once').toHaveLength(2);
    expect(made.host.calls.changes, 'the changes wait for the graph').toHaveLength(1);
    made.host.calls.neighbourhood[2]?.resolve(settledAt(READ, 3_000));
    await settle();

    expect(made.host.calls.changes, 'one read of what came after theirs, for all of them').toHaveLength(2);
    expect(made.host.calls.neighbourhood, 'and the graph is read once more for what came while it ran').toHaveLength(4);
  });

  it('keeps the graph that is drawn, says the last read failed, and asks again at the next signal, and not before', async () => {
    const made = await followed();
    tells(made);
    made.host.calls.neighbourhood[2]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', stale: { kind: 'other' } });
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);
    made.advance(TEN_MINUTES);
    expect(made.host.calls.neighbourhood, 'a failed read is not asked again by the clock').toHaveLength(3);

    tells(made);
    expect(made.host.calls.neighbourhood).toHaveLength(4);
    made.host.calls.neighbourhood[3]?.resolve(settledAt(READ, 5_000));
    await settle();
    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', stale: undefined });
  });

  it('keeps the answer it holds when the read again says the same, so that nothing that is drawn is made again', async () => {
    const made = await followed();
    const before = made.model.getSnapshot().scene;

    tells(made);
    made.host.calls.neighbourhood[2]?.resolve(settledAt(READ, 5_000));
    await settle();

    expect(made.model.getSnapshot().scene, 'the same scene, not an equal one').toBe(before);
    expect(made.model.getSnapshot().now, 'and the page is as of what the answer says').toBe(instant(5_000));
  });

  it('keeps the projection on a live read and redraws when only a fact changed', async () => {
    const made = await followed();
    made.model.setProjection({ ...graphLenses.ownership, groupBy: [{ by: 'fact', name: 'team' }] }, false);
    const read = (team: string) => neighbourhood([{ ...node('widgets', 'w1', 0, 'live', CHECKOUT), attributes: { team } }]);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(read('East'), 2_000));
    await settle();
    expect(made.model.getSnapshot().scene?.groups).toMatchObject([{ label: expect.stringContaining('East') }]);

    await refreshed(made, 3_000, read('West'));
    expect(made.host.calls.neighbourhood.at(-1)?.request.attributes).toEqual(['team', ...HOST_FACTS]);
    expect(made.model.getSnapshot().scene?.groups).toMatchObject([{ label: expect.stringContaining('West') }]);
  });

  it('hears what the host says of what it follows and of nothing else: the changes of another connection tell it nothing', async () => {
    const made = await followed({ connections: [connection('north'), connection('south')] });
    const before = counts(made);

    made.model.hearFeed({ source: 'graph', read: 'changes', request: { connections: [{ pluginID: PLUGIN, connection: 'south' }], from: '1', limit: 1 } }, { data: { first: NO_CHANGES, deltas: [deltaOf()] }, state: LIVE_STATE });
    expect(counts(made)).toEqual(before);
  });

  it('does not read what it follows when the host says only what it records of the connection changed, but reads what it records, the whole range of the changes and the graph', async () => {
    const made = await followed();
    const before = counts(made);

    tells(made, { recording: true });

    expect(counts(made).info).toBe(before.info + 1);
    expect(made.host.calls.info.at(-1)?.request).toEqual({ pluginID: PLUGIN, route: { connection: 'north' } });
    expect(made.host.calls.changes.at(-1)?.request, 'the whole range, not what came after the last').toMatchObject({ from: expect.not.stringMatching(/^1700000001000000$/u) as string });
    expect(counts(made).neighbourhood).toBe(before.neighbourhood + 1);
  });

  it('does not ask what the host records of the connection when it says only that the history changed', async () => {
    const made = await followed();
    const before = counts(made).info;

    tells(made);

    expect(counts(made).info).toBe(before);
  });
});

describe('the changes of the axis', () => {
  it('are read whole again when the range is another: another preset, the steps, or the resource', async () => {
    const made = await followed();
    made.model.setPreset('24h');

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request.to, 'a read of the whole range names where it ends').not.toBe('');
    expect(made.host.calls.changes[1]?.request.from).not.toBe(instant(1_000));
  });

  it('are read whole again when what came after them cannot be joined to them: the host cut it, dated nothing, or found a change after a gap', async () => {
    const cut = await followed();
    await refreshed(cut, 2_000);
    cut.host.calls.changes[1]?.resolve(changePage([nodeChange('modified', instant(2_000), 'widgets', 'w1')], [], 'more'));
    await settle();
    expect(cut.host.calls.changes, 'the tail was cut: the range is read whole').toHaveLength(3);
    expect(cut.host.calls.changes[2]?.request.from).not.toBe(instant(1_000));
    expect(cut.host.calls.changes[2]?.request.limit).toBe(CHANGES_PAGE);
    expect(cut.model.getSnapshot().axis.changes, 'the bars drawn stay while it is read').toBe('ready');
    expect(cut.model.getSnapshot().axis.changeTimes).toEqual([BigInt(instant(500))]);

    const gap = await followed();
    await refreshed(gap, 2_000);
    gap.host.calls.changes[1]?.resolve(settledAt(changes([instant(2_000)], '', instant(1_500)), 3_000));
    await settle();
    expect(gap.host.calls.changes, 'a change found after a gap has no time of its own').toHaveLength(3);

    const unsaid = await opened();
    unsaid.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    unsaid.host.calls.changes[0]?.resolve(changes([instant(500)]));
    await settle();
    unsaid.host.calls.neighbourhood[1]?.resolve(settledAt(READ, 1_000));
    await settle();
    await refreshed(unsaid, 2_000);
    expect(unsaid.host.calls.changes, 'the first read named no instant: the range is read whole').toHaveLength(2);
    expect(unsaid.host.calls.changes[1]?.request.limit).toBe(CHANGES_PAGE);
    expect(unsaid.host.calls.changes[1]?.request.to).not.toBe('');
  });

  it('are read whole again when the host went back: what came after them says it is complete up to before they were', async () => {
    const made = await followed();
    await refreshed(made, 2_000);
    made.host.calls.changes[1]?.resolve(settledAt(changes([instant(2_000)]), 500));
    await settle();

    expect(made.host.calls.changes).toHaveLength(3);
  });

  it('keep what they hold of a range that was cut, and are not read again for a signal: what came after would not be in it', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();
    for (let page = 0; page < CHANGES_PAGES; page += 1) {
      made.host.calls.changes[page]?.resolve({ ...settledAt(changes([instant(page)], `cursor-${String(page)}`), 1_000) });
      await settle();
    }

    const before = made.host.calls.changes.length;
    tells(made);
    expect(made.host.calls.changes).toHaveLength(before);
    expect(made.model.getSnapshot().axis).toMatchObject({ changes: 'ready', changesCut: true });
  });

  it('draw the bars of the range as it slides, with no read: the right end is the page’s instant', async () => {
    const made = await followed();
    const before = made.model.getSnapshot().axis.range;

    tells(made);
    made.host.calls.neighbourhood[2]?.resolve(settledAt(READ, 60_000));
    made.host.calls.changes[1]?.resolve(settledAt(changes([]), 60_000));
    await settle();
    const after = made.model.getSnapshot().axis.range;

    expect(BigInt(after.to) - BigInt(before.to)).toBe(59_000_000n);
    expect(made.host.calls.changes, 'one read of what came after, none for the range').toHaveLength(2);
  });

  it('are read once more for the person asking again, and keep the bars of the range while it is read', async () => {
    const made = await followed();
    made.model.retry('changes');

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.model.getSnapshot().axis.density).toBeDefined();
    expect(made.model.getSnapshot().axis.changes).toBe('loading');
  });
});

describe('the time axis, collapsed to its readout', () => {
  it('reads nothing of the axis, for a signal or at all, and reads the changes and the coverage once when it is shown again', async () => {
    const made = await followed();
    made.model.setAxisHidden(true);
    expect(made.model.getSnapshot().axis, 'what is not drawn is not held').toMatchObject({ changes: 'idle', coverage: 'idle', density: undefined, bands: undefined });
    const before = counts(made);

    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(BIGGER, 4_000));
    await settle();
    tells(made);
    made.advance(TEN_MINUTES);
    expect(counts(made), 'the graph is read again for each signal, the axis is not').toEqual({ ...before, neighbourhood: before.neighbourhood + 2 });
    expect(made.timers.pending()).toBe(0);

    made.model.setAxisHidden(false);
    expect(counts(made), 'shown: one read of each, and of the whole range').toEqual({ ...before, neighbourhood: before.neighbourhood + 2, changes: before.changes + 1, coverage: before.coverage + 1 });
    expect(made.host.calls.changes.at(-1)?.request).toMatchObject({ limit: CHANGES_PAGE, cursor: '' });
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(BIGGER, 5_000));
    made.host.calls.changes.at(-1)?.resolve(settledAt(changes([instant(500)]), 5_000));
    made.host.calls.coverage.at(-1)?.resolve(settledAt(coverageResult(OBSERVED), 5_000));
    await settle();
    expect(made.model.getSnapshot().axis).toMatchObject({ changes: 'ready', coverage: 'ready' });
  });

  it('is not read at all by a page opened with it collapsed, until it is shown', async () => {
    const made = await opened({ memory: { axisHidden: true } });
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();
    made.advance(TEN_MINUTES);
    expect(counts(made), 'the graph, and once more for the first page of the feed, which no read that began before it covers').toMatchObject({ neighbourhood: 2, changes: 0, coverage: 0 });

    made.model.setAxisHidden(false);
    expect(counts(made)).toMatchObject({ changes: 1, coverage: 1 });
  });

  it('ends the reads of the axis that are in flight when it is collapsed, and draws no answer of them', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();

    made.model.setAxisHidden(true);
    expect(made.host.calls.changes.every((call) => call.cancelled())).toBe(true);
    expect(made.host.calls.coverage.every((call) => call.cancelled())).toBe(true);
    made.host.calls.changes[0]?.resolve(settledAt(changes([instant(500)]), 1_000));
    made.host.calls.coverage.at(-1)?.resolve(settledAt(coverageResult(OBSERVED), 1_000));
    await settle();

    expect(made.model.getSnapshot().axis).toMatchObject({ changes: 'idle', coverage: 'idle' });
  });

  it('reads the bands of a time in the past, which the banner and the canvas say, and its bars only when it is shown', async () => {
    const made = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), at: instant(-3_600_000) }, memory: { axisHidden: true } });
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 0));
    await settle();
    made.host.calls.coverage.at(-1)?.resolve(settledAt(coverageResult(OBSERVED), 0));
    await settle();
    expect(made.model.getSnapshot().axis, 'the bands are read, the bars are not').toMatchObject({ coverage: 'ready', changes: 'idle' });
    expect(made.model.getSnapshot().axis.bands).toBeDefined();
    const before = counts(made);
    expect(before.changes).toBe(0);

    tells(made);
    made.advance(TEN_MINUTES);
    expect(counts(made), 'a time in the past is not read again for a signal').toEqual(before);

    made.model.setAxisHidden(false);
    expect(counts(made), 'shown: the bars are read, the bands are held').toEqual({ ...before, changes: 1 });
  });
});

describe('the instant a page that follows now is as of', () => {
  it('is what the last answer says it is complete up to, and moves when the page reads and never by itself', async () => {
    const made = await followed({}, 7_000);
    expect(made.model.getSnapshot().now).toBe(instant(7_000));

    made.advance(TEN_MINUTES);
    expect(made.model.getSnapshot().now, 'the clock moved on, and the page did not').toBe(instant(7_000));

    tells(made);
    made.host.calls.neighbourhood[2]?.resolve(settledAt(READ, TEN_MINUTES + 2_000));
    await settle();
    expect(made.model.getSnapshot().now).toBe(instant(TEN_MINUTES + 2_000));
  });

  it('is the clock at the answer when the answer says no instant', async () => {
    const made = await opened();
    made.advance(3_000);
    made.host.calls.neighbourhood[0]?.resolve(READ);
    await settle();

    expect(made.model.getSnapshot().now).toBe(instant(3_000));
  });

  it('is the end of the range of the axis, and the bars after it are not drawn', async () => {
    const made = await followed({}, 2_000);

    expect(made.model.getSnapshot().axis.range.to).toBe(instant(2_000));
  });

  it('follows now only while the page is told: live, and showing now', async () => {
    const made = await followed();
    expect(made.model.getSnapshot().following).toBe(true);

    made.bindings.live(false);
    expect(made.model.getSnapshot().following).toBe(false);
    expect(made.model.getSnapshot().live).toBe(false);
    made.bindings.live(true);
    expect(made.model.getSnapshot().following).toBe(true);
  });
});

describe('a page that is hidden, and one that is not told', () => {
  it('holds no read and no timer while it is hidden, whatever the host says, and reads once when it is shown again', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();
    made.detach();
    expect(made.bindings.held(), 'a page that is hidden follows nothing').toEqual([]);

    const before = counts(made);
    tells(made);
    made.advance(TEN_MINUTES);
    expect(counts(made), 'hidden: nothing is read').toEqual(before);
    expect(made.timers.pending()).toBe(0);

    made.attach();
    expect(counts(made), 'shown: one read of each part, the access among them, and the graph once, for the first page of the feed that it binds again, which no read that began before it covers').toEqual({
      ...before,
      info: before.info + 1,
      neighbourhood: before.neighbourhood + 1,
      coverage: before.coverage + 1,
      history: before.history + 1,
    });
    expect(made.model.getSnapshot().scene?.nodes, 'the graph is drawn as it was while it is read').toHaveLength(3);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 1_000));
    await settle();
    expect(counts(made).changes, 'what came after the graph is read once it has answered').toBe(before.changes + 1);
  });

  it('reads nothing by a signal while it is not live, says so, and reads each part once when it is live again', async () => {
    const made = await followed();
    made.bindings.live(false);
    expect(made.model.getSnapshot().live).toBe(false);

    const before = counts(made);
    tells(made);
    tells(made);
    made.advance(TEN_MINUTES);
    expect(counts(made), 'not live: nothing is read').toEqual(before);

    made.bindings.live(true);
    expect(made.model.getSnapshot().live).toBe(true);
    expect(counts(made), 'live again: one read of each part for all that was missed, and the changes when the graph has answered').toEqual({ ...before, neighbourhood: before.neighbourhood + 1, coverage: before.coverage + 1 });
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 5_000));
    await settle();
    expect(made.host.calls.changes).toHaveLength(before.changes + 1);
  });

  it('reads what it must to draw something when it is shown while it is not live, and then waits to be told', async () => {
    const made = world();
    made.bindings.live(false);
    made.attach();
    made.host.calls.info[0]?.resolve(info());
    await settle();
    expect(made.host.calls.neighbourhood, 'a first read is not a read again').toHaveLength(1);
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();

    const before = counts(made);
    made.advance(TEN_MINUTES);
    expect(counts(made)).toEqual(before);
    expect(made.model.getSnapshot().live).toBe(false);
  });

  it('waits to be told when it is shown again while it is not live, drawing what it has', async () => {
    const made = await followed();
    made.detach();
    made.bindings.live(false);
    const before = counts(made);

    made.attach();
    expect(counts(made), 'nothing is read until the host tells the page').toEqual(before);
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);

    made.bindings.live(true);
    expect(counts(made).neighbourhood).toBe(before.neighbourhood + 1);
  });
});

describe('what says that the graph is being updated', () => {
  /** What the page said of being updated, each time it changed. */
  const updatingLog = (made: World): boolean[] => {
    const log: boolean[] = [made.model.getSnapshot().updating];
    made.model.subscribe(() => {
      const { updating } = made.model.getSnapshot();
      if (log.at(-1) !== updating) {
        log.push(updating);
      }
    });
    return log;
  };

  it('is not said of a read that is over before UPDATING_AFTER_MS, and no render is made for it', async () => {
    const made = await followed();
    const log = updatingLog(made);

    for (let refresh = 0; refresh < 5; refresh += 1) {
      tells(made);
      made.advance(UPDATING_AFTER_MS - 1);
      made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000 + refresh));
      await settle();
    }

    expect(log, 'it was never said').not.toContain(true);
    expect(made.model.getSnapshot().updating).toBe(false);
    expect(made.timers.pending(), 'and nothing waits to say it').toBe(0);
  });

  it('is said once a read has lasted UPDATING_AFTER_MS, and stays at least UPDATING_LEAST_MS after it is said, however soon the read ends', async () => {
    const made = await followed();
    const log = updatingLog(made);
    tells(made);
    made.advance(UPDATING_AFTER_MS);
    expect(made.model.getSnapshot().updating).toBe(true);

    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();
    expect(made.model.getSnapshot().updating, 'the read is over and it stays').toBe(true);

    made.advance(UPDATING_LEAST_MS - 1);
    expect(made.model.getSnapshot().updating).toBe(true);
    made.advance(1);
    expect(made.model.getSnapshot().updating).toBe(false);
    expect(log).toEqual([false, true, false]);
  });

  it('does not blink: a read that follows one that was said, while it stays, keeps it, and it ends once', async () => {
    const made = await followed();
    const log = updatingLog(made);
    tells(made);
    made.advance(UPDATING_AFTER_MS);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();

    tells(made);
    made.advance(UPDATING_LEAST_MS);
    expect(made.model.getSnapshot().updating, 'another read is in flight').toBe(true);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 3_000));
    await settle();
    made.advance(UPDATING_LEAST_MS);

    expect(made.model.getSnapshot().updating).toBe(false);
    expect(log).toEqual([false, true, false]);
  });

  it('is not said while the first graph is read, which the canvas says, nor of a graph that is not followed', async () => {
    const first = await opened();
    first.advance(UPDATING_AFTER_MS * 10);
    expect(first.model.getSnapshot().updating).toBe(false);

    const past = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), at: instant(-3_600_000) } });
    past.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 0));
    await settle();
    tells(past);
    past.advance(UPDATING_AFTER_MS * 10);
    expect(past.model.getSnapshot().updating).toBe(false);
  });
});

describe('a resource that is selected and is no longer read', () => {
  const FIRST = keyOf(address('sprockets', 's1'));

  it('stays selected, drawn where it was as a resource that is gone, until another is selected', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: FIRST });
    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();

    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's2', 1, 'removed')], [edge(0, 1)]), 2_000));
    await settle();
    const { scene, selection, inspector } = made.model.getSnapshot();

    expect(selection).toEqual({ kind: 'node', id: FIRST });
    expect(scene?.nodes.find((drawn) => drawn.id === FIRST)).toMatchObject({ state: 'removed', live: false, label: 's1' });
    expect(scene?.byId.get(FIRST)?.state).toBe('removed');
    expect(inspector).toMatchObject({ kind: 'node', node: { state: 'removed' } });
    expect(scene?.read.resources, 'what was read is counted, and the ghost was not read').toBe(2);

    // It stays through the next read, and a read that holds it again draws it as it is.
    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's2', 1, 'removed')], [edge(0, 1)]), 3_000));
    await settle();
    expect(made.model.getSnapshot().scene?.nodes.some((drawn) => drawn.id === FIRST)).toBe(true);

    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 4_000));
    await settle();
    expect(made.model.getSnapshot().scene?.nodes.find((drawn) => drawn.id === FIRST)).toMatchObject({ state: 'present' });
  });

  it('reads what the history says of a resource that is gone, as it does for any removed resource', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: FIRST });
    made.host.calls.history[0]?.resolve(versions([version('1000')]));
    await settle();
    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]), 2_000));
    await settle();

    const asked = made.host.calls.history.at(-1)?.request;
    expect(asked, 'the newest version too, for when it was removed').toMatchObject({ limit: 1 });
    expect(made.host.calls.history.filter((call) => !call.cancelled()).length).toBeGreaterThan(0);
  });

  it('is let go of when the person selects something else, or nothing', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: FIRST });
    tells(made);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]), 2_000));
    await settle();
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(2);

    made.model.select({ kind: 'node', id: keyOf(CENTRE) });
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(1);

    const again = await followed();
    again.model.select({ kind: 'node', id: FIRST });
    tells(again);
    again.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]), 2_000));
    await settle();
    again.model.deselect('node');
    expect(again.model.getSnapshot().scene?.nodes).toHaveLength(1);
    expect(again.model.getSnapshot().selection).toBeUndefined();
  });

  it('is not kept for another time or another resource: the selection of a graph that was moved away from is dropped as it was', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: FIRST });
    made.model.setInstant(instant(-3_600_000));
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]), 0));
    await settle();

    expect(made.model.getSnapshot().selection).toBeUndefined();
  });
});

describe('the History view, followed', () => {
  const ROUTE = { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), view: 'history' };
  const NEWEST = version('3000000000000000', '');
  const MIDDLE = version('2000000000000000', '3000000000000000');
  const OLDEST = version('1000000000000000', '2000000000000000');

  it('reads the first page again for a signal and puts what is new at the top of the list, with the versions read further kept', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve({ ...versions([MIDDLE]), next: 'page-2' });
    made.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();
    made.model.loadMoreVersions();
    made.host.calls.history[1]?.resolve(versions([OLDEST]));
    await settle();
    expect(made.model.getSnapshot().history.versions).toMatchObject({ kind: 'ready', versions: [MIDDLE, OLDEST], more: { kind: 'end' } });

    tells(made);
    expect(made.host.calls.history[2]?.request).toMatchObject({ cursor: '', limit: HISTORY_PAGE });
    expect(made.host.calls.coverage, 'the gaps are read again when what the host records changes, not when the history does').toHaveLength(1);
    made.host.calls.history[2]?.resolve({ ...versions([NEWEST, { ...MIDDLE, to: '3000000000000000' }]), next: 'cursor-of-the-new-page-2' });
    await settle();

    expect(made.model.getSnapshot().history.versions).toMatchObject({ kind: 'ready', versions: [NEWEST, { ...MIDDLE, to: '3000000000000000' }, OLDEST], more: { kind: 'end' } });
  });

  it('keeps the list it holds when the read again says nothing new, and the first page alone is replaced by the new one', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve(versions([MIDDLE, OLDEST]));
    made.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();
    const list = made.model.getSnapshot().history.list;

    tells(made);
    made.host.calls.history[1]?.resolve(versions([MIDDLE, OLDEST]));
    await settle();
    expect(made.model.getSnapshot().history.list, 'the same list, not an equal one').toBe(list);

    tells(made);
    made.host.calls.history[2]?.resolve(versions([NEWEST, MIDDLE, OLDEST]));
    await settle();
    expect(made.model.getSnapshot().history.versions).toMatchObject({ kind: 'ready', versions: [NEWEST, MIDDLE, OLDEST] });
  });

  it('is one read at a time and one more for the signals that came meanwhile', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve(versions([MIDDLE]));
    made.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();

    tells(made);
    tells(made);
    tells(made);
    expect(made.host.calls.history).toHaveLength(2);
    made.host.calls.history[1]?.resolve(versions([NEWEST, MIDDLE]));
    await settle();
    expect(made.host.calls.history).toHaveLength(3);
  });

  it('reads the gaps again when the host says what it records changed, and keeps the versions it has while it reads', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve(versions([MIDDLE]));
    made.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();

    tells(made, { recording: true });
    expect(made.host.calls.coverage).toHaveLength(2);
    expect(made.model.getSnapshot().history.gaps, 'the gaps read before stay').toMatchObject({ kind: 'ready' });
    expect(made.model.getSnapshot().history.versions).toMatchObject({ kind: 'ready' });
  });

  it('keeps the list when a read again fails, and asks again at the next signal', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.history[0]?.resolve(versions([MIDDLE]));
    await settle();
    tells(made);
    made.host.calls.history[1]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().history.versions).toMatchObject({ kind: 'ready', versions: [MIDDLE], more: { kind: 'end' } });
    tells(made);
    expect(made.host.calls.history).toHaveLength(3);
  });

  it('is read again for a signal while the page shows a time in the past: a list of versions is not as of a time', async () => {
    const made = await opened({ params: { ...ROUTE, at: instant(-3_600_000) } });
    made.host.calls.history[0]?.resolve(versions([MIDDLE]));
    await settle();

    tells(made);
    expect(made.host.calls.history).toHaveLength(2);
  });
});

describe('the Query view, followed', () => {
  const QUERY = { plugin: PLUGIN, connection: 'north', view: 'query' };

  it('reads what is recorded again for a signal while it shows now, with the two statements the page makes for its examples, and the list read before stays; it runs no statement of the person', async () => {
    const made = await opened({ params: QUERY });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve({ envelopeVersion: 0, envelope: null, diagnostic: { message: 'no', line: 1, column: 1 }, skipped: [] });
    await settle();
    const before = counts(made);

    tells(made);

    expect(counts(made)).toEqual({ ...before, catalog: before.catalog + 1, joins: before.joins + 1, carriers: before.carriers + 1 });
    expect(made.model.getSnapshot().query.catalog).toMatchObject({ kind: 'ready', stale: undefined });
    made.host.calls.catalog.at(-1)?.resolve(catalogOf());
    await settle();
    expect(made.host.calls.statement, 'the statement of the person is run when the person runs it').toHaveLength(1);
  });

  it('keeps the list and says it could not be read again when the read again fails', async () => {
    const made = await opened({ params: QUERY });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    tells(made);
    made.host.calls.catalog[1]?.reject(new Error('boom'));
    await settle();

    expect(made.model.getSnapshot().query.catalog).toMatchObject({ kind: 'ready', catalog: catalogOf(), stale: { kind: 'other' } });
  });

  it('is not read again while the page shows a time in the past', async () => {
    const made = await opened({ params: { ...QUERY, at: instant(-3_600_000) } });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    const before = counts(made);

    tells(made);
    expect(counts(made)).toEqual(before);
  });
});

describe('a comparison that ends now, followed', () => {
  const ROUTE = { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), at: instant(-3_600_000), compare: 'live' };

  async function compared(): Promise<World & { readonly detach: () => void }> {
    const made = await opened({ params: ROUTE });
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 0));
    made.host.calls.neighbourhood[1]?.resolve(settledAt(READ, 1_000));
    windowOf(made)?.resolve(settledAt(changePage(), 1_000));
    await settle();
    return made;
  }

  it('replaces both sides of an in-flight comparison without projecting facts onto changes', async () => {
    const made = await compared();
    const calls = made.host.calls.neighbourhood;
    expect(calls[0]?.request).not.toHaveProperty('attributes');
    expect(calls[1]?.request).not.toHaveProperty('attributes');
    tells(made);
    const oldChanges = windowOf(made);
    made.model.setProjection(graphLenses.placement, true);
    expect(calls[2]?.cancelled()).toBe(true);
    expect(calls[3]?.cancelled()).toBe(true);
    expect(oldChanges?.cancelled()).toBe(true);
    const attributes = ['status', 'statusRole', 'zone', ...HOST_FACTS, STATUS_SINCE];
    expect(calls[4]?.request).toMatchObject({ at: ROUTE.at, attributes });
    expect(calls[5]?.request).toMatchObject({ at: '', attributes });
    expect(windowOf(made)?.request).not.toHaveProperty('attributes');
    made.model.setProjection({ ...graphLenses.placement }, true);
    expect(calls).toHaveLength(6);

    calls[4]?.resolve(settledAt(READ, 1_000));
    calls[5]?.resolve(settledAt(READ, 1_000));
    windowOf(made)?.resolve(changePage());
    await settle();
    calls[2]?.resolve(BIGGER);
    calls[3]?.resolve(BIGGER);
    oldChanges?.resolve(changePage());
    await settle();
    expect(made.model.getSnapshot().scene?.nodes).toHaveLength(3);

    made.model.setProjection(undefined, false);
    expect(calls).toHaveLength(8);
    expect(calls[6]?.request).not.toHaveProperty('attributes');
    expect(calls[7]?.request).not.toHaveProperty('attributes');
  });

  it('reads the two graphs and the changes between them again for a signal, once for all that came while it ran', async () => {
    const made = await compared();
    const before = counts(made);

    tells(made);
    tells(made);
    tells(made);

    expect(counts(made)).toMatchObject({ neighbourhood: before.neighbourhood + 2 });
    expect(made.model.getSnapshot().following).toBe(true);
    made.host.calls.neighbourhood.at(-2)?.resolve(settledAt(READ, 2_000));
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(BIGGER, 3_000));
    windowOf(made)?.resolve(settledAt(changePage(), 3_000));
    await settle();
    expect(counts(made).neighbourhood, 'and once more for what came meanwhile').toBe(before.neighbourhood + 4);
    expect(made.model.getSnapshot().now).toBe(instant(3_000));
  });
});

describe('what the page follows through the host', () => {
  const INFO = (connection: string) => ({ source: 'graph', read: 'info', request: { pluginID: PLUGIN, route: { connection } } });

  it('follows the connection it shows, and no longer the one it showed when the person chooses another', async () => {
    const made = await followed({ connections: [connection('north'), connection('south')], recorded: [{ plugin: PLUGIN, connection: 'north' }, { plugin: PLUGIN, connection: 'south' }] });
    expect(made.bindings.held('info')).toEqual([INFO('north')]);
    made.model.chooseConnection(PLUGIN, 'south');
    expect(made.bindings.held('info')).toEqual([INFO('south')]);
    expect(made.bindings.held('changes'), 'what is not centred follows the changes of the connection, from when the page began to follow').toEqual([{ source: 'graph', read: 'changes', request: { connections: [{ pluginID: PLUGIN, connection: 'south' }], from: instant(0), limit: 1 } }]);

    const before = counts(made);
    tells(made);
    expect(counts(made), 'what the host says of the connection it showed is none of its business').toEqual(before);
  });

  it('follows what it shows while it is attached, and lets go of it when it is detached', async () => {
    const made = await opened();

    expect(made.bindings.held('info')).toEqual([INFO('north')]);
    expect(made.bindings.held('changes'), 'a graph that is being read has no instant to be followed from: the changes of the connection are').toEqual([{ source: 'graph', read: 'changes', request: { connections: [{ pluginID: PLUGIN, connection: 'north' }], from: instant(0), limit: 1 } }]);
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();
    expect(made.bindings.held('changes'), 'a graph that was read is followed from the instant it is complete up to, around its centre').toEqual([
      { source: 'graph', read: 'changes', request: { target: { pluginID: PLUGIN, route: { connection: 'north' }, reference: { address: CENTRE } }, up: 2, down: 2, relationships: [], from: instant(1_000), limit: 250 } },
    ]);
    made.detach();
    expect(made.bindings.held()).toEqual([]);
    made.attach();
    expect(made.bindings.held('info')).toHaveLength(1);
  });

  it('says that the page is not live until the host says that it keeps it current, and again when it stops', async () => {
    const made = await opened();
    expect(made.model.getSnapshot().live, 'the double tells a page that is told at once').toBe(true);

    made.bindings.live(false);
    expect(made.model.getSnapshot().live).toBe(false);
    made.bindings.live(true);
    expect(made.model.getSnapshot().live).toBe(true);

    made.detach();
    expect(made.model.getSnapshot().live, 'a page that follows nothing has nothing to be not live of').toBe(true);
  });

  it('reads the graph once more when the host keeps the page current again after it did not: what came meanwhile is not known', async () => {
    const made = await followed();
    made.bindings.live(false);
    const before = counts(made);

    made.bindings.live(true);

    expect(counts(made).neighbourhood).toBe(before.neighbourhood + 1);
  });

  it('reads the changes a scan bound marked as it read them, and says so, as it did', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    made.host.calls.changes[0]?.resolve(scanned(settledAt(changes([instant(500)]), 1_000)));
    await settle();

    expect(made.model.getSnapshot().axis.changesScanCut).toBe(true);
    tells(made);
    made.host.calls.changes[1]?.resolve(settledAt(changes([instant(2_000)]), 3_000));
    await settle();
    expect(made.model.getSnapshot().axis.changesScanCut, 'a tail that is not cut leaves what the whole range said').toBe(true);
  });

  it('draws a graph that a recording signal brings back, from nothing, when the history was cleared', async () => {
    const made = await followed();
    tells(made, { recording: true });
    made.host.calls.info.at(-1)?.resolve(info({ recording: recording({ environment: false, cleared: '1772366400000000' }) }));
    await settle();

    expect(made.model.getSnapshot().graph).toEqual({ kind: 'idle' });
    expect(made.model.getSnapshot().axis.changes).toBe('idle');
  });
});

describe('the changes of the axis, and the resources of the graph', () => {
  it('reads the whole range, and not what came after, each time a resource came or went, and only what came after while none did', async () => {
    const made = await followed();

    // A resource came.
    await refreshed(made, 2_000, BIGGER);
    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request.from, 'the whole range').not.toBe(instant(1_000));
    expect(made.host.calls.changes[1]?.request.limit).toBe(CHANGES_PAGE);
    expect(made.model.getSnapshot().axis.changes, 'what is drawn stays while it is read').toBe('ready');
    expect(made.model.getSnapshot().axis.changeTimes).toEqual([BigInt(instant(500))]);
    made.host.calls.changes[1]?.resolve(settledAt(changes([instant(100), instant(500), instant(1_800)]), 2_000));
    await settle();
    expect(made.model.getSnapshot().axis.changeTimes).toEqual([BigInt(instant(100)), BigInt(instant(500)), BigInt(instant(1_800))]);

    // None came or went: what came after.
    await refreshed(made, 3_000, BIGGER);
    expect(made.host.calls.changes).toHaveLength(3);
    expect(made.host.calls.changes[2]?.request).toMatchObject({ from: instant(2_000), to: '' });
    made.host.calls.changes[2]?.resolve(settledAt(changes([instant(2_500)]), 3_000));
    await settle();

    // One went.
    await refreshed(made, 4_000, READ);
    expect(made.host.calls.changes).toHaveLength(4);
    expect(made.host.calls.changes[3]?.request.from, 'the whole range again').not.toBe(instant(3_000));
  });

  it('does not take other relationships of the same resources for a resource that came or went', async () => {
    const made = await followed();
    await refreshed(made, 2_000, neighbourhood(READ.nodes, [edge(0, 1)]));

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request).toMatchObject({ from: instant(1_000), to: '' });
  });

  it('reads what came after the held changes when the graph read for the signal failed: nothing says that a resource came', async () => {
    const made = await followed();
    tells(made);
    made.host.calls.neighbourhood.at(-1)?.reject(new Error('boom'));
    await settle();

    expect(made.host.calls.changes).toHaveLength(2);
    expect(made.host.calls.changes[1]?.request).toMatchObject({ from: instant(1_000), to: '' });
  });

  it('is not held back by a graph that is read again as fast as the signals come: a read of the changes follows each answer of it', async () => {
    const made = await followed();
    for (let round = 1; round <= 3; round += 1) {
      tells(made);
      tells(made);
      made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, round * 1_000 + 1_000));
      await settle();
      expect(made.host.calls.changes, `a read of the changes follows the answer ${String(round)}, though the graph is being read again for the second signal`).toHaveLength(round + 1);
      made.host.calls.changes.at(-1)?.resolve(settledAt(changes([]), round * 1_000 + 1_000));
      await settle();
      made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, round * 1_000 + 1_500));
      await settle();
    }
  });
});

describe('the finder, followed', () => {
  /** `count` widgets of the checkout region, named after their number from `from`. */
  const page = (from: number, count: number) => Array.from({ length: count }, (_, index) => match('widgets', `w-${String(from + index).padStart(3, '0')}`, CHECKOUT));
  const named = (made: World): string[] => {
    const { results } = made.model.getSnapshot().finder;
    return results.kind === 'ready' ? results.found.map((found) => found.address.id) : [];
  };

  /** A page that follows now, with the finder looking through the widgets and its first page answered. */
  async function finding(first = matches(page(0, 2)), options: Parameters<typeof world>[0] = {}): Promise<World & { readonly detach: () => void }> {
    const made = await followed(options);
    made.model.setFinderType('widgets');
    made.host.calls.find[0]?.resolve(first);
    await settle();
    return made;
  }

  it('reads its search again from the first match for a signal, once, and draws the list it holds until the new one comes', async () => {
    const made = await finding();
    const before = counts(made);

    tells(made);

    expect(counts(made).find, 'one read of the search').toBe(before.find + 1);
    expect(made.host.calls.find.at(-1)?.request).toMatchObject({ type: 'widgets', prefix: '', at: '', cursor: '', limit: FIND_PAGE, includeRemoved: true });
    expect(named(made), 'what was drawn stays').toEqual(['w-000', 'w-001']);

    made.host.calls.find.at(-1)?.resolve(matches([match('widgets', 'w-000', CHECKOUT), match('widgets', 'w-001', CHECKOUT, 'removed', { at: instant(2_000) }), match('widgets', 'w-002', CHECKOUT)]));
    await settle();
    expect(named(made), 'a resource that came is listed').toEqual(['w-000', 'w-001', 'w-002']);
    const { results } = made.model.getSnapshot().finder;
    expect(results.kind === 'ready' ? results.found.map((found) => found.removed !== undefined) : [], 'one that went is listed as removed').toEqual([false, true, false]);
    expect(counts(made).find, 'and nothing more is read').toBe(before.find + 1);
  });

  it('is one more read for any number of signals that came while one ran: ten in a burst are two, with the graph read the same way', async () => {
    const made = await finding();
    const before = counts(made);

    for (let signal = 0; signal < 10; signal += 1) {
      tells(made);
    }

    expect(counts(made), 'one read of each part in flight').toMatchObject({ find: before.find + 1, neighbourhood: before.neighbourhood + 1 });
    made.host.calls.find.at(-1)?.resolve(matches(page(0, 2)));
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();
    expect(counts(made), 'and one more for all that came meanwhile').toMatchObject({ find: before.find + 2, neighbourhood: before.neighbourhood + 2 });

    made.host.calls.find.at(-1)?.resolve(matches(page(0, 2)));
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 3_000));
    await settle();
    expect(counts(made), 'never a queue').toMatchObject({ find: before.find + 2, neighbourhood: before.neighbourhood + 2 });
  });

  it('reads again a signal that came while the first page was being read, once it has answered, and no earlier', async () => {
    const made = await followed();
    made.model.setFinderType('widgets');
    tells(made);
    expect(made.host.calls.find, 'the first page is still the one in flight').toHaveLength(1);

    made.host.calls.find[0]?.resolve(matches(page(0, 2)));
    await settle();
    expect(made.host.calls.find, 'the search may have changed after the page was read').toHaveLength(2);
  });

  it('reads the pages a person read further in one read of as many matches, and no more than one read of a find holds', async () => {
    const made = await finding(matches(page(0, FIND_PAGE), 'c1'));
    made.model.findMore();
    made.host.calls.find.at(-1)?.resolve(matches(page(FIND_PAGE, 30)));
    await settle();
    expect(named(made)).toHaveLength(FIND_PAGE + 30);

    tells(made);
    expect(made.host.calls.find.at(-1)?.request, 'the list as it is, from its start').toMatchObject({ cursor: '', limit: FIND_PAGE + 30 });
    made.host.calls.find.at(-1)?.resolve(matches([...page(0, 20), ...page(21, FIND_PAGE + 10)], 'e1'));
    await settle();
    expect(named(made), 'what it says replaces the list, with no match twice').toHaveLength(FIND_PAGE + 30);
    expect(named(made).slice(18, 23)).toEqual(['w-018', 'w-019', 'w-021', 'w-022', 'w-023']);

    for (let more = 1; more < 6; more += 1) {
      made.model.findMore();
      made.host.calls.find.at(-1)?.resolve(matches(page(1_000 * more, FIND_PAGE), more < 5 ? `e${String(more + 1)}` : ''));
      await settle();
    }

    expect(named(made)).toHaveLength(FIND_PAGE + 30 + 5 * FIND_PAGE);
    tells(made);
    expect(made.host.calls.find.at(-1)?.request.limit, 'the most the history gives in one read').toBe(FIND_READ);
  });

  it('asks for the next page of what it read again, with the cursor that read gave', async () => {
    const made = await finding(matches(page(0, FIND_PAGE), 'c1'));
    tells(made);
    made.host.calls.find.at(-1)?.resolve(matches(page(0, FIND_PAGE), 'd1'));
    await settle();

    made.model.findMore();
    expect(made.host.calls.find.at(-1)?.request).toMatchObject({ cursor: 'd1', limit: FIND_PAGE });
    made.host.calls.find.at(-1)?.resolve(matches(page(FIND_PAGE, 5)));
    await settle();
    expect(named(made)).toHaveLength(FIND_PAGE + 5);
  });

  it('reads the list again, and does not add the page it held to it again, when the page is shown after it was hidden', async () => {
    const made = await finding(matches(page(0, FIND_PAGE), 'c1'));
    made.model.findMore();
    made.host.calls.find.at(-1)?.resolve(matches(page(FIND_PAGE, 10)));
    await settle();
    const before = counts(made).find;

    made.detach();
    made.attach();

    expect(counts(made).find).toBe(before + 1);
    expect(made.host.calls.find.at(-1)?.request).toMatchObject({ cursor: '', limit: FIND_PAGE + 10 });
    made.host.calls.find.at(-1)?.resolve(matches(page(0, FIND_PAGE + 10)));
    await settle();
    expect(named(made)).toHaveLength(FIND_PAGE + 10);
  });

  it('keeps the list when the read again fails, says nothing of it, and asks again for the next signal', async () => {
    const made = await finding();
    tells(made);
    made.host.calls.find.at(-1)?.reject(new Error('boom'));
    await settle();

    expect(named(made)).toEqual(['w-000', 'w-001']);
    expect(made.model.getSnapshot().finder.results).toMatchObject({ kind: 'ready', more: { kind: 'end' } });
    const before = counts(made).find;
    tells(made);
    expect(counts(made).find).toBe(before + 1);
  });

  it('reads nothing for a time in the past, whatever the host says', async () => {
    const made = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), at: instant(-3_600_000) } });
    made.model.setFinderType('widgets');
    made.host.calls.find[0]?.resolve(matches(page(0, 2), '', {}, []));
    await settle();

    const before = counts(made);
    tells(made);
    tells(made, { recording: true });
    made.advance(TEN_MINUTES);
    expect(counts(made).find).toBe(before.find);
  });

  it('reads nothing while it is not drawn, in the Query view and while two times are compared, and the list it holds once it is drawn again', async () => {
    const made = await finding();
    const before = counts(made).find;

    made.model.setView('query');
    tells(made);
    tells(made);
    expect(counts(made).find, 'the Query view draws what is recorded in its place').toBe(before);
    made.model.setView('explore');
    expect(counts(made).find, 'one read for the signals that came, when it is drawn').toBe(before + 1);
    made.host.calls.find.at(-1)?.resolve(matches(page(0, 2)));
    await settle();

    made.model.setCompare(true);
    tells(made);
    expect(counts(made).find, 'a comparison draws the changes between the two times in its place').toBe(before + 1);
    made.model.setCompare(false);
    expect(counts(made).find).toBe(before + 2);
    expect(made.host.calls.find.at(-1)?.request).toMatchObject({ at: '', cursor: '' });
  });

  it('reads nothing in five minutes with the list drawn, and waits for no timer, however long it is idle', async () => {
    const made = await finding();
    const before = counts(made);

    made.advance(5 * 60_000);

    expect(counts(made)).toEqual(before);
    expect(made.timers.pending()).toBe(0);
    tells(made);
    expect(counts(made).find).toBe(before.find + 1);
  });

  it('lists a resource that went as removed while the removed resources are in the list, and a search without them leaves it out', async () => {
    const made = await finding(matches([match('widgets', 'w-000', CHECKOUT), match('widgets', 'w-001', CHECKOUT)]));
    tells(made);
    made.host.calls.find.at(-1)?.resolve(matches([match('widgets', 'w-000', CHECKOUT), match('widgets', 'w-001', CHECKOUT, 'removed', { at: instant(2_000) })]));
    await settle();
    const { results } = made.model.getSnapshot().finder;
    expect(results.kind === 'ready' ? results.found.map((found) => found.removed?.at) : []).toEqual([undefined, instant(2_000)]);

    made.model.setShowRemoved(false);
    expect(made.host.calls.find.at(-1)?.request).toMatchObject({ includeRemoved: false, cursor: '' });
    made.host.calls.find.at(-1)?.resolve(matches([match('widgets', 'w-000', CHECKOUT)]));
    await settle();
    expect(named(made)).toEqual(['w-000']);
  });
});

describe('a graph that shows now, and the changes the host tells of the resources around its centre', () => {
  const CENTRE_END = ['widgets', 'w1', CHECKOUT] as const;
  /** The ids of the resources that come in a delta of twenty changes: ten resources, each joined to the centre. */
  const ARRIVING = Array.from({ length: 10 }, (_, at) => `n${String(at)}`);
  const TWENTY = deltaOf({
    nodes: ARRIVING.map((id) => nodeChange('added', instant(2_000), 'sprockets', id)),
    edges: ARRIVING.map((id) => edgeChange('added', instant(2_000), CENTRE_END, ['sprockets', id])),
  });

  /** What of each node of the scene the canvas is told: all of it but what is of the page's own state. */
  const drawnOf = (made: World) => made.model.getSnapshot().scene?.nodes ?? [];

  /** Twenty modifications of the resources the graph holds, as a delta of the watch tells them: it tells that no key moved, and the client reads again for them all the same. */
  const MODIFIED = deltaOf({
    settled: instant(2_000),
    nodes: Array.from({ length: 20 }, (_, at) => nodeChange('modified', instant(2_000), 'sprockets', at % 2 === 0 ? 's1' : 's2')),
  });

  it('reads the graph again, once, for twenty modifications, and draws every resource as it was when the answer says what the last said: nothing is made again, the selection stays, and no mark of an update is said for a read that is short', async () => {
    const made = await followed();
    const id = keyOf(address('sprockets', 's1'));
    made.model.select({ kind: 'node', id });
    const scene = made.model.getSnapshot().scene;
    const was = drawnOf(made);
    const reads = counts(made).neighbourhood;
    const said = made.model.getSnapshot().updating;
    expect(was).toHaveLength(3);

    made.bindings.more(MODIFIED);

    expect(counts(made).neighbourhood, 'the client applies nothing: one read').toBe(reads + 1);
    expect(made.model.getSnapshot().updating, 'and says nothing of it while it is short').toBe(said);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 3_000));
    await settle();
    expect(counts(made).neighbourhood).toBe(reads + 1);
    expect(made.model.getSnapshot().scene, 'the same scene: nothing drawn is made again').toBe(scene);
    expect(drawnOf(made).map((entry) => entry.id)).toEqual(was.map((entry) => entry.id));
    expect(made.model.getSnapshot().selection).toEqual({ kind: 'node', id });
    expect(made.model.getSnapshot().updating).toBe(said);
  });

  it('is one follow-up read, and no more, for any number of deltas that come while a read is in flight', async () => {
    const made = await followed();
    const reads = counts(made).neighbourhood;
    const delta = (at: number) => deltaOf({ settled: instant(at), nodes: [nodeChange('modified', instant(at), 'sprockets', 's1')] });

    made.bindings.more(delta(2_000));
    for (let at = 2_001; at < 2_010; at += 1) {
      made.bindings.more(delta(at));
    }

    expect(counts(made).neighbourhood, 'ten deltas, one read in flight').toBe(reads + 1);
    // The answer is complete up to before the last of them: what came after it is one more read, whatever its number.
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_001));
    await settle();
    expect(counts(made).neighbourhood, 'and one follow-up').toBe(reads + 2);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 9_000));
    await settle();
    expect(counts(made).neighbourhood, 'which covers them all').toBe(reads + 2);
  });

  it('reads the graph again, once, for twenty resources that go with their relationships: only the hub says what a neighbourhood holds then', async () => {
    const held = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), ...ARRIVING.map((id) => node('sprockets', id, 1))], ARRIVING.map((_, at) => edge(0, at + 1)));
    const made = await followed({}, 1_000, held);
    const reads = counts(made).neighbourhood;

    made.bindings.more(deltaOf({
      nodes: ARRIVING.map((id) => nodeChange('removed', instant(2_000), 'sprockets', id)),
      edges: ARRIVING.map((id) => edgeChange('removed', instant(2_000), CENTRE_END, ['sprockets', id])),
    }));

    expect(counts(made).neighbourhood).toBe(reads + 1);
    expect(drawnOf(made), 'what is drawn stays while it is read').toHaveLength(11);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([held.nodes[0] ?? node('widgets', 'w1', 0, 'live', CHECKOUT)]), 3_000));
    await settle();
    expect(drawnOf(made).map((entry) => entry.label)).toEqual(['w1']);
  });

  it('reads the graph again for resources that come, since the links that only the live index knows are not told, and draws every resource that was not touched as it was', async () => {
    const made = await followed();
    const was = drawnOf(made);
    const reads = counts(made).neighbourhood;

    made.bindings.more(TWENTY);

    expect(counts(made).neighbourhood, 'a resource that comes may hold a link that the changes do not tell').toBe(reads + 1);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([...READ.nodes, ...ARRIVING.map((id) => node('sprockets', id, 1))], [...READ.edges, ...ARRIVING.map((_, at) => edge(0, at + 3))]), 3_000));
    await settle();
    const now = drawnOf(made);
    expect(now).toHaveLength(13);
    for (const held of was) {
      expect(now.find((entry) => entry.id === held.id), `${held.label} stays as it was`).toEqual(held);
    }
  });

  it('is one more read for any number of resources that come while a read is in flight: what is told meanwhile is covered by the answer, and none is read for', async () => {
    const made = await followed();
    const reads = counts(made).neighbourhood;

    for (let delta = 0; delta < 6; delta += 1) {
      made.bindings.more(deltaOf({ settled: instant(2_000 + delta), nodes: [nodeChange('added', instant(2_000 + delta), 'sprockets', `c${String(delta)}`)], edges: [edgeChange('added', instant(2_000 + delta), CENTRE_END, ['sprockets', `c${String(delta)}`])] }));
    }

    expect(counts(made).neighbourhood, 'six deltas, one read').toBe(reads + 1);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(BIGGER, 9_000));
    await settle();
    expect(counts(made).neighbourhood, 'and the answer, which is complete up to after them all, is the last').toBe(reads + 1);
  });

  it('applies what came after the graph was read and not what it holds already: a change at or before the instant it is complete up to is in it', async () => {
    const made = await followed();
    const was = made.model.getSnapshot().scene;

    made.bindings.more(deltaOf({ nodes: [nodeChange('added', instant(1_000), 'sprockets', 'seen')], edges: [edgeChange('added', instant(1_000), CENTRE_END, ['sprockets', 'seen'])] }));

    expect(made.model.getSnapshot().scene, 'nothing is drawn again for what the graph holds').toBe(was);
  });

  it.each([
    { name: 'a relationship that went', delta: () => deltaOf({ edges: [edgeChange('removed', instant(3_000), CENTRE_END, ['sprockets', 's1'])] }) },
    { name: 'a resource that went, which a relationship still names', delta: () => deltaOf({ nodes: [nodeChange('removed', instant(3_000), 'sprockets', 's1')] }) },
    { name: 'a resource that came again', delta: () => deltaOf({ nodes: [nodeChange('added', instant(3_000), 'sprockets', 's1')] }) },
    { name: 'a relationship that was modified', delta: () => deltaOf({ edges: [{ ...edgeChange('added', instant(3_000), CENTRE_END, ['sprockets', 's1']), kind: 'modified' }] }) },
  ])('reads the graph again, once, for $name', async ({ delta }) => {
    const made = await followed();
    const reads = counts(made).neighbourhood;

    made.bindings.more(delta());

    expect(counts(made).neighbourhood).toBe(reads + 1);
  });

  it('reads the graph again, and applies nothing, while the changes that cannot be applied have not been made good by a read: a read that fails leaves it out of date', async () => {
    const made = await followed();
    const reads = counts(made).neighbourhood;
    made.bindings.more(deltaOf({ settled: instant(2_000), edges: [{ ...edgeChange('added', instant(2_000), CENTRE_END, ['sprockets', 's1']), kind: 'modified' }] }));
    expect(counts(made).neighbourhood, 'a change of a relationship is read').toBe(reads + 1);
    made.host.calls.neighbourhood.at(-1)?.reject(new Error('boom'));
    await settle();
    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', stale: { kind: 'other' } });

    made.bindings.more(deltaOf({ settled: instant(3_000), nodes: [nodeChange('added', instant(3_000), 'sprockets', 'late')], edges: [edgeChange('added', instant(3_000), CENTRE_END, ['sprockets', 'late'])] }));

    expect(drawnOf(made).map((entry) => entry.label).sort(), 'nothing is applied to a graph that is out of date').toEqual(['s1', 's2', 'w1']);
    expect(made.model.getSnapshot().graph, 'and it still says so').toMatchObject({ kind: 'ready', stale: { kind: 'other' } });
    expect(counts(made).neighbourhood, 'it is read again for what the host tells next').toBe(reads + 2);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(BIGGER, 4_000));
    await settle();
    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', stale: undefined });
    expect(drawnOf(made).map((entry) => entry.label).sort()).toEqual(['s1', 's2', 's3', 'w1']);
  });

  it('reads the graph again for a delta that has more to come, and for a window that reaches before the history', async () => {
    const reads = async (delta: GraphWatchDelta): Promise<number> => {
      const made = await followed();
      const before = counts(made).neighbourhood;
      made.bindings.more(delta);
      return counts(made).neighbourhood - before;
    };

    expect(await reads(deltaOf({ more: true, settled: instant(2_000) }))).toBe(1);
    expect(await reads(deltaOf({ coverage: { ...QUIET, beforeHistoryStart: true } }))).toBe(1);
  });

  it.each([
    {
      name: 'a feed that the host refuses',
      refuse: (made: World): void => {
        made.bindings.say('changes', { first: NO_CHANGES, deltas: [] }, { ...LIVE_STATE, phase: 'denied' }, ofTheResource);
      },
    },
    {
      name: 'an info that the host refuses',
      refuse: (made: World): void => {
        made.bindings.say('info', info(), { ...LIVE_STATE, phase: 'not-found' });
      },
    },
  ])('lets go of the graph it drew when it is told $name, and reads it again: what the host withholds is no longer its to show', async ({ refuse }) => {
    const made = await followed();
    const reads = counts(made).neighbourhood;

    refuse(made);

    expect(made.model.getSnapshot().graph.kind, 'what was drawn is not drawn').toBe('loading');
    expect(counts(made).neighbourhood, 'and the host is asked').toBe(reads + 1);
  });

  it('reads the graph again, once, when the host tells the feed from its start: what the page holds of it may be stale', async () => {
    const made = await followed();
    const reads = counts(made).neighbourhood;

    made.bindings.reset();
    expect(counts(made).neighbourhood, 'one read').toBe(reads + 1);
    made.bindings.reset();
    expect(counts(made).neighbourhood, 'what comes while a read is in flight waits for it').toBe(reads + 1);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 5_000));
    await settle();
    expect(counts(made).neighbourhood, 'and is one more read, however many came').toBe(reads + 2);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 6_000));
    await settle();
    expect(counts(made).neighbourhood, 'and nothing is read for what that said').toBe(reads + 2);
  });

  it('reads the graph again when what the host tells cannot be applied: a page of changes it cut, the centre gone, more resources than a graph holds, and a reset', async () => {
    const reads = async (delta: GraphWatchDelta): Promise<number> => {
      const made = await followed();
      const before = counts(made).neighbourhood;
      made.bindings.more(delta);
      return counts(made).neighbourhood - before;
    };

    expect(await reads(deltaOf({ truncation: { truncated: true, causes: ['scan'] } })), 'cut').toBe(1);
    expect(await reads(deltaOf({ nodes: [nodeChange('removed', instant(2_000), 'widgets', 'w1', '', CHECKOUT)] })), 'the centre is gone').toBe(1);
    expect(await reads(deltaOf({ reset: { cause: 'overflow', connections: [] } })), 'the host says so').toBe(1);
    const many = Array.from({ length: 260 }, (_, at) => `m${String(at)}`);
    expect(await reads(deltaOf({ nodes: many.map((id) => nodeChange('added', instant(2_000), 'sprockets', id)), edges: many.map((id) => edgeChange('added', instant(2_000), CENTRE_END, ['sprockets', id])) })), 'more than a graph holds').toBe(1);
  });

  it('reads the graph again for a change in the first page of the feed, which is what came after the instant the graph was read as of: a page that was read omits the changes of keys', async () => {
    const made = world();
    made.bindings.feed(changePage([nodeChange('modified', instant(1_500), 'sprockets', 's1')]));
    made.attach();
    made.host.calls.info[0]?.resolve(info());
    await settle();
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();

    expect(counts(made).neighbourhood).toBe(2);
  });

  /** A page that shows now and carries the status of its resources, read as of 2 s, with the gap that follows a read of facts gone by. */
  async function withFacts(): Promise<World & { readonly detach: () => void }> {
    const made = await followed();
    made.model.setProjection(undefined, true);
    expect(made.host.calls.neighbourhood.at(-1)?.request.attributes).toEqual(['status', 'statusRole']);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();
    made.advance(FACTS_GAP_MS);
    return made;
  }

  it('follows the changes around its centre, from the instant it was first read as of, and keeps that feed through the reads that answer them', async () => {
    const made = await withFacts();
    const feeds = () => made.bindings.held('changes').map(({ request }) => request);
    expect(feeds()).toEqual([expect.objectContaining({ target: expect.anything(), from: instant(1_000) })]);
    const bound = made.bindings.bound('changes').length;

    made.bindings.more(deltaOf({ nodes: [nodeChange('modified', instant(3_000), 'sprockets', 's1')] }));
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 3_000));
    await settle();
    expect(feeds()).toEqual([expect.objectContaining({ target: expect.anything(), from: instant(1_000) })]);
    expect(made.bindings.bound('changes'), 'a read is not a new feed').toHaveLength(bound);
  });

  it('draws what a read answers, and not what the host tells: a change tells no fact', async () => {
    const made = await withFacts();
    const reads = counts(made).neighbourhood;
    made.bindings.more(deltaOf({ nodes: [nodeChange('added', instant(3_000), 'sprockets', 'late')], edges: [edgeChange('added', instant(3_000), CENTRE_END, ['sprockets', 'late'])] }));
    expect(counts(made).neighbourhood).toBe(reads + 1);
    expect(drawnOf(made).map(({ label }) => label).sort()).toEqual(['s1', 's2', 'w1']);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(BIGGER, 3_000));
    await settle();
    expect(drawnOf(made).map(({ label }) => label).sort()).toEqual(['s1', 's2', 's3', 'w1']);
  });

  it('reads a graph that carries facts again at most once in the gap, and once more when the gap ends for what came meanwhile', async () => {
    const made = await withFacts();
    const reads = counts(made).neighbourhood;
    made.bindings.more(deltaOf());
    expect(counts(made).neighbourhood, 'a change after the gap is read at once').toBe(reads + 1);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 3_000));
    await settle();

    made.bindings.more(deltaOf());
    made.bindings.more(deltaOf());
    expect(counts(made).neighbourhood, 'what comes within the gap waits for it').toBe(reads + 1);
    made.advance(FACTS_GAP_MS - 1);
    expect(counts(made).neighbourhood).toBe(reads + 1);
    made.advance(1);
    expect(counts(made).neighbourhood, 'and is one read, however many came').toBe(reads + 2);
  });

  it.each([
    { name: 'after the read', at: 1_500 },
    { name: 'at the instant the read answered', at: 1_000 },
  ])('reads a graph that carries facts again once for the first page of its feed, whatever it tells: a read that began before the feed is bound does not cover it, $name', async ({ at }) => {
    const made = world();
    made.bindings.feed({ ...changePage([nodeChange('added', instant(at), 'sprockets', 'early')], [edgeChange('added', instant(at), CENTRE_END, ['sprockets', 'early'])]), settled: instant(at) });
    made.model.setProjection(undefined, true);
    made.attach();
    made.host.calls.info[0]?.resolve(info());
    await settle();
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();
    made.advance(FACTS_GAP_MS);
    expect(counts(made).neighbourhood).toBe(2);
  });
});

describe('what the page takes for told, and when', () => {
  /** A page whose feed is bound and has not told its first page: the host's word that it keeps the page current, and no page. */
  async function waiting(): Promise<World> {
    const made = world();
    made.bindings.unsay('changes', LIVE_STATE);
    made.attach();
    made.host.calls.info[0]?.resolve(info());
    await settle();
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();
    return made;
  }

  it('keeps the feed bound through a read, so that a first page that was read does not follow every read: one modification in it is no read, and twenty modifications after a read are none', async () => {
    const made = await followed();
    // A feed that is bound from the instant the next read answers (as one that is bound again after it would be) begins with a page of changes that was read, which holds a modification and tells no keys.
    const rebound = (binding: { readonly request: unknown }): boolean => ofTheResource(binding) && JSON.stringify(binding.request).includes(`"from":"${instant(2_000)}"`);
    made.bindings.say('changes', { first: { ...changePage([nodeChange('modified', instant(2_500), 'sprockets', 's1')]), settled: instant(2_600) }, deltas: [] }, LIVE_STATE, rebound);
    made.signal({ recording: true });
    expect(counts(made).neighbourhood, 'the host says what it records, and the graph is read').toBe(3);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();
    const reads = counts(made).neighbourhood;
    expect(reads, 'the answer is followed by no read for the first page of a feed that is bound again').toBe(3);
    const feeds = made.bindings.bound('changes').length;

    made.bindings.more(deltaOf({ settled: instant(3_000), nodes: Array.from({ length: 20 }, (_, at) => nodeChange('modified', instant(3_000), 'sprockets', at % 2 === 0 ? 's1' : 's2')) }));

    expect(counts(made).neighbourhood, 'twenty modifications after a read are one read, and not one for each').toBe(reads + 1);
    expect(made.bindings.bound('changes'), 'on the feed that was bound before it').toHaveLength(feeds);
  });

  /** The `from` of the feeds of a resource that are held now, as the page binds them. */
  const fromsOf = (made: World, id: string): string[] =>
    made.bindings.held('changes').flatMap(({ request }) => ('target' in request && 'from' in request && request.target.reference?.address.id === id ? [request.from ?? ''] : []));

  it('binds the feed again, from the instant the read that answers is complete up to, when the host reads its first page again from the start; and that page, at or before it, is no read', async () => {
    const made = await followed();
    expect(fromsOf(made, 'w1'), 'the feed began where the first read was complete up to').toEqual([instant(1_000)]);
    made.bindings.more(deltaOf({ settled: instant(1_000) }));
    const reads = counts(made).neighbourhood;

    made.bindings.reset({ ...changePage(), settled: instant(1_500) });
    expect(counts(made).neighbourhood, 'the host reads the first page again, and keeps no delta: the graph is read').toBe(reads + 1);
    expect(fromsOf(made, 'w1'), 'and the feed is not bound again before the read answers').toEqual([instant(1_000)]);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();

    expect(fromsOf(made, 'w1'), 'it is bound from the read that answered').toEqual([instant(2_000)]);
    expect(counts(made).neighbourhood, 'and its first page is covered by no read that began before it: one read, which begins with the feed bound').toBe(reads + 2);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();
    expect(counts(made).neighbourhood, 'which covers it').toBe(reads + 2);
  });

  it('follows the connection, and not the resource it moved to, until the resource is read: the feed is bound from the read of what the page shows', async () => {
    const made = await followed();
    made.model.setRoute({ plugin: PLUGIN, connection: 'north', resource: keyOf(address('sprockets', 's1')) });

    expect(fromsOf(made, 's1'), 'not from the instant that the resource that was shown was read as of').toEqual([]);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 5_000));
    await settle();

    expect(fromsOf(made, 's1')).toEqual([instant(5_000)]);
  });

  it('is not told to read again by a feed that was loading and answers: the first answer is no gap', async () => {
    const made = await followed();

    expect(counts(made).neighbourhood, 'one read of the graph, and one that begins with the feed bound, for the loading and the answer of its feed: none for the answer after the loading').toBe(2);
  });

  it('reads the graph once for the first page of a feed that was bound after the read began, though the page is at or before the instant the read is complete up to; and that read, which began with the feed bound, covers it', async () => {
    const made = await waiting();
    const reads = counts(made).neighbourhood;

    made.bindings.feed({ ...changePage([nodeChange('modified', instant(900), 'sprockets', 's1')]), settled: instant(900) });
    expect(counts(made).neighbourhood, 'the read began before the feed was bound: its reach is not the feed’s').toBe(reads + 1);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 1_000));
    await settle();

    expect(counts(made).neighbourhood, 'and the one that began with the feed bound is read for no more').toBe(reads + 1);
  });

  it('reads the graph once more for the first page of a feed when the read that began while the feed was still loading answered: the host had not opened its watch, so the read saw none of its reach', async () => {
    const made = world();
    made.bindings.unsay('changes', LOADING_STATE);
    made.attach();
    made.host.calls.info[0]?.resolve(info());
    await settle();
    made.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();
    // The person changes what the page draws: a flow asks for facts, rings for none, and each begins a read while the feed is loading.
    made.model.setProjection(undefined, false, 'flow');
    made.model.setProjection(undefined, false, 'rings');
    expect(counts(made).neighbourhood, 'a read that begins while the feed is loading').toBeGreaterThan(1);
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();
    const reads = counts(made).neighbourhood;

    made.bindings.feed({ ...changePage([nodeChange('modified', instant(900), 'sprockets', 's1')]), settled: instant(900) });

    expect(counts(made).neighbourhood).toBe(reads + 1);
  });

  it('reads nothing for the first page of a feed, at or before the instant the read is complete up to, when the read began after the feed was bound: it saw the reach of the binding', async () => {
    const made = await waiting();
    made.signal({ recording: true });
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();
    const reads = counts(made).neighbourhood;

    made.bindings.feed({ ...changePage([nodeChange('modified', instant(900), 'sprockets', 's1')]), settled: instant(900) });

    expect(counts(made).neighbourhood).toBe(reads);
  });

  it('applies a first page that arrives while the graph is read, to the answer: it is not in it, and what came after is read for', async () => {
    const made = await waiting();
    const reads = counts(made).neighbourhood;
    made.signal({ recording: true });
    expect(counts(made).neighbourhood, 'the read begins before the first page is told').toBe(reads + 1);

    made.bindings.feed(changePage([nodeChange('removed', instant(1_500), 'sprockets', 's1')], [edgeChange('removed', instant(1_500), ['widgets', 'w1', CHECKOUT] as const, ['sprockets', 's1'])]));
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 1_000));
    await settle();

    expect(counts(made).neighbourhood, 'what the page says came after the instant the answer is complete up to, which the answer does not hold').toBe(reads + 2);
  });

  it('applies the deltas of a feed that starts again while the graph is read, from its start: the count of the feed that was is no count of the one that is', async () => {
    const made = await followed();
    made.bindings.more(deltaOf({ settled: instant(2_000), nodes: [nodeChange('modified', instant(2_000), 'sprockets', 's1')] }), deltaOf({ settled: instant(2_001), nodes: [nodeChange('modified', instant(2_001), 'sprockets', 's2')] }));
    made.signal({ recording: true });
    made.bindings.reset(changePage());
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 3_000));
    await settle();
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 3_000));
    await settle();
    const reads = counts(made).neighbourhood;

    made.bindings.more(deltaOf({ settled: instant(5_000), nodes: [nodeChange('removed', instant(5_000), 'sprockets', 's1')], edges: [edgeChange('removed', instant(5_000), ['widgets', 'w1', CHECKOUT] as const, ['sprockets', 's1'])] }));

    expect(counts(made).neighbourhood, 'the first delta of the new feed is not one that was counted for the old').toBe(reads + 1);
  });

  it('reads the graph again for the next thing the host tells when a read that was to refresh it failed, whatever asked for the read', async () => {
    const made = await followed();
    made.model.setProjection(undefined, true, 'flow');
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();
    made.advance(FACTS_GAP_MS);
    made.model.setProjection(undefined, false, 'rings');
    const asked = counts(made).neighbourhood;
    expect(made.host.calls.neighbourhood.at(-1)?.request.attributes ?? [], 'the refresh asks for no facts').toEqual([]);
    made.host.calls.neighbourhood.at(-1)?.reject(new Error('boom'));
    await settle();
    expect(made.model.getSnapshot().graph, 'the read that was to refresh it failed').toMatchObject({ kind: 'ready', stale: { kind: 'other' } });

    made.bindings.more(deltaOf({ settled: instant(5_000), nodes: [nodeChange('modified', instant(5_000), 'sprockets', 's1')] }));

    expect(counts(made).neighbourhood, 'a graph that is out of date is read for the next signal, and nothing is applied to it').toBe(asked + 1);
  });
});

describe('what the page does when the host withholds what it follows', () => {
  const DENIED = { ...LIVE_STATE, phase: 'denied' } as const;

  it('lets go of what the History view drew of the versions, as of the graph, in the same step', async () => {
    const made = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), view: 'history' } });
    made.host.calls.history[0]?.resolve(versions([version('2000000000000000', '')]));
    made.host.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();
    expect(made.model.getSnapshot().history.versions.kind).toBe('ready');

    made.bindings.say('info', info(), DENIED);

    expect(made.model.getSnapshot().history.versions.kind, 'what the host withholds is not drawn').not.toBe('ready');
  });

  it('lets go of the axis of the graph that was lost, with the graph', async () => {
    const made = await followed();
    expect(made.model.getSnapshot().axis.changes).toBe('ready');

    made.bindings.say('info', info(), DENIED);

    expect(made.model.getSnapshot().axis.changes).not.toBe('ready');
    expect(made.model.getSnapshot().axis.coverage).not.toBe('ready');
  });

  it('lets go of the graph of a time in the past as it does of the one that shows now', async () => {
    const past = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE), at: instant(-3_600_000) } });
    past.host.calls.neighbourhood[0]?.resolve(settledAt(READ, 1_000));
    await settle();
    expect(past.model.getSnapshot().graph.kind).toBe('ready');
    const reads = counts(past).neighbourhood;

    past.bindings.say('info', info(), DENIED);

    expect(past.model.getSnapshot().graph.kind, 'what was drawn is not drawn').toBe('loading');
    expect(counts(past).neighbourhood, 'and it is asked').toBe(reads + 1);
  });

  it('lets go of the graph once for a denial, however many times the host says it, and reads a bounded number of times while the feed stays denied and the reads succeed', async () => {
    const made = await followed();
    const reads = counts(made).neighbourhood;

    // The host withholds the feed of the resource and answers the feed of the connection, which the page follows while it reads the graph again: what the second says is no recovery of the first.
    for (let times = 0; times < 4; times += 1) {
      made.bindings.say('changes', { first: NO_CHANGES, deltas: [] }, DENIED, ofTheResource);
      made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000 + times));
      await settle();
    }

    expect(counts(made).neighbourhood, 'one episode: one read').toBe(reads + 1);
    expect(made.model.getSnapshot().graph.kind).toBe('ready');

    made.bindings.say('changes', { first: NO_CHANGES, deltas: [] }, LIVE_STATE, ofTheResource);
    made.bindings.say('changes', { first: NO_CHANGES, deltas: [] }, DENIED, ofTheResource);
    // The host that answers again after it withheld has not kept the page told meanwhile: one read for what came, and one more for the denial that follows, which is another episode.
    expect(counts(made).neighbourhood, 'a feed that was answered and is withheld again is another episode').toBe(reads + 3);
  });

  it('lets go of what a statement paired with its plan, and of what was sent, with the graph: an Explain that was withdrawn is not offered again', async () => {
    const made = await opened({ params: { plugin: PLUGIN, connection: 'north', view: 'query' } });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.explainStatement();
    made.host.calls.statement[0]?.resolve({ envelopeVersion: 0, envelope: null, diagnostic: { message: 'no', line: 1, column: 1 }, skipped: [] });
    await settle();
    expect(made.model.getSnapshot().query.sent, 'what was sent').toBeDefined();

    made.bindings.say('info', info(), DENIED);

    expect(made.model.getSnapshot().query.sent).toBeUndefined();
    expect(made.model.getSnapshot().query.paired).toBeUndefined();
  });

  it('lets go of the finder for a denial of the connection, and not for that of the resource that is shown', async () => {
    const made = await followed();
    made.model.setFinderType('widgets');
    made.host.calls.find[0]?.resolve(matches([match('widgets', 'w-000', CHECKOUT)]));
    await settle();
    expect(made.model.getSnapshot().finder.results.kind).toBe('ready');

    made.bindings.say('changes', { first: NO_CHANGES, deltas: [] }, { ...LIVE_STATE, phase: 'not-found' }, ofTheResource);
    expect(made.model.getSnapshot().finder.results.kind, 'the names of what the connection holds are still the host to give').toBe('ready');

    made.bindings.say('info', info(), DENIED);
    expect(made.model.getSnapshot().finder.results.kind).not.toBe('ready');
  });
});

describe('what the page takes for a change of what the host records', () => {
  /** The types of a recording, with what stands of the older details of the widgets as the host's record says it: a removal that has taken `removed` versions so far. */
  const removing = (removed: number) => recording({ types: recording().types.map((held) => (held.type === 'widgets' ? { ...held, olderDetails: { type: 'widgets', name: 'Widget', state: 'removing' as const, stopped: '', decided: '1', before: '2', removed, finished: '', compacted: false, also: [], previous: false } } : held)) });

  it('reads the graph again for what the host says it records of a connection, and not for how far the removal of older details has gone', async () => {
    const made = await followed();
    made.bindings.say('info', info());
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 2_000));
    await settle();
    const before = counts(made);

    made.bindings.say('info', info({ recording: removing(1) }));
    made.bindings.say('info', info({ recording: removing(2) }));
    expect(counts(made), 'a removal that goes on reads nothing').toEqual(before);

    made.bindings.say('info', info({ recording: recording({ environment: false }) }));
    expect(counts(made).neighbourhood, 'a connection that records no more is read').toBe(before.neighbourhood + 1);
  });
});

describe('what the page asks the host to tell it', () => {
  const NOW_ROUTE = { plugin: PLUGIN, connection: 'north', resource: keyOf(CENTRE) };
  const asks = (made: World): boolean => made.bindings.held('changes').length > 0;

  it('asks to be told of the changes only while what it shows is read again for them, and is not told of them otherwise', async () => {
    const made = await followed();
    expect(asks(made)).toBe(true);

    made.model.showGraphAt(instant(-3_600_000));
    expect(asks(made), 'a time in the past is not read again').toBe(false);
    const before = counts(made);
    tells(made);
    expect(counts(made)).toEqual(before);

    made.model.setRoute(NOW_ROUTE);
    expect(asks(made), 'and now is').toBe(true);
  });

  it('asks for them in the History view, which lists what the history holds now, and in a comparison that ends now, and not in one that ends at a time or in the Query view at a time', async () => {
    const history = await opened({ params: { ...NOW_ROUTE, view: 'history' } });
    expect(asks(history)).toBe(true);

    const live = await opened({ params: { ...NOW_ROUTE, at: instant(-3_600_000), compare: 'live' } });
    expect(asks(live)).toBe(true);

    const ended = await opened({ params: { ...NOW_ROUTE, at: instant(-3_600_000), compare: instant(-1_800_000) } });
    expect(asks(ended)).toBe(false);

    const inQuery = await opened({ params: { plugin: PLUGIN, connection: 'north', view: 'query', at: instant(-3_600_000) } });
    expect(asks(inQuery)).toBe(false);
  });
});
