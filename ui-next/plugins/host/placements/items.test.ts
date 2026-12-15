import { PLACEMENTS, PLACEMENTS_BY_KIND } from '@omniviewdev/runtime/internal/extensions-v1';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ChromeLayoutSnapshot, ChromeLayoutStore } from '../../../page/columnLayout';
import { ExtensionAuthority, type ExtensionSource } from '../extensionAuthority';
import { recordKey } from '../extensionDiagnostics';
import { EXTENSION_DEADLINE_MS } from '../extensionRoleLoader';
import { NO_FACTS, type ChromeFacts, type ChromeFactsStore } from './chromeFacts';
import { createHostItems, type HostBarSpec, type HostPress } from './hostItems';
import { createItemController, ITEM_LANE, ITEM_REPAINT_MS, type BarEntry, type BarStore, type ItemController } from './items';
import type { ItemPlacement } from './itemResult';

// The item controller over a real extension authority and the real role loader, with fake sources, a fake clock, a fake `requestAnimationFrame` and fake layout and fact stores: it is the timing and the counts that are held here, never milliseconds of a real clock.
// Everything that depends on the catalogue is held to every item placement of it.

// The native read is mocked where the runtime's `api` entry takes it from: more than one load is in flight at once here, and Vitest's VM pool hands the mock to only the first of several concurrent dynamic imports of a mocked specifier.
const native = vi.hoisted(() => vi.fn());
vi.mock('../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/servicewrapper', () => ({ ReadExtensionAsset: native }));

const realTimeout = globalThis.setTimeout;
const tick = async (): Promise<void> => new Promise((resolve) => {
  realTimeout(resolve, 0);
});
async function until(done: () => boolean, what: string): Promise<void> {
  for (let i = 0; i < 400; i++) {
    if (done()) {
      return;
    }

    await tick();
  }

  throw new Error(`never: ${what}`);
}

const settle = async () => {
  for (let i = 0; i < 10; i++) {
    await tick();
  }
};

// ── a fake animation frame ────────────────────────────────────────────────────

const frames = new Map<number, FrameRequestCallback>();
let nextFrame = 1;
const frame = () => {
  const due = [...frames.values()];
  frames.clear();
  for (const callback of due) {
    callback(performance.now());
  }
};

// ── what the contributors' code does ──────────────────────────────────────────

type Live = { readonly input: unknown; readonly emit: (value: unknown) => void; readonly signal: AbortSignal };
const live = new Map<string, Live>();
const watched: string[] = [];
const behaviour = new Map<string, () => unknown>();
const modules = new Map<string, readonly string[]>();
const response = (source: string | Promise<string>): PromiseLike<string> & { readonly cancel: () => Promise<void> } => Object.assign(Promise.resolve(source), { cancel: vi.fn(async () => undefined) });
const moduleOf = (plugin: string, ids: readonly string[]) => `System.register([], function (publish) { return { execute: function () {
  publish({ ${ids.map((id) => `${JSON.stringify(id)}: function (input, emit, signal) { return __watch(${JSON.stringify(plugin)}, ${JSON.stringify(id)}, input, emit, signal); }`).join(',')} });
} }; });`;

type Wanted = { readonly id: string; readonly placement: ItemPlacement; readonly hint?: number; readonly requests?: readonly string[]; readonly info?: true };
/** A route-less contributor with the items it offers, each at the point of its placement. */
function contributor(id: string, items: readonly Wanted[], generation = 'one'): ExtensionSource {
  modules.set(id, items.map((item) => item.id));
  const offers = items.map(({ id: offer, placement, hint, requests = [], info }) => ({
    id: offer, label: offer, kind: 'item', protocol: PLACEMENTS[placement].hostPoint.protocol, requests,
    ...(hint === undefined ? {} : { order: hint }), ...(info === undefined ? {} : { action: { kind: 'info' } }),
  }));
  const bindings = items.map(({ id: offer, placement }) => ({ offer, target: `host/${PLACEMENTS[placement].hostPoint.id}` }));
  return { id, generation, ordinaryReady: false, manifest: JSON.stringify({ schemaVersion: 1, id, points: [], offers, bindings }) };
}

const one = (id: string, placement: ItemPlacement, extra: Partial<Wanted> = {}) => contributor(id, [{ id: 'item', placement, ...extra }]);
const keyOf = (plugin: string, offer = 'item') => `${plugin}/${offer}`;
/** An item of the host's own at a bar, that says `text`. */
const hostSpec = (placement: ItemPlacement, id: `host/${string}`, text: string, extra: { readonly order?: number; readonly press?: HostPress } = {}): HostBarSpec =>
  placement === 'status-bar' ? { id, point: placement, label: id, face: { text }, ...extra } : { id, point: placement, label: id, face: { icon: 'bell', tip: text }, ...extra };

/** A value an item of the placement may emit, that says `text`. */
const valueOf = (placement: ItemPlacement, text: string): Record<string, unknown> => (placement === 'status-bar' ? { text } : { icon: 'bell', tip: text });
const textOf = (entry: BarEntry | undefined): string | undefined => {
  const face = entry?.face;
  return face === undefined ? undefined : 'text' in face ? face.text : face.tip;
};

// ── stores the controller reads ───────────────────────────────────────────────

function fakeLayouts() {
  let state: ChromeLayoutSnapshot = { statusBar: [], topBar: [], writable: true };
  let waiting = false;
  const listeners = new Set<() => void>();
  const told = () => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const store: ChromeLayoutStore = {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    snapshot: () => state,
    waiting: () => waiting,
    unreadable: () => false,
    writer: () => () => undefined,
  };
  return {
    store, subscribers: () => listeners.size,
    set: (next: Partial<Pick<ChromeLayoutSnapshot, 'statusBar' | 'topBar'>> & { readonly waiting?: boolean }) => {
      const { waiting: wait, ...arranged } = next;
      state = { ...state, ...arranged };
      waiting = wait ?? waiting;
      told();
    },
  };
}

function fakeFacts(initial: ChromeFacts = NO_FACTS) {
  let facts = initial;
  const listeners = new Set<() => void>();
  const store: ChromeFactsStore = {
    getSnapshot: () => facts,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  return {
    store, subscribers: () => listeners.size,
    set: (next: ChromeFacts) => {
      facts = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

type World = Awaited<ReturnType<typeof start>>;
async function start(sources: readonly ExtensionSource[], options: { readonly facts?: ChromeFacts; readonly waiting?: boolean; readonly open?: boolean; readonly awaitSwitches?: boolean } = {}) {
  const authority = new ExtensionAuthority({ awaitSwitches: options.awaitSwitches === true });
  const layouts = fakeLayouts();
  const facts = fakeFacts(options.facts);
  const hostItems = createHostItems();
  if (options.waiting === true) {
    layouts.set({ waiting: true });
  }

  await authority.replaceSources(sources);
  const begin = vi.spyOn(authority, 'beginDemand');
  const controller = createItemController({ authority, facts: facts.store, layouts: layouts.store, hostItems });
  const world = { authority, layouts, facts, hostItems, controller, begin, bars: (placement: ItemPlacement) => controller.bar(placement), open: async () => {
    frame();
    frame();
    await vi.advanceTimersByTimeAsync(0);
  } };
  if (options.open !== false) {
    await world.open();
  }

  return world;
}

/** The entries of one bar, in the order it draws them. */
const entriesOf = (bar: BarStore): readonly BarEntry[] => bar.ids().map((id) => bar.entry(id)!);
const idsOf = (bar: BarStore): readonly string[] => [...bar.ids()];
const watching = async (...keys: readonly string[]) => {
  await until(() => keys.every((key) => live.has(key)), `a watch of ${keys.join(', ')}`);
};

const controllers: ItemController[] = [];
const hidden = () => vi.spyOn(document, 'hidden', 'get');
let console_: ReturnType<typeof vi.spyOn>;
let muted = false;
/** A test that is about a failure says its message: the console is held back for it, and its calls are asserted with the exact words. Any other test must not write to it. */
const mute = () => {
  muted = true;
  console_.mockImplementation(() => undefined);
};

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date', 'performance'] });
  frames.clear();
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    const id = nextFrame++;
    frames.set(id, callback);
    return id;
  });
  vi.stubGlobal('cancelAnimationFrame', (id: number) => {
    frames.delete(id);
  });
  vi.stubGlobal('__watch', (plugin: string, id: string, input: unknown, emit: (value: unknown) => void, signal: AbortSignal) => {
    const key = keyOf(plugin, id);
    live.set(key, { input, emit, signal });
    watched.push(key);
    return behaviour.get(key)?.();
  });
  native.mockReset().mockImplementation((plugin: string) => response(moduleOf(plugin, modules.get(plugin) ?? [])));
  muted = false;
  console_ = vi.spyOn(console, 'error');
});

afterEach(() => {
  if (!muted) {
    expect(console_).not.toHaveBeenCalled();
  }

  for (const controller of controllers.splice(0)) {
    controller.dispose();
  }

  live.clear();
  watched.length = 0;
  behaviour.clear();
  modules.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

/** A world whose controller is disposed with the test. */
async function made(...args: Parameters<typeof start>): Promise<World> {
  const world = await start(...args);
  controllers.push(world.controller);
  return world;
}

describe('before the first paint', () => {
  it('places a lease at every item placement at once, and begins no demand, reads no module and calls no watch before the gate opens', async () => {
    const sources = PLACEMENTS_BY_KIND.item.map((placement) => one(`peer-${placement}`, placement));
    const { authority, begin, facts, layouts } = await made(sources, { open: false });
    for (const placement of PLACEMENTS_BY_KIND.item) {
      expect(authority.slots().find((slot) => slot.point === `host/${PLACEMENTS[placement].hostPoint.id}`), placement).toMatchObject({ placed: true, owner: 'host' });
    }

    frame();
    await settle();
    expect(frames.size).toBe(1); // The second frame: the first paint is not behind it yet.
    // What the window is told before its first paint (the tab, the layout, the inventory of plugins) begins nothing either.
    facts.set({ plugin: 'acme' });
    layouts.set({ topBar: [{ id: 'peer-top-bar/item' }] });
    await authority.replaceSources([...sources, one('late', 'status-bar')]);
    await settle();
    expect(begin).not.toHaveBeenCalled();
    frame();
    await settle();
    expect(begin).not.toHaveBeenCalled();
    expect(native).not.toHaveBeenCalled();
    expect(watched).toEqual([]);
    // Two frames, and then the next task where the engine has no idle callback.
    await vi.advanceTimersByTimeAsync(0);
    expect(begin).toHaveBeenCalledTimes(PLACEMENTS_BY_KIND.item.length + 1);
    await watching(...PLACEMENTS_BY_KIND.item.map((placement) => keyOf(`peer-${placement}`)), keyOf('late'));
  });

  it('waits for an idle moment, with a timeout, where the engine has an idle callback, and calls no timer instead', async () => {
    const requested: Array<{ readonly callback: () => void; readonly options: unknown }> = [];
    vi.stubGlobal('requestIdleCallback', (callback: () => void, options: unknown) => {
      requested.push({ callback, options });
      return requested.length;
    });
    vi.stubGlobal('cancelIdleCallback', vi.fn());
    const { begin } = await made([one('peer', 'status-bar')], { open: false });
    frame();
    frame();
    await vi.advanceTimersByTimeAsync(0);
    expect(requested.map(({ options }) => options)).toEqual([{ timeout: 1000 }]);
    expect(vi.getTimerCount()).toBe(0);
    expect(begin).not.toHaveBeenCalled();
    requested[0].callback();
    expect(begin).toHaveBeenCalledTimes(1);
  });

  it('begins no demand while the layout document is read, and none for an item the person hid, even for the moment the document takes to arrive', async () => {
    const { begin, layouts, open } = await made([one('a-shown', 'status-bar'), one('b-hidden', 'status-bar')], { waiting: true, open: false });
    await open();
    await settle();
    expect(begin).not.toHaveBeenCalled();
    layouts.set({ statusBar: [{ id: 'b-hidden/item', hidden: true }], waiting: false });
    await watching(keyOf('a-shown'));
    expect(begin.mock.calls.map(([, binding]) => binding.offer)).toEqual(['a-shown/item']);
    await settle();
    expect(live.has(keyOf('b-hidden'))).toBe(false);
    expect(native.mock.calls.map(([plugin]) => plugin)).toEqual(['a-shown']);
  });

  it('is told of what it must read again by the layout only when something changed, and begins again nothing it has begun', async () => {
    const { begin, layouts } = await made([one('peer', 'status-bar')]);
    await watching(keyOf('peer'));
    layouts.set({});
    await settle();
    expect(begin).toHaveBeenCalledTimes(1);
  });
});

describe('what loads, and how many at once', () => {
  it('reads one module for all the items of a contributor, and begins them all', async () => {
    const { begin } = await made([contributor('peer', [{ id: 'one', placement: 'status-bar' }, { id: 'two', placement: 'status-bar' }, { id: 'three', placement: 'top-bar' }])]);
    await watching(keyOf('peer', 'one'), keyOf('peer', 'two'), keyOf('peer', 'three'));
    expect(begin).toHaveBeenCalledTimes(3);
    expect(native.mock.calls).toEqual([['peer', 'one', 'features']]);
  });

  it(`runs at most ${String(ITEM_LANE)} loads and first calls at a time, and the next as one ends`, async () => {
    const reads: Array<(source: string) => void> = [];
    native.mockImplementation(() => response(new Promise<string>((resolve) => {
      reads.push((source) => {
        resolve(source);
      });
    })));
    const ids = Array.from({ length: ITEM_LANE + 2 }, (_, i) => `p${String(i)}`);
    await made(ids.map((id) => one(id, 'status-bar')));
    await until(() => native.mock.calls.length === ITEM_LANE, `${String(ITEM_LANE)} reads`);
    await settle();
    expect(native).toHaveBeenCalledTimes(ITEM_LANE);
    expect(watched).toEqual([]);
    reads[0](moduleOf('p0', ['item']));
    await until(() => native.mock.calls.length === ITEM_LANE + 1, 'the next read');
    expect(watched).toEqual([keyOf('p0')]);
    reads[1](moduleOf('p1', ['item']));
    await until(() => native.mock.calls.length === ITEM_LANE + 2, 'the last read');
    await settle();
    expect(native).toHaveBeenCalledTimes(ITEM_LANE + 2);
  });
});

describe.each(PLACEMENTS_BY_KIND.item)('the item of %s', (placement) => {
  const bar = (world: World) => world.bars(placement);

  it('shows nothing until its first value, and its first value in the next frame', async () => {
    const world = await made([one('peer', placement)]);
    await watching(keyOf('peer'));
    expect(idsOf(bar(world))).toEqual([]);
    live.get(keyOf('peer'))!.emit(valueOf(placement, 'first'));
    expect(idsOf(bar(world))).toEqual([]);
    const told = vi.fn();
    bar(world).subscribe(told);
    frame();
    expect(told).toHaveBeenCalledTimes(1);
    expect(entriesOf(bar(world))).toMatchObject([{ id: 'peer/item', label: 'item', failed: false, press: 'none' }]);
    expect(textOf(bar(world).entry('peer/item'))).toBe('first');
    expect(Object.isFrozen(bar(world).entry('peer/item'))).toBe(true);
    expect(frames.size + vi.getTimerCount()).toBe(0);
  });

  it(`paints at most ${String(1000 / ITEM_REPAINT_MS)} times a second and keeps the last value, and its neighbour is not painted at all`, async () => {
    const world = await made([one('busy', placement), one('quiet', placement)]);
    await watching(keyOf('busy'), keyOf('quiet'));
    live.get(keyOf('quiet'))!.emit(valueOf(placement, 'still'));
    live.get(keyOf('busy'))!.emit(valueOf(placement, '0'));
    frame();
    const quiet = bar(world).entry('quiet/item');
    const told = vi.fn();
    bar(world).subscribe(told);
    const painted = new Set<BarEntry | undefined>();
    // 100 emits in a second, at 10 ms; a frame at each of them.
    for (let i = 1; i < 100; i++) {
      await vi.advanceTimersByTimeAsync(10);
      live.get(keyOf('busy'))!.emit(valueOf(placement, String(i)));
      frame();
      painted.add(bar(world).entry('busy/item'));
    }

    // The first value was painted in the frame before the loop: it and three more in the second, at 0, 250, 500 and 750 ms.
    expect(painted.size).toBe(1000 / ITEM_REPAINT_MS);
    expect(told).toHaveBeenCalledTimes(1000 / ITEM_REPAINT_MS - 1);
    expect(bar(world).entry('quiet/item')).toBe(quiet);
    // What waits is the last value that was said, and it is painted when its time comes.
    await vi.advanceTimersByTimeAsync(ITEM_REPAINT_MS);
    frame();
    expect(textOf(bar(world).entry('busy/item'))).toBe('99');
    expect(told).toHaveBeenCalledTimes(1000 / ITEM_REPAINT_MS);
  });

  it('paints nothing for a value that says what is shown already, whatever object it is said in', async () => {
    const world = await made([one('peer', placement)]);
    await watching(keyOf('peer'));
    const { emit } = live.get(keyOf('peer'))!;
    emit(valueOf(placement, 'same'));
    frame();
    const entry = bar(world).entry('peer/item');
    const told = vi.fn();
    bar(world).subscribe(told);
    for (let i = 0; i < 3; i++) {
      await vi.advanceTimersByTimeAsync(ITEM_REPAINT_MS);
      emit(valueOf(placement, 'same'));
      frame();
    }

    expect(told).not.toHaveBeenCalled();
    expect(bar(world).entry('peer/item')).toBe(entry);
    expect(frames.size + vi.getTimerCount()).toBe(0);
  });

  it('is hidden by `undefined` and shown again by a value', async () => {
    const world = await made([one('peer', placement)]);
    await watching(keyOf('peer'));
    const { emit } = live.get(keyOf('peer'))!;
    emit(valueOf(placement, 'there'));
    frame();
    emit(undefined);
    frame(); // Going is not a repaint: it waits for no interval.
    expect(idsOf(bar(world))).toEqual([]);
    emit(valueOf(placement, 'back'));
    frame();
    expect(textOf(bar(world).entry('peer/item'))).toBe('back');
  });

  it('draws its failure look for a value the bar cannot draw, says it once in the record of the offer, never keeps what was refused, and is well again with the next valid value', async () => {
    mute();
    const world = await made([one('peer', placement)]);
    await watching(keyOf('peer'));
    const { emit } = live.get(keyOf('peer'))!;
    emit(valueOf(placement, 'fine'));
    frame();
    const binding = world.authority.point(`host/${PLACEMENTS[placement].hostPoint.id}`)[0];
    const failure = () => world.authority.diagnostics.getSnapshot().records.get(recordKey(binding))?.failure;
    for (let i = 0; i < 50; i++) {
      emit({ ...valueOf(placement, 'wrong'), tone: 'danger' });
    }

    frame();
    expect(bar(world).entry('peer/item')).toMatchObject({ failed: true, face: undefined });
    expect(failure()).toMatchObject({ stage: 'evaluate', message: 'It emitted a value the bar cannot draw: tone.' });
    expect(console_).toHaveBeenCalledTimes(1);
    expect(console_).toHaveBeenCalledWith(`[extensions] peer/item at host/${PLACEMENTS[placement].hostPoint.id}`, 'It emitted a value the bar cannot draw: tone.');
    emit({ ...valueOf(placement, 'wrong'), extra: 1 });
    frame();
    expect(failure()?.message).toBe('It emitted a value the bar cannot draw: extra.');
    emit(valueOf(placement, 'well'));
    await vi.advanceTimersByTimeAsync(ITEM_REPAINT_MS);
    frame();
    expect(bar(world).entry('peer/item')).toMatchObject({ failed: false });
    expect(textOf(bar(world).entry('peer/item'))).toBe('well');
    expect(failure()).toBeUndefined();
    expect(live.get(keyOf('peer'))!.signal.aborted).toBe(false); // The watch runs on through a failure of what it said.
  });

  it.each(['throws', 'rejects'] as const)('draws its failure look for a watch that %s, once, with what it threw on the console', async (how) => {
    mute();
    const wrong = new Error('no data');
    behaviour.set(keyOf('peer'), how === 'throws' ? () => {
      throw wrong;
    } : async () => {
      throw wrong;
    });
    const world = await made([one('peer', placement)]);
    await until(() => entriesOf(bar(world)).length > 0 || frames.size > 0, 'a failure to paint');
    frame();
    expect(bar(world).entry('peer/item')).toMatchObject({ failed: true });
    expect(console_).toHaveBeenCalledTimes(1);
    expect(console_).toHaveBeenCalledWith(`[extensions] peer/item at host/${PLACEMENTS[placement].hostPoint.id}`, wrong);
  });

  it(`draws its failure look when its first value does not come in ${String(EXTENSION_DEADLINE_MS / 1000)} s, keeps the watch running, and is well when a valid value comes`, async () => {
    mute();
    const world = await made([one('peer', placement)]);
    await watching(keyOf('peer'));
    await vi.advanceTimersByTimeAsync(EXTENSION_DEADLINE_MS - 1);
    expect(frames.size).toBe(0);
    await vi.advanceTimersByTimeAsync(1);
    frame();
    expect(bar(world).entry('peer/item')).toMatchObject({ failed: true });
    expect(console_).toHaveBeenCalledWith(`[extensions] peer/item at host/${PLACEMENTS[placement].hostPoint.id}`, 'It did not answer within 5 s.');
    expect(live.get(keyOf('peer'))!.signal.aborted).toBe(false);
    live.get(keyOf('peer'))!.emit(valueOf(placement, 'late'));
    frame();
    expect(bar(world).entry('peer/item')).toMatchObject({ failed: false });
    expect(textOf(bar(world).entry('peer/item'))).toBe('late');
    expect(frames.size + vi.getTimerCount()).toBe(0);
  });

  it('has a face that belongs to its input: it is gone when the input changes, and its watch is run again with the new one', async () => {
    const world = await made([one('peer', placement, { requests: ['connection'] })], { facts: { connection: 'alpha' } });
    await watching(keyOf('peer'));
    const first = live.get(keyOf('peer'))!;
    expect(first.input).toEqual({ connection: 'alpha' });
    first.emit(valueOf(placement, 'of alpha'));
    frame();
    expect(textOf(bar(world).entry('peer/item'))).toBe('of alpha');
    live.clear();
    world.facts.set({ connection: 'beta' });
    expect(first.signal.aborted).toBe(true);
    await watching(keyOf('peer'));
    frame();
    expect(idsOf(bar(world))).toEqual([]); // Not for a moment the value of another connection.
    const second = live.get(keyOf('peer'))!;
    expect(second.input).toEqual({ connection: 'beta' });
    first.emit(valueOf(placement, 'late for alpha'));
    second.emit(valueOf(placement, 'of beta'));
    frame();
    expect(textOf(bar(world).entry('peer/item'))).toBe('of beta');
    // A fact it did not ask for changes nothing of it.
    world.facts.set({ connection: 'beta', resourceKey: 'k' });
    await settle();
    expect(watched).toEqual([keyOf('peer'), keyOf('peer')]);
    expect(second.signal.aborted).toBe(false);
  });
});

describe('what the authority admits', () => {
  it('begins nothing before the switches are told, none of an offer a person turned off, and takes it away when it is turned off, and back when it is turned on', async () => {
    const world = await made([one('a-first', 'status-bar'), one('b-second', 'status-bar')], { awaitSwitches: true });
    await settle();
    expect(world.begin).not.toHaveBeenCalled();
    world.authority.setSwitches({ enabled: true, disabled: new Set(['b-second/item']) });
    await watching(keyOf('a-first'));
    await settle();
    expect(live.has(keyOf('b-second'))).toBe(false);
    live.get(keyOf('a-first'))!.emit({ text: 'first' });
    frame();
    world.authority.setSwitches({ enabled: true, disabled: new Set(['a-first/item']) });
    await watching(keyOf('b-second'));
    expect(live.get(keyOf('a-first'))!.signal.aborted).toBe(true);
    expect(idsOf(world.bars('status-bar'))).toEqual([]);
    live.get(keyOf('b-second'))!.emit({ text: 'second' });
    frame();
    expect(idsOf(world.bars('status-bar'))).toEqual(['b-second/item']);
    world.authority.setSwitches({ enabled: true, disabled: new Set() });
    live.clear();
    await watching(keyOf('a-first'));
    live.get(keyOf('a-first'))!.emit({ text: 'first again' });
    frame();
    expect(idsOf(world.bars('status-bar'))).toEqual(['a-first/item', 'b-second/item']);
  });

  it('runs the watch of a plugin that reloaded, and shows nothing of the one that was replaced', async () => {
    const world = await made([one('peer', 'status-bar')]);
    await watching(keyOf('peer'));
    const before = live.get(keyOf('peer'))!;
    before.emit({ text: 'before' });
    frame();
    expect(idsOf(world.bars('status-bar'))).toEqual(['peer/item']);
    live.clear();
    await world.authority.replaceSources([{ ...one('peer', 'status-bar'), generation: 'two' }]);
    await watching(keyOf('peer'));
    expect(before.signal.aborted).toBe(true);
    expect(idsOf(world.bars('status-bar'))).toEqual([]);
    live.get(keyOf('peer'))!.emit({ text: 'after' });
    frame();
    expect(textOf(world.bars('status-bar').entry('peer/item'))).toBe('after');
    expect(native.mock.calls.map(([, generation]) => generation)).toEqual(['one', 'two']);
  });
});

describe('a window that is not shown', () => {
  it('runs no watch and holds no timer, frame or idle callback while it is hidden, keeps what the bars showed, and runs again when it is shown', async () => {
    const shown = hidden();
    const world = await made([one('first', 'status-bar', { requests: ['connection'] }), one('second', 'top-bar')], { facts: { connection: 'alpha' } });
    await watching(keyOf('first'), keyOf('second'));
    live.get(keyOf('first'))!.emit({ text: 'kept' });
    // `second` has not said anything yet: its deadline is the one timer.
    frame();
    expect(vi.getTimerCount()).toBe(1);
    const before = live.get(keyOf('first'))!;
    shown.mockReturnValue(true);
    document.dispatchEvent(new Event('visibilitychange'));
    expect(before.signal.aborted).toBe(true);
    expect(live.get(keyOf('second'))!.signal.aborted).toBe(true);
    expect(vi.getTimerCount()).toBe(0);
    expect(frames.size).toBe(0);
    expect(world.authority.slots().some((slot) => slot.placed)).toBe(false);
    expect(textOf(world.bars('status-bar').entry('first/item'))).toBe('kept');
    // Nothing runs while it is hidden, whatever changes: the tab, or the layout.
    live.clear();
    world.facts.set({ connection: 'beta' });
    world.layouts.set({ statusBar: [{ id: 'first/item', hidden: true }] });
    await vi.advanceTimersByTimeAsync(10 * EXTENSION_DEADLINE_MS);
    frame();
    await settle();
    expect(live.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(frames.size).toBe(0);
    world.layouts.set({ statusBar: [] });
    shown.mockReturnValue(false);
    document.dispatchEvent(new Event('visibilitychange'));
    await watching(keyOf('first'), keyOf('second'));
    // The restarted watch is run with the tab as it is now, and what was shown stays until it says something.
    expect(live.get(keyOf('first'))!.input).toEqual({ connection: 'beta' });
    expect(world.bars('status-bar').entry('first/item')).toBeDefined();
    live.get(keyOf('first'))!.emit({ text: 'again' });
    frame();
    expect(textOf(world.bars('status-bar').entry('first/item'))).toBe('again');
  });

  it('does not wait for a first paint that has not happened if it is hidden before it, and waits for it again when it is shown', async () => {
    const shown = hidden();
    const { begin } = await made([one('peer', 'status-bar')], { open: false });
    frame();
    shown.mockReturnValue(true);
    document.dispatchEvent(new Event('visibilitychange'));
    expect(frames.size).toBe(0);
    frame();
    await vi.advanceTimersByTimeAsync(0);
    expect(begin).not.toHaveBeenCalled();
    shown.mockReturnValue(false);
    document.dispatchEvent(new Event('visibilitychange'));
    frame();
    await settle();
    expect(begin).not.toHaveBeenCalled();
    frame();
    await vi.advanceTimersByTimeAsync(0);
    expect(begin).toHaveBeenCalledTimes(1);
  });
});

describe('what the controller waits for', () => {
  it('holds one timer or one frame at a time for any number of items, and none when nothing is pending', async () => {
    const ids = Array.from({ length: 6 }, (_, i) => `p${String(i)}`);
    const world = await made(ids.map((id) => one(id, 'status-bar')));
    await watching(...ids.map((id) => keyOf(id)));
    // Six items wait for a first value, and the loader's own timers are gone with the loads.
    expect(vi.getTimerCount() + frames.size).toBe(1);
    for (const id of ids) {
      live.get(keyOf(id))!.emit({ text: id });
      expect(vi.getTimerCount() + frames.size).toBe(1);
    }

    frame();
    expect(vi.getTimerCount() + frames.size).toBe(0);
    for (const id of ids) {
      live.get(keyOf(id))!.emit({ text: `${id}!` });
    }

    expect(vi.getTimerCount() + frames.size).toBe(1); // One timer for the six repaints that wait.
    await vi.advanceTimersByTimeAsync(ITEM_REPAINT_MS);
    frame();
    expect(vi.getTimerCount() + frames.size).toBe(0);
    expect(world.bars('status-bar').ids()).toHaveLength(6);
  });

  it('adds no subscription of its own for an item, takes none of the catalogue, and lets go of all it took', async () => {
    const world = await made(Array.from({ length: 4 }, (_, i) => one(`p${String(i)}`, 'status-bar')));
    const subscribeCatalogue = vi.spyOn(world.authority, 'subscribeCatalogue');
    const catalogue = vi.spyOn(world.authority, 'catalogue');
    const points = vi.spyOn(world.authority, 'subscribePoint');
    await watching(...Array.from({ length: 4 }, (_, i) => keyOf(`p${String(i)}`)));
    expect([world.layouts.subscribers(), world.facts.subscribers()]).toEqual([1, 1]);
    // Arranging a bar is a change of order and hiding at the point, and the catalogue is not told of any of it.
    world.layouts.set({ statusBar: [{ id: 'p3/item' }, { id: 'p1/item', hidden: true }, { id: 'gone/item', hidden: true }] });
    await settle();
    world.layouts.set({ statusBar: [] });
    await settle();
    expect(subscribeCatalogue).not.toHaveBeenCalled();
    expect(catalogue).not.toHaveBeenCalled();
    expect(points).not.toHaveBeenCalled(); // Its points are subscribed once, at the start.
    expect(world.authority.catalogue().points.find((point) => point.point === 'host/status-bar')!.entries.map((entry) => entry.state)).toEqual(['active', 'active', 'active', 'active']);
    world.controller.dispose();
    expect([world.layouts.subscribers(), world.facts.subscribers()]).toEqual([0, 0]);
    expect(world.authority.slots().some((slot) => slot.placed)).toBe(false);
    expect(vi.getTimerCount() + frames.size).toBe(0);
    expect(live.get(keyOf('p0'))!.signal.aborted).toBe(true);
  });
});

describe.each(PLACEMENTS_BY_KIND.item)('the order, caps and hiding of the items of %s', (placement) => {
  const { surface, contributor: perContributor } = PLACEMENTS[placement].caps;
  const ids = Array.from({ length: surface + 1 }, (_, i) => `p${String(i).padStart(2, '0')}`);
  const sources = () => ids.map((id) => one(id, placement));

  it('runs and shows at most as many as the surface takes, and a hidden one frees its slot for the next', async () => {
    const world = await made(sources());
    const everyone = ids.slice(0, surface).map((id) => keyOf(id));
    await watching(...everyone);
    await settle();
    expect(watched).toHaveLength(surface);
    expect(live.has(keyOf(ids[surface]))).toBe(false); // Past the cap: no demand, no module of its own.
    for (const key of everyone) {
      live.get(key)!.emit(valueOf(placement, key));
    }

    frame();
    expect(idsOf(world.bars(placement))).toEqual(ids.slice(0, surface).map((id) => `${id}/item`));
    const key = placement === 'status-bar' ? 'statusBar' : 'topBar';
    world.layouts.set({ [key]: [{ id: 'p00/item', hidden: true }] });
    await watching(keyOf(ids[surface]));
    expect(live.get(keyOf('p00'))!.signal.aborted).toBe(true);
    live.get(keyOf(ids[surface]))!.emit(valueOf(placement, 'next'));
    frame();
    expect(idsOf(world.bars(placement))).toEqual(ids.slice(1).map((id) => `${id}/item`));
  });

  it('shows what the person ordered first, in the order they gave, and the rest in the host\'s order by hint and then by id', async () => {
    const hints = [['x-late', 90], ['y-early', 10], ['z-plain', undefined]] as const;
    const world = await made(hints.map(([id, hint]) => one(id, placement, hint === undefined ? {} : { hint })));
    await watching(...hints.map(([id]) => keyOf(id)));
    for (const [id] of hints) {
      live.get(keyOf(id))!.emit(valueOf(placement, id));
    }

    frame();
    expect(idsOf(world.bars(placement))).toEqual(['y-early/item', 'z-plain/item', 'x-late/item']);
    const key = placement === 'status-bar' ? 'statusBar' : 'topBar';
    world.layouts.set({ [key]: [{ id: 'x-late/item' }, { id: 'not-offered/item' }, { id: 'z-plain/item' }] });
    await settle();
    expect(idsOf(world.bars(placement))).toEqual(['x-late/item', 'z-plain/item', 'y-early/item']);
    expect(perContributor).toBeGreaterThan(0);
  });

  it('is in the order the authority lists them for the same lease, whatever stands between them', async () => {
    const hints = Array.from({ length: Math.min(surface, 4) }, (_, i) => [`q${String(i)}`, (i * 37) % 100] as const);
    const world = await made(hints.map(([id, hint]) => one(id, placement, { hint })));
    await watching(...hints.map(([id]) => keyOf(id)));
    for (const [id] of hints) {
      live.get(keyOf(id))!.emit(valueOf(placement, id));
    }

    world.hostItems.set(hostSpec(placement, 'host/between', 'h', { order: 50 }));
    const key = placement === 'status-bar' ? 'statusBar' : 'topBar';
    world.layouts.set({ [key]: [{ id: `${hints[1][0]}/item` }] });
    frame();
    const listed = world.authority.slots().find((slot) => slot.point === `host/${PLACEMENTS[placement].hostPoint.id}`)!.filledBy.map(({ offer }) => offer);
    expect(idsOf(world.bars(placement)).filter((id) => !id.startsWith('host/'))).toEqual(listed);
    expect(idsOf(world.bars(placement))).toContain('host/between');
  });
});

describe('the host\'s own items', () => {
  it.each(PLACEMENTS_BY_KIND.item)('stand beside the offers of plugins at %s, with no module read for them, in the one order, hidden as any is, and a press on one acts', async (placement) => {
    const world = await made([one('peer', placement, { hint: 50 })]);
    await watching(keyOf('peer'));
    const run = vi.fn();
    const first = hostSpec(placement, 'host/first', 'host', { order: 0, press: { kind: 'press', run } });
    const second = hostSpec(placement, 'host/second', 'host', { press: { kind: 'popover', content: 'inside' } });
    const told = vi.fn();
    world.bars(placement).subscribe(told);
    world.hostItems.set(first);
    world.hostItems.set(second);
    expect(told).toHaveBeenCalledTimes(2); // A host item is as soon as it is said: no frame, no interval.
    live.get(keyOf('peer'))!.emit(valueOf(placement, 'peer'));
    frame();
    expect(idsOf(world.bars(placement))).toEqual(['host/first', 'host/second', 'peer/item']);
    expect(entriesOf(world.bars(placement))).toMatchObject([{ press: 'press' }, { press: 'popover', content: 'inside' }, { press: 'none' }]);
    world.controller.activate(placement, 'host/first');
    world.controller.activate(placement, 'host/second');
    world.controller.activate(placement, 'peer/item');
    expect(run).toHaveBeenCalledTimes(1);
    const key = placement === 'status-bar' ? 'statusBar' : 'topBar';
    world.layouts.set({ [key]: [{ id: 'peer/item' }, { id: 'host/first', hidden: true }] });
    expect(idsOf(world.bars(placement))).toEqual(['peer/item', 'host/second']);
    world.hostItems.remove('host/second');
    expect(idsOf(world.bars(placement))).toEqual(['peer/item']);
    expect(native).toHaveBeenCalledTimes(1); // The plugin's.
  });

  it('keep the entry of an item while it says the same, so that a change to one replaces that one alone', async () => {
    const world = await made([]);
    const bar = world.bars('status-bar');
    world.hostItems.set({ id: 'host/a', point: 'status-bar', label: 'A', face: { text: '1' } });
    world.hostItems.set({ id: 'host/b', point: 'status-bar', label: 'B', face: { text: '1' } });
    const [a, b] = [bar.entry('host/a'), bar.entry('host/b')];
    const ids = bar.ids();
    world.hostItems.set({ id: 'host/b', point: 'status-bar', label: 'B', face: { text: '2' } });
    expect(bar.entry('host/a')).toBe(a);
    expect(bar.entry('host/b')).not.toBe(b);
    expect(bar.ids()).toBe(ids);
  });
});
