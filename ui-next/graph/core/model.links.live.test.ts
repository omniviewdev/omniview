import { describe, expect, it } from 'vitest';
import type { GraphChangesRequest } from '@omniviewdev/runtime/models';
import { deltaOf } from '../../testing/graphDouble';
import { paramsOf } from '../route';
import { address, changePage, COMPLETE, edge, farNode, info, keyEdge, keyOf, neighbourhood, node, nodeChange, opened, PLUGIN, recording, REQUEST, settle, stubNode, type World } from '../testing';

// What the page follows and shows while links reach into other plugins' connections, as the hub tells it: a resource of another connection that stops being readable, the comparison and the axis following what the read of them reads, and the answers the hub gives for the weak links.

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = address('widgets', 'w1', CHECKOUT);
const FAR = farNode('orbit', 'east', 'balancers', 'lb-1', 1);
const START = 1_700_000_000_000;
const instant = (after: number): string => String((START + after) * 1000);
const settledAt = <Read extends Record<string, unknown>>(read: Read, after: number): Read & { readonly settled: string } => ({ ...read, settled: instant(after) });
const FORBIDDEN = { type: 'omniview:resource/forbidden', title: 'Forbidden', status: 403, detail: 'The host refuses it.' };
const LINKED = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), FAR], [keyEdge(0, 1)]);
const WITHHELD = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), stubNode('orbit', 'balancers', 1)], [keyEdge(0, 1)]);
const feedsOf = (made: World): GraphChangesRequest[] => made.bindings.held('changes').flatMap(({ request }) => ('target' in request ? [request as GraphChangesRequest] : []));

/** A page drawn from a read complete up to an instant, with the far resource selected and its versions read. */
async function selected(options: Parameters<typeof opened>[0] = {}, answer = info()) {
  const made = await opened(options, answer);
  made.host.calls.neighbourhood[0]?.resolve(settledAt(LINKED, 1_000));
  await settle();
  made.host.calls.neighbourhood[1]?.resolve(settledAt(LINKED, 1_000));
  await settle();
  made.model.select({ kind: 'node', id: FAR.resource.addressKey });
  await settle();
  return made;
}

describe('a resource of another connection that a link brought, selected', () => {
  it('is let go of when the next read holds only a stub of it: no ghost that names it, no selection, and no read about its old reference', async () => {
    const made = await selected();
    const reads = made.host.calls.history.length;
    made.signal({ data: true });
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(WITHHELD, 2_000));
    await settle();

    const state = made.model.getSnapshot();
    expect(state.selection).toBeUndefined();
    expect(state.scene?.nodes.map(({ label }) => label)).not.toContain('lb-1');
    expect(state.details).toBeUndefined();
    expect(made.host.calls.history, 'nothing is asked of a resource the window may no longer read').toHaveLength(reads);
  });

  it('is let go of, with what was read of it, when the read of its versions is refused: the page keeps nothing that names it', async () => {
    const made = await selected();
    made.host.calls.history.at(-1)?.reject(FORBIDDEN);
    await settle();

    const state = made.model.getSnapshot();
    expect(state.selection).toBeUndefined();
    expect(state.details).toBeUndefined();
    // The graph is read again, and nothing that names the resource is drawn meanwhile.
    expect(state.inspector).toBeUndefined();
  });

  it('lets go of the drawn graph for that refusal, as for a denial of the graph itself: the resource is not drawn, linked or opened until the graph is read again', async () => {
    const made = await selected();
    const reads = made.host.calls.neighbourhood.length;
    made.host.calls.history.at(-1)?.reject(FORBIDDEN);
    await settle();

    expect(made.host.calls.neighbourhood, 'the graph is read again').toHaveLength(reads + 1);
    expect(made.model.getSnapshot().scene?.nodes.map(({ label }) => label) ?? []).not.toContain('lb-1');
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(WITHHELD, 2_000));
    await settle();
    expect(made.model.getSnapshot().scene?.nodes.map(({ label }) => label)).not.toContain('lb-1');
  });

  it('is let go of for a refusal that says not found at once, without asking what the page’s own connection records again, even where its own kind of that name is being tried again', async () => {
    const tried = info({ recording: recording({ types: [{ type: 'widgets', state: 'recording', partial: false, details: 'recorded' }, { type: 'balancers', state: 'interrupted', partial: false, details: 'recorded' }] }) });
    const made = await selected({}, tried);
    const asked = made.host.calls.info.length;
    made.host.calls.history.at(-1)?.reject({ type: 'omniview:resource/not-found', title: 'Not found', status: 404, detail: 'Nothing is recorded.' });
    await settle();

    expect(made.model.getSnapshot().selection).toBeUndefined();
    expect(made.host.calls.info, 'what the connection of the page records says nothing of another connection').toHaveLength(asked);
    expect(made.host.calls.history.filter((call) => call.request.target.pluginID === 'orbit'), 'the old reference is not asked again').toHaveLength(1);
  });

  it('is kept as a removed resource only when it is a resource of this connection that went: the ghost is of what the page is about', async () => {
    const made = await opened();
    made.host.calls.neighbourhood[0]?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)], [edge(0, 1)]), 1_000));
    await settle();
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    made.signal({ data: true });
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]), 2_000));
    await settle();

    expect(made.model.getSnapshot().scene?.nodes.find(({ label }) => label === 's1')).toMatchObject({ state: 'removed' });
  });
});

describe('a comparison that ends now, with links', () => {
  const ROUTE = { ...paramsOf(REQUEST), at: instant(-3_600_000), compare: 'live' };

  async function compared(memory?: unknown) {
    const made = await opened({ params: ROUTE, ...(memory === undefined ? {} : { memory }) });
    made.host.calls.neighbourhood[0]?.resolve(settledAt(LINKED, 0));
    made.host.calls.neighbourhood[1]?.resolve(settledAt(LINKED, 1_000));
    made.host.calls.changes.find((call) => call.request.limit === 0)?.resolve(settledAt(changePage(), 1_000));
    await settle();
    return made;
  }

  it('follows the changes around its resource in the mode, to the depth and from the instant of the read that ends now: a change of another connection alone reads it again', async () => {
    const made = await compared({ links: 'all' });

    expect(feedsOf(made)).toEqual([expect.objectContaining({ target: expect.objectContaining({ pluginID: PLUGIN }), up: 2, down: 2, links: 'all', from: instant(1_000) })]);
    const reads = made.host.calls.neighbourhood.length;
    made.bindings.more(deltaOf({ nodes: [nodeChange('modified', instant(1_500), 'widgets', 'w1', '', CHECKOUT)], settled: instant(1_500) }));
    await settle();

    expect(made.host.calls.neighbourhood, 'both ends are read again').toHaveLength(reads + 2);
  });

  it('reads the changes of the axis and its coverage again for what is told, as the page that shows now does', async () => {
    const made = await compared();
    made.host.calls.changes.find((call) => call.request.limit !== 0)?.resolve(settledAt(changePage(), 1_000));
    made.host.calls.coverage.at(-1)?.resolve(settledAt({ populations: [], coverage: COMPLETE, truncation: { truncated: false, causes: [] } }, 1_000));
    await settle();
    const before = { changes: made.host.calls.changes.filter((call) => call.request.limit !== 0).length, coverage: made.host.calls.coverage.length };
    made.signal({ data: true });
    // The axis waits for the read of the two times, which says which resources the changes are scoped to.
    made.host.calls.neighbourhood.at(-2)?.resolve(settledAt(LINKED, 1_000));
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(LINKED, 2_000));
    made.host.calls.changes.filter((call) => call.request.limit === 0).at(-1)?.resolve(settledAt(changePage(), 2_000));
    await settle();

    expect(made.host.calls.changes.filter((call) => call.request.limit !== 0)).toHaveLength(before.changes + 1);
    expect(made.host.calls.coverage).toHaveLength(before.coverage + 1);
  });

  it('reads the whole range of the axis again, and not what came after it, when the resources of the later end change: a resource that came linked has changes from before', async () => {
    const made = await compared();
    const axis = () => made.host.calls.changes.filter((call) => call.request.limit !== 0);
    axis()[0]?.resolve(settledAt(changePage(), 1_000));
    made.host.calls.coverage.at(-1)?.resolve(settledAt({ populations: [], coverage: COMPLETE, truncation: { truncated: false, causes: [] } }, 1_000));
    await settle();
    made.signal({ data: true });
    expect(axis(), 'it waits for the read that says which resources the later end holds').toHaveLength(1);

    const more = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), FAR, farNode('orbit', 'east', 'balancers', 'lb-2', 1)], [keyEdge(0, 1), keyEdge(0, 2)]);
    made.host.calls.neighbourhood.at(-2)?.resolve(settledAt(LINKED, 1_000));
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(more, 2_000));
    made.host.calls.changes.filter((call) => call.request.limit === 0).at(-1)?.resolve(settledAt(changePage(), 2_000));
    await settle();

    expect(axis()).toHaveLength(2);
    expect(axis()[1]?.request.from, 'not the tail after the instant the changes held were complete up to').not.toBe(instant(1_000));
    expect(axis()[1]?.request.cursor).toBe('');
  });

  it('follows in no mode when the person chose none: the binding names none, as the reads do', async () => {
    const made = await compared();

    expect(feedsOf(made)).toEqual([expect.not.objectContaining({ links: expect.anything() })]);
  });

  it('says its indexing as the reads of both times do, and a comparison with links incomplete is not one of nothing changed', async () => {
    const made = await opened({ params: ROUTE });
    made.host.calls.neighbourhood[0]?.resolve(settledAt(LINKED, 0));
    made.host.calls.neighbourhood[1]?.resolve(settledAt({ ...LINKED, coverage: { ...COMPLETE, indexing: [{ plugin: 'orbit', connection: 'east', type: 'balancers', state: 'cold' }] } }, 1_000));
    made.host.calls.changes.find((call) => call.request.limit === 0)?.resolve(settledAt(changePage(), 1_000));
    await settle();

    const { view } = made.model.getSnapshot().compare;
    expect(view.kind === 'ready' ? view.data.linksIncomplete : undefined).toBe(true);
  });
});

describe('the weak links, which the hub answers with replacements and never with deltas', () => {
  /** The first page of the changes since the instant, cut: more than a page holds. */
  const CUT = (after: number) => ({ ...changePage([nodeChange('modified', instant(after), 'widgets', 'w1', '', CHECKOUT)], [], 'more'), settled: instant(after) });

  it('binds the feed again from the instant of the read that answers when the answer is cut, so that what comes after the first page is not frozen out', async () => {
    const made = await opened({ memory: { links: 'all' } });
    made.host.calls.neighbourhood[0]?.resolve(settledAt(LINKED, 1_000));
    await settle();
    made.host.calls.neighbourhood[1]?.resolve(settledAt(LINKED, 1_000));
    await settle();
    expect(feedsOf(made).map(({ from }) => from)).toEqual([instant(1_000)]);

    // The hub's answer to a read that follows weak links: the first page of the changes since the instant, whole, and no delta.
    made.bindings.feed(CUT(1_200));
    await settle();
    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(LINKED, 2_000));
    await settle();

    expect(feedsOf(made).map(({ from }) => from)).toEqual([instant(2_000)]);
  });

  it('reads the graph again for each replacement that holds a change, and only once while that read runs', async () => {
    const made = await opened({ memory: { links: 'all' } });
    made.host.calls.neighbourhood[0]?.resolve(settledAt(LINKED, 1_000));
    await settle();
    made.host.calls.neighbourhood[1]?.resolve(settledAt(LINKED, 1_000));
    await settle();
    const reads = made.host.calls.neighbourhood.length;

    made.bindings.feed(settledAt(changePage([nodeChange('modified', instant(1_300), 'widgets', 'w1', '', CHECKOUT)]), 1_300));
    made.bindings.feed(settledAt(changePage([nodeChange('modified', instant(1_400), 'widgets', 'w1', '', CHECKOUT)]), 1_400));

    expect(made.host.calls.neighbourhood).toHaveLength(reads + 1);
  });
});
