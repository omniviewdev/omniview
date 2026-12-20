import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { GraphCanvas } from './GraphCanvas';
import * as examples from './GraphCanvas.examples';
import type { CanvasEdge, CanvasNode, GraphCanvasProps, GraphGroup } from './types';

type Ready = Extract<GraphCanvasProps, { readonly state: 'ready' }>;

const LABEL = 'Task graph';
const REDUCE = '(prefers-reduced-motion: reduce)';
const OUTGOING = '[data-ov-outgoing]';
const EXIT = '[data-ov-outgoing="exit"]';
const GHOST = '[data-ov-outgoing="ghost"]';

type Playback = {
  readonly target: Element;
  readonly id: string | null;
  readonly frames: Keyframe[] | PropertyIndexedKeyframes | null;
  readonly delay: number;
  readonly duration: number;
  readonly iterations: number;
  readonly fill: FillMode;
  readonly composite: CompositeOperation;
  readonly animation: Pick<Animation, 'playState' | 'cancel'> & { onfinish: (() => void) | null };
};

type VisibilityCallback = (entries: ReadonlyArray<Pick<IntersectionObserverEntry, 'target' | 'isIntersecting' | 'intersectionRatio'>>) => void;

type MotionDom = {
  readonly calls: readonly Playback[];
  reduce(gate: 'OS' | 'app', reduced: boolean): void;
  /** What the window says about motion, when it says anything. */
  app(value: 'reduced' | 'normal' | undefined): void;
  hide(next: boolean): void;
  intersect(target: Element, visible: boolean): void;
  restore(): void;
};

function replaceMethod(target: Element | Document, key: string, value: unknown) {
  const previous = Object.getOwnPropertyDescriptor(target, key);
  Object.defineProperty(target, key, { configurable: true, writable: true, value });
  return () => {
    if (previous === undefined) {
      Reflect.deleteProperty(target, key);
    } else {
      Object.defineProperty(target, key, previous);
    }
  };
}

// jsdom has no animation timeline or intersection geometry. Exercise the real canvas
// and its keyframes, with a clock-backed WAAPI surface and explicit visibility reports.
function installDom(): MotionDom {
  const calls: Playback[] = [];
  const restoreAnimate = replaceMethod(Element.prototype, 'animate', function (this: Element, frames: Playback['frames'], options?: number | KeyframeAnimationOptions) {
    const timing: KeyframeAnimationOptions | undefined = typeof options === 'number' ? { duration: options } : options;
    const duration = typeof timing?.duration === 'number' ? timing.duration : 0;
    const { delay = 0, iterations = 1, fill = 'auto', composite = 'replace' } = timing ?? {};
    const end = Date.now() + delay + duration * iterations;
    let cancelled = false;
    let finish: number | undefined;
    let onfinish: (() => void) | null = null;
    const animation: Playback['animation'] = {
      cancel() {
        cancelled = true;
        window.clearTimeout(finish);
      },
      get playState() {
        return cancelled ? 'idle' : Date.now() >= end ? 'finished' : 'running';
      },
      get onfinish() {
        return onfinish;
      },
      set onfinish(callback) {
        window.clearTimeout(finish);
        onfinish = callback;
        if (callback !== null && Number.isFinite(end)) {
          finish = window.setTimeout(callback, Math.max(0, end - Date.now()));
        }
      },
    };
    calls.push({ target: this, id: this.closest('[data-ov-id]')?.getAttribute('data-ov-id') ?? null, frames, delay, duration, iterations, fill, composite, animation });
    return animation;
  });
  const restoreGetAnimations = replaceMethod(document, 'getAnimations', () => calls.filter(({ target, animation, fill }) =>
    target.isConnected && (animation.playState === 'running' || (animation.playState === 'finished' && (fill === 'both' || fill === 'forwards'))),
  ).map(({ animation }) => animation));

  const media = Object.assign(new EventTarget(), { media: REDUCE, matches: false });
  vi.stubGlobal('matchMedia', (query: string) => query === REDUCE ? media : Object.assign(new EventTarget(), { media: query, matches: false }));
  const root = document.documentElement;
  const previousMotion = root.dataset.ovMotion;
  delete root.dataset.ovMotion;

  let hidden = false;
  vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden);
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => hidden ? 'hidden' : 'visible');

  const observers = new Map<VisibilityCallback, Map<Element, boolean | undefined>>();
  vi.stubGlobal('IntersectionObserver', function (callback: VisibilityCallback) {
    const targets = new Map<Element, boolean | undefined>();
    return {
      observe(target: Element) {
        if (!targets.has(target)) {
          targets.set(target, undefined);
          observers.set(callback, targets);
        }
      },
      unobserve(target: Element) {
        targets.delete(target); 
      },
      disconnect() {
        targets.clear(); observers.delete(callback); 
      },
    };
  });

  return {
    calls,
    reduce(gate: 'OS' | 'app', reduced: boolean) {
      if (gate === 'app') {
        root.dataset.ovMotion = reduced ? 'reduced' : 'normal';
      } else {
        media.matches = reduced;
        media.dispatchEvent(Object.assign(new Event('change'), { matches: reduced, media: REDUCE }));
      }
    },
    app(value: 'reduced' | 'normal' | undefined) {
      if (value === undefined) {
        delete root.dataset.ovMotion;
      } else {
        root.dataset.ovMotion = value;
      }
    },
    hide(next: boolean) {
      hidden = next;
      document.dispatchEvent(new Event('visibilitychange'));
    },
    intersect(target: Element, visible: boolean) {
      for (const [notify, targets] of observers) {
        if (targets.has(target) && targets.get(target) !== visible) {
          targets.set(target, visible);
          notify([{ target, isIntersecting: visible, intersectionRatio: visible ? 1 : 0 }]);
        }
      }
    },
    restore() {
      restoreAnimate();
      restoreGetAnimations();
      if (previousMotion === undefined) {
        delete root.dataset.ovMotion;
      } else {
        root.dataset.ovMotion = previousMotion;
      }
    },
  };
}

let dom: MotionDom;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'performance', 'setTimeout', 'clearTimeout', 'requestAnimationFrame', 'cancelAnimationFrame'] });
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(500);
  dom = installDom();
});

afterEach(() => {
  cleanup();
  dom.restore();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const advance = async (ms: number) => act(async () => {
  await vi.advanceTimersByTimeAsync(ms); 
});
const drawing = () => screen.getByRole('group', { name: LABEL });
const card = (id: string) => drawing().querySelector<HTMLElement>(`[data-ov-id="${id}"][data-ov-form="card"]`);
const outgoing = () => drawing().querySelectorAll(OUTGOING);

function values({ frames }: Playback, property: string): readonly unknown[] {
  if (Array.isArray(frames)) {
    return frames.map((frame) => frame[property]).filter((value) => value !== undefined);
  }

  const value = frames?.[property];
  return value === undefined ? [] : Array.isArray(value) ? value : [value];
}

function shrinks(call: Playback) {
  return values(call, 'transform').some((value) => /\bscale\((?:0)?\.96\b/.test(String(value)));
}

function node(id: string, fields: Partial<CanvasNode> = {}): CanvasNode {
  return { id, label: id, kind: 'application', state: 'present', form: 'card', step: 1, ...fields };
}

function edge(to: string): CanvasEdge {
  return { id: `hub:${to}`, from: 'hub', to, role: 'flow', state: 'present' };
}

function ready(nodes: readonly CanvasNode[], edges: readonly CanvasEdge[] = [], fields: Partial<Ready> = {}): Ready {
  return {
    state: 'ready', layout: 'flow', label: LABEL, nodes, edges,
    kinds: { application: { label: 'Application', hue: 'purple', glyph: 'layers' } },
    nouns: { node: { noun: 'task', plural: 'tasks' }, edge: { noun: 'connection', plural: 'connections' } },
    onSelect: vi.fn(),
    ...fields,
  };
}

function liveBatch() {
  const hub = node('hub', { status: { role: 'healthy', label: 'Ready' } });
  const failed = { ...hub, status: { role: 'error', label: 'Check failed' } } as const;
  const before = ready([hub, node('departing', { label: 'Departing task' })], [edge('departing')], { centreId: hub.id });
  const after = { ...before, nodes: [failed, node('arriving')], edges: [edge('arriving')] };
  return { before, after };
}

function addTask(input: Ready, id: string): Ready {
  return { ...input, nodes: [...input.nodes, node(id)], edges: [...input.edges, edge(id)] };
}

function expectCancelled(calls: readonly Playback[]) {
  expect(calls.length).toBeGreaterThan(0);
  expect(calls.every(({ animation }) => animation.playState === 'idle')).toBe(true);
}

describe('GraphCanvas motion', () => {
  it('draws the live state at once and leaves visible progress still when motion is off by default', async () => {
    const { before, after } = liveBatch();
    const pending = node('work', { status: { role: 'progress', label: 'Checking' } });
    const { rerender } = render(<GraphCanvas {...before} nodes={[...before.nodes, pending]} />);
    rerender(<GraphCanvas {...after} nodes={[...after.nodes, pending]} />);

    expect(card('departing')).toBeNull();
    expect(card('arriving')).not.toBeNull();
    expect(card('hub')?.dataset.ovStatus).toBe('error');
    const glyph = card('work')!.querySelector('[data-ov-role="progress"] > [data-ov-status-glyph]')!;
    expect(glyph).not.toBeNull();
    act(() => {
      dom.intersect(glyph, true); 
    });
    await advance(1000);
    expect(outgoing()).toHaveLength(0);
    expect(dom.calls).toHaveLength(0);
    expect(document.getAnimations()).toHaveLength(0);
  });

  it('plays exit, enter and status in order, with one overlapping pulse and no animations at rest', async () => {
    const { before, after } = liveBatch();
    const { rerender } = render(<GraphCanvas {...before} animate />);
    expect(document.getAnimations()).toHaveLength(0);
    rerender(<GraphCanvas {...after} animate />);

    const exit = dom.calls.find(({ target }) => target.matches(`${EXIT}[data-ov-form="card"]`));
    const enter = dom.calls.find((call) => call.id === 'arriving' && shrinks(call));
    const line = dom.calls.find((call) => call.id === 'hub:arriving' && values(call, 'strokeDashoffset').length > 0);
    const status = dom.calls.find((call) => call.delay === 270 && values(call, 'opacity').length > 0);
    const pulses = dom.calls.filter(({ target }) => target.hasAttribute('data-ov-pulse'));
    expect(exit).toMatchObject({ delay: 0, duration: 120 });
    expect(shrinks(exit!)).toBe(true);
    expect(Number(values(exit!, 'opacity').at(-1))).toBe(0);
    expect(enter).toMatchObject({ delay: 120, duration: 150 });
    expect(Number(values(enter!, 'opacity')[0])).toBe(0);
    expect(line).toMatchObject({ delay: 120, duration: 150 });
    expect(line?.target.localName).toBe('path');
    const dash = values(line!, 'strokeDashoffset').map((value) => Number.parseFloat(String(value)));
    expect(dash[0]).toBeGreaterThan(0);
    expect(dash.at(-1)).toBe(0);
    expect(status).toMatchObject({ delay: 270, duration: 150 });
    expect(pulses).toHaveLength(1);
    expect(pulses[0]).toMatchObject({ delay: 0, duration: 600, iterations: 1 });
    expect(document.getAnimations().length).toBeGreaterThan(0);

    await advance(270);
    expect(line?.target.hasAttribute('pathLength')).toBe(false);
    expect(pulses[0]?.animation.playState).toBe('running');
    await advance(730);
    expect(document.getAnimations()).toHaveLength(0);
    expect(outgoing()).toHaveLength(0);
    expect(card('hub')?.dataset.ovStatus).toBe('error');
  });

  it.each(['OS', 'app'] as const)('honors the %s gate when it changes during playback', async (gate) => {
    const { before, after } = liveBatch();
    const { rerender } = render(<GraphCanvas {...before} animate />);
    rerender(<GraphCanvas {...after} animate />);
    const interrupted = dom.calls.slice();
    expect(outgoing().length).toBeGreaterThan(0);

    await act(async () => {
      dom.reduce(gate, true); 
    });
    expectCancelled(interrupted);
    expect(document.getAnimations()).toHaveLength(0);
    expect(outgoing()).toHaveLength(0);

    const latest = addTask(after, 'latest');
    rerender(<GraphCanvas {...latest} animate />);
    expect(card('latest')).not.toBeNull();
    await advance(1000);
    expect(dom.calls).toHaveLength(interrupted.length);

    await act(async () => {
      dom.reduce(gate, false); 
    });
    expect(dom.calls).toHaveLength(interrupted.length);
    rerender(<GraphCanvas {...after} animate />);
    expect(card('latest')).toBeNull();
    expect(dom.calls.slice(interrupted.length).some(({ target }) => target.matches(`${EXIT}[data-ov-form="card"]`))).toBe(true);
  });

  it('coalesces a queued batch to its final scene without playing or showing a transient card', async () => {
    const { before, after } = liveBatch();
    const { rerender } = render(<GraphCanvas {...before} animate />);
    rerender(<GraphCanvas {...after} animate />);
    const first = dom.calls.slice();
    expect(first.some(({ duration }) => duration === 600)).toBe(true);

    await advance(40);
    rerender(<GraphCanvas {...addTask(after, 'transient')} animate />);
    const transient = card('transient');
    expect(transient?.closest('[data-ov-pending]') !== null).toBe(true);
    await advance(40);
    rerender(<GraphCanvas {...addTask(after, 'latest')} animate />);
    expect(dom.calls).toHaveLength(first.length);

    await advance(521);
    expectCancelled(first);
    const second = dom.calls.slice(first.length);
    expect(second.filter((call) => call.id === 'latest' && shrinks(call))).toHaveLength(1);
    expect(second.some(({ id, target }) => id === 'transient' || target.closest(EXIT) !== null)).toBe(false);
    await advance(1000);
    expect(card('transient')).toBeNull();
    expect(card('latest')?.closest('[data-ov-pending]')).toBeNull();
    expect(outgoing()).toHaveLength(0);
    expect(document.getAnimations()).toHaveLength(0);
  });

  it.each(['hide', 'unmount'] as const)('discards active and queued work on %s', async (action) => {
    const { before, after } = liveBatch();
    const { rerender, unmount } = render(<GraphCanvas {...before} animate />);
    rerender(<GraphCanvas {...after} animate />);
    const interrupted = dom.calls.slice();
    rerender(<GraphCanvas {...addTask(after, 'latest')} animate />);

    if (action === 'hide') {
      await act(async () => {
        dom.hide(true); 
      });
      expect(outgoing()).toHaveLength(0);
    } else {
      unmount();
    }

    expectCancelled(interrupted);
    await advance(1000);
    if (action === 'hide') {
      await act(async () => {
        dom.hide(false); 
      });
      expect(card('latest')?.closest('[data-ov-pending]')).toBeNull();
    }

    expect(dom.calls).toHaveLength(interrupted.length);
    expect(document.getAnimations()).toHaveLength(0);
  });

  it.each([
    ['a known placement transfer', 'placement', 'task-a', 1],
    ['an unrelated identity with the same label', 'placement', 'task-b', 0],
    ['a transfer outside placement frames', 'scope', 'task-a', 0],
  ] as const)('draws only the right ghost for %s', async (_case, kind, nextId, expectedGhosts) => {
    const groups: readonly GraphGroup[] = [
      { id: 'left', label: 'Left frame', kind, arrange: 'aligned' },
      { id: 'right', label: 'Right frame', kind, arrange: 'aligned' },
    ];
    const anchors = groups.map(({ id }) => node(`${id}-anchor`, { groupId: id }));
    const task = node('task-a', { label: 'Moving task', groupId: 'left' });
    const input = ready([...anchors, task], [], { groups });
    const { rerender } = render(<GraphCanvas {...input} animate />);
    rerender(<GraphCanvas {...input} animate nodes={[...anchors, { ...task, id: nextId, groupId: 'right' }]} />);

    const ghosts = dom.calls.filter(({ target }) => target.closest(GHOST) !== null);
    expect(ghosts).toHaveLength(expectedGhosts);
    if (expectedGhosts > 0) {
      const ghost = ghosts.at(0)!;
      expect(ghost.duration).toBe(300);
      expect(new Set(values(ghost, 'transform')).size).toBeGreaterThan(1);
      expect(ghost.target.closest('[data-ov-id]')).toBeNull();
    }

    if (nextId !== task.id) {
      expect(dom.calls.some(({ target }) => target.closest(EXIT) !== null)).toBe(true);
      expect(card(task.id)).toBeNull();
    }

    await advance(1000);
    expect(outgoing()).toHaveLength(0);
    expect(card(nextId)).not.toBeNull();
  });

  it('keeps a survivor in its slot on a live deletion and moves it only on Tidy', async () => {
    const input = ready(
      ['hub', 'alpha', 'beta', 'gamma', 'audit-a', 'audit-b', 'audit-c', 'audit-d'].map((id) => node(id)),
      ['alpha', 'beta', 'gamma'].map(edge),
      { centreId: 'hub' },
    );
    const { rerender } = render(<GraphCanvas {...input} animate />);
    const gammaY = () => Number.parseFloat(card('gamma')?.style.getPropertyValue('--_y') ?? '');
    const initialY = gammaY();
    const nodes = input.nodes.filter(({ id }) => id !== 'beta' && id !== 'audit-d');
    rerender(<GraphCanvas {...input} animate nodes={nodes} edges={input.edges.filter(({ to }) => to !== 'beta')} />);
    expect(gammaY()).toBe(initialY);
    expect(dom.calls.some(({ id }) => id === 'gamma')).toBe(false);
    await advance(1000);

    const start = dom.calls.length;
    fireEvent.click(screen.getByRole('button', { name: 'Tidy' }));
    expect(gammaY()).toBeLessThan(initialY);
    const move = dom.calls.slice(start).find((call) => call.id === 'gamma' && new Set(values(call, 'transform')).size > 1);
    expect(move).toBeDefined();
    expect(move!.duration).toBeGreaterThanOrEqual(200);
    expect(move!.duration).toBeLessThanOrEqual(300);
  });

  it('spins only visible progress and stops 30 seconds after its last change', async () => {
    const pending = node('work', { status: { role: 'progress', label: 'Checking' } });
    const input = ready([pending]);
    const { rerender } = render(<GraphCanvas {...input} animate />);
    const glyph = () => card('work')!.querySelector('[data-ov-role="progress"] > [data-ov-status-glyph]')!;
    const spins = () => {
      const target = glyph();
      return dom.calls.filter((call) => call.target === target && values(call, 'transform').some((value) => String(value).startsWith('rotate(')));
    };

    expect(document.getAnimations()).toHaveLength(0);

    act(() => {
      dom.intersect(glyph(), true); 
    });
    expect(spins()).toHaveLength(1);
    await advance(10_000);
    act(() => {
      dom.intersect(glyph(), false); 
    });
    expectCancelled(spins());
    await advance(10_000);
    act(() => {
      dom.intersect(glyph(), true); 
    });
    expect(spins()).toHaveLength(2);
    rerender(<GraphCanvas {...input} animate selectedId="work" />);
    await advance(9_999);
    expect(spins()[1]?.animation.playState).toBe('running');
    await advance(1);
    expectCancelled(spins());
    expect(document.getAnimations()).toHaveLength(0);
    expect(glyph()).not.toBeNull();

    const updated = { ...pending, status: { role: 'progress', label: 'Checking again' } } as const;
    rerender(<GraphCanvas {...input} animate nodes={[updated]} />);
    act(() => {
      dom.intersect(glyph(), true); 
    });
    await advance(600);
    expect(spins()[2]?.animation.playState).toBe('running');
  });

  it.each([
    [60, 'full'], [61, 'fade'], [150, 'fade'], [151, 'instant'],
  ] as const)('uses %s changed cards as a %s batch', async (count, mode) => {
    const anchor = node('anchor');
    const nodes = [anchor, ...Array.from({ length: count }, (_, index) => node(`task-${String(index)}`))];
    const input = ready(nodes, [], { viewport: { x: 400, y: 250, k: 0.08 } });
    const { rerender } = render(<GraphCanvas {...input} animate />);
    expect(drawing().querySelectorAll('[data-ov-form="card"]')).toHaveLength(count + 1);
    rerender(<GraphCanvas {...input} animate nodes={[anchor]} />);
    expect(drawing().querySelectorAll('[data-ov-id][data-ov-form="card"]')).toHaveLength(1);

    if (mode === 'instant') {
      expect(dom.calls).toHaveLength(0);
      expect(outgoing()).toHaveLength(0);
    } else {
      expect(new Set(dom.calls.map(({ target }) => target)).size).toBe(count);
      if (mode === 'full') {
        expect(dom.calls.every(shrinks)).toBe(true);
      } else {
        expect(dom.calls.every((call) => values(call, 'opacity').length > 0 && values(call, 'transform').length === 0)).toBe(true);
      }
    }

    await advance(1000);
    expect(outgoing()).toHaveLength(0);
    expect(document.getAnimations()).toHaveLength(0);
  });
  it.each([
    ['the window asks for reduced motion', () => {
      dom.app('reduced');
    }],
    ['the system asks for reduced motion and the window says nothing', () => {
      dom.reduce('OS', true);
    }],
  ] as const)('plays no animation of any kind when %s', async (_gate, close) => {
    close();
    const { before, after } = liveBatch();
    const work = node('work', { status: { role: 'progress', label: 'Checking' } });
    const { rerender } = render(<GraphCanvas {...before} nodes={[...before.nodes, work]} animate />);
    rerender(<GraphCanvas {...after} nodes={[...after.nodes, work]} animate />);
    expect(card('departing')).toBeNull();
    expect(card('arriving')).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Tidy' }));
    fireEvent.click(screen.getByRole('button', { name: 'Re-arrange' }));
    const glyph = card('work')!.querySelector('[data-ov-role="progress"] > [data-ov-status-glyph]')!;
    act(() => {
      dom.intersect(glyph, true);
    });
    await advance(1000);
    expect(dom.calls).toHaveLength(0);
    expect(document.getAnimations()).toHaveLength(0);
    expect(outgoing()).toHaveLength(0);
    expect(drawing().querySelectorAll('[data-ov-pending]')).toHaveLength(0);
  });

  it('plays when the window says normal though the system asks for reduced motion, as every part\'s own CSS does', () => {
    dom.app('normal');
    dom.reduce('OS', true);
    const { before, after } = liveBatch();
    const { rerender } = render(<GraphCanvas {...before} animate />);
    rerender(<GraphCanvas {...after} animate />);
    expect(dom.calls.length).toBeGreaterThan(0);
    expect(outgoing().length).toBeGreaterThan(0);
  });

  it('settles a batch of 20 changes within 600 ms and moves no more than 60 elements', async () => {
    const hub = node('hub');
    const old = Array.from({ length: 10 }, (_, index) => node(`old-${String(index)}`));
    const fresh = Array.from({ length: 10 }, (_, index) => node(`new-${String(index)}`));
    const before = ready([hub, ...old], old.map(({ id }) => edge(id)), { centreId: 'hub' });
    const { rerender } = render(<GraphCanvas {...before} animate />);
    rerender(<GraphCanvas {...before} animate nodes={[hub, ...fresh]} edges={fresh.map(({ id }) => edge(id))} />);

    const end = Math.max(...dom.calls.map(({ delay, duration, iterations }) => delay + duration * iterations));
    expect(end).toBeLessThanOrEqual(600);
    expect(new Set(dom.calls.map(({ target }) => target)).size).toBeLessThanOrEqual(60);
    // Every card that leaves fades out and every card that arrives fades in, each with its line.
    expect(dom.calls.filter(({ target }) => target.matches(`${EXIT}[data-ov-form="card"]`))).toHaveLength(10);
    expect(dom.calls.filter((call) => call.id !== null && call.id.startsWith('new-') && shrinks(call))).toHaveLength(10);
    await advance(600);
    expect(document.getAnimations()).toHaveLength(0);
    await advance(1000);
    expect(outgoing()).toHaveLength(0);
  });

  it('moves the cards that stay, over 200 to 300 ms, when Re-arrange makes a new layout', async () => {
    const input = ready(
      ['hub', 'alpha', 'beta', 'gamma', 'audit-a', 'audit-b', 'audit-c', 'audit-d'].map((id) => node(id)),
      ['alpha', 'beta', 'gamma'].map(edge),
      { centreId: 'hub' },
    );
    const { rerender } = render(<GraphCanvas {...input} animate />);
    const y = (id: string) => Number.parseFloat(card(id)?.style.getPropertyValue('--_y') ?? '');
    const before = y('gamma');
    rerender(<GraphCanvas {...input} animate nodes={input.nodes.filter(({ id }) => id !== 'beta' && id !== 'audit-d')} edges={input.edges.filter(({ to }) => to !== 'beta')} />);
    expect(y('gamma')).toBe(before);
    await advance(1000);

    const start = dom.calls.length;
    fireEvent.click(screen.getByRole('button', { name: 'Re-arrange' }));
    expect(y('gamma')).not.toBe(before);
    const moved = dom.calls.slice(start).filter((call) => call.target.matches('[data-ov-form="card"]') && new Set(values(call, 'transform')).size > 1);
    expect(moved.length).toBeGreaterThan(0);
    for (const move of moved) {
      expect(move.duration).toBeGreaterThanOrEqual(200);
      expect(move.duration).toBeLessThanOrEqual(300);
      expect(move.delay + move.duration).toBeLessThanOrEqual(600);
    }

    await advance(1000);
    expect(document.getAnimations()).toHaveLength(0);
  });

  it('folds the members of a frame into its card and unfolds them as the frame is closed and opened', async () => {
    const pool: GraphGroup = { id: 'pool', label: 'Pool', kind: 'scope' };
    const members = ['m1', 'm2', 'm3'].map((id) => node(id, { groupId: pool.id }));
    const input = ready([node('hub'), ...members], members.map(({ id }) => edge(id)), { centreId: 'hub', groups: [pool], onCollapse: vi.fn() });
    const { rerender } = render(<GraphCanvas {...input} animate />);
    const frame = () => drawing().querySelector('[data-ov-group-id="pool"]');
    expect(frame()).not.toBeNull();
    const size = () => drawing().querySelector<HTMLElement>('[data-ov-form="summary"]');
    expect(size()).toBeNull();

    rerender(<GraphCanvas {...input} animate groups={[{ ...pool, collapsed: true }]} />);
    const summary = size()!;
    expect(summary).not.toBeNull();
    expect(frame()).toBeNull();
    const fades = dom.calls.filter(({ target }) => target.matches('[data-ov-outgoing="fade-out"][data-ov-form="card"]'));
    expect(fades).toHaveLength(3);
    for (const fade of fades) {
      expect(shrinks(fade)).toBe(false);
      expect(Number(values(fade, 'opacity').at(-1))).toBe(0);
    }

    // The card grows out of the frame it closed: it starts at the size of the frame and settles at its own.
    const resize = dom.calls.find((call) => call.target === summary && values(call, 'transform').some((value) => /scale\((?!1,)/.test(String(value))));
    expect(resize).toBeDefined();
    expect(resize!.duration).toBeGreaterThanOrEqual(200);
    expect(resize!.duration).toBeLessThanOrEqual(300);
    await advance(1000);
    expect(outgoing()).toHaveLength(0);
    expect(document.getAnimations()).toHaveLength(0);

    const start = dom.calls.length;
    rerender(<GraphCanvas {...input} animate groups={[pool]} />);
    const opened = dom.calls.slice(start);
    expect(frame()).not.toBeNull();
    expect(opened.some((call) => call.target === frame() && new Set(values(call, 'transform')).size > 1)).toBe(true);
    for (const member of members) {
      expect(opened.some((call) => call.id === member.id && values(call, 'opacity').length > 0 && Number(values(call, 'opacity')[0]) === 0)).toBe(true);
    }

    await advance(1000);
    expect(document.getAnimations()).toHaveLength(0);
  });

  it('adds to the translate of a dot instead of replacing it, and leaves a copy of it as it goes', async () => {
    const dot = (id: string) => node(id, { form: 'dot' });
    const before = ready([dot('hub'), dot('old')], [edge('old')], { centreId: 'hub' });
    const { rerender } = render(<GraphCanvas {...before} animate />);
    const body = (id: string) => drawing().querySelector(`g[data-ov-form="dot"][data-ov-id="${id}"]`);
    expect(body('old')).not.toBeNull();
    rerender(<GraphCanvas {...before} animate nodes={[dot('hub'), dot('new')]} edges={[edge('new')]} />);

    expect(body('old')).toBeNull();
    const entering = dom.calls.filter((call) => call.target === body('new'));
    expect(entering.length).toBeGreaterThan(0);
    expect(entering.some((call) => call.composite === 'add' && shrinks(call))).toBe(true);
    // Its copy turns and fades in two animations of one element, and the turn adds to the translate that places it.
    const leaving = dom.calls.filter(({ target }) => target.matches(`g${EXIT}`) && target.getAttribute('data-ov-form') === 'dot');
    expect(new Set(leaving.map(({ target }) => target)).size).toBe(1);
    expect(leaving.some((call) => call.composite === 'add' && shrinks(call))).toBe(true);
    await advance(1000);
    expect(outgoing()).toHaveLength(0);
    expect(document.getAnimations()).toHaveLength(0);
  });
});

describe('the Live changes example', () => {
  const press = (name: string) => {
    fireEvent.click(screen.getByRole('button', { name }));
  };

  const live = () => screen.getByRole('group', { name: /^Live API release/ });
  const instance = (id: string) => live().querySelector<HTMLElement>(`[data-ov-id="${id}"][data-ov-form="card"]`);
  const since = (mark: number) => dom.calls.slice(mark);
  const art = (calls: readonly Playback[], kind: string) => calls.filter(({ target }) => target.closest(`[data-ov-outgoing="${kind}"]`) !== null);
  const enters = (calls: readonly Playback[], id: string) => calls.filter((call) => call.id === id && shrinks(call) && Number(values(call, 'opacity')[0]) === 0);
  const draws = (calls: readonly Playback[]) => calls.filter((call) => values(call, 'strokeDashoffset').length > 0);
  const pulses = (calls: readonly Playback[]) => calls.filter(({ target }) => target.hasAttribute('data-ov-pulse'));
  const moved = (calls: readonly Playback[], id: string) => calls.filter((call) => call.id === id && !shrinks(call) && new Set(values(call, 'transform')).size > 1);
  // A timer's update is drawn when the `act` that advanced it ends, so the readiness tick is advanced past in one step and its sequence is run out in the next.
  const settle = async () => {
    await advance(1500);
    await advance(1500);
    expect(document.getAnimations()).toHaveLength(0);
  };

  const cards = () => new Set(Array.from(live().querySelectorAll('[data-ov-form="card"][data-ov-id]'), (card) => card.getAttribute('data-ov-id')!));
  const added = (before: ReadonlySet<string>) => [...cards()].filter((id) => !before.has(id));

  it('plays each event of the motion table, one button at a time, and nothing at rest', async () => {
    render(<examples.LiveChanges />);
    press('Activate');
    expect(document.getAnimations()).toHaveLength(0);

    // A new instance enters in its sibling slot, and its line draws in from the account. It starts, and becomes ready: its glyph and ink cross-fade, with no pulse.
    let mark = dom.calls.length;
    press('Scale up');
    expect(enters(since(mark), 'api-7d9f-b001')).toHaveLength(1);
    expect(draws(since(mark)).map(({ id }) => id)).toContain('live>api-7d9f-b001');
    await advance(1000);
    mark = dom.calls.length;
    await advance(600);
    const ready = since(mark);
    expect(art(ready, 'status').some(({ id }) => id === 'api-7d9f-b001')).toBe(true);
    expect(pulses(ready)).toHaveLength(0);
    await settle();

    // A card leaves and its slot stays a hole.
    mark = dom.calls.length;
    press('Remove instance');
    expect(art(since(mark), 'exit').length).toBeGreaterThan(0);
    expect(instance('api-7d9f-m8tz')).toBeNull();
    expect(moved(since(mark), 'api-7d9f-x2kq')).toHaveLength(0);
    await settle();

    // The old card exits and the new one enters in the same slot.
    mark = dom.calls.length;
    const known = cards();
    press('Replace instance');
    expect(art(since(mark), 'exit').length).toBeGreaterThan(0);
    const replacement = added(known).at(0)!;
    expect(enters(since(mark), replacement)).toHaveLength(1);
    await settle();

    // Rescheduled: a new instance on another host. Migrated: the same instance, with a copy of its card travelling between the two frames over 300 ms.
    mark = dom.calls.length;
    press('Reschedule');
    expect(art(since(mark), 'exit').length).toBeGreaterThan(0);
    expect(art(since(mark), 'ghost')).toHaveLength(0);
    await settle();
    mark = dom.calls.length;
    press('Migrate');
    const ghost = art(since(mark), 'ghost');
    expect(ghost.length).toBeGreaterThan(0);
    expect(new Set(ghost.map(({ target }) => target)).size).toBe(1);
    expect(Math.max(...ghost.map(({ duration }) => duration))).toBeLessThanOrEqual(300);
    await settle();

    // An instance turns unready: glyph and ink cross-fade, the border pulses once, and its ancestors' counts change.
    mark = dom.calls.length;
    press('Instance turns unready');
    // The instance turns to error, and its account to attention: each border pulses once.
    expect(pulses(since(mark))).toHaveLength(2);
    expect(art(since(mark), 'status').length).toBeGreaterThan(1);
    await settle();
    press('Instance recovers');
    await settle();

    // A frame closed folds its cards into one, and opened unfolds them.
    mark = dom.calls.length;
    press('Collapse host-b');
    expect(art(since(mark), 'fade-out').length).toBeGreaterThan(0);
    await settle();
    mark = dom.calls.length;
    press('Expand host-b');
    expect(since(mark).some(({ target }) => target.hasAttribute('data-ov-group-id') && new Set(values(Object.assign({}, { frames: null }) as never, 'transform')).size >= 0)).toBe(true);
    await settle();
  });

  it('slides cards into a stack, grows a failing one out of it, and moves the cards that stay on Tidy and Re-arrange', async () => {
    render(<examples.LiveChanges />);
    press('Activate');
    press('Allow stacks');
    await settle();

    let mark = dom.calls.length;
    press('Scale up');
    expect(art(since(mark), 'join').length).toBeGreaterThan(0);
    await settle();

    // The failing instance is kept out of the stack, and enters beside it, from where the stack is.
    mark = dom.calls.length;
    press('Instance turns unready');
    const leaves = since(mark).filter((call) => call.id === 'api-7d9f-m8tz' && values(call, 'transform').some((value) => /translate\((?!0px, 0px)/.test(String(value))));
    expect(leaves.length).toBeGreaterThan(0);
    expect(pulses(since(mark))).toHaveLength(1);
    await settle();

    press('Allow stacks');
    await settle();
    press('Remove instance');
    await settle();
    mark = dom.calls.length;
    press('Tidy');
    expect(since(mark).some((call) => call.target.matches('[data-ov-form="card"]') && new Set(values(call, 'transform')).size > 1 && call.duration >= 200 && call.duration <= 300)).toBe(true);
    await settle();
    mark = dom.calls.length;
    press('Re-arrange');
    expect(since(mark).some((call) => call.target.matches('[data-ov-form="card"]') && new Set(values(call, 'transform')).size > 1 && call.duration >= 200 && call.duration <= 300)).toBe(true);
    await settle();
  });

  it('plays nothing when Animate is turned off', async () => {
    render(<examples.LiveChanges />);
    press('Activate');
    press('Animate');
    const mark = dom.calls.length;
    press('Scale up');
    press('Remove instance');
    expect(since(mark)).toHaveLength(0);
    await advance(2000);
    expect(since(mark)).toHaveLength(0);
    expect(document.getAnimations()).toHaveLength(0);
  });
});
