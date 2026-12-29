import {
  HOST_GENERATION,
  OFFER_ORDER,
  PLACEMENTS,
  PLACEMENTS_BY_KIND,
} from '@omniviewdev/runtime/internal/extensions-v2';
import type { CommandContextV1 } from '@omniviewdev/runtime/ui/extensions/v2';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { createElement, useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ChromeLayoutSnapshot, ChromeLayoutStore } from '../../../page/columnLayout';
import { makeNotices } from '../../../shell/core/notices/testing';
import { ExtensionAuthority, type ExtensionSource } from '../extensions/extensionAuthority';
import { recordKey } from '../extensions/extensionDiagnostics';
import { commandActs } from '../extensions/extensionMenu';
import type { ExtensionMenuNavigation } from '../extensions/extensionMenuNavigation';
import { EXTENSION_DEADLINE_MS } from '../extensions/extensionRoleLoader';
import { NO_FACTS, type ChromeFacts, type ChromeFactsStore } from './chromeFacts';
import { createHostItems, type HostBarSpec, type HostPress } from '../../../shell/chrome/hostItems';
import {
  createItemController,
  ITEM_LANE,
  ITEM_REPAINT_MS,
  type BarEntry,
  type BarStore,
  type ChromeNavigation,
  type ItemController,
} from './items';
import type { ItemPlacement } from '../../../shell/chrome/itemFace';
// The host reads these with `import()`: the run of a command at the first press, the `api` entry at the first role it loads. Read with the file, neither is waited for in a test: a first read lasts as long as the machine makes it, and after `settle` a test says that nothing ran.
import '@omniviewdev/runtime/api';
import '../extensions/extensionCommandRun';

// The item controller over a real extension authority and the real role loader, with fake sources, a fake clock, a fake `requestAnimationFrame` and fake layout and fact stores: it is the timing and the counts that are held here, never milliseconds of a real clock.
// Everything that depends on the catalogue is held to every item placement of it.

// The native read is mocked where the runtime's `api` entry takes it from: more than one load is in flight at once here, and Vitest's VM pool hands the mock to only the first of several concurrent dynamic imports of a mocked specifier.
const native = vi.hoisted(() => vi.fn());
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/servicewrapper',
  () => ({ ReadExtensionAsset: native }),
);
// The native question a command that declares one is asked first: only its transport is stubbed, and no renderer can answer it.
const confirmation = vi.hoisted(() => vi.fn());
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  confirmExtensionCommand: confirmation,
}));

const realTimeout = globalThis.setTimeout;
const tick = async (): Promise<void> =>
  new Promise((resolve) => {
    realTimeout(resolve, 0);
  });
/** The running test's own signal, which Vitest aborts when its time is up. */
let testSignal: AbortSignal;

/** Turns the event loop until `done`, as `chrome.test.tsx` does: no count of turns decides. What never comes is ended by the test's own timeout, whose signal ends this loop too. */
async function until(done: () => boolean, what: string): Promise<void> {
  const signal = testSignal;
  while (!done()) {
    if (signal.aborted) {
      // Vitest has already failed the test with its timeout, which names nothing, and drops what is thrown now: what was waited for is written out.
      process.stderr.write(`never: ${what}\n`);
      throw new Error(`never: ${what}`);
    }

    await tick();
  }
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

type Live = {
  readonly input: unknown;
  readonly emit: (value: unknown) => void;
  readonly signal: AbortSignal;
};
const live = new Map<string, Live>();
const watched: string[] = [];
const behaviour = new Map<string, () => unknown>();
/** What a contributor's module exports: the watch of each item under its id, and the command of an item that carries one under the id and the word Command. */
type Exports = { readonly ids: readonly string[]; readonly commands: readonly string[] };
const modules = new Map<string, Exports>();
const response = (
  source: string | Promise<string>,
): PromiseLike<string> & { readonly cancel: () => Promise<void> } =>
  Object.assign(Promise.resolve(source), { cancel: vi.fn(async () => undefined) });
const moduleOf = (
  plugin: string,
  { ids, commands }: Exports,
) => `System.register([], function (publish) { return { execute: function () {
  publish({ ${[
    ...ids.map(
      (id) =>
        `${JSON.stringify(id)}: function (input, emit, signal) { return __watch(${JSON.stringify(plugin)}, ${JSON.stringify(id)}, input, emit, signal); }`,
    ),
    ...commands.map(
      (id) =>
        `${JSON.stringify(`${id}Command`)}: function (input, context) { return __command(${JSON.stringify(plugin)}, ${JSON.stringify(id)}, input, context); }`,
    ),
  ].join(',')} });
} }; });`;
/** What the command of each item did: the facts it was given and the context of its run, in the order the runs began, and what it answers. */
const ran: Array<{
  readonly key: string;
  readonly input: unknown;
  readonly context: CommandContextV1;
}> = [];
const answers = new Map<string, () => unknown>();

type Wanted = {
  readonly id: string;
  readonly placement: ItemPlacement;
  readonly hint?: number;
  readonly requests?: readonly string[];
  readonly info?: true;
  /** The offer carries a command: one that runs at once, or one that asks the person first. */
  readonly command?: 'runs' | 'asks';
  /** The offer opens a view: the contributor's own local view offer, bound to the sidebar point of another plugin. */
  readonly opens?: true;
};
const QUESTION = {
  title: 'Sweep the cache',
  body: 'Everything it holds is lost.',
  verb: 'Sweep',
  destructive: true,
};
/** The sidebar point of another plugin that an item opens a view at, and the view offer of the contributor that it names. */
const SIDEBAR = 'owner/sidebar';
const TOOLS = 'tools';
/** A route-less contributor with the items it offers, each at the point of its placement. */
function contributor(id: string, items: readonly Wanted[], generation = 'one'): ExtensionSource {
  modules.set(id, {
    ids: items.map((item) => item.id),
    commands: items.filter((item) => item.command !== undefined).map((item) => item.id),
  });
  const offers: unknown[] = items.map(
    ({ id: offer, placement, hint, requests = [], info, command, opens }) => ({
      id: offer,
      label: offer,
      kind: 'item',
      protocol: PLACEMENTS[placement].hostPoint.protocol,
      requests,
      ...(hint === undefined ? {} : { order: hint }),
      ...(info === undefined ? {} : { action: { kind: 'info' } }),
      ...(command === undefined
        ? {}
        : {
            action:
              command === 'asks' ? { kind: 'command', confirm: QUESTION } : { kind: 'command' },
          }),
      ...(opens === undefined
        ? {}
        : { action: { kind: 'openView', point: SIDEBAR, offer: TOOLS } }),
    }),
  );
  const bindings: unknown[] = items.map(({ id: offer, placement }) => ({
    offer,
    target: `host/${PLACEMENTS[placement].hostPoint.id}`,
  }));
  if (items.some((item) => item.opens !== undefined)) {
    // The view the items open: an offer of this contributor at the sidebar point of another plugin, whose code is in a module of its own that nothing here reads.
    offers.push({
      id: TOOLS,
      label: 'Tools',
      kind: 'view',
      protocol: 'owner/tools@1',
      fields: {},
      requests: [],
    });
    bindings.push({ offer: TOOLS, target: SIDEBAR });
  }

  return {
    id,
    generation,
    ordinaryReady: false,
    manifest: JSON.stringify({ schemaVersion: 2, id, points: [], offers, bindings }),
  };
}

const one = (id: string, placement: ItemPlacement, extra: Partial<Wanted> = {}) =>
  contributor(id, [{ id: 'item', placement, ...extra }]);
const keyOf = (plugin: string, offer = 'item') => `${plugin}/${offer}`;
/** An item of the host's own at a bar, that says `text`. */
const hostSpec = (
  placement: ItemPlacement,
  id: `host/${string}`,
  text: string,
  extra: { readonly order?: number; readonly press?: HostPress } = {},
): HostBarSpec =>
  placement === 'status-bar'
    ? { id, point: placement, label: id, face: { text }, ...extra }
    : { id, point: placement, label: id, face: { icon: 'bell', tip: text }, ...extra };

/** A value an item of the placement may emit, that says `text`. */
const valueOf = (placement: ItemPlacement, text: string): Record<string, unknown> =>
  placement === 'status-bar' ? { text } : { icon: 'bell', tip: text };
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
    store,
    subscribers: () => listeners.size,
    set: (
      next: Partial<Pick<ChromeLayoutSnapshot, 'statusBar' | 'topBar'>> & {
        readonly waiting?: boolean;
      },
    ) => {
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
    store,
    subscribers: () => listeners.size,
    set: (next: ChromeFacts) => {
      facts = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

/**
 * The window's navigation as the controller reads it: one that can open a sidebar view where `can` says so, and opens it when asked (the window's own answer is `openSidebar`'s: whether the guard it is given holds), as an external store the test changes.
 */
function fakeNavigation(initial: ExtensionMenuNavigation | null) {
  let navigation = initial;
  const listeners = new Set<() => void>();
  const store: ChromeNavigation = {
    current: () => navigation,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  return {
    store,
    subscribers: () => listeners.size,
    set: (next: ExtensionMenuNavigation | null) => {
      navigation = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

/** A navigation whose sidebar is mounted for the connections `can` says, as the window's is for the one it was mounted for: it opens a view where it can, and only while the guard it is given holds. */
function navigationOf(can: (connection: string | undefined) => boolean = () => true) {
  const canOpenSidebar = vi.fn<ExtensionMenuNavigation['canOpenSidebar']>((_menu, connection) =>
    can(connection),
  );
  const openSidebar = vi.fn<ExtensionMenuNavigation['openSidebar']>(
    (_menu, connection, current) => current() && can(connection),
  );
  const navigation: ExtensionMenuNavigation = {
    canOpenSidebar,
    openSidebar,
    canOpenOwnView: () => false,
    openOwnView: () => false,
    canOpenDetail: () => false,
    openDetail: () => false,
    onDetailReady: () => undefined,
    openPage: () => false,
    openOwnPage: () => undefined,
    viewsAt: () => () => undefined,
  };
  return { navigation, canOpenSidebar, openSidebar };
}

type World = Awaited<ReturnType<typeof start>>;
async function start(
  sources: readonly ExtensionSource[],
  options: {
    readonly facts?: ChromeFacts;
    readonly waiting?: boolean;
    readonly open?: boolean;
    readonly awaitSwitches?: boolean;
    readonly navigation?: ExtensionMenuNavigation;
  } = {},
) {
  const authority = new ExtensionAuthority({ awaitSwitches: options.awaitSwitches === true });
  const layouts = fakeLayouts();
  const facts = fakeFacts(options.facts);
  const navigation = fakeNavigation(options.navigation ?? null);
  const hostItems = createHostItems();
  // What runs a command is the one every surface is given: the real run, which tells the person in the contributor's name. Its `run` is counted, which is how a press is told to have reached it.
  const notices = makeNotices();
  const acts = commandActs(
    authority,
    notices.store,
    () => true,
    (contributor) => contributor,
    () => null,
  );
  const run = vi.fn(acts.run);
  const command = { commands: acts.commands, run };
  if (options.waiting === true) {
    layouts.set({ waiting: true });
  }

  await authority.replaceSources(sources);
  const begin = vi.spyOn(authority, 'beginDemand');
  const controller = createItemController({
    authority,
    facts: facts.store,
    layouts: layouts.store,
    hostItems,
    command,
    navigation: navigation.store,
  });
  const told = () =>
    notices.store.selectors
      .recent()
      .map((record) => [record.source, record.title, record.text, record.severity]);
  const world = {
    authority,
    layouts,
    facts,
    navigation,
    hostItems,
    controller,
    begin,
    run,
    commands: acts.commands,
    told,
    bars: (placement: ItemPlacement) => controller.bar(placement),
    open: async () => {
      frame();
      frame();
      await vi.advanceTimersByTimeAsync(0);
    },
  };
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

beforeEach(({ signal }) => {
  testSignal = signal;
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
  vi.stubGlobal(
    '__watch',
    (
      plugin: string,
      id: string,
      input: unknown,
      emit: (value: unknown) => void,
      signal: AbortSignal,
    ) => {
      const key = keyOf(plugin, id);
      live.set(key, { input, emit, signal });
      watched.push(key);
      return behaviour.get(key)?.();
    },
  );
  vi.stubGlobal(
    '__command',
    (plugin: string, id: string, input: unknown, context: CommandContextV1) => {
      const key = keyOf(plugin, id);
      ran.push({ key, input, context });
      return answers.get(key)?.() ?? { ok: true, message: 'Done' };
    },
  );
  native
    .mockReset()
    .mockImplementation((plugin: string) =>
      response(moduleOf(plugin, modules.get(plugin) ?? { ids: [], commands: [] })),
    );
  confirmation
    .mockReset()
    .mockReturnValue(Object.assign(Promise.resolve(false), { cancel: async () => undefined }));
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
  ran.length = 0;
  answers.clear();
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
      expect(
        authority
          .slots()
          .find((slot) => slot.point === `host/${PLACEMENTS[placement].hostPoint.id}`),
        placement,
      ).toMatchObject({ placed: true, owner: 'host' });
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
    await watching(
      ...PLACEMENTS_BY_KIND.item.map((placement) => keyOf(`peer-${placement}`)),
      keyOf('late'),
    );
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
    const { begin, layouts, open } = await made(
      [one('a-shown', 'status-bar'), one('b-hidden', 'status-bar')],
      { waiting: true, open: false },
    );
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
    const { begin } = await made([
      contributor('peer', [
        { id: 'one', placement: 'status-bar' },
        { id: 'two', placement: 'status-bar' },
        { id: 'three', placement: 'top-bar' },
      ]),
    ]);
    await watching(keyOf('peer', 'one'), keyOf('peer', 'two'), keyOf('peer', 'three'));
    expect(begin).toHaveBeenCalledTimes(3);
    expect(native.mock.calls).toEqual([['peer', 'one', 'features']]);
  });

  it(`runs at most ${String(ITEM_LANE)} loads and first calls at a time, and the next as one ends`, async () => {
    const reads: Array<(source: string) => void> = [];
    native.mockImplementation(() =>
      response(
        new Promise<string>((resolve) => {
          reads.push((source) => {
            resolve(source);
          });
        }),
      ),
    );
    const ids = Array.from({ length: ITEM_LANE + 2 }, (_, i) => `p${String(i)}`);
    await made(ids.map((id) => one(id, 'status-bar')));
    await until(() => native.mock.calls.length === ITEM_LANE, `${String(ITEM_LANE)} reads`);
    await settle();
    expect(native).toHaveBeenCalledTimes(ITEM_LANE);
    expect(watched).toEqual([]);
    reads[0](moduleOf('p0', { ids: ['item'], commands: [] }));
    await until(() => native.mock.calls.length === ITEM_LANE + 1, 'the next read');
    expect(watched).toEqual([keyOf('p0')]);
    reads[1](moduleOf('p1', { ids: ['item'], commands: [] }));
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
    expect(entriesOf(bar(world))).toMatchObject([
      { id: 'peer/item', label: 'item', failed: false, press: 'none' },
    ]);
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
    const failure = () =>
      world.authority.diagnostics.getSnapshot().records.get(recordKey(binding))?.failure;
    for (let i = 0; i < 50; i++) {
      emit({ ...valueOf(placement, 'wrong'), tone: 'danger' });
    }

    frame();
    expect(bar(world).entry('peer/item')).toMatchObject({ failed: true, face: undefined });
    expect(failure()).toMatchObject({
      stage: 'evaluate',
      message: 'It emitted a value the bar cannot draw: tone.',
    });
    expect(console_).toHaveBeenCalledTimes(1);
    expect(console_).toHaveBeenCalledWith(
      `[extensions] peer/item at host/${PLACEMENTS[placement].hostPoint.id}`,
      'It emitted a value the bar cannot draw: tone.',
    );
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

  it.each(['throws', 'rejects'] as const)(
    'draws its failure look for a watch that %s, once, with what it threw on the console',
    async (how) => {
      mute();
      const wrong = new Error('no data');
      behaviour.set(
        keyOf('peer'),
        how === 'throws'
          ? () => {
              throw wrong;
            }
          : async () => {
              throw wrong;
            },
      );
      const world = await made([one('peer', placement)]);
      await until(() => entriesOf(bar(world)).length > 0 || frames.size > 0, 'a failure to paint');
      frame();
      expect(bar(world).entry('peer/item')).toMatchObject({ failed: true });
      expect(console_).toHaveBeenCalledTimes(1);
      expect(console_).toHaveBeenCalledWith(
        `[extensions] peer/item at host/${PLACEMENTS[placement].hostPoint.id}`,
        wrong,
      );
    },
  );

  it(`draws its failure look when its first value does not come in ${String(EXTENSION_DEADLINE_MS / 1000)} s, keeps the watch running, and is well when a valid value comes`, async () => {
    mute();
    const world = await made([one('peer', placement)]);
    await watching(keyOf('peer'));
    await vi.advanceTimersByTimeAsync(EXTENSION_DEADLINE_MS - 1);
    expect(frames.size).toBe(0);
    await vi.advanceTimersByTimeAsync(1);
    frame();
    expect(bar(world).entry('peer/item')).toMatchObject({ failed: true });
    expect(console_).toHaveBeenCalledWith(
      `[extensions] peer/item at host/${PLACEMENTS[placement].hostPoint.id}`,
      'It did not answer within 5 s.',
    );
    expect(live.get(keyOf('peer'))!.signal.aborted).toBe(false);
    live.get(keyOf('peer'))!.emit(valueOf(placement, 'late'));
    frame();
    expect(bar(world).entry('peer/item')).toMatchObject({ failed: false });
    expect(textOf(bar(world).entry('peer/item'))).toBe('late');
    expect(frames.size + vi.getTimerCount()).toBe(0);
  });

  it('has a face that belongs to its input: it is gone when the input changes, and its watch is run again with the new one', async () => {
    const world = await made([one('peer', placement, { requests: ['connection'] })], {
      facts: { connection: 'alpha' },
    });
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
    const world = await made([one('a-first', 'status-bar'), one('b-second', 'status-bar')], {
      awaitSwitches: true,
    });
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
    const world = await made(
      [one('first', 'status-bar', { requests: ['connection'] }), one('second', 'top-bar')],
      { facts: { connection: 'alpha' } },
    );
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
    const world = await made(
      Array.from({ length: 4 }, (_, i) => one(`p${String(i)}`, 'status-bar')),
    );
    const subscribeCatalogue = vi.spyOn(world.authority, 'subscribeCatalogue');
    const catalogue = vi.spyOn(world.authority, 'catalogue');
    const points = vi.spyOn(world.authority, 'subscribePoint');
    await watching(...Array.from({ length: 4 }, (_, i) => keyOf(`p${String(i)}`)));
    expect([
      world.layouts.subscribers(),
      world.facts.subscribers(),
      world.navigation.subscribers(),
    ]).toEqual([1, 1, 1]);
    // Arranging a bar is a change of order and hiding at the point, and the catalogue is not told of any of it.
    world.layouts.set({
      statusBar: [
        { id: 'p3/item' },
        { id: 'p1/item', hidden: true },
        { id: 'gone/item', hidden: true },
      ],
    });
    await settle();
    world.layouts.set({ statusBar: [] });
    await settle();
    expect(subscribeCatalogue).not.toHaveBeenCalled();
    expect(catalogue).not.toHaveBeenCalled();
    expect(points).not.toHaveBeenCalled(); // Its points are subscribed once, at the start.
    expect(
      world.authority
        .catalogue()
        .points.find((point) => point.point === 'host/status-bar')!
        .entries.map((entry) => entry.state),
    ).toEqual(['active', 'active', 'active', 'active']);
    world.controller.dispose();
    expect([
      world.layouts.subscribers(),
      world.facts.subscribers(),
      world.navigation.subscribers(),
    ]).toEqual([0, 0, 0]);
    expect(world.authority.slots().some((slot) => slot.placed)).toBe(false);
    expect(vi.getTimerCount() + frames.size).toBe(0);
    expect(live.get(keyOf('p0'))!.signal.aborted).toBe(true);
  });
});

describe.each(PLACEMENTS_BY_KIND.item)(
  'the order, caps and hiding of the items of %s',
  (placement) => {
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

    it("shows what the person ordered first, in the order they gave, and the rest in the host's order by hint and then by id", async () => {
      const hints = [
        ['x-late', 90],
        ['y-early', 10],
        ['z-plain', undefined],
      ] as const;
      const world = await made(
        hints.map(([id, hint]) => one(id, placement, hint === undefined ? {} : { hint })),
      );
      await watching(...hints.map(([id]) => keyOf(id)));
      for (const [id] of hints) {
        live.get(keyOf(id))!.emit(valueOf(placement, id));
      }

      frame();
      expect(idsOf(world.bars(placement))).toEqual(['y-early/item', 'z-plain/item', 'x-late/item']);
      const key = placement === 'status-bar' ? 'statusBar' : 'topBar';
      world.layouts.set({
        [key]: [{ id: 'x-late/item' }, { id: 'not-offered/item' }, { id: 'z-plain/item' }],
      });
      await settle();
      expect(idsOf(world.bars(placement))).toEqual(['x-late/item', 'z-plain/item', 'y-early/item']);
      expect(perContributor).toBeGreaterThan(0);
    });

    it('is in the order the authority lists them for the same lease, whatever stands between them', async () => {
      const hints = Array.from(
        { length: Math.min(surface, 4) },
        (_, i) => [`q${String(i)}`, (i * 37) % 100] as const,
      );
      const world = await made(hints.map(([id, hint]) => one(id, placement, { hint })));
      await watching(...hints.map(([id]) => keyOf(id)));
      for (const [id] of hints) {
        live.get(keyOf(id))!.emit(valueOf(placement, id));
      }

      world.hostItems.set(hostSpec(placement, 'host/between', 'h', { order: 50 }));
      const key = placement === 'status-bar' ? 'statusBar' : 'topBar';
      world.layouts.set({ [key]: [{ id: `${hints[1][0]}/item` }] });
      frame();
      const listed = world.authority
        .slots()
        .find((slot) => slot.point === `host/${PLACEMENTS[placement].hostPoint.id}`)!
        .filledBy.map(({ offer }) => offer);
      expect(idsOf(world.bars(placement)).filter((id) => !id.startsWith('host/'))).toEqual(listed);
      expect(idsOf(world.bars(placement))).toContain('host/between');
    });
  },
);

describe("the host's own items", () => {
  it.each(PLACEMENTS_BY_KIND.item)(
    'stand beside the offers of plugins at %s, with no module read for them, in the one order, hidden as any is, and a press on one acts',
    async (placement) => {
      const world = await made([one('peer', placement, { hint: 50 })]);
      await watching(keyOf('peer'));
      const run = vi.fn();
      const first = hostSpec(placement, 'host/first', 'host', {
        order: 0,
        press: { kind: 'press', run },
      });
      const second = hostSpec(placement, 'host/second', 'host', {
        press: { kind: 'popover', content: 'inside', width: 'wide' },
      });
      const told = vi.fn();
      world.bars(placement).subscribe(told);
      world.hostItems.set(first);
      world.hostItems.set(second);
      expect(told).toHaveBeenCalledTimes(2); // A host item is as soon as it is said: no frame, no interval.
      live.get(keyOf('peer'))!.emit(valueOf(placement, 'peer'));
      frame();
      expect(idsOf(world.bars(placement))).toEqual(['host/first', 'host/second', 'peer/item']);
      expect(entriesOf(world.bars(placement))).toMatchObject([
        { press: 'press' },
        { press: 'popover', content: 'inside', width: 'wide' },
        { press: 'none' },
      ]);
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
    },
  );

  it.each(PLACEMENTS_BY_KIND.item)(
    "stand after the offers of plugins at %s when they ask for the end of the order, whatever the ids, and a person's arrangement moves them as it moves any item",
    async (placement) => {
      const world = await made([
        one('zeta', placement, {}),
        one('alpha', placement, { hint: OFFER_ORDER.max - 1 }),
      ]);
      await watching(keyOf('zeta'), keyOf('alpha'));
      for (const id of ['zeta', 'alpha']) {
        live.get(keyOf(id))!.emit(valueOf(placement, id));
      }

      world.hostItems.set(
        hostSpec(placement, 'host/theme-preview', 't', { order: OFFER_ORDER.max }),
      );
      world.hostItems.set(hostSpec(placement, 'host/profiling', 'p', { order: OFFER_ORDER.max }));
      frame();
      // The offers by their hints, then the host's own, as they have always stood: `zeta` sorts after `host/` by id, and still stands before them, by its hint.
      expect(idsOf(world.bars(placement))).toEqual([
        'zeta/item',
        'alpha/item',
        'host/profiling',
        'host/theme-preview',
      ]);

      const key = placement === 'status-bar' ? 'statusBar' : 'topBar';
      world.layouts.set({
        [key]: [{ id: 'host/theme-preview' }, { id: 'host/profiling', hidden: true }],
      });
      expect(idsOf(world.bars(placement))).toEqual([
        'host/theme-preview',
        'zeta/item',
        'alpha/item',
      ]);
    },
  );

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

/** What a bar's consumer makes of the controller's entries: a toolbar with one button for each, in its order, named by the item's label, that says whether its command runs and presses through the controller. The shell draws the same entries its own way. */
function BarOf({
  controller,
  placement,
}: {
  readonly controller: ItemController;
  readonly placement: ItemPlacement;
}) {
  const bar = controller.bar(placement);
  const ids = useSyncExternalStore(bar.subscribe, bar.ids);
  return createElement(
    'div',
    { role: 'toolbar', 'aria-label': 'Items' },
    ...ids.map((id) => createElement(ButtonOf, { key: id, controller, placement, id })),
  );
}

function ButtonOf({
  controller,
  placement,
  id,
}: {
  readonly controller: ItemController;
  readonly placement: ItemPlacement;
  readonly id: string;
}) {
  const bar = controller.bar(placement);
  const entry = useSyncExternalStore(bar.subscribe, () => bar.entry(id));
  return entry === undefined
    ? null
    : createElement(
        'button',
        {
          type: 'button',
          'aria-busy': entry.busy,
          disabled: entry.press !== 'press',
          onClick: () => {
            controller.activate(placement, id);
          },
        },
        entry.label,
      );
}

// What a person is shown of an item that carries a command, read from a bar that draws the controller's entries: nothing until it says something, then a button that a click presses once, that says it is busy while the command runs, and the notice that tells what came of it.
describe.each(PLACEMENTS_BY_KIND.item)(
  'what a person sees of an item of %s that carries a command',
  (placement) => {
    it('is a button that a click presses, busy while the command runs and pressed once whatever the clicks, and free again with the notice that says what came of it', async () => {
      const world = await made([one('peer', placement, { command: 'runs' })]);
      await watching(keyOf('peer'));
      const finish = Promise.withResolvers<unknown>();
      answers.set(keyOf('peer'), async () => finish.promise);
      render(createElement(BarOf, { controller: world.controller, placement }));
      expect(screen.getByRole('toolbar', { name: 'Items' }).children).toHaveLength(0);
      live.get(keyOf('peer'))!.emit(valueOf(placement, 'shown'));
      act(() => {
        frame();
      });
      expect(screen.getByRole('button', { name: 'item' }).getAttribute('aria-busy')).toBe('false');
      // The clock of this file is fake, which user-event waits on: a click is an event, sent as one.
      fireEvent.click(screen.getByRole('button', { name: 'item' }));
      await until(() => ran.length === 1, 'the command to begin');
      expect(screen.getByRole('button', { name: 'item' }).getAttribute('aria-busy')).toBe('true');
      fireEvent.click(screen.getByRole('button', { name: 'item' }));
      await settle();
      expect(ran).toHaveLength(1);
      await act(async () => {
        finish.resolve({ ok: true, message: 'Swept.' });
        await until(() => world.told().length === 1, 'the notice');
      });
      expect(world.told()).toEqual([['peer', 'item', 'Swept.', 'info']]);
      expect(screen.getByRole('button', { name: 'item' }).getAttribute('aria-busy')).toBe('false');
    });
  },
);

// A command on an item is run for a press and for nothing else, by the one run every surface has, under a lease of its own. The bar draws a press and the busy mark from what it is handed: the entry says that the item acts and that it runs.
describe.each(PLACEMENTS_BY_KIND.item)(
  'a press on an item of %s that carries a command',
  (placement) => {
    const bar = (world: World) => world.bars(placement);
    const point = `host/${PLACEMENTS[placement].hostPoint.id}`;
    /** A world with the items given, each with a first value shown. */
    async function drawn(...items: readonly ExtensionSource[]): Promise<World> {
      const world = await made(items);
      await watching(...items.map(({ id }) => keyOf(id)));
      for (const { id } of items) {
        live.get(keyOf(id))!.emit(valueOf(placement, id));
      }

      frame();
      return world;
    }

    /** The question is asked of a person who has not answered: it is theirs to answer, and the test's to release. */
    function asking() {
      const gate = Promise.withResolvers<boolean>();
      const cancel = vi.fn(async () => undefined);
      confirmation.mockReturnValueOnce(Object.assign(gate.promise, { cancel }));
      return { answer: gate.resolve, cancel };
    }

    it("hands the bar an entry that acts and is not busy, runs no code of its command before a press, and a press reaches the one run every surface has, once, and tells the person in the contributor's name", async () => {
      const world = await drawn(one('peer', placement, { command: 'runs', requests: ['plugin'] }));
      expect(entriesOf(bar(world))).toMatchObject([
        { id: 'peer/item', label: 'item', press: 'press', busy: false, failed: false },
      ]);
      // Placed, drawn, hidden and shown again: it is code that runs for a press, and for nothing else.
      const shown = hidden();
      shown.mockReturnValue(true);
      document.dispatchEvent(new Event('visibilitychange'));
      shown.mockReturnValue(false);
      document.dispatchEvent(new Event('visibilitychange'));
      await settle();
      expect(world.run).not.toHaveBeenCalled();
      expect(ran).toEqual([]);
      world.controller.activate(placement, 'peer/item');
      await until(
        () => world.told().length === 1,
        'the notice that tells what the command came to',
      );
      expect(world.run).toHaveBeenCalledOnce();
      expect(world.run).toHaveBeenCalledWith(
        expect.objectContaining({ offer: 'peer/item', point }),
        expect.anything(),
        expect.objectContaining({ about: undefined, release: expect.any(Function) }),
      );
      expect(ran.map(({ key, input }) => [key, input])).toEqual([['peer/item', {}]]);
      expect(world.told()).toEqual([['peer', 'item', 'Done', 'info']]);
      // The command is in the module the watch was read from: a press reads nothing.
      expect(native).toHaveBeenCalledTimes(1);
      expect(entriesOf(bar(world))).toMatchObject([{ press: 'press', busy: false }]);
    });

    it('is busy for as long as its command runs, does nothing for a press meanwhile, is not busy when it ends, and only its own entry changes', async () => {
      const world = await drawn(
        one('peer', placement, { command: 'runs' }),
        one('quiet', placement),
      );
      const quiet = bar(world).entry('quiet/item');
      const before = bar(world).entry('peer/item');
      const finish = Promise.withResolvers<unknown>();
      answers.set(keyOf('peer'), async () => finish.promise);
      const told = vi.fn();
      bar(world).subscribe(told);
      world.controller.activate(placement, 'peer/item');
      await until(() => ran.length === 1, 'the run to begin');
      expect(bar(world).entry('peer/item')).toMatchObject({ busy: true, press: 'press' });
      expect(bar(world).entry('quiet/item')).toBe(quiet);
      expect(told).toHaveBeenCalledTimes(1);
      world.controller.activate(placement, 'peer/item');
      world.controller.activate(placement, 'peer/item');
      await settle();
      expect(world.run).toHaveBeenCalledOnce();
      expect(ran).toHaveLength(1);
      finish.resolve({ ok: true, message: 'Swept.' });
      await until(() => world.told().length === 1, 'the notice');
      expect(world.told()).toEqual([['peer', 'item', 'Swept.', 'info']]);
      expect(bar(world).entry('peer/item')).toMatchObject({ busy: false });
      expect(bar(world).entry('peer/item')).not.toBe(before);
      expect(bar(world).entry('quiet/item')).toBe(quiet);
      world.controller.activate(placement, 'peer/item');
      await until(() => ran.length === 2, 'the next run');
    });

    it('takes a lease of its own for the press, with the facts as they are and no connection or scope key of its own, leaves the watch of the item as it is, and ends the lease with the run', async () => {
      const source = one('peer', placement, { command: 'asks', requests: ['connection'] });
      const world = await made([source], { facts: { connection: 'west' } });
      await watching(keyOf('peer'));
      live.get(keyOf('peer'))!.emit(valueOf(placement, 'shown'));
      frame();
      const place = vi.spyOn(world.authority, 'setPlacement');
      const end = vi.spyOn(world.authority, 'endPlacement');
      const [first] = world.begin.mock.calls[0];
      world.begin.mockClear();
      const question = asking();
      world.controller.activate(placement, 'peer/item');
      await until(() => confirmation.mock.calls.length === 1, 'the question');
      expect(place).toHaveBeenCalledOnce();
      const [, outlet] = place.mock.calls[0];
      expect(outlet).toMatchObject({
        point,
        owner: 'host',
        placement,
        subject: 'host',
        place: `chrome/${placement}`,
        ready: true,
        visible: true,
        context: { connection: 'west' },
      });
      expect(outlet).not.toHaveProperty('connection');
      expect(outlet).not.toHaveProperty('scopeKey');
      const lease = place.mock.results[0].value;
      expect(world.begin).toHaveBeenCalledOnce();
      expect(world.begin).toHaveBeenCalledWith(
        lease,
        expect.objectContaining({ offer: 'peer/item' }),
      );
      expect(lease).not.toBe(first);
      expect(end).not.toHaveBeenCalled();
      // The watch of the item goes on under the lease it has.
      expect(live.get(keyOf('peer'))!.signal.aborted).toBe(false);
      expect(watched).toEqual([keyOf('peer')]);
      question.answer(false);
      await until(() => end.mock.calls.length === 1, 'the lease to end');
      expect(end).toHaveBeenCalledWith(lease);
      expect(live.get(keyOf('peer'))!.signal.aborted).toBe(false);
    });

    it('asks the question its offer declares before the person is told or any code of the command runs, with a scope that is the placement and the connection it was given, and runs nothing when it is declined', async () => {
      const world = await made(
        [one('peer', placement, { command: 'asks', requests: ['connection'] })],
        { facts: { connection: 'west' } },
      );
      await watching(keyOf('peer'));
      live.get(keyOf('peer'))!.emit(valueOf(placement, 'shown'));
      frame();
      world.controller.activate(placement, 'peer/item');
      await until(() => confirmation.mock.calls.length === 1, 'the question');
      expect(confirmation).toHaveBeenCalledWith('peer', {
        point,
        offer: 'peer/item',
        ownerGeneration: HOST_GENERATION,
        contributorGeneration: 'one',
        input: { connection: 'west' },
        target: { subject: 'host', scopeKey: placement, connection: 'west' },
      });
      // Declined: nothing ran, nothing is said, and the item is not busy any more.
      await until(
        () =>
          !world.commands.running(JSON.stringify([point, 'peer/item', 'one', 'host', null, null])),
        'the item to be free',
      );
      expect(ran).toEqual([]);
      expect(world.told()).toEqual([]);
      expect(bar(world).entry('peer/item')).toMatchObject({ busy: false });
      // Accepted: the command runs with the facts it asked for, and the person is told.
      confirmation.mockReturnValueOnce(
        Object.assign(Promise.resolve(true), { cancel: async () => undefined }),
      );
      world.controller.activate(placement, 'peer/item');
      await until(() => world.told().length === 1, 'the notice');
      expect(ran.map(({ key, input }) => [key, input])).toEqual([
        ['peer/item', { connection: 'west' }],
      ]);
    });

    it('says no connection in the scope of the question when its offer asked for none, whatever the tab has', async () => {
      const world = await made([one('peer', placement, { command: 'asks' })], {
        facts: { connection: 'west', plugin: 'aws' },
      });
      await watching(keyOf('peer'));
      live.get(keyOf('peer'))!.emit(valueOf(placement, 'shown'));
      frame();
      world.controller.activate(placement, 'peer/item');
      await until(() => confirmation.mock.calls.length === 1, 'the question');
      expect(confirmation).toHaveBeenCalledWith(
        'peer',
        expect.objectContaining({ input: {}, target: { subject: 'host', scopeKey: placement } }),
      );
    });

    it('does nothing for a press on an item that carries information or no action, on one that is not on the bar, on an id nothing offers, and on one the person hid', async () => {
      const world = await drawn(
        contributor('inform', [{ id: 'item', placement, info: true }]),
        one('plain', placement),
        one('peer', placement, { command: 'runs' }),
      );
      expect(entriesOf(bar(world)).map((entry) => [entry.id, entry.press])).toEqual([
        ['inform/item', 'popover'],
        ['peer/item', 'press'],
        ['plain/item', 'none'],
      ]);
      for (const id of ['inform/item', 'plain/item', 'nobody/item', 'host/nothing']) {
        world.controller.activate(placement, id);
      }

      world.layouts.set({
        [placement === 'status-bar' ? 'statusBar' : 'topBar']: [{ id: 'peer/item', hidden: true }],
      });
      expect(idsOf(bar(world))).not.toContain('peer/item');
      world.controller.activate(placement, 'peer/item');
      await settle();
      expect(world.run).not.toHaveBeenCalled();
      expect(ran).toEqual([]);
    });

    it('is fenced when the window lets go while the person is asked: the question is withdrawn, nothing runs, and the item is free', async () => {
      const world = await drawn(one('peer', placement, { command: 'asks' }));
      const question = asking();
      world.controller.activate(placement, 'peer/item');
      await until(() => confirmation.mock.calls.length === 1, 'the question');
      expect(bar(world).entry('peer/item')).toMatchObject({ busy: true });
      world.controller.dispose();
      await until(() => question.cancel.mock.calls.length === 1, 'the question to be withdrawn');
      await settle();
      expect(ran).toEqual([]);
      expect(world.told()).toEqual([]);
      expect(
        world.commands.running(JSON.stringify([point, 'peer/item', 'one', 'host', null, null])),
      ).toBe(false);
    });
  },
);

// An item that opens a view is a button where the window has somewhere to open it, and a mark where it has none. The window's navigation is what says so (`canOpenSidebar`), and what opens it (`openSidebar`); the controller asks it with the connection of the tab on screen, again when
// either changes, and never reads the code of the view.
describe.each(PLACEMENTS_BY_KIND.item)('an item of %s that opens a view', (placement) => {
  const bar = (world: World) => world.bars(placement);
  const point = `host/${PLACEMENTS[placement].hostPoint.id}`;
  /** A world with the items given, each with a first value shown. */
  async function drawn(
    options: Parameters<typeof start>[1],
    ...items: readonly ExtensionSource[]
  ): Promise<World> {
    const world = await made(items, options);
    await watching(...items.map(({ id }) => keyOf(id)));
    for (const { id } of items) {
      live.get(keyOf(id))!.emit(valueOf(placement, id));
    }

    frame();
    return world;
  }

  it('is a button where the window has somewhere to open the view and a mark where it has none, asks nothing of the window before the first paint, and asks again when the navigation or the connection changes, and renews no other entry', async () => {
    const west = navigationOf((connection) => connection === 'west');
    const world = await made([one('peer', placement, { opens: true }), one('quiet', placement)], {
      navigation: west.navigation,
      open: false,
    });
    expect(west.canOpenSidebar).not.toHaveBeenCalled();
    await world.open();
    await watching(keyOf('peer'), keyOf('quiet'));
    live.get(keyOf('peer'))!.emit(valueOf(placement, 'peer'));
    live.get(keyOf('quiet'))!.emit(valueOf(placement, 'quiet'));
    frame();
    // The tab on screen has no connection, and the sidebar is mounted for one: nowhere to open it. The window was asked once the items were there, with the connection the tab says.
    expect(entriesOf(bar(world))).toMatchObject([
      { id: 'peer/item', press: 'none', failed: false },
      { id: 'quiet/item', press: 'none' },
    ]);
    expect(west.canOpenSidebar).toHaveBeenCalledWith(
      expect.objectContaining({ offer: 'peer/item', point }),
      undefined,
    );
    expect(west.canOpenSidebar.mock.calls.every(([binding]) => binding.offer === 'peer/item')).toBe(
      true,
    ); // An item that names no view is not asked about.
    const quiet = bar(world).entry('quiet/item');
    const told = vi.fn();
    bar(world).subscribe(told);
    world.facts.set({ connection: 'west' });
    await settle();
    expect(west.canOpenSidebar).toHaveBeenLastCalledWith(
      expect.objectContaining({ offer: 'peer/item' }),
      'west',
    );
    expect(entriesOf(bar(world))).toMatchObject([
      { id: 'peer/item', press: 'press' },
      { id: 'quiet/item', press: 'none' },
    ]);
    expect(bar(world).entry('quiet/item')).toBe(quiet);
    expect(told).toHaveBeenCalledTimes(1);
    // Another page is on screen: the window's navigation is another, and what it says is the controller's answer, with no change of the facts.
    const away = navigationOf(() => false);
    world.navigation.set(away.navigation);
    expect(bar(world).entry('peer/item')).toMatchObject({ press: 'none' });
    expect(bar(world).entry('quiet/item')).toBe(quiet);
    expect(told).toHaveBeenCalledTimes(2);
    world.navigation.set(null);
    expect(told).toHaveBeenCalledTimes(2); // A mark that stays a mark is not drawn again.
    world.navigation.set(west.navigation);
    expect(bar(world).entry('peer/item')).toMatchObject({ press: 'press' });
    expect(told).toHaveBeenCalledTimes(3);
  });

  it('opens the view for the connection of the tab on screen on a press, through a lease of its own that ends with the call, and reads no code for it: the watch goes on and no module but its own is read', async () => {
    const there = navigationOf();
    const world = await drawn(
      { facts: { connection: 'west' }, navigation: there.navigation },
      one('peer', placement, { opens: true, requests: ['plugin'] }),
    );
    expect(entriesOf(bar(world))).toMatchObject([{ id: 'peer/item', press: 'press', busy: false }]);
    const place = vi.spyOn(world.authority, 'setPlacement');
    const end = vi.spyOn(world.authority, 'endPlacement');
    const [first] = world.begin.mock.calls[0];
    world.begin.mockClear();
    world.controller.activate(placement, 'peer/item');
    expect(there.openSidebar).toHaveBeenCalledOnce();
    const [binding, connection, current] = there.openSidebar.mock.calls[0];
    expect(binding).toMatchObject({ offer: 'peer/item', point });
    // The connection is the tab's, whatever the offer asked for.
    expect(connection).toBe('west');
    expect(place).toHaveBeenCalledOnce();
    const [, outlet] = place.mock.calls[0];
    expect(outlet).toMatchObject({
      point,
      owner: 'host',
      placement,
      subject: 'host',
      place: `chrome/${placement}`,
      ready: true,
      visible: true,
      context: { connection: 'west' },
    });
    expect(outlet).not.toHaveProperty('connection');
    expect(outlet).not.toHaveProperty('scopeKey');
    const lease = place.mock.results[0].value;
    expect(lease).not.toBe(first);
    expect(world.begin).toHaveBeenCalledOnce();
    expect(world.begin).toHaveBeenCalledWith(
      lease,
      expect.objectContaining({ offer: 'peer/item' }),
    );
    expect(end).toHaveBeenCalledOnce();
    expect(end).toHaveBeenCalledWith(lease);
    // The watch of the item is as it was, nothing of a command ran, and the only module read is the one the watch came from.
    expect(live.get(keyOf('peer'))!.signal.aborted).toBe(false);
    expect(watched).toEqual([keyOf('peer')]);
    expect(world.run).not.toHaveBeenCalled();
    expect(native).toHaveBeenCalledTimes(1);
    // What the navigation waits for after the call (a question about unsaved changes) asks the guard it was given: it holds while the window lives.
    expect(current()).toBe(true);
    world.controller.dispose();
    expect(current()).toBe(false);
  });

  it('does nothing for a press where the window has no navigation or nowhere to open the view, for an item the person hid, and for what nothing offers, and takes no lease for any of them', async () => {
    const world = await drawn({}, one('peer', placement, { opens: true }));
    const place = vi.spyOn(world.authority, 'setPlacement');
    world.controller.activate(placement, 'peer/item'); // No navigation.
    const nowhere = navigationOf(() => false);
    world.navigation.set(nowhere.navigation);
    world.controller.activate(placement, 'peer/item');
    expect(nowhere.openSidebar).not.toHaveBeenCalled();
    const there = navigationOf();
    world.navigation.set(there.navigation);
    world.layouts.set({
      [placement === 'status-bar' ? 'statusBar' : 'topBar']: [{ id: 'peer/item', hidden: true }],
    });
    world.controller.activate(placement, 'peer/item');
    world.controller.activate(placement, 'nobody/item');
    world.controller.activate(placement, 'host/nothing');
    expect(there.openSidebar).not.toHaveBeenCalled();
    expect(place).not.toHaveBeenCalled();
  });

  it('ends the lease of a press whose view the window does not open after all', async () => {
    const shut = navigationOf();
    const world = await drawn(
      { navigation: shut.navigation },
      one('peer', placement, { opens: true }),
    );
    // The window mounts nothing between the answer that made the item a button and the press that came: it says no.
    shut.openSidebar.mockReturnValue(false);
    const end = vi.spyOn(world.authority, 'endPlacement');
    world.controller.activate(placement, 'peer/item');
    expect(shut.openSidebar).toHaveBeenCalledOnce();
    expect(end).toHaveBeenCalledOnce();
    expect(live.get(keyOf('peer'))!.signal.aborted).toBe(false);
  });
});
