import { describe, expect, it } from 'vitest';
import { restorePanel, serialise } from './persist';
import { sidebarPanes } from './sidebarPanes';
import { boot } from './testing';

// The panes of a sidebar (`SidebarV1.panes`) as the window keeps them: what differs from a pane's default, by plugin and pane, saved with the sidebar.

const DEFAULTS = [{ id: 'main' }, { id: 'parts' }, { id: 'extra', collapsed: true }] as const;

function setup() {
  const h = boot();
  const change = (next: Parameters<typeof h.store.setPanes>[2]) =>
    h.store.setPanes('acme', DEFAULTS, next);
  return {
    h,
    change,
    drawn: (owner = 'acme') => sidebarPanes(h.snapshot().sidebar, owner, DEFAULTS),
    kept: () => h.snapshot().sidebar.panes,
  };
}

describe('the panes of a sidebar', () => {
  it('are at their defaults until the person changes one', () => {
    const { drawn, kept } = setup();
    expect(kept()).toBeUndefined();
    expect(drawn()).toEqual([
      { id: 'main', collapsed: false },
      { id: 'parts', collapsed: false },
      { id: 'extra', collapsed: true },
    ]);
  });

  it('keep what differs from a default, by plugin and pane, and nothing of one that is back at it', () => {
    const { change, drawn, kept } = setup();
    change({ main: { collapsed: false }, parts: { collapsed: true }, extra: { collapsed: true } });
    expect(kept()).toEqual({ 'acme/parts': { collapsed: true } });
    expect(drawn()[1]).toMatchObject({ collapsed: true });
    expect(drawn('other')[1]).toEqual({ id: 'parts', collapsed: false });
    change({ main: { collapsed: false }, parts: { collapsed: true } });
    expect(kept()).toEqual({ 'acme/parts': { collapsed: true } });
    change({ parts: { collapsed: false } });
    expect(kept()).toBeUndefined();
  });

  it('tell nobody of a change that is none, and are kept when the sidebar is sized, collapsed or reset', () => {
    const { h, change, kept } = setup();
    change({ parts: { collapsed: true } });
    const before = h.snapshot();
    change({ parts: { collapsed: true } });
    expect(h.snapshot()).toBe(before);
    h.store.resizeSidebar({ size: 300 });
    h.store.toggleSidebar();
    h.store.fitSidebar(600);
    h.store.resetSidebar();
    expect(h.snapshot().sidebar).toEqual({
      width: null,
      collapsed: false,
      panes: { 'acme/parts': { collapsed: true } },
    });
    expect(kept()).toBe(before.sidebar.panes);
  });

  it('keep the 256 that were changed last', () => {
    const { h } = setup();
    for (let at = 0; at < 257; at++) {
      h.store.setPanes(`p${String(at)}`, DEFAULTS, { parts: { collapsed: true } });
    }

    h.store.setPanes('p1', DEFAULTS, { parts: { collapsed: false } });
    h.store.setPanes('p1', DEFAULTS, { parts: { collapsed: true } });
    h.store.setPanes('p257', DEFAULTS, { parts: { collapsed: true } });
    const keys = Object.keys(h.snapshot().sidebar.panes!);
    expect(keys).toHaveLength(256);
    expect(keys.slice(-2)).toEqual(['p1/parts', 'p257/parts']);
    expect(keys).not.toContain('p2/parts');
  });
});

describe('the saved panes', () => {
  const restored = (sidebar: unknown) => {
    const result = restorePanel({ ...serialise(boot().snapshot()), sidebar }, { now: 0 });
    return result.ok ? { sidebar: result.state.sidebar, problems: result.problems } : undefined;
  };

  it('come back as they were left', () => {
    const { h, change } = setup();
    change({ parts: { collapsed: true }, extra: { collapsed: false } });
    expect(restored(JSON.parse(JSON.stringify(serialise(h.snapshot()).sidebar)))).toEqual({
      sidebar: {
        width: null,
        collapsed: false,
        panes: { 'acme/parts': { collapsed: true }, 'acme/extra': { collapsed: false } },
      },
      problems: [],
    });
  });

  it('drop an entry that is damaged, and that one alone', () => {
    const good = { collapsed: true };
    expect(
      restored({
        width: 300,
        collapsed: false,
        panes: { 'a/x': good, 'a/y': {}, 'a/z': { collapsed: 'no' }, 'b/x': 4 },
      }),
    ).toEqual({
      sidebar: { width: 300, collapsed: false, panes: { 'a/x': good } },
      problems: [
        'the sidebar pane a/y does not say whether it is collapsed',
        'the sidebar pane a/z does not say whether it is collapsed',
        'the sidebar pane b/x does not say whether it is collapsed',
      ],
    });
    // An older window kept a share of the height as well.
    expect(
      restored({
        width: null,
        collapsed: false,
        panes: {
          'a/x': { weight: 41.5, collapsed: true },
          'a/y': { weight: 'x', collapsed: false },
        },
      }),
    ).toEqual({
      sidebar: {
        width: null,
        collapsed: false,
        panes: { 'a/x': { collapsed: true }, 'a/y': { collapsed: false } },
      },
      problems: [],
    });
    expect(restored({ width: null, collapsed: false, panes: [] })).toEqual({
      sidebar: { width: null, collapsed: false },
      problems: ['the sidebar panes are not an object'],
    });
  });
});
