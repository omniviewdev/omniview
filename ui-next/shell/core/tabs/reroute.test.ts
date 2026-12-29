import { describe, expect, it } from 'vitest';
import { checkInvariants } from './index';
import type { TabRoute } from './types';
import { reroute } from './reroute';
import { boot, cloudPage, doneId, pageTabOf as tab } from './testing';

// `reroute`: what a tab, its history and a closed tab were at is taken off them, as where the objects can no longer be reached.

const gone = (route: TabRoute): TabRoute | undefined =>
  route.kind !== 'extension-view' && route.params.region === 'r1'
    ? { plugin: route.plugin, contribution: route.contribution, params: { region: 'r1' } }
    : undefined;

describe('reroute', () => {
  it('moves the route on screen, those of the history and those of a closed tab, and forgets what their pages kept', () => {
    const h = boot({ home: false });
    const open = h.open(cloudPage('instances', { region: 'r1', item: 'i-1' }));
    h.store.keep(open);
    h.store.navigate(open, cloudPage('instances', { region: 'r2', item: 'i-2' }));
    h.store.setPageState(open, { ticked: ['i-2'] });
    h.store.navigate(open, cloudPage('instances', { region: 'r1', item: 'i-3' }));
    h.store.setPageState(open, { ticked: ['i-3'] });
    const closed = doneId(
      h.store.open(cloudPage('volumes', { region: 'r1', item: 'v-1' }), { how: 'new' }),
    );
    h.store.close(closed);
    h.store.setUnsaved(open, true);

    expect(h.store.apply((state, ctx) => reroute(state, ctx, gone))).toEqual([open]);
    expect(tab(h, open).location.route.params).toEqual({ region: 'r1' });
    expect([tab(h, open).pageState, tab(h, open).flags.unsaved]).toEqual([null, false]);
    expect(
      tab(h, open).history.entries.map((route) =>
        route.kind === 'extension-view' ? {} : route.params,
      ),
    ).toEqual([{ region: 'r1' }, { region: 'r2', item: 'i-2' }, { region: 'r1' }]);
    expect(checkInvariants(h.state())).toEqual([]);

    // A second time there is nothing left to move, and nobody is told of a change.
    const state = h.state();
    expect(h.store.apply((state, ctx) => reroute(state, ctx, gone))).toEqual([]);
    expect(h.state()).toBe(state);

    // What the page of another connection kept is still there, and the closed tab comes back at the list.
    h.store.back(open);
    expect(tab(h, open).pageState).toEqual({ ticked: ['i-2'] });
    h.store.reopen();
    expect(tab(h, h.state().active!).location.route.params).toEqual({ region: 'r1' });
  });
});
