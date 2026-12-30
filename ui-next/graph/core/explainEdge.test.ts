import { sceneOf } from '@omniviewdev/runtime/api';
import type {
  GraphEdge,
  GraphExplainRequest,
  GraphExplanation,
  GraphNeighbourhood,
} from '@omniviewdev/runtime/models';
import { describe, expect, it, vi } from 'vitest';
import { deferred, type Deferred } from '../../testing/graphDouble';
import { COMPLETE, CONNECTION, edge, neighbourhood, node, PLUGIN } from '../testing';
import { SCENE_WORDS } from '../words';
import { edgeExplanations, type EdgeExplanationResult } from './explainEdge';
import type { GraphData } from './types';

// The explanation of a relationship is asked for by the card that shows it, of the two resources as the picture holds them, and answers only for the relationship that the card is of. Binding it reads nothing.

const CHECKOUT = [['region', 'checkout']] as const;
const CENTRE = node('widgets', 'w1', 0, 'live', CHECKOUT);
const CHILD = node('sprockets', 's1', 1);
const STORED: GraphEdge = { ...edge(0, 1, 'owns'), sense: 'forward', origin: 'stored' };
const options = {
  hiddenKinds: new Set<string>(),
  hiddenRelationships: new Set<string>(),
  showRemoved: true,
  kindName: (type: string) => type,
  words: SCENE_WORDS,
};

type Call = Deferred<GraphExplanation> & { readonly request: GraphExplainRequest };

function bound(
  read: GraphNeighbourhood = neighbourhood([CENTRE, CHILD], [STORED]),
  at: string | undefined = undefined,
) {
  const calls: Call[] = [];
  const port = vi.fn((request: GraphExplainRequest) => {
    const call = Object.assign(deferred<GraphExplanation>(), { request });
    calls.push(call);
    return call;
  });
  const revoke = vi.fn();
  const data: GraphData = { read, at, readMs: 0, readAt: '1', settled: '', liveStatus: false };
  const scene = sceneOf(read, options);
  const explanations = edgeExplanations(
    port,
    { data, scene, at: at ?? '', plugin: PLUGIN, connection: CONNECTION },
    revoke,
  );
  const lines = [...scene.edgeById.values()];
  return { calls, port, revoke, scene, ...explanations, ids: lines.map(({ id }) => id) };
}

const answer = (hop: GraphEdge, over: Partial<GraphExplanation> = {}): GraphExplanation => ({
  related: true,
  nodes: [CENTRE, CHILD],
  edges: [hop],
  coverage: COMPLETE,
  truncation: { truncated: false, causes: [] },
  ...over,
});

const FORBIDDEN = {
  type: 'omniview:resource/forbidden',
  title: 'Forbidden',
  status: 403,
  detail: 'The host refuses it.',
};

describe('the explanation of a relationship', () => {
  it('reads nothing until a card asks, and then asks about the two ends as the picture holds them, one hop apart', () => {
    const { port, ask, ids, calls } = bound();
    expect(port).not.toHaveBeenCalled();
    void ask(ids[0] ?? '');
    expect(calls).toHaveLength(1);
    expect(calls[0]?.request).toEqual({
      from: {
        pluginID: PLUGIN,
        route: CENTRE.resource.route,
        reference: CENTRE.resource.reference,
      },
      to: { pluginID: PLUGIN, route: CHILD.resource.route, reference: CHILD.resource.reference },
      at: '',
      hops: 1,
    });
  });

  it('asks as of the time the picture was read at, when it was read at one', () => {
    const { ask, ids, calls } = bound(neighbourhood([CENTRE, CHILD], [STORED]), '1699995000000000');
    void ask(ids[0] ?? '');
    expect(calls[0]?.request.at).toBe('1699995000000000');
  });

  it('says the hop that the host read when it is the very relationship, and asks once for every card that shows it', async () => {
    const { ask, ids, calls } = bound();
    const first = ask(ids[0] ?? '');
    const second = ask(ids[0] ?? '');
    expect(second).toBe(first);
    expect(calls).toHaveLength(1);
    calls[0]?.resolve(answer(STORED));
    await expect(first).resolves.toEqual({ kind: 'ready', hop: STORED });
  });

  it.each<[string, Partial<GraphExplanation> | ((hop: GraphEdge) => Partial<GraphExplanation>)]>([
    ['it is not related', { related: false, reason: 'unrelated', nodes: [], edges: [] }],
    ['it says two hops', (hop) => ({ edges: [hop, hop] })],
    ['it names no hop', { edges: [] }],
    ['it names ends that are not the two it was asked of', { nodes: [CHILD, CENTRE] }],
    [
      'the hop is another declaration of the same ends',
      (hop) => ({ edges: [{ ...hop, type: 'uses' }] }),
    ],
    ['the hop reads the other way', (hop) => ({ edges: [{ ...hop, sense: 'inverse' }] })],
    ['the hop began at another time', (hop) => ({ edges: [{ ...hop, from: '2000' }] })],
    [
      'the hop holds other facts',
      (hop) => ({ edges: [{ ...hop, attributes: { path: '/data' } }] }),
    ],
  ])('says it is unavailable when %s', async (_, change) => {
    const { ask, ids, calls } = bound();
    const asked = ask(ids[0] ?? '');
    calls[0]?.resolve({
      ...answer(STORED),
      ...(typeof change === 'function' ? change(STORED) : change),
    });
    await expect(asked).resolves.toEqual({ kind: 'unavailable' });
  });

  it('reads nothing for a relationship that was not stored, one that is not in the picture, or one whose ends the card cannot name', async () => {
    const keyed = bound(neighbourhood([CENTRE, CHILD], [{ ...STORED, origin: 'keys' }]));
    await expect(keyed.ask(keyed.ids[0] ?? '')).resolves.toEqual({ kind: 'unavailable' });
    const alone = bound();
    await expect(alone.ask('not a line')).resolves.toEqual({ kind: 'unavailable' });
    // Only the resource that exists now has an explanation of its own: a removed one is no end of a card.
    const removed = bound(neighbourhood([CENTRE, node('sprockets', 's1', 1, 'removed')], [STORED]));
    await expect(removed.ask(removed.ids[0] ?? '')).resolves.toEqual({ kind: 'unavailable' });
    const unresolved = bound(
      neighbourhood([CENTRE, node('sprockets', 's1', 1, 'live', [], true)], [STORED]),
    );
    await expect(unresolved.ask(unresolved.ids[0] ?? '')).resolves.toEqual({ kind: 'unavailable' });
    expect(keyed.port).not.toHaveBeenCalled();
    expect(alone.port).not.toHaveBeenCalled();
    expect(removed.port).not.toHaveBeenCalled();
    expect(unresolved.port).not.toHaveBeenCalled();
  });

  it('reads nothing for a line that stands for two declarations of the same ends, since the card could not say which it explains', async () => {
    const twice = bound(neighbourhood([CENTRE, CHILD], [STORED, { ...STORED, label: 'again' }]));
    expect(twice.ids).toHaveLength(1);
    await expect(twice.ask(twice.ids[0] ?? '')).resolves.toEqual({ kind: 'unavailable' });
    expect(twice.port).not.toHaveBeenCalled();
  });

  it('says why a read failed, and asks the host again for the next card', async () => {
    const { ask, ids, calls, revoke } = bound();
    const first = ask(ids[0] ?? '');
    calls[0]?.reject({
      type: 'omniview:internal',
      title: 'Broken',
      status: 500,
      detail: 'The host stumbled.',
    });
    await expect(first).resolves.toMatchObject({
      kind: 'failed',
      problem: { kind: 'other', title: 'Broken' },
    });
    expect(
      revoke,
      'a failure that is the read’s own is not the refusal of the connection',
    ).not.toHaveBeenCalled();
    void ask(ids[0] ?? '');
    expect(calls).toHaveLength(2);
  });

  it('lets go of the page’s reads of the connection when the host refuses this one as it refuses any, and answers nothing afterwards', async () => {
    const { ask, ids, calls, revoke } = bound();
    const first = ask(ids[0] ?? '');
    calls[0]?.reject(FORBIDDEN);
    await expect(
      first,
      'the card that asked is told nothing of it, and nothing comes after',
    ).resolves.toEqual({ kind: 'unavailable' });
    expect(revoke).toHaveBeenCalledTimes(1);
    await expect(ask(ids[0] ?? '')).resolves.toEqual({ kind: 'unavailable' });
    expect(calls, 'nothing is read for a binding that was let go of').toHaveLength(1);
  });

  it('says the same when the host answers that the ends are out of its reach', async () => {
    const { ask, ids, calls, revoke } = bound();
    const asked = ask(ids[0] ?? '');
    calls[0]?.resolve({
      related: false,
      reason: 'outOfReach',
      nodes: [],
      edges: [],
      coverage: COMPLETE,
      truncation: { truncated: false, causes: [] },
    });
    await expect(asked).resolves.toEqual({ kind: 'unavailable' });
    expect(revoke).toHaveBeenCalledTimes(1);
  });

  it('ends the reads that are in flight with the picture, and answers each asker that it is unavailable', async () => {
    const { ask, stop, ids, calls, revoke } = bound();
    const asked = ask(ids[0] ?? '');
    stop();
    expect(calls[0]?.cancelled()).toBe(true);
    await expect(asked).resolves.toEqual({ kind: 'unavailable' });
    // An answer that comes after is nothing: the picture it was of is gone.
    calls[0]?.resolve(answer(STORED));
    await Promise.resolve();
    await expect(ask(ids[0] ?? '')).resolves.toEqual({ kind: 'unavailable' });
    expect(calls).toHaveLength(1);
    expect(revoke).not.toHaveBeenCalled();
  });

  it('holds the answers of at most sixty-four relationships, and ends the read of the one asked for longest ago', () => {
    const children = Array.from({ length: 65 }, (_, index) =>
      node('sprockets', `s${String(index)}`, 1),
    );
    const { ask, ids, calls, scene } = bound(
      neighbourhood(
        [CENTRE, ...children],
        children.map((_, index): GraphEdge => ({
          ...edge(0, index + 1, 'owns'),
          sense: 'forward',
          origin: 'stored',
        })),
      ),
    );
    const ordered = [...scene.edgeById.values()]
      .sort((a, b) => a.id.localeCompare(b.id))
      .map(({ id }) => id);
    expect(ordered).toHaveLength(65);
    expect(new Set(ids).size).toBe(65);
    const results: Array<Promise<EdgeExplanationResult>> = [];
    for (const id of ordered.slice(0, 64)) {
      results.push(ask(id));
    }

    expect(calls).toHaveLength(64);
    void ask(ordered[64] ?? '');
    expect(calls).toHaveLength(65);
    expect(calls[0]?.cancelled(), 'the oldest').toBe(true);
    expect(calls[1]?.cancelled()).toBe(false);
    expect(results).toHaveLength(64);
  });
});
