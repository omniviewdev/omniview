import { describe, expect, it } from 'vitest';
import { restoreTabs, type Destination, type TabsState } from '../tabs';
import { boot, cloudPage, dest, doneId, hostPage, stackPage } from '../tabs/testing';
import { activePageOf, railTarget, recentTabOf } from './index';

const app = (state: TabsState) => activePageOf(state)?.location.route.plugin;

describe('where an entry of the rail leads', () => {
  it('is nowhere for the app of the tab on screen', () => {
    const h = boot({ home: false });
    h.open(stackPage('services', { connection: 'one' }));
    h.open(stackPage('services', { connection: 'two' }), { how: 'new' });
    expect(railTarget(h.state(), 'stack')).toEqual({ kind: 'here' });
  });

  it('is the tab of the app that was used last, wherever it stands in the strip', () => {
    const h = boot({ home: false });
    const one = h.open(stackPage('services', { connection: 'one' }));
    h.open(cloudPage('buckets'), { how: 'new' });
    h.open(stackPage('services', { connection: 'two' }), { how: 'new' });
    h.store.activate(one);
    h.open(cloudPage('volumes'), { how: 'new' });
    expect(railTarget(h.state(), 'stack')).toEqual({ kind: 'tab', id: one });
    expect(recentTabOf(h.state(), 'stack')?.id).toBe(one);
  });

  it('is the landing of an app with no tab, and of one with several tabs that were never shown: which of them is a guess', () => {
    const h = boot({ home: false });
    expect(railTarget(h.state(), 'stack')).toEqual({ kind: 'landing' });
    h.open(cloudPage('buckets'));
    h.open(stackPage('services', { connection: 'one' }), { how: 'background' });
    h.open(stackPage('services', { connection: 'two' }), { how: 'background' });
    expect(railTarget(h.state(), 'stack')).toEqual({ kind: 'landing' });
  });

  it('is the only tab of the app, also one that was never shown: there is nothing to guess', () => {
    const h = boot({ home: false });
    h.open(cloudPage('buckets'));
    const behind = h.open(stackPage('services', { connection: 'one' }), { how: 'background' });
    expect(railTarget(h.state(), 'stack')).toEqual({ kind: 'tab', id: behind });
    expect(recentTabOf(h.state(), 'stack')).toBeUndefined();
  });
});

/** A small deterministic generator: the same run every time. */
function generator(seed: number) {
  let state = seed;
  const next = (n: number) => {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    // The high bits: the low ones of such a generator repeat after a few steps.
    return (state >>> 16) % n;
  };

  return { next, pick: <T>(list: readonly T[]): T => list[next(list.length)] };
}

const APPS = ['cloud', 'stack', 'compute', 'database', 'host'];

describe('2000 random operations with the rail among them', () => {
  it('name no tab of another app, lead where they say, and answer the same after a restart', () => {
    const { next, pick } = generator(2026);
    const h = boot({ home: false });
    const destinations: readonly Destination[] = [
      cloudPage('instances'),
      cloudPage('buckets'),
      stackPage('services', { connection: 'one' }),
      stackPage('services', { connection: 'two' }),
      stackPage('service', { name: 'api', group: 'shop', connection: 'two' }),
      hostPage('home'),
      hostPage('settings'),
      dest('compute', 'instances'),
      dest('database', 'instances'),
    ];
    const any = () => (h.ids().length === 0 ? 'none' : pick(h.ids()));
    // The order of use, kept apart from the model: whatever is on screen after a step goes first, and what is gone leaves.
    let used: readonly string[] = [];
    const rail = () => {
      const chosen = pick(APPS);
      const target = railTarget(h.state(), chosen);
      const before = h.state();
      if (target.kind === 'tab') {
        h.store.activate(target.id);
        expect(h.ids()).toBe(before.order);
      } else if (target.kind === 'landing') {
        doneId(h.store.open(dest(chosen, 'instances'), { how: 'new' }));
      } else {
        expect(h.state()).toBe(before);
      }

      expect(app(h.state())).toBe(chosen);
    };

    const operations: ReadonlyArray<() => unknown> = [
      rail,
      rail,
      () =>
        h.store.open(pick(destinations), {
          how: pick(['smart', 'here', 'new', 'background'] as const),
        }),
      () => h.store.open(pick(destinations), { how: 'background' }),
      () => h.store.close(any()),
      () => h.store.closeMany(pick(['others', 'right', 'left'] as const), any()),
      () => h.store.activate(any()),
      () => h.store.reopen(),
      () => h.store.duplicate(any()),
      () => h.store.reorder(any(), next(8)),
      () => h.store.back(any()),
      // A change of connection, of the tab on screen or late, of one that is not.
      () => h.store.navigate(any(), pick(destinations), { history: 'replace', reuse: true }),
      () => h.store.setKeepAlive({ cap: pick([1, 3, null]) }),
    ];
    let landings = 0;
    let unshown = 0;
    let guesses = 0;
    for (let i = 0; i < 2000; i += 1) {
      pick(operations)();
      const state = h.state();
      used = [
        ...(state.active === null ? [] : [state.active]),
        ...used.filter((id) => id !== state.active && state.tabs[id] !== undefined),
      ];
      expect(state.recent).toEqual(used);

      const targets = APPS.map((one) => railTarget(state, one));
      for (const [at, target] of targets.entries()) {
        const ofApp = (ids: readonly string[]) =>
          ids.filter((id) => state.tabs[id]?.location.route.plugin === APPS[at]);
        const open = ofApp(state.order);
        const [last = open.length === 1 ? open[0] : undefined] = ofApp(used);
        expect(target).toEqual(
          app(state) === APPS[at]
            ? { kind: 'here' }
            : last === undefined
              ? { kind: 'landing' }
              : { kind: 'tab', id: last },
        );
        unshown += target.kind === 'tab' && !used.includes(target.id) ? 1 : 0;
        guesses += target.kind === 'landing' && open.length > 1 ? 1 : 0;
        landings += target.kind === 'landing' ? 1 : 0;
      }

      if (i % 20 === 0 && state.order.length > 0) {
        const again = restoreTabs(JSON.parse(JSON.stringify(h.store.serialise())), {
          contributions: h.world.contributions,
        });
        if (!again.ok) {
          throw new Error(`step ${i}: the saved tabs did not come back: ${again.reason}`);
        }

        expect(activePageOf(again.state)?.location.route).toEqual(
          activePageOf(state)?.location.route,
        );
        expect(APPS.map((one) => railTarget(again.state, one))).toEqual(targets);
      }
    }

    expect(landings).toBeGreaterThan(0);
    expect(unshown).toBeGreaterThan(0);
    expect(guesses).toBeGreaterThan(0);
  });
});
