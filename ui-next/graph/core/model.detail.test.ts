import type { GraphEdge, GraphExplainRequest, GraphExplanation } from '@omniviewdev/runtime/models';
import { describe, expect, it, vi } from 'vitest';
import { deferred, type Deferred } from '../../testing/graphDouble';
import { paramsOf } from '../route';
import type { Json } from '../../shell/core/tabs/types';
import { address, changePage, COMPLETE, edge, HOST_FACTS, info, keyOf, neighbourhood, node, opened, REQUEST, settle, STATUS_SINCE, world, type World } from '../testing';
import { FACTS_GAP_MS } from './model';

// What a flow draws of a resource besides its place: the chips that the host says of recorded facts (with an age as of the picture's own instant), the badge of open findings, the values that a live source adds, and the explanation of a relationship that a card asks for. The page asks for
// the facts of the first, and the host's setting `graph.liveStatus` decides the second and the third. What is drawn is asserted through the model's snapshot, which the canvas, the list and the inspector read alike.

const START = 1_700_000_000_000;
const instant = (millis: number): string => String(millis * 1_000);
const CHECKOUT = [['region', 'checkout']] as const;
const CENTRE = keyOf(address('widgets', 'w1', CHECKOUT));
const CHILD = keyOf(address('sprockets', 's1'));
const STORED: GraphEdge = { ...edge(0, 1, 'owns'), sense: 'forward', origin: 'stored' };

const held = (type: string, id: string, depth: number, extra: Record<string, unknown> = {}, scope: ReadonlyArray<readonly [string, string]> = []) => Object.assign({}, node(type, id, depth, 'live', scope), extra);

/** The neighbourhood as the host answers it: the centre and one resource it owns, with what the test says of each, complete up to `settled` milliseconds. */
const answer = (centre: Record<string, unknown> = {}, child: Record<string, unknown> = {}, settled: number | null = START) => ({
  ...neighbourhood([held('widgets', 'w1', 0, centre, CHECKOUT), held('sprockets', 's1', 1, child)], [STORED]),
  ...(settled === null ? {} : { settled: instant(settled) }),
});

type Explained = Deferred<GraphExplanation> & { readonly request: GraphExplainRequest };
type Flow = World & { readonly detach: () => void; readonly explained: readonly Explained[] };

/** A page that draws a flow, with the setting of live status as the test says, and the explanations of the host as a test answers them. */
async function flow(options: { readonly status?: boolean; readonly params?: Record<string, Json>; readonly explain?: boolean } = {}): Promise<Flow> {
  const explained: Explained[] = [];
  const explain = options.explain === true
    ? (request: GraphExplainRequest) => {
      const call = Object.assign(deferred<GraphExplanation>(), { request });
      explained.push(call);
      return call;
    }
    : undefined;
  const made = world({ ...(options.params === undefined ? {} : { params: options.params }), ...(explain === undefined ? {} : { explain }) });
  made.model.setProjection(undefined, false, 'flow');
  made.model.setLiveStatus(options.status ?? true);
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(info());
  await settle();
  return { ...made, detach, explained };
}

const nodeOf = (made: World, id = CENTRE) => made.model.getSnapshot().scene?.nodes.find((candidate) => candidate.id === id);

describe('the chips of the host on a flow', () => {
  it('says them from the facts that the flow asked for, with the age as of the instant that the host certified', async () => {
    const made = await flow();
    expect(made.host.calls.neighbourhood[0]?.request.attributes).toEqual(['status', 'statusRole', ...HOST_FACTS, STATUS_SINCE]);
    made.host.calls.neighbourhood[0]?.resolve(answer({ attributes: { restarts: 2, readyReplicas: 1, desiredReplicas: 3, createdAt: START - 30_000 } }));
    await settle();

    expect(nodeOf(made)?.chips).toEqual([{ id: 'restarts', text: '2 restarts' }, { id: 'readyReplicas', text: '1/3 ready' }, { id: 'createdAt', text: 'Age 30 s' }]);
    expect(nodeOf(made, CHILD)?.chips).toBeUndefined();
    made.detach();
  });

  it('says them without the setting of live status, which only the status, the findings and the values of the signals wait for', async () => {
    const made = await flow({ status: false });
    expect(made.host.calls.neighbourhood[0]?.request.attributes).toEqual(HOST_FACTS);
    made.host.calls.neighbourhood[0]?.resolve(answer({ attributes: { restarts: 0, createdAt: START - 90_000 } }));
    await settle();

    expect(nodeOf(made)?.chips).toEqual([{ id: 'restarts', text: '0 restarts' }, { id: 'createdAt', text: 'Age 1 min' }]);
    made.detach();
  });

  it('measures the age of a picture of the past from the time that was asked for, and says none when the host certified no instant', async () => {
    const at = START - 3_600_000;
    const past = await flow({ params: paramsOf({ ...REQUEST, at: instant(at) }), status: false });
    past.host.calls.neighbourhood[0]?.resolve(answer({ attributes: { createdAt: at - 45_000 } }, {}, null));
    await settle();
    expect(nodeOf(past)?.chips).toEqual([{ id: 'createdAt', text: 'Age 45 s' }]);
    past.detach();

    const unsaid = await flow({ status: false });
    unsaid.host.calls.neighbourhood[0]?.resolve(answer({ attributes: { restarts: 1, createdAt: START - 45_000 } }, {}, null));
    await settle();
    expect(nodeOf(unsaid)?.chips, 'there is no clock to ask instead').toEqual([{ id: 'restarts', text: '1 restart' }]);
    unsaid.detach();
  });

  /** The host reads again for a change and answers what it answered, complete up to a later instant: `made` is a flow whose first read is already in. */
  async function readAgain(made: Flow, nth: number, centre: Record<string, unknown>, settled: number): Promise<void> {
    made.advance(FACTS_GAP_MS);
    made.signal({ data: true });
    made.host.calls.neighbourhood[nth]?.resolve(answer(centre, {}, settled));
    await settle();
  }

  it('keeps the scene of a read that says what the last said while no resource is young enough to say an age, though the instant moved', async () => {
    const made = await flow();
    const old = { attributes: { restarts: 1, createdAt: START - 7_200_000 } };
    made.host.calls.neighbourhood[0]?.resolve(answer(old));
    await settle();
    // The first page of the feed is covered by no read that began before the feed was bound: the graph is read once more, with it bound.
    made.advance(FACTS_GAP_MS);
    made.host.calls.neighbourhood[1]?.resolve(answer(old));
    await settle();
    const before = made.model.getSnapshot().scene;
    expect(nodeOf(made)?.chips).toEqual([{ id: 'restarts', text: '1 restart' }]);

    await readAgain(made, 2, old, START + 2_000);
    await readAgain(made, 3, old, START + 4_000);
    expect(made.host.calls.neighbourhood, 'the host was asked each time').toHaveLength(4);
    expect(made.model.getSnapshot().scene, 'two hours old is two hours old two seconds later: nothing drawn is made again').toBe(before);
    made.detach();
  });

  it('makes the scene again while a resource is young enough to say an age, and says the age as of the new instant', async () => {
    const made = await flow();
    const young = { attributes: { createdAt: START - 30_000 } };
    made.host.calls.neighbourhood[0]?.resolve(answer(young));
    await settle();
    const before = made.model.getSnapshot().scene;
    expect(nodeOf(made)?.chips).toEqual([{ id: 'createdAt', text: 'Age 30 s' }]);

    await readAgain(made, 1, young, START + 2_000);
    expect(made.model.getSnapshot().scene).not.toBe(before);
    expect(nodeOf(made)?.chips).toEqual([{ id: 'createdAt', text: 'Age 32 s' }]);
    made.detach();
  });

  it('makes it once more when the last young resource grows old, and keeps it after that', async () => {
    const made = await flow();
    const nearly = { attributes: { createdAt: START - 3_599_000 } };
    made.host.calls.neighbourhood[0]?.resolve(answer(nearly));
    await settle();
    expect(nodeOf(made)?.chips).toEqual([{ id: 'createdAt', text: 'Age 59 min' }]);

    await readAgain(made, 1, nearly, START + 2_000);
    expect(nodeOf(made)?.chips, 'an hour is no longer recent').toBeUndefined();
    const old = made.model.getSnapshot().scene;
    await readAgain(made, 2, nearly, START + 4_000);
    expect(made.model.getSnapshot().scene).toBe(old);
    made.detach();
  });

  it('makes it again for a resource made just after the instant, since its first age is the next one the picture says', async () => {
    const made = await flow();
    const skewed = { attributes: { createdAt: START + 5_000 } };
    made.host.calls.neighbourhood[0]?.resolve(answer(skewed));
    await settle();
    expect(nodeOf(made)?.chips, 'it is not made yet at the instant of the picture').toBeUndefined();

    await readAgain(made, 1, skewed, START + 2_000);
    expect(nodeOf(made)?.chips).toBeUndefined();
    await readAgain(made, 2, skewed, START + 6_000);
    expect(nodeOf(made)?.chips).toEqual([{ id: 'createdAt', text: 'Age 1 s' }]);
    made.detach();
  });

  it('draws none in rings, which ask for none of the facts', async () => {
    const made = await opened();
    expect(made.host.calls.neighbourhood[0]?.request).not.toHaveProperty('attributes');
    made.host.calls.neighbourhood[0]?.resolve(answer({ attributes: { restarts: 2 } }));
    await settle();
    expect(nodeOf(made)?.chips).toBeUndefined();
    made.detach();
  });
});

describe('the findings of a flow', () => {
  it('badges the open findings of a live resource with the highest step of the six, and says the same in the inspector', async () => {
    const made = await flow();
    made.host.calls.neighbourhood[0]?.resolve(answer({ findings: { count: 2, severity: 'fatal' } }, { findings: { count: 1, severity: 'catastrophic' } }));
    await settle();

    expect(nodeOf(made)?.findings).toEqual({ count: 2, severity: 'fatal' });
    expect(nodeOf(made, CHILD)?.findings, 'a step that is not on the scale says nothing').toBeUndefined();
    made.model.select({ kind: 'node', id: CENTRE });
    expect(made.model.getSnapshot().inspector).toMatchObject({ kind: 'node', facts: { findings: { count: 2, severity: 'fatal' } } });
    made.detach();
  });

  it('badges nothing while the setting is off, however the read answered', async () => {
    const made = await flow({ status: false });
    made.host.calls.neighbourhood[0]?.resolve(answer({ findings: { count: 3, severity: 'error' } }));
    await settle();
    expect(nodeOf(made)?.findings).toBeUndefined();
    made.model.select({ kind: 'node', id: CENTRE });
    expect(made.model.getSnapshot().inspector).toMatchObject({ kind: 'node', facts: { findings: undefined } });
    made.detach();
  });
});

describe('the values that a live source says of the cards', () => {
  const size = { id: 'signal:size', text: '1 KiB', tip: 'Size: 1 KiB' };
  const rate = { id: 'signal:rate', text: '12/s', tip: 'Rate: 12/s' };

  async function drawn(status = true) {
    const made = await flow({ status });
    made.host.calls.neighbourhood[0]?.resolve(answer({ attributes: { restarts: 1 } }));
    await settle();
    return made;
  }

  it('are offered only for a current flow of live status', async () => {
    const live = await drawn();
    expect(live.model.getSnapshot().valuesOn).toBe(true);
    live.model.setProjection(undefined, false, 'rings');
    expect(live.model.getSnapshot().valuesOn, 'rings draw no card for a value').toBe(false);
    live.detach();

    const off = await drawn(false);
    expect(off.model.getSnapshot().valuesOn).toBe(false);
    off.detach();
  });

  it('are drawn after the chips of the card itself, in the card and in the inspector, and are the same scene until they change', async () => {
    const made = await drawn();
    const before = made.model.getSnapshot().scene;
    const values = new Map([[CENTRE, [size, rate]], [CHILD, [rate]]]);
    made.model.hearValues(values);

    const after = made.model.getSnapshot().scene;
    expect(nodeOf(made)?.chips).toEqual([{ id: 'restarts', text: '1 restart' }, size, rate]);
    expect(nodeOf(made, CHILD)?.chips).toEqual([rate]);
    expect(after?.byId, 'the records of the inspector are the same').toBe(before?.byId);
    made.model.select({ kind: 'node', id: CENTRE });
    expect(made.model.getSnapshot().inspector).toMatchObject({ kind: 'node', facts: { chips: [{ id: 'restarts' }, size, rate] } });

    made.model.hearValues(values);
    made.model.select(undefined);
    expect(made.model.getSnapshot().scene, 'the same values draw the same scene').toBe(after);
    made.model.hearValues(new Map());
    expect(made.model.getSnapshot().scene, 'and none draw the one before them').toBe(before);
    made.detach();
  });

  it('are not drawn where the picture is not a current flow of live status, nor for a card that is not present', async () => {
    const made = await flow();
    made.host.calls.neighbourhood[0]?.resolve({ ...answer(), nodes: [held('widgets', 'w1', 0, {}, CHECKOUT), { ...held('sprockets', 's1', 1), state: 'removed' }] });
    await settle();
    made.model.hearValues(new Map([[CENTRE, [size]], [CHILD, [rate]]]));
    expect(nodeOf(made)?.chips).toEqual([size]);
    expect(nodeOf(made, CHILD)?.chips, 'a resource that is gone has no value').toBeUndefined();

    made.model.setLiveStatus(false);
    await settle();
    expect(nodeOf(made)?.chips, 'with the setting off, the values that were told are not drawn').toBeUndefined();
    made.detach();
  });

  it('are not drawn on the two pictures of a comparison', async () => {
    const at = instant(START - 3_600_000);
    const made = await opened({ params: paramsOf({ ...REQUEST, at, compare: 'live' }) });
    made.model.setProjection(undefined, false, 'flow');
    made.model.setLiveStatus(true);
    made.host.calls.neighbourhood.at(-2)?.resolve(answer());
    made.host.calls.neighbourhood.at(-1)?.resolve(answer());
    made.host.calls.changes.filter(({ request }) => request.limit === 0).at(-1)?.resolve(changePage());
    await settle();
    made.model.hearValues(new Map([[CENTRE, [size]]]));
    expect(made.model.getSnapshot().valuesOn).toBe(false);
    expect(nodeOf(made)?.chips).toBeUndefined();
    made.detach();
  });
});

describe('the explanation of a relationship of the picture', () => {
  const FORBIDDEN = { type: 'omniview:resource/forbidden', title: 'Forbidden', status: 403, detail: 'The host refuses it.' };
  const lineOf = (made: World): string => [...(made.model.getSnapshot().scene?.edgeById.keys() ?? [])][0] ?? '';
  const hop = (): GraphExplanation => ({ related: true, nodes: [held('widgets', 'w1', 0, {}, CHECKOUT), held('sprockets', 's1', 1)], edges: [STORED], coverage: COMPLETE, truncation: { truncated: false, causes: [] } });

  async function explaining() {
    const made = await flow({ explain: true });
    made.host.calls.neighbourhood[0]?.resolve(answer());
    await settle();
    return made;
  }

  it('is offered by the picture once the host can say it, and reads nothing until a card asks', async () => {
    const made = await explaining();
    const ask = made.model.getSnapshot().explainEdge;
    expect(ask).toBeTypeOf('function');
    expect(made.explained).toHaveLength(0);

    const asked = ask?.(lineOf(made));
    expect(made.explained).toHaveLength(1);
    expect(made.explained[0]?.request).toMatchObject({ at: '', hops: 1 });
    made.explained[0]?.resolve(hop());
    await expect(asked).resolves.toMatchObject({ kind: 'ready' });

    made.model.select({ kind: 'node', id: CENTRE });
    expect(made.model.getSnapshot().explainEdge, 'a change of the selection leaves the picture, and its explanations, as they are').toBe(ask);
    made.detach();
  });

  it('is absent where the host has no such read, and for a comparison', async () => {
    const without = await flow();
    without.host.calls.neighbourhood[0]?.resolve(answer());
    await settle();
    expect(without.model.getSnapshot().explainEdge).toBeUndefined();
    without.detach();

    const compared = world({ params: paramsOf({ ...REQUEST, at: instant(START - 3_600_000), compare: 'live' }), explain: () => deferred<GraphExplanation>() });
    compared.model.setProjection(undefined, false, 'flow');
    compared.attach();
    compared.host.calls.info[0]?.resolve(info());
    await settle();
    compared.host.calls.neighbourhood.at(-2)?.resolve(answer());
    compared.host.calls.neighbourhood.at(-1)?.resolve(answer());
    compared.host.calls.changes.filter(({ request }) => request.limit === 0).at(-1)?.resolve(changePage());
    await settle();
    expect(compared.model.getSnapshot().explainEdge).toBeUndefined();
  });

  it('ends with the picture: another read stops what was asked of the one before, and the answers of the new picture are its own', async () => {
    const made = await explaining();
    const first = made.model.getSnapshot().explainEdge;
    const asked = first?.(lineOf(made));
    made.advance(FACTS_GAP_MS);
    made.signal({ data: true });
    expect(made.host.calls.neighbourhood).toHaveLength(2);
    made.host.calls.neighbourhood[1]?.resolve({ ...neighbourhood([held('widgets', 'w1', 0, {}, CHECKOUT), held('sprockets', 's1', 1), held('sprockets', 's2', 1)], [STORED, { ...edge(0, 2, 'owns'), sense: 'forward', origin: 'stored' }]), settled: instant(START + 2_000) });
    await settle();

    const second = made.model.getSnapshot().explainEdge;
    expect(made.explained[0]?.cancelled(), 'the read for the old picture was ended').toBe(true);
    await expect(asked).resolves.toEqual({ kind: 'unavailable' });
    expect(second).not.toBe(first);
    await expect(first?.(lineOf(made))).resolves.toEqual({ kind: 'unavailable' });
    void second?.(lineOf(made));
    expect(made.explained, 'and the new picture reads for itself').toHaveLength(2);
    made.detach();
  });

  it('ends with the page: a page that is not attached has none, and what was asked is ended', async () => {
    const made = await explaining();
    const ask = made.model.getSnapshot().explainEdge;
    const asked = ask?.(lineOf(made));
    made.detach();
    expect(made.explained[0]?.cancelled()).toBe(true);
    await expect(asked).resolves.toEqual({ kind: 'unavailable' });
    expect(made.model.getSnapshot().explainEdge).toBeUndefined();
    expect(made.explained).toHaveLength(1);
  });

  it('asks the host what it may read again when the host refuses as it refuses any read, and answers no more for that picture', async () => {
    const made = await explaining();
    const ask = made.model.getSnapshot().explainEdge;
    const asked = ask?.(lineOf(made));
    expect(made.host.calls.info).toHaveLength(1);
    made.explained[0]?.reject(FORBIDDEN);
    await settle();

    await expect(asked).resolves.toEqual({ kind: 'unavailable' });
    expect(made.host.calls.info, 'what the page may read of the connection is asked again').toHaveLength(2);
    await expect(ask?.(lineOf(made))).resolves.toEqual({ kind: 'unavailable' });
    expect(made.explained).toHaveLength(1);
    made.detach();
  });

  it('is no part of what the facts of a line say: they are of the picture, and read nothing', async () => {
    const made = await explaining();
    made.model.select({ kind: 'edge', id: lineOf(made) });
    expect(made.model.getSnapshot().inspector).toMatchObject({ kind: 'edge', facts: { strength: 'strong', origin: 'stored', sense: 'forward' } });
    expect(made.explained).toHaveLength(0);
    made.detach();
  });
});
