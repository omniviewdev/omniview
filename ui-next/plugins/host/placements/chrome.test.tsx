import { MenuHost } from '@omniviewdev/kit';
import { PLACEMENTS } from '@omniviewdev/runtime/internal/extensions-v2';
import type { CommandContextV1 } from '@omniviewdev/runtime/ui/extensions/v2';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import type { ReactNode } from 'react';
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type MockInstance,
} from 'vitest';
import type {
  ArrangedItem,
  ChromeArrangement,
  ChromeLayoutSnapshot,
  ChromeLayoutStore,
} from '../../../page/columnLayout';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
import { makeNotices, type Fixture } from '../../../shell/core/notices/testing';
import type { TabsStore } from '../../../shell/core/tabs';
import { offerBars } from './hostOffers';
import { installPopover, teardown } from '../../../shell/notices/testing';
import type { PanelBindings } from '../../../shell/panel/host';
import { staticPanel, panelSwitch } from '../../../shell/panel/testing';
import type { ShellRegistration } from '../../../shell/registration';
import { Shell } from '../../../shell/Shell';
import { staticTabs } from '../../../shell/testing';
import type { PluginSource } from '../../loader/pluginSource';
import { ExtensionAuthority, type ExtensionSource } from '../extensions/extensionAuthority';
import type { ExtensionMenuNavigation } from '../extensions/extensionMenuNavigation';
import type * as Chunk from './chrome';
import {
  createHostItems,
  type HostBarSpec,
  type HostItemStore,
} from '../../../shell/chrome/hostItems';
import type { ItemPlacement } from '../../../shell/chrome/itemFace';
import { useChromeBindings } from './useChromeBindings';

// The status bar and the top row as a person sees them, from the window's gate to the pixels' DOM: the real shell regions, the real gate (`useChromeBindings`), the chunk it reads, the real item controller, the real extension authority and the real role loader, with invented contributors
// and a fake clock and animation frame. What is asserted is what the bar draws, what it says to a person who reads it, and what a person's actions write and run; the controller's own rules (the gate, the lane, the coalescing, the hidden window, the run of a command) are
// `items.test.ts`'s, and the gate's own are `useChromeBindings.test.tsx`'s.

// The native read is mocked where the runtime's `api` entry takes it from (see items.test.ts).
const native = vi.hoisted(() => vi.fn());
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/servicewrapper',
  () => ({ ReadExtensionAsset: native }),
);
// The chunk the gate reads is the real one. A module is made once for a file whatever the number of times it is imported, so what counts how often it was read is the member the gate takes from it: one read of it, one count.
const chunk = vi.hoisted(() => vi.fn());
vi.mock('./chrome', async (original) => {
  const real = await original<typeof Chunk>();
  return {
    get startChrome() {
      chunk();
      return real.startChrome;
    },
  };
});
// The two reads the window makes with `import()` (the chunk, by the gate, and the runtime's `api` entry, by the role loader) are made here, before any test, and the hook waits for them. The first read of a module graph lasts as long as the machine makes it (seconds, on a
// cold transform cache and a loaded runner), which no count of turns of the event loop waits for. A test that gave up on it left its read running, and the next test's own read then raced it: Vitest hands a mock to only the first of several concurrent dynamic imports of a
// specifier, so that test drew its bars with the real chunk and never counted the read. Once they are read, every later `import()` of them is a few microtasks.
beforeAll(async () => {
  await import('./chrome');
  await import('@omniviewdev/runtime/api');
}, 60_000);

// Each item of the bar is drawn inside its own boundary, which is drawn again when its item is: the ids of the boundaries that render say which items were drawn.
const rendered: string[] = [];

const realTimeout = globalThis.setTimeout;
const tick = async (): Promise<void> => {
  const { promise, resolve } = Promise.withResolvers<void>();
  realTimeout(resolve, 0);
  return promise;
};

const settle = async () => {
  for (let i = 0; i < 10; i++) {
    await tick();
  }
};

// ── a fake animation frame and a fake observer of sizes ───────────────────────

const frames = new Map<number, FrameRequestCallback>();
let nextFrame = 1;
const frame = () => {
  const due = [...frames.values()];
  frames.clear();
  for (const callback of due) {
    callback(performance.now());
  }
};

/** The running test's own signal, which Vitest aborts when its time is up. */
let testSignal: AbortSignal;

/**
 * Lets the window run until `done`: the frames and the timers are the test's, and what the window waits for besides is turns of the event loop. It waits for the condition itself, however many turns that takes: no count of turns and no clock of the machine decides. A window that
 * never reaches it is ended by the test's own timeout, and the signal of the test that asked, which that timeout aborts, ends this loop too: a loop that went on would run the frames and the timers of the next test.
 */
async function until(done: () => boolean, what: string): Promise<void> {
  const signal = testSignal;
  while (!done()) {
    if (signal.aborted) {
      throw new Error(`never: ${what}`);
    }

    await act(async () => {
      frame();
      await vi.advanceTimersByTimeAsync(0);
      await tick();
    });
  }
}

type Change = {
  readonly target: Element;
  readonly borderBoxSize: ReadonlyArray<{ readonly inlineSize: number }>;
  readonly contentRect: { readonly width: number };
};
class Observer {
  static readonly live = new Set<Observer>();
  /** One step of an engine, in its order: what asked for the frame runs, and then each observer is told of the boxes it observes by then, one that it observed anew among them. */
  static step(width: (element: Element) => number | undefined): void {
    frame();
    for (const observer of Observer.live) {
      observer.report(width);
    }
  }

  readonly observed = new Set<Element>();
  constructor(private readonly callback: (changes: Change[]) => void) {
    Observer.live.add(this);
  }

  observe(element: Element): void {
    this.observed.add(element);
  }

  unobserve(element: Element): void {
    this.observed.delete(element);
  }

  /** It observes nothing now, and can observe again. */
  disconnect(): void {
    this.observed.clear();
  }

  private report(width: (element: Element) => number | undefined): void {
    const changes: Change[] = [];
    for (const target of this.observed) {
      const inlineSize = width(target);
      if (inlineSize !== undefined) {
        changes.push({
          target,
          borderBoxSize: [{ inlineSize }],
          contentRect: { width: inlineSize },
        });
      }
    }

    if (changes.length > 0) {
      this.callback(changes);
    }
  }
}

// ── what the contributors' code does ──────────────────────────────────────────

type Live = {
  readonly input: unknown;
  readonly emit: (value: unknown) => void;
  readonly signal: AbortSignal;
};
const live = new Map<string, Live>();
/** What a contributor's module exports: the watch of each item under its id, and the command of an item that carries one under the id and the word Command. */
type Exports = { readonly ids: readonly string[]; readonly commands: readonly string[] };
const modules = new Map<string, Exports>();
const response = (source: string): PromiseLike<string> & { readonly cancel: () => Promise<void> } =>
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
/** What the command of each item did, in the order the runs began, and what it answers. */
const ran: Array<{
  readonly key: string;
  readonly input: unknown;
  readonly context: CommandContextV1;
}> = [];
const answers = new Map<string, () => unknown>();

type Wanted = {
  readonly id: string;
  readonly info?: true;
  readonly hint?: number;
  readonly command?: true;
  readonly opens?: true;
};
/** The view an item opens: an offer of its contributor at the sidebar point of another plugin, whose code nothing here reads. */
const VIEW = { offer: 'panel-view', point: 'owner/sidebar' } as const;
/** A route-less contributor with the items it offers at a bar: the status bar's unless it is said. */
function contributor(
  plugin: string,
  items: readonly Wanted[],
  placement: ItemPlacement = 'status-bar',
): ExtensionSource {
  modules.set(plugin, {
    ids: items.map((item) => item.id),
    commands: items.filter((item) => item.command === true).map((item) => item.id),
  });
  const { hostPoint } = PLACEMENTS[placement];
  const offers: unknown[] = items.map(({ id, info, hint, command, opens }) => ({
    id,
    label: id,
    kind: 'item',
    protocol: hostPoint.protocol,
    requests: [],
    ...(hint === undefined ? {} : { order: hint }),
    ...(info === undefined ? {} : { action: { kind: 'info' } }),
    ...(command === undefined ? {} : { action: { kind: 'command' } }),
    ...(opens === undefined
      ? {}
      : { action: { kind: 'openView', point: VIEW.point, offer: VIEW.offer } }),
  }));
  const bindings: unknown[] = items.map(({ id }) => ({
    offer: id,
    target: `host/${hostPoint.id}`,
  }));
  if (items.some((item) => item.opens !== undefined)) {
    offers.push({
      id: VIEW.offer,
      label: 'Panel',
      kind: 'view',
      protocol: 'owner/panel@1',
      fields: {},
      requests: [],
    });
    bindings.push({ offer: VIEW.offer, target: VIEW.point });
  }

  return {
    id: plugin,
    generation: 'one',
    ordinaryReady: false,
    manifest: JSON.stringify({ schemaVersion: 2, id: plugin, points: [], offers, bindings }),
  };
}

/** A navigation of the window whose sidebar is mounted for the connections `can` says, and that opens a view where it can, while the guard it is given holds. */
function navigationOf(can: (connection: string | undefined) => boolean) {
  const openSidebar = vi.fn<ExtensionMenuNavigation['openSidebar']>(
    (_menu, connection, current) => current() && can(connection),
  );
  const navigation: ExtensionMenuNavigation = {
    canOpenSidebar: (_menu, connection) => can(connection),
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
  return { navigation, openSidebar };
}

// ── the stores the controller reads, and the shell over them ──────────────────

type FakeLayouts = { readonly chrome: ChromeLayoutStore; readonly written: ChromeArrangement[] };

function fakeLayouts(
  initial: readonly ArrangedItem[] = [],
  writable = true,
  top: readonly ArrangedItem[] = [],
): FakeLayouts {
  let state: ChromeLayoutSnapshot = { statusBar: initial, topBar: top, writable };
  const written: ChromeArrangement[] = [];
  const listeners = new Set<() => void>();
  const chrome: ChromeLayoutStore = {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    snapshot: () => state,
    waiting: () => false,
    unreadable: () => false,
    writer: () => (next) => {
      written.push(next);
      state = { ...next, writable: state.writable };
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
  return { chrome, written };
}

const registration: ShellRegistration = { plugin: { name: 'Acme' } };
const PAGES = [
  { title: 'Widgets', icon: 'box', path: ['Acme', 'north', 'Widgets'] },
  { title: 'Gadgets', icon: 'box', path: ['Acme', 'north', 'Gadgets'] },
] as const;
/** The window's plugins: none is installed, so a contributor is called by its id, as the host says it of one it has no name for. */
const plugins: PluginSource = { subscribe: () => () => undefined, getSnapshot: () => [] };

type WindowProps = {
  readonly authority: ExtensionAuthority;
  readonly layouts: FakeLayouts;
  readonly hostItems: HostItemStore;
  readonly tabs: TabsStore;
  readonly notices: Fixture;
  readonly panel?: PanelBindings | undefined;
  /** The window's navigation, which is another with every page: none where the window has none. */
  readonly navigation: ExtensionMenuNavigation | null;
};

/** What the host makes of a window: the gate, and the shell that draws what the gate gives it. */
function Window({ authority, layouts, hostItems, tabs, notices, panel, navigation }: WindowProps) {
  const chrome = useChromeBindings({
    authority,
    layouts,
    hostItems,
    tabs,
    notices: notices.store,
    plugins,
    navigation,
  });
  return (
    <MenuHost>
      <Shell
        registration={registration}
        tabs={tabs}
        renderPage={() => null}
        empty={null}
        chrome={chrome}
        panel={panel}
      />
    </MenuHost>
  );
}

const tabsOf = (): TabsStore =>
  staticTabs(PAGES.map((page) => ({ ...page, context: { plugin: { id: 'acme', name: 'Acme' } } })));

type Options = {
  readonly layout?: readonly ArrangedItem[];
  readonly topLayout?: readonly ArrangedItem[];
  readonly writable?: boolean;
  readonly hostItems?: readonly HostBarSpec[];
  readonly open?: boolean;
  /** The window has a bottom panel, and so its toggle in the status bar: a control of the bar that has the focus. */
  readonly panel?: boolean;
  /** The window's navigation as it is when it opens. */
  readonly navigation?: ExtensionMenuNavigation;
};
type World = {
  readonly authority: ExtensionAuthority;
  readonly layouts: FakeLayouts;
  readonly hostItems: HostItemStore;
  readonly tabs: TabsStore;
  readonly user: UserEvent;
  readonly bar: HTMLElement;
  /** The window's top row. */
  readonly row: HTMLElement;
  /** What the person was told, as the notices hold it: the contributor, the title, the text and the severity of each record. */
  readonly told: () => ReadonlyArray<readonly [string, string, string, string]>;
  /** The window goes to another page: its navigation is another one. */
  readonly navigate: (navigation: ExtensionMenuNavigation | null) => void;
  /** Runs the window's frames and timers, and what they cause: the first paint, a publish. */
  readonly pass: () => Promise<void>;
  readonly emit: (key: string, value: unknown) => Promise<void>;
};

async function mount(sources: readonly ExtensionSource[], options: Options = {}): Promise<World> {
  const authority = new ExtensionAuthority();
  await authority.replaceSources(sources);
  const layouts = fakeLayouts(options.layout, options.writable, options.topLayout);
  const hostItems = createHostItems();
  for (const spec of options.hostItems ?? []) {
    hostItems.set(spec);
  }

  const tabs = tabsOf();
  const notices = makeNotices();
  const panel = options.panel === true ? staticPanel() : undefined;
  const draw = (navigation: ExtensionMenuNavigation | null) => (
    <Window
      authority={authority}
      layouts={layouts}
      hostItems={hostItems}
      tabs={tabs}
      notices={notices}
      panel={panel}
      navigation={navigation}
    />
  );
  const view = render(draw(options.navigation ?? null));
  const navigate = (navigation: ExtensionMenuNavigation | null) => {
    view.rerender(draw(navigation));
  };

  const pass = async () => {
    await act(async () => {
      frame();
      frame();
      await vi.advanceTimersByTimeAsync(300);
      await settle();
    });
  };

  const emit = async (key: string, value: unknown) => {
    await until(() => live.has(key), `a watch of ${key}`);
    await act(async () => {
      live.get(key)?.emit(value);
      await settle();
    });
    await pass();
  };

  const told = () =>
    notices.store.selectors
      .recent()
      .map((record) => [record.source, record.title, record.text, record.severity] as const);
  const world: World = {
    authority,
    layouts,
    hostItems,
    tabs,
    user: userEvent.setup({ delay: null }),
    bar: screen.getByRole('contentinfo', { name: 'Status bar' }),
    row: screen.getByRole('banner', { name: 'Window' }),
    told,
    navigate,
    pass,
    emit,
  };
  if (options.open !== false) {
    await pass();
  }

  return world;
}

let errors: MockInstance<typeof console.error>;

beforeAll(installPopover);
afterAll(teardown);
beforeEach(({ signal }) => {
  testSignal = signal;
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date', 'performance'] });
  frames.clear();
  live.clear();
  ran.length = 0;
  answers.clear();
  chunk.mockClear();
  rendered.length = 0;
  const render_ = PlacementBoundary.prototype.render;
  vi.spyOn(PlacementBoundary.prototype, 'render').mockImplementation(function counted(
    this: PlacementBoundary,
  ): ReactNode {
    const { resetKey } = this.props;
    if (
      typeof resetKey === 'object' &&
      resetKey !== null &&
      'id' in resetKey &&
      typeof resetKey.id === 'string'
    ) {
      rendered.push(resetKey.id);
    }

    return render_.call(this);
  });
  Observer.live.clear();
  // Testing Library's wait for user-event looks for Jest's fake clock to advance it: Vitest's is told in the same words.
  vi.stubGlobal('jest', { advanceTimersByTime: (ms: number) => vi.advanceTimersByTime(ms) });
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
      live.set(`${plugin}/${id}`, { input, emit, signal });
    },
  );
  vi.stubGlobal(
    '__command',
    (plugin: string, id: string, input: unknown, context: CommandContextV1) => {
      const key = `${plugin}/${id}`;
      ran.push({ key, input, context });
      return answers.get(key)?.() ?? { ok: true, message: 'Done' };
    },
  );
  native
    .mockReset()
    .mockImplementation((plugin: string) =>
      response(moduleOf(plugin, modules.get(plugin) ?? { ids: [], commands: [] })),
    );
  errors = vi.spyOn(console, 'error');
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  modules.clear();
  // Nothing here writes to the console but the test that says what it writes.
  expect(errors.mock.calls).toEqual([]);
  errors.mockRestore();
});

const toolbar = (bar: HTMLElement) => within(bar).queryByRole('toolbar', { name: 'Status items' });
/** What each item of the bar is called, in the order the bar draws them. */
const namesOf = (bar: HTMLElement): readonly string[] =>
  [...bar.querySelectorAll('[data-bar-item]')].map(
    (slot) =>
      slot
        .querySelector('[aria-label], [data-ov-part="popover-trigger"]')
        ?.getAttribute('aria-label') ?? '',
  );

describe('the code that draws the items', () => {
  it('is not read before the window has painted, and then, for a bar that has an offer at its point, once: the items draw with their glyph and their text, named by their label and their tip', async () => {
    const world = await mount([contributor('alpha', [{ id: 'jobs' }, { id: 'sync' }])], {
      open: false,
    });
    expect(chunk).not.toHaveBeenCalled();
    expect(native).not.toHaveBeenCalled();
    expect(toolbar(world.bar)).toBeNull();

    await world.pass();
    await world.emit('alpha/jobs', {
      text: '3 running',
      icon: 'activity',
      tone: 'healthy',
      tip: 'In flight',
    });
    await world.emit('alpha/sync', { text: 'idle' });

    const item = within(toolbar(world.bar)!).getByRole('img', {
      name: 'jobs, 3 running, In flight',
    });
    expect(item.textContent).toBe('3 running');
    expect(item.getAttribute('data-tone')).toBe('healthy');
    expect(item.querySelector('[data-ov-glyph]')?.getAttribute('data-ov-glyph')).toBe('activity');
    expect(item.getAttribute('data-ov-tip')).toBe('jobs, 3 running, In flight');
    expect(chunk).toHaveBeenCalledOnce();
  });

  it('is not read for a bar that has nothing at its point, which is drawn exactly as it is without it: no element, no width, no gap and no menu, and no frame or timer is left waiting', async () => {
    const world = await mount([], {});
    await world.pass();
    await world.pass();
    const bare = world.bar.outerHTML;
    expect(world.bar.hasAttribute('data-ov-menu')).toBe(false);
    expect(chunk).not.toHaveBeenCalled();
    expect(native).not.toHaveBeenCalled();
    expect(frames.size).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    cleanup();
    // The same shell with nothing that could be put in a bar: the control.
    render(
      <Shell registration={registration} tabs={tabsOf()} renderPage={() => null} empty={null} />,
    );

    expect(bare).toBe(screen.getByRole('contentinfo', { name: 'Status bar' }).outerHTML);
  });

  it("is read when the host says an item of its own at a bar that had nothing, once, and the item draws: the bar's other parts are the same elements in the same order, as nothing was reserved for it and nothing is built again when it arrives", async () => {
    const world = await mount([], {});
    await world.pass();
    expect(chunk).not.toHaveBeenCalled();
    const before = [...world.bar.children];

    act(() => {
      world.hostItems.set({
        id: 'host/mark',
        point: 'status-bar',
        label: 'mark',
        face: { text: 'Mark' },
      });
    });
    await until(() => namesOf(world.bar).length === 1, 'the item');
    act(() => {
      world.hostItems.set({
        id: 'host/other',
        point: 'status-bar',
        label: 'other',
        face: { text: 'Other' },
      });
    });
    await world.pass();

    expect(namesOf(world.bar)).toEqual(['mark, Mark', 'other, Other']);
    expect(chunk).toHaveBeenCalledOnce();
    const after = [...world.bar.children];
    expect(after.filter((part) => before.includes(part))).toEqual(before);
    expect(after).toHaveLength(before.length + 1);
  });
});

describe('the status bar over the item controller', () => {
  it('draws the items in the order the host says and the person arranged, and none that the person hid', async () => {
    const sources = [
      contributor('alpha', [
        { id: 'jobs', hint: 10 },
        { id: 'sync', hint: 20 },
      ]),
      contributor('beta', [{ id: 'alerts', hint: 30 }]),
    ];
    const world = await mount(sources);
    for (const key of ['alpha/jobs', 'alpha/sync', 'beta/alerts']) {
      await world.emit(key, { text: key });
    }

    expect(namesOf(world.bar)).toEqual([
      'jobs, alpha/jobs',
      'sync, alpha/sync',
      'alerts, beta/alerts',
    ]);

    act(() => {
      world.layouts.chrome.writer()({
        statusBar: [{ id: 'beta/alerts' }, { id: 'alpha/jobs', hidden: true }],
        topBar: [],
      });
    });
    await world.pass();
    expect(namesOf(world.bar)).toEqual(['alerts, beta/alerts', 'sync, alpha/sync']);
  });

  it('hides an item from its own menu, writes the arrangement that keeps every other id, and leaves the focus on the bar', async () => {
    const world = await mount(
      [
        contributor('alpha', [
          { id: 'jobs', hint: 10 },
          { id: 'sync', hint: 20 },
        ]),
      ],
      { layout: [{ id: 'gone/other' }] },
    );
    await world.emit('alpha/jobs', { text: 'one' });
    await world.emit('alpha/sync', { text: 'two' });

    fireEvent.contextMenu(within(world.bar).getByRole('img', { name: 'jobs, one' }), {
      button: 2,
      clientX: 10,
      clientY: 10,
    });
    const menu = screen.getByRole('menu');
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((row) => row.textContent),
    ).toEqual(['Hide', 'Customize layout']);
    await world.user.click(within(menu).getByRole('menuitem', { name: 'Hide' }));
    await world.pass();

    expect(world.layouts.written).toEqual([
      { statusBar: [{ id: 'gone/other' }, { id: 'alpha/jobs', hidden: true }], topBar: [] },
    ]);
    expect(namesOf(world.bar)).toEqual(['sync, two']);
    expect(document.activeElement).toBe(within(world.bar).getByRole('img', { name: 'sync, two' }));
  });

  it("keeps the bar's own menu while every item is hidden, so that they can be brought back, and draws nothing until one is", async () => {
    const world = await mount([contributor('alpha', [{ id: 'jobs' }])], {
      layout: [{ id: 'alpha/jobs', hidden: true }],
    });
    await until(() => world.bar.hasAttribute('data-ov-menu'), "the bar's menu");

    expect(toolbar(world.bar)).toBeNull();
    expect(native).not.toHaveBeenCalled();
    fireEvent.contextMenu(world.bar, { button: 2, clientX: 10, clientY: 10 });
    await world.user.click(
      within(screen.getByRole('menu')).getByRole('menuitem', { name: 'Customize layout' }),
    );
    const box = within(
      screen.getByRole('dialog', { name: 'Customize layout' }),
    ).getByRole<HTMLInputElement>('checkbox');
    expect(box.checked).toBe(false);
    await world.user.click(box);
    await world.pass();

    expect(world.layouts.written).toEqual([{ statusBar: [{ id: 'alpha/jobs' }], topBar: [] }]);
    await world.emit('alpha/jobs', { text: 'back' });
    expect(namesOf(world.bar)).toEqual(['jobs, back']);
  });

  it.each<[string, string, (world: World) => unknown]>([
    [
      'an item of the host',
      'host/mark',
      ({ hostItems }) => {
        hostItems.set({
          id: 'host/mark',
          point: 'status-bar',
          label: 'mark',
          face: { text: 'Mark' },
        });
      },
    ],
    [
      'an offer of a plugin',
      'alpha/jobs',
      async ({ authority }) => authority.replaceSources([contributor('alpha', [{ id: 'jobs' }])]),
    ],
  ])(
    'has its menu when the first thing that comes after it was drawn is %s, which the person hid',
    async (_what, id, come) => {
      // The top row has an item, so both bars are drawn before the status bar has anything.
      const world = await mount([], {
        layout: [{ id, hidden: true }],
        hostItems: [
          { id: 'host/top', point: 'top-bar', label: 'top', face: { icon: 'box', tip: 'Top' } },
        ],
      });
      await until(() => world.row.hasAttribute('data-ov-menu'), "the top row's menu");
      expect(world.bar).not.toHaveAttribute('data-ov-menu');

      await act(async () => {
        await come(world);
      });
      await world.pass();

      expect(toolbar(world.bar)).toBeNull();
      expect(world.bar).toHaveAttribute('data-ov-menu');
    },
  );

  it('opens the tip in a popover for an item that gives information, and Escape gives the focus back to the item', async () => {
    const world = await mount([contributor('alpha', [{ id: 'jobs', info: true }])]);
    await world.emit('alpha/jobs', { text: '3 running', tip: 'Three jobs are running.' });

    const trigger = within(toolbar(world.bar)!).getByRole('button', { name: 'jobs' });
    expect(trigger.getAttribute('aria-describedby')).not.toBeNull();
    await world.user.click(trigger);
    const panel = screen.getByRole('dialog', { name: 'jobs' });
    expect(panel.textContent).toBe('Three jobs are running.');

    await world.user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it('is one Tab stop of a toolbar, and the arrows, Home and End move between the items', async () => {
    const world = await mount([
      contributor('alpha', [
        { id: 'jobs', hint: 10, info: true },
        { id: 'sync', hint: 20 },
      ]),
      contributor('beta', [{ id: 'alerts', hint: 30 }]),
    ]);
    for (const key of ['alpha/jobs', 'alpha/sync', 'beta/alerts']) {
      await world.emit(key, { text: key, tip: `The ${key}` });
    }

    const items = [
      ...toolbar(world.bar)!.querySelectorAll<HTMLElement>('button, [data-roving-item]'),
    ];
    expect(items.map((item) => item.getAttribute('tabindex'))).toEqual(['0', '-1', '-1']);

    await world.user.tab();
    await world.user.tab();
    await world.user.tab();
    await world.user.tab();
    // Tab goes through the bar one control at a time; the items hold one stop between them.
    const stops = [
      ...world.bar.querySelectorAll<HTMLElement>('[tabindex="0"], button:not([tabindex="-1"])'),
    ].filter((element) => toolbar(world.bar)!.contains(element));
    expect(stops).toHaveLength(1);

    items[0].focus();
    await world.user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(items[1]);
    await world.user.keyboard('{End}');
    expect(document.activeElement).toBe(items[2]);
    await world.user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(items[2]);
    await world.user.keyboard('{Home}');
    expect(document.activeElement).toBe(items[0]);
    await world.user.keyboard('{Enter}');
    expect(screen.getByRole('dialog', { name: 'jobs' })).toBeTruthy();
  });

  it("keeps the place of an item that failed and draws the kit's dash with the host's sentence, and the others are as they were", async () => {
    const world = await mount([
      contributor('alpha', [
        { id: 'jobs', hint: 10 },
        { id: 'sync', hint: 20 },
      ]),
    ]);
    await world.emit('alpha/jobs', { text: 'fine' });
    errors.mockImplementation(() => undefined);
    await world.emit('alpha/sync', { text: 'x'.repeat(49) });

    const failed = toolbar(world.bar)!.querySelector<HTMLElement>('[data-failed]')!;
    expect(failed.getAttribute('aria-label')).toBe('sync, Information unavailable.');
    expect(failed.getAttribute('data-ov-tip')).toBe('Information unavailable.');
    expect(failed.textContent).toBe('—');
    expect(namesOf(world.bar)).toEqual(['jobs, fine', 'sync, Information unavailable.']);
    expect(errors.mock.calls.map(([first]) => first)).toEqual([
      '[extensions] alpha/sync at host/status-bar',
    ]);
    errors.mockReset();
  });

  it('takes the items that do not fit into More from the end, and a choice in its menu does what pressing the item does', async () => {
    vi.stubGlobal('ResizeObserver', Observer);
    const run = vi.fn();
    const world = await mount(
      [
        contributor('alpha', [
          { id: 'jobs', hint: 10 },
          { id: 'sync', hint: 20 },
        ]),
        contributor('beta', [{ id: 'alerts', hint: 30, info: true }]),
      ],
      {
        hostItems: [
          {
            id: 'host/mark',
            point: 'status-bar',
            label: 'mark',
            order: 40,
            face: { text: 'Mark' },
            press: { kind: 'press', run },
          },
        ],
      },
    );
    for (const key of ['alpha/jobs', 'alpha/sync', 'beta/alerts']) {
      await world.emit(key, { text: key.split('/')[1], tip: `The ${key.split('/')[1] ?? ''}` });
    }

    // Four items of 100 px, More of 40 and a path of 160 at least: with 40 px of path left, the room for the group is 292 px, which holds two items and More. The browser reports each box when it changes, and again after the bar was made again.
    const widths =
      (path: number, group: number) =>
      (element: Element): number | undefined => {
        if (element.matches('nav')) {
          return path;
        }

        return element.matches('[data-shell-part="barGroup"]')
          ? group
          : element.matches('[data-bar-more]')
            ? 40
            : 100;
      };

    const report = (path: number, group: number) => {
      act(() => {
        Observer.step(widths(path, group));
      });
    };

    report(40, 4 * 100 + 3 * 4);
    report(204, 2 * 100 + 4 + 4 + 40);
    expect(namesOf(world.bar)).toEqual(['jobs, jobs, The jobs', 'sync, sync, The sync']);

    const more = within(toolbar(world.bar)!).getByRole('button', { name: 'More' });
    await world.user.click(more);
    const menu = screen.getByRole('menu');
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((row) => row.textContent),
    ).toEqual(['alertsalerts', 'Markmark']);
    await world.user.click(within(menu).getByRole('menuitem', { name: /Mark/ }));
    expect(run).toHaveBeenCalledOnce();

    await world.user.click(more);
    await world.user.click(
      within(screen.getByRole('menu')).getByRole('menuitem', { name: /alerts/ }),
    );
    expect(screen.getByRole('dialog', { name: 'alerts' }).textContent).toBe('The alerts');

    // The window widens: everything fits again, More goes, and the items are as they were.
    report(400, 2 * 100 + 4 + 4 + 40);
    expect(namesOf(world.bar)).toHaveLength(4);
    expect(within(toolbar(world.bar)!).queryByRole('button', { name: 'More' })).toBeNull();
  });

  it('takes an item that throws while it draws, and nothing else, and says so', async () => {
    const world = await mount([contributor('alpha', [{ id: 'jobs', hint: 10 }])], {
      hostItems: [
        {
          id: 'host/panel',
          point: 'status-bar',
          label: 'panel',
          order: 20,
          face: { icon: 'bell', text: 'Panel' },
          press: { kind: 'popover', content: <Throws /> },
        },
      ],
    });
    await world.emit('alpha/jobs', { text: 'fine' });
    errors.mockImplementation(() => undefined);

    await world.user.click(within(world.bar).getByRole('button', { name: 'panel' }));
    const said = errors.mock.calls.filter(
      ([first]) => first === '[placements] host/panel at status-bar failed to render',
    );
    expect(said).toHaveLength(1);
    expect(toolbar(world.bar)!.querySelector('[data-failed]')?.getAttribute('aria-label')).toBe(
      'panel, Information unavailable.',
    );
    expect(namesOf(world.bar)).toEqual(['jobs, fine', 'panel, Information unavailable.']);
    errors.mockReset();
  });

  it('draws again only the item that changed: not the others, and no item when the tab changes and the facts do not', async () => {
    const world = await mount([
      contributor('alpha', [
        { id: 'jobs', hint: 10 },
        { id: 'sync', hint: 20 },
      ]),
    ]);
    await world.emit('alpha/jobs', { text: 'one' });
    await world.emit('alpha/sync', { text: 'two' });

    rendered.length = 0;
    await world.emit('alpha/jobs', { text: 'three' });
    expect(rendered).toEqual(['alpha/jobs']);

    rendered.length = 0;
    act(() => {
      world.tabs.goto(2);
    });
    await world.pass();
    // The path is drawn for the new page, and no item is drawn again.
    expect(
      within(world.bar).getByRole('navigation', { name: 'Current resource' }).textContent,
    ).toContain('Gadgets');
    expect(rendered).toEqual([]);
    expect(namesOf(world.bar)).toEqual(['jobs, three', 'sync, two']);
  });

  it('draws a host item among the offers by the same order, and a press on it runs what it says', async () => {
    const run = vi.fn();
    const world = await mount([contributor('alpha', [{ id: 'jobs', hint: 10 }])], {
      hostItems: [
        {
          id: 'host/mark',
          point: 'status-bar',
          label: 'mark',
          order: 0,
          face: { text: 'Mark', busy: true },
          press: { kind: 'press', run },
        },
      ],
    });
    await world.emit('alpha/jobs', { text: 'fine' });

    expect(namesOf(world.bar)).toEqual(['mark, Mark', 'jobs, fine']);
    const mark = within(world.bar).getByRole('button', { name: 'mark, Mark' });
    expect(mark.getAttribute('data-busy')).toBe('true');
    await world.user.click(mark);
    expect(run).toHaveBeenCalledOnce();
  });

  it('presses an item that carries a command: the click reaches the command once, the item shows that it is busy while it runs, a second click meanwhile does nothing, and the person is told what came of it', async () => {
    const world = await mount([contributor('alpha', [{ id: 'sweep', command: true }])]);
    const finish = Promise.withResolvers<unknown>();
    answers.set('alpha/sweep', async () => finish.promise);
    await world.emit('alpha/sweep', { text: 'Sweep', icon: 'activity' });

    const button = within(toolbar(world.bar)!).getByRole('button', { name: 'sweep, Sweep' });
    expect(button.getAttribute('aria-busy')).toBeNull();
    expect(button.getAttribute('data-busy')).toBeNull();
    await world.user.click(button);
    await until(() => ran.length === 1, 'the command to begin');
    await until(() => button.getAttribute('aria-busy') === 'true', 'the busy mark');
    expect(button.getAttribute('data-busy')).toBe('true');
    // The command was handed what the item asked for, nothing of the tab, and the person has not been told yet.
    expect(ran.map(({ key, input }) => [key, input])).toEqual([['alpha/sweep', {}]]);
    expect(world.told()).toEqual([]);

    await world.user.click(button);
    await world.pass();
    expect(ran).toHaveLength(1);

    await act(async () => {
      finish.resolve({ ok: true, message: 'Swept.' });
      await settle();
    });
    await until(() => world.told().length === 1, 'the notice');
    expect(world.told()).toEqual([['alpha', 'sweep', 'Swept.', 'info']]);
    await until(() => button.getAttribute('aria-busy') === null, 'the item to be free');
    expect(button.getAttribute('data-busy')).toBeNull();
    expect(ran).toHaveLength(1);

    // Free again: a press runs it again.
    await world.user.click(button);
    await until(() => ran.length === 2, 'the next run');
  });

  it('presses an item that opens a view where the window has somewhere to open it, and is a mark where it has none: the click opens the view for the connection of the tab, and a page with another sidebar makes it a mark and back', async () => {
    const mounted = navigationOf((connection) => connection === undefined);
    const world = await mount([contributor('alpha', [{ id: 'tools', opens: true }])], {
      navigation: mounted.navigation,
    });
    await world.emit('alpha/tools', { text: 'Tools', icon: 'activity' });

    const items = () => within(toolbar(world.bar)!);
    await world.user.click(items().getByRole('button', { name: 'tools, Tools' }));
    // The tab on screen has no connection, and says so; nothing ran and nobody is told: opening a view is the window's navigation, and the code of the view is read when the person is there.
    expect(mounted.openSidebar).toHaveBeenCalledOnce();
    expect(mounted.openSidebar).toHaveBeenCalledWith(
      expect.objectContaining({ offer: 'alpha/tools', point: 'host/status-bar' }),
      undefined,
      expect.any(Function),
    );
    expect(world.told()).toEqual([]);
    expect(native).toHaveBeenCalledTimes(1);
    expectNoProse(world.bar, { tips: true });

    world.navigate(navigationOf(() => false).navigation);
    await world.pass();
    expect(items().queryByRole('button', { name: 'tools, Tools' })).toBeNull();
    expect(
      items().getByRole('img', { name: 'tools, Tools' }).hasAttribute('data-roving-item'),
    ).toBe(true); // Still a stop of the toolbar: what the eye reads, the keyboard reaches.
    expectNoProse(world.bar, { tips: true });

    world.navigate(mounted.navigation);
    await world.pass();
    expect(items().getByRole('button', { name: 'tools, Tools' })).toBeTruthy();
  });

  it("opens the list of Customize layout from the bar's own menu with every item, the hidden ones too, and writes what is chosen", async () => {
    const world = await mount(
      [
        contributor('alpha', [
          { id: 'jobs', hint: 10 },
          { id: 'sync', hint: 20 },
        ]),
      ],
      { layout: [{ id: 'alpha/sync', hidden: true }] },
    );
    await world.emit('alpha/jobs', { text: 'one' });

    fireEvent.contextMenu(world.bar, { button: 2, clientX: 10, clientY: 10 });
    expect(
      within(screen.getByRole('menu'))
        .getAllByRole('menuitem')
        .map((row) => row.textContent),
    ).toEqual(['Customize layout']);
    await world.user.click(
      within(screen.getByRole('menu')).getByRole('menuitem', { name: 'Customize layout' }),
    );

    const list = screen.getByRole('dialog', { name: 'Customize layout' });
    const boxes = within(list).getAllByRole<HTMLInputElement>('checkbox');
    expect(boxes.map((box) => [box.closest('label')?.textContent, box.checked])).toEqual([
      ['jobs', true],
      ['sync', false],
    ]);

    await world.user.click(boxes[1]);
    await world.pass();
    expect(world.layouts.written).toEqual([
      { statusBar: [{ id: 'alpha/jobs' }, { id: 'alpha/sync' }], topBar: [] },
    ]);
    await world.emit('alpha/sync', { text: 'two' });
    expect(namesOf(world.bar)).toEqual(['jobs, one', 'sync, two']);

    await world.user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('lists what the window itself offers in Customize layout among the items of plugins, and hides it as one of them', async () => {
    const world = await mount([contributor('zeta', [{ id: 'jobs' }])]);
    const stop = offerBars(world.authority, {
      status: {
        beacon: {
          title: 'Beacon',
          watch: (emit) => {
            emit({ text: 'on' });
          },
        },
      },
    });
    await world.pass();
    await world.emit('zeta/jobs', { text: 'one' });
    expect(namesOf(world.bar)).toEqual(['Beacon, on', 'jobs, one']);

    fireEvent.contextMenu(world.bar, { button: 2, clientX: 10, clientY: 10 });
    await world.user.click(
      within(screen.getByRole('menu')).getByRole('menuitem', { name: 'Customize layout' }),
    );
    const boxes = within(
      screen.getByRole('dialog', { name: 'Customize layout' }),
    ).getAllByRole<HTMLInputElement>('checkbox');
    expect(boxes.map((box) => box.closest('label')?.textContent)).toEqual(['Beacon', 'jobs']);

    await world.user.click(boxes[0]);
    await world.pass();
    expect(world.layouts.written).toEqual([
      { statusBar: [{ id: 'host/beacon', hidden: true }, { id: 'zeta/jobs' }], topBar: [] },
    ]);
    expect(namesOf(world.bar)).toEqual(['jobs, one']);
    stop();
  });

  it('lists the items in Customize layout and changes nothing, with the reason, while the choices cannot be kept', async () => {
    const world = await mount([contributor('alpha', [{ id: 'jobs' }])], { writable: false });
    await world.emit('alpha/jobs', { text: 'one' });

    fireEvent.contextMenu(within(world.bar).getByRole('img', { name: 'jobs, one' }), {
      button: 2,
      clientX: 10,
      clientY: 10,
    });
    const rows = within(screen.getByRole('menu')).getAllByRole('menuitem');
    expect(rows.map((row) => [row.textContent, row.getAttribute('aria-disabled')])).toEqual([
      ['Hide', 'true'],
      ['Customize layout', null],
    ]);
    await world.user.click(rows[1]);

    const list = screen.getByRole('dialog', { name: 'Customize layout' });
    expect(list.textContent).toContain('Layout choices are loading');
    await world.user.click(within(list).getByRole('checkbox'));
    expect(world.layouts.written).toEqual([]);
  });

  it('says no sentence in any state: empty, with items, failed, busy, overflowed, with a menu and a popover open', async () => {
    vi.stubGlobal('ResizeObserver', Observer);
    const world = await mount(
      [
        contributor('alpha', [
          { id: 'jobs', hint: 10, info: true },
          { id: 'sync', hint: 20 },
        ]),
        contributor('beta', [{ id: 'alerts', hint: 30 }]),
      ],
      { open: false },
    );
    const check = () => {
      expectNoProse(world.bar, { tips: true });
    };

    check();
    await world.pass();
    check();

    await world.emit('alpha/jobs', {
      text: '3 running',
      tip: 'Three jobs are running right now.',
      icon: 'activity',
      tone: 'attention',
      busy: true,
    });
    await world.emit('alpha/sync', {
      text: 'A long sentence that a plugin says here',
      tip: 'It says it in many words, and the bar does not count them.',
    });
    errors.mockImplementation(() => undefined);
    await world.emit('beta/alerts', { text: 'x'.repeat(49) });
    check();

    act(() => {
      Observer.step((element) =>
        element.matches('nav') ? 60 : element.matches('[data-shell-part="barGroup"]') ? 316 : 100,
      );
    });
    expect(within(toolbar(world.bar)!).getByRole('button', { name: 'More' })).toBeTruthy();
    check();

    fireEvent.contextMenu(world.bar, { button: 2, clientX: 10, clientY: 10 });
    expectNoProse(screen.getByRole('menu'), { tips: true });
    await world.user.keyboard('{Escape}');

    await world.user.click(within(toolbar(world.bar)!).getByRole('button', { name: 'jobs' }));
    expectNoProse(screen.getByRole('dialog', { name: 'jobs' }), { tips: true });
    check();
    errors.mockReset();
  });
});

const TOP = 'top-bar';
const topToolbar = (row: HTMLElement) =>
  within(row).queryByRole('toolbar', { name: 'Top bar items' });
/** What each child of the top row is, by the part it says it is, else its role, else its tag. */
const partsOf = (row: HTMLElement): readonly string[] =>
  [...row.children].map(
    (child) =>
      child.getAttribute('data-shell-part') ??
      child.getAttribute('role') ??
      child.tagName.toLowerCase(),
  );

describe('the top row over the item controller', () => {
  it('is the row it is without them for a top bar that has nothing at its point, though the window has read the code for the status bar: no element, no width, no gap and no menu', async () => {
    const world = await mount([contributor('alpha', [{ id: 'jobs' }])]);
    await world.emit('alpha/jobs', { text: 'one' });

    expect(chunk).toHaveBeenCalledOnce();
    expect(topToolbar(world.row)).toBeNull();
    expect(world.row.hasAttribute('data-ov-menu')).toBe(false);
    expect(partsOf(world.row)).toEqual(['group', 'div', 'div', 'scopeTrack', 'actions']);
  });

  it('is read for an offer at the top bar alone, once, and draws it between the scope and the window actions as one toolbar named Top bar items: a glyph in a square, with its tone and its count', async () => {
    const world = await mount([contributor('alpha', [{ id: 'alerts' }], TOP)], { open: false });
    expect(chunk).not.toHaveBeenCalled();
    expect(native).not.toHaveBeenCalled();
    expect(partsOf(world.row)).toEqual(['group', 'div', 'div', 'scopeTrack', 'actions']);

    await world.pass();
    await world.emit('alpha/alerts', { icon: 'bell', tip: '3 firing', tone: 'error', count: 3 });

    expect(chunk).toHaveBeenCalledOnce();
    expect(partsOf(world.row)).toEqual([
      'group',
      'div',
      'div',
      'scopeTrack',
      'barGroup',
      'actions',
    ]);
    const item = within(topToolbar(world.row)!).getByRole('img', { name: 'alerts, 3 firing, 3' });
    expect(item.getAttribute('data-tone')).toBe('error');
    expect(item.getAttribute('data-ov-tip')).toBe('alerts, 3 firing, 3');
    expect(item.querySelector('[data-ov-glyph]')?.getAttribute('data-ov-glyph')).toBe('bell');
    expect(item.querySelector('[data-ov-glyph]')?.getAttribute('data-ov-size')).toBe('20');
    expect(item.querySelector('[data-ov-part="count-box"]')?.textContent).toBe('3');

    // A count of 0 draws no badge and says nothing of itself.
    await world.emit('alpha/alerts', { icon: 'bell', tip: 'All clear', count: 0 });
    const clear = within(topToolbar(world.row)!).getByRole('img', { name: 'alerts, All clear' });
    expect(clear.querySelector('[data-ov-part="count-box"]')).toBeNull();
  });

  it('draws at most two items and puts the rest in More, whatever room the row has, and a choice in More does what pressing the item does', async () => {
    const world = await mount([
      contributor('alpha', [{ id: 'jobs', info: true }], TOP),
      contributor('beta', [{ id: 'alerts', info: true }], TOP),
      contributor('gamma', [{ id: 'audit', info: true }], TOP),
    ]);
    for (const key of ['alpha/jobs', 'beta/alerts', 'gamma/audit']) {
      await world.emit(key, { icon: 'bell', tip: `The ${key.split('/')[1] ?? ''}` });
    }

    expect(namesOf(world.row)).toEqual(['jobs', 'alerts']);
    const more = within(topToolbar(world.row)!).getByRole('button', { name: 'More' });
    await world.user.click(more);
    const rows = within(screen.getByRole('menu')).getAllByRole('menuitem');
    expect(
      rows.map((row) => [
        row.textContent,
        row.querySelector('[data-ov-glyph]')?.getAttribute('data-ov-glyph'),
      ]),
    ).toEqual([['audit', 'bell']]);
    await world.user.click(rows[0]);
    expect(screen.getByRole('dialog', { name: 'audit' }).textContent).toBe('The audit');
  });

  it('lets the drag lane keep its floor: the items take its width, and where it would fall under it none stands and all are in More', async () => {
    vi.stubGlobal('ResizeObserver', Observer);
    const world = await mount([
      contributor('alpha', [{ id: 'jobs' }], TOP),
      contributor('beta', [{ id: 'alerts' }], TOP),
    ]);
    for (const key of ['alpha/jobs', 'beta/alerts']) {
      await world.emit(key, { icon: 'bell', tip: `The ${key.split('/')[1] ?? ''}` });
    }

    // Each box is 30 px, 4 px apart. The browser reports the lane and the group when they change, and the lane is what is left of the row: it keeps 48 px, and an item never counts on the pixel after them.
    const report = (lane: number, group: number) => {
      act(() => {
        Observer.step((element) =>
          element.matches('[data-shell-part="dragLane"]')
            ? lane
            : element.matches('[data-shell-part="barGroup"]')
              ? group
              : 30,
        );
      });
    };

    const more = () => within(topToolbar(world.row)!).queryByRole('button', { name: 'More' });
    report(120, 2 * 30 + 4);
    expect(namesOf(world.row)).toHaveLength(2);
    expect(more()).toBeNull();

    // The window narrows: the lane would fall under its floor with two, and with one beside More. The browser reports the box of More when it is first drawn, so the bar settles in two reports.
    report(40, 2 * 30 + 4);
    report(40, 30 + 4 + 30);
    expect(namesOf(world.row)).toEqual([]);
    expect(more()).not.toBeNull();
    report(60, 30);
    expect(namesOf(world.row)).toEqual([]);

    // It widens: both stand again.
    report(200, 30);
    expect(namesOf(world.row)).toHaveLength(2);
    expect(more()).toBeNull();
  });

  it("hides an item from its own menu and writes the top bar's arrangement alone: every id it held stays, and the status bar's is as it was", async () => {
    const world = await mount(
      [
        contributor('alpha', [{ id: 'jobs', hint: 10 }], TOP),
        contributor('beta', [{ id: 'alerts', hint: 20 }], TOP),
      ],
      { layout: [{ id: 'keep/status' }], topLayout: [{ id: 'gone/other' }] },
    );
    await world.emit('alpha/jobs', { icon: 'bell', tip: 'one' });
    await world.emit('beta/alerts', { icon: 'bell', tip: 'two' });

    fireEvent.contextMenu(within(world.row).getByRole('img', { name: 'jobs, one' }), {
      button: 2,
      clientX: 10,
      clientY: 10,
    });
    const menu = screen.getByRole('menu');
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((row) => row.textContent),
    ).toEqual(['Hide', 'Customize layout']);
    await world.user.click(within(menu).getByRole('menuitem', { name: 'Hide' }));
    await world.pass();

    expect(world.layouts.written).toEqual([
      {
        statusBar: [{ id: 'keep/status' }],
        topBar: [{ id: 'gone/other' }, { id: 'alpha/jobs', hidden: true }],
      },
    ]);
    expect(namesOf(world.row)).toEqual(['alerts, two']);
    expect(document.activeElement).toBe(
      within(world.row).getByRole('img', { name: 'alerts, two' }),
    );
  });

  it("opens the list of Customize layout from the row's own menu, over every item of the top bar and the hidden ones too, and writes what is chosen", async () => {
    const world = await mount(
      [
        contributor('alpha', [{ id: 'jobs', hint: 10 }], TOP),
        contributor('beta', [{ id: 'alerts', hint: 20 }], TOP),
      ],
      { topLayout: [{ id: 'beta/alerts', hidden: true }] },
    );
    await world.emit('alpha/jobs', { icon: 'bell', tip: 'one' });

    fireEvent.contextMenu(world.row.querySelector('[data-shell-part="dragLane"]')!, {
      button: 2,
      clientX: 10,
      clientY: 10,
    });
    expect(
      within(screen.getByRole('menu'))
        .getAllByRole('menuitem')
        .map((row) => row.textContent),
    ).toEqual(['Customize layout']);
    await world.user.click(
      within(screen.getByRole('menu')).getByRole('menuitem', { name: 'Customize layout' }),
    );

    const list = screen.getByRole('dialog', { name: 'Customize layout' });
    const boxes = within(list).getAllByRole<HTMLInputElement>('checkbox');
    expect(boxes.map((box) => [box.closest('label')?.textContent, box.checked])).toEqual([
      ['jobs', true],
      ['alerts', false],
    ]);
    await world.user.click(boxes[1]);
    await world.pass();

    expect(world.layouts.written).toEqual([
      { statusBar: [], topBar: [{ id: 'alpha/jobs' }, { id: 'beta/alerts' }] },
    ]);
    await world.emit('beta/alerts', { icon: 'bell', tip: 'two' });
    expect(namesOf(world.row)).toEqual(['jobs, one', 'alerts, two']);
  });

  it('opens the tip in a popover for an item that gives information, and Escape gives the focus back to the item', async () => {
    const world = await mount([contributor('alpha', [{ id: 'jobs', info: true }], TOP)]);
    await world.emit('alpha/jobs', { icon: 'activity', tip: 'Three jobs are running.', count: 3 });

    const trigger = within(topToolbar(world.row)!).getByRole('button', { name: 'jobs' });
    expect(trigger.getAttribute('aria-describedby')).not.toBeNull();
    await world.user.click(trigger);
    expect(screen.getByRole('dialog', { name: 'jobs' }).textContent).toBe(
      'Three jobs are running.',
    );

    await world.user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it('is one Tab stop of a toolbar, and the arrows, Home and End move between the items', async () => {
    const world = await mount([
      contributor('alpha', [{ id: 'jobs', hint: 10, info: true }], TOP),
      contributor('beta', [{ id: 'alerts', hint: 20 }], TOP),
    ]);
    await world.emit('alpha/jobs', { icon: 'bell', tip: 'one' });
    await world.emit('beta/alerts', { icon: 'bell', tip: 'two' });

    const items = [
      ...topToolbar(world.row)!.querySelectorAll<HTMLElement>('button, [data-roving-item]'),
    ];
    expect(items.map((item) => item.getAttribute('tabindex'))).toEqual(['0', '-1']);
    items[0].focus();
    await world.user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(items[1]);
    await world.user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(items[1]);
    await world.user.keyboard('{Home}');
    expect(document.activeElement).toBe(items[0]);
    await world.user.keyboard('{End}');
    expect(document.activeElement).toBe(items[1]);
    await world.user.keyboard('{Home}{Enter}');
    expect(screen.getByRole('dialog', { name: 'jobs' })).toBeTruthy();
  });

  it("keeps the place of an item that failed and draws the kit's dash with the host's sentence, and the others are as they were", async () => {
    const world = await mount([
      contributor('alpha', [{ id: 'jobs' }], TOP),
      contributor('beta', [{ id: 'alerts' }], TOP),
    ]);
    await world.emit('alpha/jobs', { icon: 'bell', tip: 'fine' });
    errors.mockImplementation(() => undefined);
    await world.emit('beta/alerts', { icon: 'not a glyph', tip: 'x' });

    const failed = topToolbar(world.row)!.querySelector<HTMLElement>('[data-failed]')!;
    expect(failed.getAttribute('aria-label')).toBe('alerts, Information unavailable.');
    expect(failed.textContent).toBe('—');
    expect(namesOf(world.row)).toEqual(['jobs, fine', 'alerts, Information unavailable.']);
    expect(errors.mock.calls.map(([first]) => first)).toEqual([
      '[extensions] beta/alerts at host/top-bar',
    ]);
    errors.mockReset();
  });

  it('presses an item that carries a command: it runs once, the item shows that it is busy while it runs, a second press meanwhile does nothing, and the person is told what came of it', async () => {
    const world = await mount([contributor('alpha', [{ id: 'sweep', command: true }], TOP)]);
    const finish = Promise.withResolvers<unknown>();
    answers.set('alpha/sweep', async () => finish.promise);
    await world.emit('alpha/sweep', { icon: 'activity', tip: 'Sweep' });

    const button = within(topToolbar(world.row)!).getByRole('button', { name: 'sweep, Sweep' });
    await world.user.click(button);
    await until(() => ran.length === 1, 'the command to begin');
    await until(() => button.getAttribute('aria-busy') === 'true', 'the busy mark');
    expect(button.getAttribute('data-busy')).toBe('true');
    expect(world.told()).toEqual([]);

    await world.user.click(button);
    await world.pass();
    expect(ran).toHaveLength(1);

    await act(async () => {
      finish.resolve({ ok: true, message: 'Swept.' });
      await settle();
    });
    await until(() => world.told().length === 1, 'the notice');
    expect(world.told()).toEqual([['alpha', 'sweep', 'Swept.', 'info']]);
    await until(() => button.getAttribute('aria-busy') === null, 'the item to be free');
  });

  it('presses an item that opens a view where the window has somewhere to open it, and is a mark where it has none: the click opens the view for the connection of the tab, and a page with another sidebar makes it a mark and back', async () => {
    const mounted = navigationOf((connection) => connection === undefined);
    const world = await mount([contributor('alpha', [{ id: 'tools', opens: true }], TOP)], {
      navigation: mounted.navigation,
    });
    await world.emit('alpha/tools', { icon: 'activity', tip: 'Tools' });

    const items = () => within(topToolbar(world.row)!);
    await world.user.click(items().getByRole('button', { name: 'tools, Tools' }));
    expect(mounted.openSidebar).toHaveBeenCalledOnce();
    expect(mounted.openSidebar).toHaveBeenCalledWith(
      expect.objectContaining({ offer: 'alpha/tools', point: 'host/top-bar' }),
      undefined,
      expect.any(Function),
    );
    expect(world.told()).toEqual([]);
    expect(native).toHaveBeenCalledTimes(1);

    world.navigate(navigationOf(() => false).navigation);
    await world.pass();
    expect(items().queryByRole('button', { name: 'tools, Tools' })).toBeNull();
    expect(
      items().getByRole('img', { name: 'tools, Tools' }).hasAttribute('data-roving-item'),
    ).toBe(true);
    const group = world.row.querySelector<HTMLElement>('[data-shell-part="barGroup"]')!;
    expectNoProse(group, { tips: true });

    world.navigate(mounted.navigation);
    await world.pass();
    expect(items().getByRole('button', { name: 'tools, Tools' })).toBeTruthy();
    expectNoProse(group, { tips: true });
  });

  it('draws again only the item that changed, and none when the tab changes and the facts do not', async () => {
    const world = await mount([
      contributor('alpha', [{ id: 'jobs', hint: 10 }], TOP),
      contributor('beta', [{ id: 'alerts', hint: 20 }], TOP),
    ]);
    await world.emit('alpha/jobs', { icon: 'bell', tip: 'one' });
    await world.emit('beta/alerts', { icon: 'bell', tip: 'two' });

    rendered.length = 0;
    await world.emit('alpha/jobs', { icon: 'bell', tip: 'three' });
    expect(rendered).toEqual(['alpha/jobs']);

    rendered.length = 0;
    act(() => {
      world.tabs.goto(2);
    });
    await world.pass();
    expect(rendered).toEqual([]);
    expect(namesOf(world.row)).toEqual(['jobs, three', 'alerts, two']);
  });

  it('says no sentence in any state: empty, with items, failed, busy, overflowed, with a menu and a popover open', async () => {
    vi.stubGlobal('ResizeObserver', Observer);
    const world = await mount(
      [
        contributor('alpha', [{ id: 'jobs', hint: 10, info: true }], TOP),
        contributor('beta', [{ id: 'alerts', hint: 20 }], TOP),
        contributor('gamma', [{ id: 'audit', hint: 30 }], TOP),
      ],
      { open: false },
    );
    // What the row draws besides the items is the window's own (the tips of Back and Forward say why they cannot go): the items are the group.
    const check = () => {
      const group = world.row.querySelector<HTMLElement>('[data-shell-part="barGroup"]');
      if (group !== null) {
        expectNoProse(group, { tips: true });
      }
    };

    check();
    await world.pass();
    check();

    await world.emit('alpha/jobs', {
      icon: 'activity',
      tone: 'attention',
      tip: 'Three jobs are running right now.',
      count: 99,
    });
    await world.emit('beta/alerts', {
      icon: 'bell',
      tip: 'It says it in many words, and the bar does not count them.',
    });
    errors.mockImplementation(() => undefined);
    await world.emit('gamma/audit', { icon: 'not a glyph', tip: 'x' });
    check();

    expect(within(topToolbar(world.row)!).getByRole('button', { name: 'More' })).toBeTruthy();
    check();

    fireEvent.contextMenu(world.row.querySelector('[data-shell-part="dragLane"]')!, {
      button: 2,
      clientX: 10,
      clientY: 10,
    });
    expectNoProse(screen.getByRole('menu'), { tips: true });
    await world.user.keyboard('{Escape}');

    await world.user.click(within(topToolbar(world.row)!).getByRole('button', { name: 'jobs' }));
    expectNoProse(screen.getByRole('dialog', { name: 'jobs' }), { tips: true });
    check();
    errors.mockReset();
  });
});

describe('the way to Customize layout by keyboard', () => {
  it('is the menu key on a control of the status bar, while every item is hidden: the bar keeps its menu, and the focus goes back to the control when the list closes', async () => {
    const world = await mount([contributor('alpha', [{ id: 'jobs' }])], {
      layout: [{ id: 'alpha/jobs', hidden: true }],
      panel: true,
    });
    await until(() => world.bar.hasAttribute('data-ov-menu'), "the bar's menu");
    expect(toolbar(world.bar)).toBeNull();

    const control = panelSwitch();
    control.focus();
    fireEvent.keyDown(control, { key: 'ContextMenu' });
    expect(
      within(screen.getByRole('menu'))
        .getAllByRole('menuitem')
        .map((row) => row.textContent),
    ).toEqual(['Customize layout']);
    await world.user.click(
      within(screen.getByRole('menu')).getByRole('menuitem', { name: 'Customize layout' }),
    );
    expect(
      within(screen.getByRole('dialog', { name: 'Customize layout' })).getByRole('checkbox'),
    ).toBeTruthy();

    await world.user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(control);
  });

  it('is the menu key on a control of the top row, while every item is hidden: the row keeps its menu, and the focus goes back to the control when the list closes', async () => {
    const world = await mount([contributor('alpha', [{ id: 'alerts' }], TOP)], {
      topLayout: [{ id: 'alpha/alerts', hidden: true }],
    });
    await until(() => world.row.hasAttribute('data-ov-menu'), "the row's menu");
    expect(topToolbar(world.row)).toBeNull();
    expect(native).not.toHaveBeenCalled();

    const control = within(world.row).getByRole('button', { name: 'Back' });
    control.focus();
    fireEvent.keyDown(control, { key: 'F10', shiftKey: true });
    expect(
      within(screen.getByRole('menu'))
        .getAllByRole('menuitem')
        .map((row) => row.textContent),
    ).toEqual(['Customize layout']);
    await world.user.click(
      within(screen.getByRole('menu')).getByRole('menuitem', { name: 'Customize layout' }),
    );
    expect(
      within(screen.getByRole('dialog', { name: 'Customize layout' })).getByRole('checkbox'),
    ).toBeTruthy();

    await world.user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(control);
  });
});

/** An item's popover content that fails while it is drawn. */
function Throws(): never {
  throw new Error('It cannot be drawn.');
}
