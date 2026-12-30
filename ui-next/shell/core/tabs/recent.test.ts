import { describe, expect, it } from 'vitest';
import { restoreTabs } from './index';
import { serialise } from './persist';
import { boot, cloudPage, stackPage } from './testing';

// The order of use: which tab a person was in last, saved with the tabs. The rail goes back to an app by it, so it holds what was shown and never what was only opened behind.

describe('the order of use', () => {
  it('leads with the tab on screen, then the ones shown before it, each once', () => {
    const h = boot({ home: false });
    const [a, b, c] = h.openAll(['a', 'b', 'c']);
    expect(h.state().recent).toEqual([c, b, a]);

    h.store.activate(a);
    expect(h.state().recent).toEqual([a, c, b]);
  });

  it('does not hold a tab that was opened behind until it is shown', () => {
    const h = boot({ home: false });
    const [a] = h.openAll(['a']);
    const behind = h.open(cloudPage('b'), { how: 'background' });
    expect(h.state().recent).toEqual([a]);

    h.store.activate(behind);
    expect(h.state().recent).toEqual([behind, a]);
  });

  it('keeps the tabs whose page the keep-alive cap let go', () => {
    const h = boot({ home: false, keepAlive: { cap: 1 } });
    const [a, b, c] = h.openAll(['a', 'b', 'c']);
    expect(h.state().mounted).toEqual([c]);
    expect(h.state().recent).toEqual([c, b, a]);
  });

  it('lets go of a tab that closes, and leads with the neighbour that is shown', () => {
    const h = boot({ home: false });
    const [a, b, c] = h.openAll(['a', 'b', 'c']);
    h.store.activate(a);
    h.store.close(a);
    expect(h.state().recent).toEqual([b, c]);

    h.store.closeMany('others', b);
    h.store.close(b);
    expect(h.state().recent).toEqual([]);
  });

  it('comes back with the saved tabs, and not from their order in the strip', () => {
    const h = boot({ home: false });
    const [a, b, c] = h.openAll(['a', 'b', 'c']);
    h.store.activate(a);
    const again = restoreTabs(JSON.parse(JSON.stringify(h.store.serialise())), {
      contributions: h.world.contributions,
    });
    expect(again).toMatchObject({
      ok: true,
      repaired: false,
      state: { order: [a, b, c], recent: [a, c, b] },
    });
  });

  it('is only the tab on screen for a session saved before there was one: the strip says nothing of what was used', () => {
    const h = boot({ home: false });
    const [, , c] = h.openAll(['a', 'b', 'c']);
    const { recent: _absent, ...before } = serialise(h.state());
    const again = restoreTabs({ ...before, version: 2 }, { contributions: h.world.contributions });
    expect(again).toMatchObject({ ok: true, repaired: false, state: { active: c, recent: [c] } });
  });

  it('comes back with none for a window saved before there was one with only tabs opened behind', () => {
    const h = boot({ home: false });
    const view = h.store.open(
      { route: { kind: 'extension-view', plugin: 'stack', point: 'side', offer: 'peer/view' } },
      { how: 'background' },
    );
    expect(view).toMatchObject({ status: 'done', focused: false });
    const { recent: _absent, ...before } = serialise(h.state());
    expect(
      restoreTabs({ ...before, version: 2 }, { contributions: h.world.contributions }),
    ).toMatchObject({ ok: true, state: { active: null, recent: [] } });
  });

  it('is repaired from a damaged session: the tab on screen leads, and what is not a tab is left out', () => {
    const h = boot({ home: false });
    const [a, b] = [h.open(stackPage('services')), h.open(cloudPage('b'), { how: 'new' })];
    const saved = h.store.serialise();
    const read = (recent: unknown) => {
      const result = restoreTabs({ ...saved, recent }, { contributions: h.world.contributions });
      return result.ok ? result.state.recent : undefined;
    };

    expect(read([a, 'gone', 7, a])).toEqual([b, a]);
    expect(read('nonsense')).toEqual([b]);
  });
});
