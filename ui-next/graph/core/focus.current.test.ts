import { describe, expect, it } from 'vitest';
import { deltaOf } from '../../testing/graphDouble';
import { address, changePage, changes, coverageResult, edge, keyOf, neighbourhood, node, nodeChange, opened, PLUGIN, settle, type World } from '../testing';
import { focusOf } from './focus';

// What the Graph page says it is focused on, while the graph it is on is kept current by the host: the real model over the double of the host's graph arm, with the feed of changes bound, as the page binds it. What is told is answered by the test, one read at a time.

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const READ = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)], [edge(0, 1)]);
const OBSERVED = [{ population: { type: 'widgets', scope: 'region=checkout' }, firstObserved: '1', observedSince: '1', gaps: [] }];
const START = 1_700_000_000_000;
const instant = (after: number): string => String((START + after) * 1000);
const settledAt = <Read extends Record<string, unknown>>(read: Read, after: number): Read & { readonly settled: string } => ({ ...read, settled: instant(after) });
const S1 = keyOf(address('sprockets', 's1'));
const S2 = keyOf(address('sprockets', 's2'));

const focusNow = (made: World) => focusOf(made.model.getSnapshot(), made.model.getSnapshot().request);
const labels = (made: World): readonly string[] => made.model.getSnapshot().scene?.nodes.map((drawn) => drawn.label) ?? [];

/** The page drawn and its axis read as of one second after the clock started: the graph, read once more with the feed bound, and the changes and the coverage answered. */
async function followed(read = READ): Promise<World & { readonly detach: () => void }> {
  const made = await opened();
  made.host.calls.neighbourhood[0]?.resolve(settledAt(read, 1_000));
  await settle();
  made.host.calls.neighbourhood[1]?.resolve(settledAt(read, 1_000));
  await settle();
  made.host.calls.changes[0]?.resolve(settledAt(changes([instant(500)]), 1_000));
  made.host.calls.coverage.at(-1)?.resolve(settledAt(coverageResult(OBSERVED), 1_000));
  await settle();
  return made;
}

/** What the page would say at each notification of the model: what a reader of the record is told as it happens. */
function listening(made: World): { readonly told: Array<string | undefined>; readonly stop: () => void } {
  const told: Array<string | undefined> = [];
  const stop = made.model.subscribe(() => {
    const focus = focusNow(made);
    told.push(focus?.kind === 'resource' ? focus.reference.address.id : undefined);
  });
  return { told, stop };
}

describe('the focus while the graph is kept current', () => {
  it('is the selected resource while the host tells the page of changes and the graph holds them', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: S1 });
    expect(made.model.getSnapshot()).toMatchObject({ following: true, current: true });
    expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's1' });
  });

  it('is none from the change that removes the resource until a read that holds every change told meanwhile has answered', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: S1 });
    const heard = listening(made);

    made.bindings.more(deltaOf({ settled: instant(3_000), nodes: [nodeChange('removed', instant(3_000), 'sprockets', 's1')] }));
    const reads = made.host.calls.neighbourhood.length;
    expect(made.model.getSnapshot().current, 'a read is on its way and the graph still draws the resource').toBe(false);
    expect(focusNow(made)).toBeUndefined();

    // Another change is told while that read is out: the answer is not of it.
    made.bindings.more(deltaOf({ settled: instant(3_500), nodes: [nodeChange('added', instant(3_500), 'sprockets', 's3')] }));
    made.host.calls.neighbourhood.at(reads - 1)?.resolve(settledAt(READ, 3_000));
    await settle();
    expect(labels(made)).toContain('s1');
    expect(made.model.getSnapshot().current, 'the answer began before the second change').toBe(false);
    expect(focusNow(made)).toBeUndefined();

    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1), node('sprockets', 's3', 1)], [edge(0, 1), edge(0, 2)]), 4_000));
    await settle();
    expect(made.model.getSnapshot().current).toBe(true);
    expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's1' });
    // At no notification between the first change and the answer that holds both was the resource said.
    expect(heard.told.slice(0, -1).filter((said) => said !== undefined)).toEqual([]);
    heard.stop();
  });

  it('is none while the page is not told, and comes back with the read that answers once it is again', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: S1 });

    made.bindings.live(false);
    expect(focusNow(made)).toBeUndefined();
    made.bindings.live(true);
    expect(made.model.getSnapshot()).toMatchObject({ following: true, current: false });
    expect(focusNow(made)).toBeUndefined();

    made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(READ, 5_000));
    await settle();
    expect(made.model.getSnapshot().current).toBe(true);
    expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's1' });
  });

  it('is none while the page is away: a graph that is held and is not followed is not the graph now, and it is not again before a read answers', async () => {
    const made = await followed();
    made.model.select({ kind: 'node', id: S1 });
    const heard = listening(made);

    made.detach();
    expect(made.model.getSnapshot().current).toBe(false);
    expect(focusNow(made)).toBeUndefined();

    const back = made.model.attach();
    expect(made.model.getSnapshot().current, 'what came while the page was away is not known').toBe(false);
    expect(focusNow(made)).toBeUndefined();
    expect(heard.told.filter((said) => said !== undefined)).toEqual([]);

    // The reads the page makes as it comes back answer.
    for (const call of made.host.calls.neighbourhood.slice(2)) {
      call.resolve(settledAt(READ, 6_000));
    }

    await settle();
    expect(made.model.getSnapshot()).toMatchObject({ following: true, current: true });
    expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's1' });
    back();
    heard.stop();
  });

  describe('on a comparison that ends now', () => {
    const A = '1699990000000000';
    const THEN = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)], [edge(0, 1)]);
    const NOW = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's2', 1)], [edge(0, 1)]);

    async function compared(): Promise<World & { readonly detach: () => void }> {
      const made = await opened({ params: { plugin: PLUGIN, connection: 'north', resource: keyOf(address('widgets', 'w1', CHECKOUT)), at: A, compare: 'live' } });
      made.host.calls.neighbourhood[0]?.resolve(settledAt(THEN, 1_000));
      made.host.calls.neighbourhood[1]?.resolve(settledAt(NOW, 1_000));
      made.host.calls.changes.filter((call) => call.request.from === A).at(-1)?.resolve(changePage([nodeChange('modified', '1699995000000000', 'widgets', 'w1', '', CHECKOUT)]));
      await settle();
      return made;
    }

    it('is the resource that is there now, and is none while a change told is not in the comparison, until the comparison that holds it has answered', async () => {
      const made = await compared();
      made.model.select({ kind: 'node', id: S2 });
      expect(made.model.getSnapshot()).toMatchObject({ following: true, current: true });
      expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's2' });

      made.bindings.more(deltaOf({ settled: instant(3_000), nodes: [nodeChange('removed', instant(3_000), 'sprockets', 's2')] }));
      expect(made.model.getSnapshot().current).toBe(false);
      expect(focusNow(made)).toBeUndefined();

      const reads = made.host.calls.neighbourhood.length;
      made.host.calls.neighbourhood.at(-2)?.resolve(settledAt(THEN, 3_000));
      made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(NOW, 3_000));
      made.host.calls.changes.filter((call) => call.request.from === A).at(-1)?.resolve(changePage([]));
      await settle();
      expect(made.host.calls.neighbourhood).toHaveLength(reads);
      expect(made.model.getSnapshot().current).toBe(true);
      expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's2' });
    });

    it('is none while the page is not told, and is there again once the comparison it is read again for has answered', async () => {
      const made = await compared();
      made.model.select({ kind: 'node', id: S2 });
      expect(focusNow(made)).toBeDefined();

      made.bindings.live(false);
      expect(focusNow(made)).toBeUndefined();
      made.bindings.live(true);
      expect(made.model.getSnapshot()).toMatchObject({ following: true, current: false });
      expect(focusNow(made)).toBeUndefined();

      made.host.calls.neighbourhood.at(-2)?.resolve(settledAt(THEN, 5_000));
      made.host.calls.neighbourhood.at(-1)?.resolve(settledAt(NOW, 5_000));
      made.host.calls.changes.filter((call) => call.request.from === A).at(-1)?.resolve(changePage([]));
      await settle();
      expect(made.model.getSnapshot().current).toBe(true);
      expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's2' });
    });
  });
});
