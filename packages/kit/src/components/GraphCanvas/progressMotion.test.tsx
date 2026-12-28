// @vitest-environment jsdom
import { act, cleanup, render } from '@testing-library/react';
import { useLayoutEffect } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { GraphScene, GraphSceneNode } from './engine';
import { FlowCard } from './FlowCard';
import type { GraphZoom } from './levels';
import { useGraphMotionAllowed } from './motionGate';
import { ProgressMotionContext, useProgressMotion } from './useProgressMotion';

const box = { x0: 0, y0: 0, x1: 180, y1: 64 };
const originalAnimate = Object.getOwnPropertyDescriptor(Element.prototype, 'animate');
const originalMotion = document.documentElement.dataset.ovMotion;
const onImageError = vi.fn();

function card(id: string, word = 'Starting'): GraphSceneNode {
  return {
    id,
    x: 90,
    y: 32,
    radius: 0,
    box,
    form: 'card',
    centre: false,
    label: id,
    sublabel: undefined,
    labelSide: 'below',
    labelled: true,
    hue: 'blue',
    state: 'present',
    mark: undefined,
    dimmed: false,
    hiddenConnections: 0,
    status: { role: 'progress', label: word },
    icon: { glyph: 'box', src: undefined, mode: undefined, tone: undefined },
  };
}

function Cards({
  nodes,
  zoom = 'full',
  animate = true,
  playing = false,
}: {
  readonly nodes: readonly GraphSceneNode[];
  readonly zoom?: GraphZoom;
  readonly animate?: boolean;
  readonly playing?: boolean;
}) {
  const scene: GraphScene = {
    nodes,
    edges: [],
    rings: [],
    slots: [],
    centreId: undefined,
    bounds: box,
    content: box,
  };
  const allowed = useGraphMotionAllowed(animate);
  const progress = useProgressMotion(scene, allowed, animate);
  useLayoutEffect(() => {
    progress?.setPlaying(playing);
  }, [playing, progress]);
  return (
    <ProgressMotionContext.Provider value={progress}>
      {nodes.map((node) => (
        <FlowCard key={node.id} node={node} zoom={zoom} onImageError={onImageError} />
      ))}
    </ProgressMotionContext.Provider>
  );
}

type Visibility = Pick<
  IntersectionObserverEntry,
  'target' | 'isIntersecting' | 'intersectionRatio'
>;

function browser() {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] });
  delete document.documentElement.dataset.ovMotion;
  const media = Object.assign(new EventTarget(), { matches: false });
  const matchMedia = vi.fn(() => media);
  vi.stubGlobal('matchMedia', matchMedia);
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
  const watchers = new Set<Viewport>();
  class Viewport {
    readonly targets = new Set<Element>();
    // oxlint-disable-next-line typescript/parameter-properties -- `erasableSyntaxOnly` does not allow a parameter property
    readonly notify: (entries: Visibility[]) => void;

    constructor(notify: (entries: Visibility[]) => void) {
      this.notify = notify;
      watchers.add(this);
    }

    observe(target: Element) {
      this.targets.add(target);
    }

    unobserve(target: Element) {
      this.targets.delete(target);
    }

    disconnect() {
      this.targets.clear();
      watchers.delete(this);
    }
  }

  vi.stubGlobal('IntersectionObserver', Viewport);
  const running = new Set<Element>();
  const play = vi.fn(function (
    this: Element,
    _frames: Keyframe[],
    timing: KeyframeAnimationOptions,
  ) {
    running.add(this);
    return {
      timing,
      cancel: () => {
        running.delete(this);
      },
    };
  });
  Object.defineProperty(Element.prototype, 'animate', { configurable: true, value: play });

  function show(ratio = 1) {
    for (const watcher of watchers) {
      watcher.notify(
        [...watcher.targets].map((target) => ({
          target,
          isIntersecting: ratio > 0,
          intersectionRatio: ratio,
        })),
      );
    }
  }

  function reduce(matches: boolean) {
    act(() => {
      media.matches = matches;
      media.dispatchEvent(new Event('change'));
    });
  }

  function hide(value: boolean) {
    act(() => {
      hidden.mockReturnValue(value);
      document.dispatchEvent(new Event('visibilitychange'));
    });
  }

  return { watchers, running, play, show, reduce, hide, matchMedia };
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  if (originalAnimate === undefined) {
    Reflect.deleteProperty(Element.prototype, 'animate');
  } else {
    Object.defineProperty(Element.prototype, 'animate', originalAnimate);
  }

  if (originalMotion === undefined) {
    delete document.documentElement.dataset.ovMotion;
  } else {
    document.documentElement.dataset.ovMotion = originalMotion;
  }
});

describe('visible graph progress', () => {
  it('uses one observer and one deadline alarm, extending only the changed observation', () => {
    const { watchers, running, play, show } = browser();
    const { container, rerender } = render(<Cards nodes={[card('a'), card('b')]} />);
    expect(watchers.size).toBe(1);
    expect(running.size).toBe(0);
    show();
    expect(running.size).toBe(2);
    expect(vi.getTimerCount()).toBe(1);
    vi.advanceTimersByTime(12_000);
    rerender(<Cards nodes={[{ ...card('a'), x: 112, dimmed: true }, card('b')]} />);
    expect(play).toHaveBeenCalledTimes(2);
    rerender(<Cards nodes={[card('a', 'Finishing'), card('b')]} />);
    vi.advanceTimersByTime(18_000);
    expect([...running]).toEqual([
      container.querySelector('[data-ov-id="a"] [data-ov-status-glyph]'),
    ]);
    vi.advanceTimersByTime(12_000);
    expect(running.size).toBe(0);
    expect(watchers.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    rerender(<Cards nodes={[card('a', 'Finishing'), card('b')]} />);
    show();
    expect(running.size).toBe(0);
  });

  it('uses the remaining wall time after a pan and does not renew it when zoom remounts the glyph', () => {
    const { running, show, play } = browser();
    const nodes = [card('a')];
    const { rerender } = render(<Cards nodes={nodes} />);
    show();
    vi.advanceTimersByTime(9_000);
    show(0);
    expect(running.size).toBe(0);
    vi.advanceTimersByTime(20_000);
    show(0.5);
    expect(running.size).toBe(1);
    const timing = play.mock.calls.at(-1)![1];
    expect(Number(timing.duration) * Number(timing.iterations)).toBeCloseTo(1_000);
    rerender(<Cards nodes={nodes} zoom="overview" />);
    expect(running.size).toBe(0);
    vi.advanceTimersByTime(1_000);
    rerender(<Cards nodes={nodes} zoom="compact" />);
    show();
    expect(running.size).toBe(0);
    rerender(<Cards nodes={[card('a', 'Next step')]} />);
    show();
    expect(running.size).toBe(1);
  });

  it('keeps past observations static and cancels when a verdict changes or disappears', () => {
    const { running, watchers, show } = browser();
    const { container, rerender } = render(
      <Cards
        nodes={[
          { ...card('old'), state: 'last-seen', activity: 'progress' },
          { ...card('current'), status: { role: 'running', label: 'Active' } },
          { ...card('work'), status: { label: 'Working' }, activity: 'progress' },
          { ...card('both'), activity: 'progress' },
        ]}
      />,
    );
    show();
    expect(
      [...running].map((glyph) => glyph.closest('[data-ov-id]')?.getAttribute('data-ov-id')).sort(),
    ).toEqual(['both', 'work']);
    expect(container.querySelector('[data-ov-icon-motion="spin"]')).toBeNull();
    rerender(<Cards nodes={[{ ...card('both'), status: { role: 'healthy', label: 'Done' } }]} />);
    expect(running.size).toBe(0);
    expect(watchers.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('gives batch motion the whole budget, then resumes only the unexpired visible glyphs in id order', () => {
    const { running, watchers, show } = browser();
    const nodes = Array.from({ length: 61 }, (_, index) =>
      card(String(60 - index).padStart(2, '0')),
    );
    const { container, rerender } = render(<Cards nodes={nodes} />);
    show();
    expect(watchers.size).toBe(1);
    expect(running.size).toBe(60);
    const last = container.querySelector('[data-ov-id="60"] [data-ov-status-glyph]');
    expect(last).not.toBeNull();
    expect(running.has(last!)).toBe(false);
    vi.advanceTimersByTime(29_000);
    rerender(<Cards nodes={nodes} playing />);
    expect(running.size).toBe(0);
    vi.advanceTimersByTime(600);
    rerender(<Cards nodes={nodes} />);
    expect(running.size).toBe(60);
    vi.advanceTimersByTime(400);
    expect(running.size).toBe(0);
  });

  it('ages docked leaves even when their glyphs are hidden by the zoom level', () => {
    const { running, show } = browser();
    const parent = card('owner');
    const nodes: GraphSceneNode[] = [
      {
        ...parent,
        status: { role: 'healthy', label: 'Ready' },
        docked: [
          {
            id: 'leaf',
            kind: 'item',
            label: 'Leaf',
            step: 1,
            state: 'present',
            status: { role: 'progress', label: 'Preparing' },
          },
        ],
        dockedBoxes: [box],
        dockedVisuals: [{ icon: parent.icon, hue: parent.hue, kindLabel: 'Item' }],
      },
    ];
    const { container, rerender } = render(<Cards nodes={nodes} zoom="compact" />);
    vi.advanceTimersByTime(29_500);
    rerender(<Cards nodes={nodes} />);
    show();
    expect([...running]).toEqual([
      container.querySelector('[data-ov-docked] [data-ov-status-glyph]'),
    ]);
    vi.advanceTimersByTime(500);
    expect(running.size).toBe(0);
  });

  it('does not renew a member when a folded summary opens', () => {
    const { running, show } = browser();
    const member = card('member');
    const folded: GraphSceneNode = {
      ...card('summary'),
      form: 'summary',
      state: 'group',
      rollup: { role: 'progress', observed: 1, total: 1, affected: 1 },
      members: [{ ...member, kind: 'item', step: 1 }],
    };
    const { rerender } = render(<Cards nodes={[folded]} />);
    show();
    expect(running.size).toBe(1);
    vi.advanceTimersByTime(30_000);
    rerender(<Cards nodes={[member]} />);
    show();
    expect(running.size).toBe(0);
  });

  it("stops under either gate, lets the window's normal override the system, and counts time while reduced", async () => {
    const { running, watchers, reduce, show } = browser();
    document.documentElement.dataset.ovMotion = 'normal';
    const { unmount } = render(<Cards nodes={[card('a')]} />);
    show();
    expect(running.size).toBe(1);
    // The window says normal: what the system prefers does not stop it.
    reduce(true);
    expect(running.size).toBe(1);
    // The window says reduced: that stops it, whatever the system says.
    await act(async () => {
      document.documentElement.dataset.ovMotion = 'reduced';
      await Promise.resolve();
    });
    expect(running.size).toBe(0);
    expect(watchers.size).toBe(0);
    reduce(false);
    show();
    expect(running.size).toBe(0);
    // With neither saying anything the system decides.
    await act(async () => {
      delete document.documentElement.dataset.ovMotion;
      await Promise.resolve();
    });
    show();
    expect(running.size).toBe(1);
    reduce(true);
    expect(running.size).toBe(0);
    expect(watchers.size).toBe(0);
    reduce(false);
    show();
    expect(running.size).toBe(1);
    // The deadline is the clock's, not the gate's: time that passes while reduced is spent.
    await act(async () => {
      document.documentElement.dataset.ovMotion = 'reduced';
      await Promise.resolve();
    });
    expect(running.size).toBe(0);
    vi.advanceTimersByTime(30_000);
    await act(async () => {
      document.documentElement.dataset.ovMotion = 'normal';
      await Promise.resolve();
    });
    show();
    expect(running.size).toBe(0);
    unmount();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('disconnects on hide, page exit and unmount, ignoring queued intersection reports', () => {
    const { running, watchers, hide, show } = browser();
    const { unmount } = render(<Cards nodes={[card('a')]} />);
    show();
    const stale = [...watchers].at(0)!;
    const target = [...running].at(0)!;
    hide(true);
    expect(running.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    hide(false);
    stale.notify([{ target, isIntersecting: true, intersectionRatio: 1 }]);
    expect(running.size).toBe(0);
    show();
    expect(running.size).toBe(1);
    act(() => {
      window.dispatchEvent(new Event('pagehide'));
    });
    expect(running.size).toBe(0);
    expect(watchers.size).toBe(0);
    act(() => {
      window.dispatchEvent(new Event('pageshow'));
    });
    show();
    expect(running.size).toBe(1);
    unmount();
    expect(running.size).toBe(0);
    expect(watchers.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('does not subscribe or animate when graph motion is off', () => {
    const { matchMedia, watchers, play } = browser();
    const { container } = render(
      <Cards nodes={[{ ...card('a'), activity: 'progress' }]} animate={false} />,
    );
    expect(container.querySelector('[data-ov-status-glyph]')).not.toBeNull();
    expect(container.querySelector('[data-ov-icon-motion="spin"]')).toBeNull();
    expect(matchMedia).not.toHaveBeenCalled();
    expect(watchers.size).toBe(0);
    expect(play).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });

  it.each(['IntersectionObserver', 'animate'])(
    'keeps the progress glyph static without %s',
    (api) => {
      const { watchers, play, show } = browser();
      if (api === 'animate') {
        Object.defineProperty(Element.prototype, 'animate', {
          configurable: true,
          value: undefined,
        });
      } else {
        vi.stubGlobal(api, undefined);
      }

      const { container } = render(<Cards nodes={[card('a')]} />);
      show();
      expect(container.querySelector('[data-ov-status-glyph]')).not.toBeNull();
      expect(watchers.size).toBe(0);
      expect(play).not.toHaveBeenCalled();
      expect(vi.getTimerCount()).toBe(0);
    },
  );
});
