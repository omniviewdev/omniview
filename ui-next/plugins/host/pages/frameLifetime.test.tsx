import { act, cleanup, render } from '@testing-library/react';
import { useLayoutEffect, useMemo } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createTabsStore, type Route, type TabId, type TabsStore } from '../../../shell';
import { routeKey, type PageFrame } from '../context/contributions';
import { PageFrames } from './frameLifetime';
import { useRouteGeneration } from './useRouteGeneration';

// The frames of pages live as long as a tab is at their route, and a page that is not at a tab's route cannot publish one.

const route = (contribution: string): Route => ({ plugin: 'acme', contribution, params: {} });
const WIDGETS = route('widgets');
const GADGETS = route('gadgets');
const frame = (title: string): PageFrame => ({ tab: { title, icon: 'box' }, path: [title] });

function world() {
  const tabs = createTabsStore({ contributions: { describe: () => undefined } });
  const frames = new PageFrames();
  frames.follow(tabs);
  return { tabs, frames };
}

function openTab(tabs: TabsStore, at: Route, how: 'new' | 'background' = 'new'): TabId {
  const result = tabs.open({ route: at }, { how });
  if (result.status !== 'done') {
    throw new Error('the tab did not open');
  }

  return result.id;
}

afterEach(() => {
  cleanup();
});

describe('PageFrames at the door', () => {
  it('holds the frame of a route a tab is at, and refuses the one of a route no tab is at, telling nobody', () => {
    const { tabs, frames } = world();
    const told = vi.fn();
    frames.subscribe(told);
    openTab(tabs, WIDGETS);

    expect(frames.publish(routeKey(GADGETS), frame('Gadgets'))).toBe(false);
    expect(frames.get(routeKey(GADGETS))).toBeUndefined();
    expect(told).not.toHaveBeenCalled();

    expect(frames.publish(routeKey(WIDGETS), frame('Widgets'))).toBe(true);
    expect(frames.get(routeKey(WIDGETS))).toEqual(frame('Widgets'));
  });

  it('refuses the next update of a page whose tab has left its route, so the dropped frame does not come back', () => {
    const { tabs, frames } = world();
    const stop = frames.attach();
    const id = openTab(tabs, WIDGETS);
    frames.publish(routeKey(WIDGETS), frame('Widgets'));

    tabs.navigate(id, { route: GADGETS });
    expect(frames.get(routeKey(WIDGETS))).toBeUndefined();

    // The page that is held still answers: its frame changed, and the route it is at is no tab's.
    expect(frames.publish(routeKey(WIDGETS), frame('Widgets again'))).toBe(false);
    expect(frames.get(routeKey(WIDGETS))).toBeUndefined();
    stop();
  });

  it('drops the frame with the last tab at the route, and not before', () => {
    const { tabs, frames } = world();
    const stop = frames.attach();
    const first = openTab(tabs, WIDGETS);
    const second = openTab(tabs, WIDGETS);
    frames.publish(routeKey(WIDGETS), frame('Widgets'));

    tabs.close(first);
    expect(frames.get(routeKey(WIDGETS))).toBeDefined();
    tabs.close(second);
    expect(frames.get(routeKey(WIDGETS))).toBeUndefined();
    stop();
  });

  it('is told once for a change of the strip that drops frames, and not for one that moves no tab', () => {
    const { tabs, frames } = world();
    const stop = frames.attach();
    const id = openTab(tabs, WIDGETS);
    frames.publish(routeKey(WIDGETS), frame('Widgets'));
    const told = vi.fn();
    frames.subscribe(told);

    tabs.pin(id, true);
    expect(told).not.toHaveBeenCalled();
    tabs.close(id);
    expect(told).toHaveBeenCalledTimes(1);
    stop();
  });

  it('prunes the frames of routes no tab is at when it is attached, for a route a child changed before the attachment', () => {
    const { tabs, frames } = world();
    const id = openTab(tabs, WIDGETS);
    frames.publish(routeKey(WIDGETS), frame('Widgets'));
    // A page publishes, then moves its own tab (`setParams`), all before the window's layout effect attaches.
    tabs.navigate(id, { route: GADGETS });
    expect(frames.get(routeKey(WIDGETS))).toBeDefined();

    const stop = frames.attach();

    expect(frames.get(routeKey(WIDGETS))).toBeUndefined();
    stop();
  });

  it('is not told when the tabs are reordered, or when one of two tabs at a route closes: the routes the tabs are at are the same', () => {
    const { tabs, frames } = world();
    const first = openTab(tabs, WIDGETS);
    const second = openTab(tabs, GADGETS);
    const twin = openTab(tabs, GADGETS);
    const told = vi.fn();
    frames.subscribeOpen(told);

    tabs.reorder(second, 0);
    tabs.close(twin);
    expect(told).not.toHaveBeenCalled();

    tabs.close(first);
    expect(told).toHaveBeenCalledTimes(1);
  });

  it('tells the listeners of publications which key was published, once for each change, and never for an equal frame, a refused one or a drop', () => {
    const { tabs, frames } = world();
    const stop = frames.attach();
    const id = openTab(tabs, WIDGETS);
    const told = vi.fn();
    frames.onPublish(told);

    frames.publish(routeKey(WIDGETS), frame('Widgets'));
    frames.publish(routeKey(WIDGETS), frame('Widgets'));
    frames.publish(routeKey(GADGETS), frame('Gadgets'));
    tabs.close(id);

    expect(told.mock.calls).toEqual([[routeKey(WIDGETS)]]);
    stop();
  });
});

describe('a page that stays mounted while its tab goes away from its route and comes back', () => {
  /** What the pages of the host do: publish in a layout effect that reads whether a tab is at the route, with the same route object throughout. */
  function Page({
    frames,
    at,
    title,
  }: {
    readonly frames: PageFrames;
    readonly at: Route;
    readonly title: string;
  }) {
    const generation = useRouteGeneration(frames, at);
    const value = useMemo(() => frame(title), [title]);
    useLayoutEffect(() => {
      frames.publish(routeKey(at), value);
    }, [frames, at, value, generation]);

    return null;
  }

  it("publishes its frame again when its route is a tab's again, with nothing else about it changed", () => {
    const { tabs, frames } = world();
    const stop = frames.attach();
    const id = openTab(tabs, WIDGETS);
    render(<Page frames={frames} at={WIDGETS} title="Widgets" />);
    expect(frames.get(routeKey(WIDGETS))).toEqual(frame('Widgets'));

    act(() => {
      tabs.navigate(id, { route: GADGETS });
    });
    expect(frames.get(routeKey(WIDGETS))).toBeUndefined();

    act(() => {
      tabs.back(id);
    });
    expect(frames.get(routeKey(WIDGETS))).toEqual(frame('Widgets'));
    stop();
  });

  it("publishes its frame again when the tab left and came back inside one batch, where the route is a tab's before and after", () => {
    const { tabs, frames } = world();
    const stop = frames.attach();
    const id = openTab(tabs, WIDGETS);
    render(<Page frames={frames} at={WIDGETS} title="Widgets" />);

    act(() => {
      tabs.navigate(id, { route: GADGETS });
      tabs.back(id);
    });

    expect(frames.get(routeKey(WIDGETS))).toEqual(frame('Widgets'));
    stop();
  });

  it('does not render again for a change of the strip that leaves its route where it was', () => {
    const { tabs, frames } = world();
    const stop = frames.attach();
    const id = openTab(tabs, WIDGETS);
    let renders = 0;
    function Counted() {
      renders += 1;
      useRouteGeneration(frames, WIDGETS);
      return null;
    }

    render(<Counted />);
    const before = renders;
    act(() => {
      tabs.pin(id, true);
      openTab(tabs, GADGETS);
    });

    expect(renders).toBe(before);
    stop();
  });
});
