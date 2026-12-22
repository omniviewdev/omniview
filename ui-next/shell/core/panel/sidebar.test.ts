import { describe, expect, it } from 'vitest';
import { restorePanel, serialise } from './persist';
import { resolveWidth, sidebarCollapses, sidebarLimits } from './sidebar';
import { boot } from './testing';

// The sidebar's width and collapse (status/ux-sidebar.md): 244 px by default, 180 at least, min(480, 40% of the window) at most, collapsed to its column below two thirds of the minimum; one layout
// for the window, saved with the panel and read back as it was left.

describe('the sidebar\'s limits', () => {
  it('are 180 at least and min(480, 40% of the window) at most, never below the minimum', () => {
    expect(sidebarLimits(1440)).toEqual({ min: 180, max: 480 });
    expect(sidebarLimits(1000)).toEqual({ min: 180, max: 400 });
    expect(sidebarLimits(300)).toEqual({ min: 180, max: 180 });
  });

  it('draw the default while the user chose none, and the choice within the window', () => {
    expect(resolveWidth(null, 1440)).toBe(244);
    expect(resolveWidth(460, 1000)).toBe(400);
    expect(resolveWidth(100, 1440)).toBe(180);
  });

  it('collapse a release below 120, two thirds of the minimum', () => {
    expect(sidebarCollapses(119)).toBe(true);
    expect(sidebarCollapses(120)).toBe(false);
  });
});

describe('the sidebar in the store', () => {
  it('starts expanded at the default, and a width expands it at that width, at the minimum at least', () => {
    const h = boot();
    expect(h.snapshot().sidebar).toEqual({ width: null, collapsed: false });
    expect(h.store.resizeSidebar({ size: 300.4 }).status).toBe('done');
    expect(h.snapshot().sidebar).toEqual({ width: 300, collapsed: false });
    h.store.resizeSidebar({ size: 20 });
    expect(h.snapshot().sidebar.width).toBe(180);
  });

  it('collapses keeping its width, and the toggle expands it at that width again', () => {
    const h = boot();
    h.store.resizeSidebar({ size: 320 });
    h.store.resizeSidebar({ collapse: true });
    expect(h.snapshot().sidebar).toEqual({ width: 320, collapsed: true });
    h.store.toggleSidebar();
    expect(h.snapshot().sidebar).toEqual({ width: 320, collapsed: false });
    h.store.toggleSidebar();
    expect(h.snapshot().sidebar.collapsed).toBe(true);
  });

  it('tells nobody for a change that changes nothing', () => {
    const h = boot();
    const before = h.notified();
    expect(h.store.resetSidebar().status).not.toBe('done');
    expect(h.store.resizeSidebar({ size: 244 }).status).toBe('done');
    expect(h.store.resizeSidebar({ size: 244 }).status).not.toBe('done');
    expect(h.notified()).toBe(before + 1);
  });

  it('refuses a width that is not a number', () => {
    const h = boot();
    expect(h.store.resizeSidebar({ size: Number.NaN }).status).toBe('refused');
    expect(h.snapshot().sidebar.width).toBeNull();
  });

  it('brings a remembered width within a narrower window for good, and leaves the default alone', () => {
    const h = boot();
    expect(h.store.fitSidebar(1000).status).not.toBe('done');
    h.store.resizeSidebar({ size: 460 });
    h.store.fitSidebar(1000);
    expect(h.snapshot().sidebar.width).toBe(400);
    h.store.fitSidebar(1440);
    expect(h.snapshot().sidebar.width).toBe(400);
  });
});

describe('the saved sidebar', () => {
  it('is not written while it is the default, so a window that never touched it saves what it saved before', () => {
    const h = boot();
    expect('sidebar' in serialise(h.snapshot())).toBe(false);
    h.store.resizeSidebar({ size: 300 });
    h.store.resetSidebar();
    expect('sidebar' in serialise(h.snapshot())).toBe(false);
  });

  it('comes back as it was left: its width and whether it was collapsed', () => {
    const h = boot();
    h.store.resizeSidebar({ size: 312 });
    h.store.toggleSidebar();
    const saved = serialise(h.snapshot());
    expect(saved.sidebar).toEqual({ width: 312, collapsed: true });
    const restored = restorePanel(JSON.parse(JSON.stringify(saved)), { now: 0 });
    expect(restored.ok && restored.state.sidebar).toEqual({ width: 312, collapsed: true });
    expect(restored.ok && restored.repaired).toBe(false);
  });

  it('a damaged sidebar is the default, and the rest of the panel is kept', () => {
    const h = boot();
    h.store.resize({ size: 300 });
    const saved = { ...serialise(h.snapshot()), sidebar: { width: 'wide', collapsed: 'yes' } };
    const restored = restorePanel(saved, { now: 0 });
    expect(restored.ok && restored.state.sidebar).toEqual({ width: null, collapsed: false });
    expect(restored.ok && restored.state.height).toBe(300);
    expect(restored.ok && restored.problems).toEqual(['the sidebar width is not a size']);
  });
});
