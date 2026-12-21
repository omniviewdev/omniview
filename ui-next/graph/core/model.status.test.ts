import type { StatusRole } from '@omniviewdev/kit';
import { graphLenses } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { deltaOf } from '../../testing/graphDouble';
import { paramsOf } from '../route';
import { address, edge, HOST_FACTS, info, keyOf, neighbourhood, node, nodeChange, opened, REQUEST, settle, STATUS_SINCE, world, type World } from '../testing';
import { FACTS_GAP_MS } from './model';

// The host's setting `graph.liveStatus` decides whether a page asks for the status of the resources it shows and draws it. It is off until a person turns it on. Off, the page asks for no status fact and draws none: nothing of
// live status runs. On, the page reads the current graph with `status` and `statusRole`, draws only what that read said, and never moves a node for it. A flow asks for the facts that the host says as chips of its own (`HOST_FACTS`) whatever the setting says, and for the
// time a status began once it asks for the status.

const CHECKOUT = [['region', 'checkout']] as const;
const SUBJECT = keyOf(address('sprockets', 's1', CHECKOUT));
const WORD = 'Review required';
const FACTS = ['status', 'statusRole'];
/** What a flow asks for while the status is asked for: the status, the host's own facts, and the time the status began. */
const ASKED = [...FACTS, ...HOST_FACTS, STATUS_SINCE];
const instant = (after: number): string => String((1_700_000_000_000 + after) * 1_000);

const answer = (after: number, role?: StatusRole, word = WORD) => ({
  ...neighbourhood([
    { ...node('widgets', 'w1', 0, 'live', CHECKOUT), attributes: { team: 'East' } },
    { ...node('sprockets', 's1', 1, 'live', CHECKOUT), attributes: { team: 'East', ...(role === undefined ? {} : { status: word, statusRole: role }) } },
  ], [edge(0, 1)]),
  settled: instant(after),
});
const modified = (after: number) => nodeChange('modified', instant(after), 'sprockets', 's1', '', CHECKOUT);
const statusOf = (made: World) => made.model.getSnapshot().scene?.nodes.find(({ id }) => id === SUBJECT)?.status;

/** A page that draws a flow, and was told the setting is on before its first read. */
async function live() {
  const made = world();
  made.model.setProjection(undefined, false, 'flow');
  made.model.setLiveStatus(true);
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(info());
  await settle();
  return { ...made, detach };
}

describe('live graph status', () => {
  it('asks for no status and draws none while the setting is off, even for an explicit projection and an answer that carries it', async () => {
    const made = await opened();
    const calls = made.host.calls.neighbourhood;
    expect(calls[0]?.request).not.toHaveProperty('attributes');
    made.model.setLiveStatus(false);
    made.model.setProjection(undefined, true);
    expect(calls, 'the person asked, and the host said no: nothing is asked again').toHaveLength(1);
    calls[0]?.resolve(answer(1_000, 'error'));
    await settle();

    expect(statusOf(made)).toBeUndefined();
    expect(made.model.getSnapshot().scene?.byId.get(SUBJECT)?.attributes, 'nor do the details of the resource hold what was not asked for').toEqual({ team: 'East' });
    made.bindings.more(deltaOf({ nodes: [modified(2_000)] }));
    made.advance(FACTS_GAP_MS);
    expect(calls.every(({ request }) => request.attributes === undefined), 'no read asked for it').toBe(true);
  });

  it('asks for no status in rings, which draw none, and asks for it once the page draws a flow', async () => {
    const made = await opened();
    const calls = made.host.calls.neighbourhood;
    calls[0]?.resolve(answer(1_000, 'error'));
    await settle();
    // The feed is bound once the graph is read, and its first page is covered by no read that began before it.
    calls[1]?.resolve(answer(1_000, 'error'));
    await settle();

    made.model.setLiveStatus(true);
    expect(calls, 'a read of facts that nothing draws is cost for nothing').toHaveLength(2);
    expect(statusOf(made)).toBeUndefined();

    made.model.setProjection(undefined, false, 'flow');
    expect(calls[2]?.request.attributes).toEqual(ASKED);
    calls[2]?.resolve(answer(2_000, 'error'));
    await settle();
    expect(statusOf(made)).toEqual({ role: 'error', label: WORD });

    made.model.setProjection(undefined, false, 'rings');
    expect(calls[3]?.request, 'and for none when it draws rings again').not.toHaveProperty('attributes');
    calls[3]?.resolve(answer(3_000, 'error'));
    await settle();
    expect(statusOf(made)).toBeUndefined();
    expect(calls).toHaveLength(4);
  });

  it('reads the current graph again when the setting is turned on, draws the word and its role, and moves nothing', async () => {
    const made = await opened();
    const calls = made.host.calls.neighbourhood;
    calls[0]?.resolve(answer(1_000));
    await settle();
    calls[1]?.resolve(answer(1_000));
    await settle();
    made.model.setProjection(undefined, false, 'flow');
    expect(calls[2]?.request.attributes, 'a flow asks for the facts of the host alone while the setting is off').toEqual(HOST_FACTS);
    const before = made.model.getSnapshot().scene;
    expect(statusOf(made)).toBeUndefined();

    made.model.setLiveStatus(true);
    expect(calls[2]?.cancelled(), 'and the read that asks for the status replaces it').toBe(true);
    expect(calls[3]?.request.attributes).toEqual(ASKED);
    calls[3]?.resolve(answer(2_000, 'attention'));
    await settle();

    const after = made.model.getSnapshot().scene;
    expect(statusOf(made)).toEqual({ role: 'attention', label: WORD });
    expect(after?.nodes.map(({ id }) => id)).toEqual(before?.nodes.map(({ id }) => id));
    expect(after).toMatchObject({ centreId: before?.centreId, direction: before?.direction, groups: before?.groups, edges: before?.edges });
    expect(calls).toHaveLength(4);
  });

  it('reads a newer modification once for a burst, and a word with no role is the word alone', async () => {
    const made = await live();
    const calls = made.host.calls.neighbourhood;
    calls[0]?.resolve(answer(1_000, 'attention'));
    await settle();
    made.advance(FACTS_GAP_MS);
    expect(statusOf(made)).toEqual({ role: 'attention', label: WORD });

    made.bindings.more(deltaOf({ nodes: [modified(2_000)] }));
    expect(calls).toHaveLength(2);
    expect(calls[1]?.request.attributes).toEqual(ASKED);
    made.bindings.more(deltaOf({ nodes: [modified(2_100)] }));
    made.bindings.more(deltaOf({ nodes: [modified(2_200)] }));
    expect(calls, 'what comes within the gap waits for it').toHaveLength(2);
    calls[1]?.resolve(answer(2_000, undefined));
    await settle();
    expect(statusOf(made), 'the read said no word, so none is drawn').toBeUndefined();

    made.advance(FACTS_GAP_MS);
    expect(calls, 'and is one read when the gap ends').toHaveLength(3);
    calls[2]?.resolve({ ...answer(3_000), nodes: answer(3_000, 'info', 'Pinned').nodes });
    await settle();
    expect(statusOf(made)).toEqual({ role: 'info', label: 'Pinned' });
  });

  it('stops asking for and drawing status when the setting goes off, even if the read it ended answers last', async () => {
    const made = await opened();
    const calls = made.host.calls.neighbourhood;
    calls[0]?.resolve(answer(1_000));
    await settle();
    calls[1]?.resolve(answer(1_000));
    await settle();

    made.model.setProjection(undefined, false, 'flow');
    made.model.setLiveStatus(true);
    calls[3]?.resolve(answer(2_000, 'attention'));
    await settle();
    made.advance(FACTS_GAP_MS);
    expect(statusOf(made)).toEqual({ role: 'attention', label: WORD });

    made.bindings.more(deltaOf({ nodes: [modified(3_000)] }));
    const held = calls[4];
    expect(held?.request.attributes).toEqual(ASKED);
    made.model.setLiveStatus(false);
    expect(held?.cancelled()).toBe(true);
    expect(statusOf(made), 'nothing is drawn from the read that was answered before').toBeUndefined();
    expect(calls[5]?.request.attributes, 'and the read that replaces it asks for the status of none').toEqual(HOST_FACTS);
    calls[5]?.resolve(answer(4_000));
    await settle();

    held?.resolve(answer(5_000, 'error'));
    await settle();
    expect(made.model.getSnapshot().now).toBe(instant(4_000));
    expect(statusOf(made)).toBeUndefined();
  });

  it('draws no status for a graph at a time in the past, whatever the setting says', async () => {
    const at = instant(-3_600_000);
    const made = world({ params: paramsOf({ ...REQUEST, at }) });
    made.model.setProjection(undefined, false, 'flow');
    made.model.setLiveStatus(true);
    made.attach();
    made.host.calls.info[0]?.resolve(info());
    await settle();

    const [asked] = made.host.calls.neighbourhood;
    expect(asked?.request.at).toBe(at);
    expect(asked?.request.attributes, 'what was recorded then, and no status').toEqual(HOST_FACTS);
    asked?.resolve(answer(1_000, 'error'));
    await settle();
    expect(statusOf(made)).toBeUndefined();
  });

  it('draws no status while the host does not keep the page current, and draws it again from the next read', async () => {
    const made = await live();
    const calls = made.host.calls.neighbourhood;
    calls[0]?.resolve(answer(1_000, 'attention'));
    await settle();
    made.advance(FACTS_GAP_MS);
    calls[1]?.resolve(answer(1_000, 'attention'));
    await settle();
    expect(statusOf(made)).toEqual({ role: 'attention', label: WORD });

    made.bindings.live(false);
    await settle();
    expect(statusOf(made), 'what the page holds may be older than the host says').toBeUndefined();
    made.bindings.live(true);
    await settle();
    expect(calls.at(-1)?.request.attributes).toEqual(ASKED);
    calls.at(-1)?.resolve(answer(2_000, 'error'));
    await settle();
    expect(statusOf(made)).toEqual({ role: 'error', label: WORD });
  });

  it('asks for status only at the live end of a comparison, retaining lens facts at both ends', async () => {
    const at = instant(-1_000);
    const made = world({ params: paramsOf({ ...REQUEST, at, compare: 'live' }) });
    made.model.setProjection(graphLenses.placement, false);
    made.model.setLiveStatus(true);
    const detach = made.attach();
    made.host.calls.info[0]?.resolve(info());
    await settle();

    expect(made.host.calls.neighbourhood.map(({ request }) => [request.at, request.attributes])).toEqual([
      [at, ['zone', ...HOST_FACTS]],
      ['', [...FACTS, 'zone', ...HOST_FACTS, STATUS_SINCE]],
    ]);
    detach();
  });

  it('asks the canvas to animate only while the setting is on and the page draws a flow of now', async () => {
    const made = await opened();
    expect(made.model.getSnapshot().animate, 'off by default').toBe(false);
    made.model.setLiveStatus(true);
    expect(made.model.getSnapshot().animate, 'rings draw no status and play no motion, whatever the setting says').toBe(false);
    made.model.setProjection(undefined, false, 'flow');
    expect(made.model.getSnapshot().animate).toBe(true);
    made.model.setLiveStatus(false);
    expect(made.model.getSnapshot().animate, 'the setting turned off').toBe(false);
  });
});
