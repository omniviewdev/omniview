import { ThemeProvider } from '@omniviewdev/kit';
import { BodyFrame, statusBarText } from '../testing';
import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  within,
} from '@testing-library/react';
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type Mock,
} from 'vitest';
import { createPanelStore, type PanelStore, type Session } from '../../core/panel';
import { installPopover, teardown } from '../../notices/testing';
import {
  DEFAULT_SELECTION,
  type LogSourceCatalog,
  type LogSourcePage,
  type LogSourceRow,
  type LogSourceSelection,
} from './catalog';
import type { LogSourceListing, LogSummary } from './feed';
import { useLogSources } from './LogSources';
import { createLogStreams, type LogStreams } from './LogStreams';
import { LogsBody } from './LogsBody';
import { fakeFeed, type FakeFeed } from './testing';
import { LOGS_TOOL } from './tool';

// The sources of a Logs session in the host's body (LOGS-MS S4b): the strip of sources in the log's filter row, the picker over the feed's catalog, the choice the person makes and what the feed is told of it, the lines of the
// sources that are turned off, and what the log says when nothing streams or the session ended. A feed of a set of sources is a `fakeFeed` that lists sources, says its counts and has the three calls of a catalog, which the test
// answers; nothing here names a kind of source: the sources are invented and the words come from the feed. jsdom has no layout: the geometry the list reads is stubbed, the strip's box has no width (so it shows chips, unless the
// listing is part of a larger catalog, or a test makes the box narrow with `narrowBox`), and time is the test's.

const LIST = { height: 625, header: 25, row: 24 };
const isList = (element: Element) => element.getAttribute('role') === 'grid';
const isProbe = (element: Element) =>
  element.getAttribute('aria-hidden') === 'true' &&
  element.parentElement !== null &&
  isList(element.parentElement);

beforeAll(() => {
  // A popover is drawn by the engine's own rule, which jsdom has not: the shared stand-in displays every popover, so the dialog and the menu are there for a query.
  installPopover();
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get: function get(this: HTMLElement) {
      return isList(this) ? LIST.height : 0;
    },
  });
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
    configurable: true,
    get: function get(this: HTMLElement) {
      return this.getAttribute('aria-rowindex') === '1' ? LIST.header : 0;
    },
  });
  Element.prototype.getBoundingClientRect = function rect(this: Element) {
    const height = isProbe(this) ? LIST.row : 0;
    return {
      x: 0,
      y: 0,
      top: 0,
      left: 0,
      right: 0,
      bottom: height,
      width: 0,
      height,
      toJSON: () => ({}),
    };
  };
});

afterAll(teardown);

/** How wide the box of the strip is, in px: jsdom has no layout, so a test says (none: the chips show). The strip learns it when its observer reports the box (`reportBox`), as an engine's does once it laid the page out. */
let boxWidth = 0;
/** The observers of the page, and what each watches. */
const watchers: Array<{ readonly callback: () => void; readonly observed: Element[] }> = [];

/** The engine tells the observer of the strip's box how wide it is, which it does when the observer starts to watch a box it has laid out. */
const reportBox = () => {
  act(() => {
    for (const watcher of watchers) {
      if (
        watcher.observed.some((element) => element.getAttribute('data-ov-part') === 'source-chips')
      ) {
        watcher.callback();
      }
    }
  });
};

beforeEach(() => {
  boxWidth = 0;
  watchers.length = 0;
  vi.stubGlobal(
    'ResizeObserver',
    class {
      readonly watcher: (typeof watchers)[number];

      constructor(callback: () => void) {
        this.watcher = { callback, observed: [] };
        watchers.push(this.watcher);
      }

      observe(element: Element) {
        this.watcher.observed.push(element);
      }

      unobserve(element: Element) {
        const at = this.watcher.observed.indexOf(element);
        if (at >= 0) {
          this.watcher.observed.splice(at, 1);
        }
      }

      disconnect() {
        this.watcher.observed.length = 0;
      }
    },
  );
  vi.useFakeTimers({
    toFake: [
      'setTimeout',
      'clearTimeout',
      'setInterval',
      'clearInterval',
      'requestAnimationFrame',
      'cancelAnimationFrame',
      'performance',
      'Date',
    ],
  });
  // jsdom has no canvas: the strip measures a text with an estimate of its own.
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function clientWidth(
    this: Element,
  ) {
    return this.getAttribute('data-ov-part') === 'source-chips' ? boxWidth : 0;
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const DIMENSIONS = [
  { key: 'instance', label: 'Instance' },
  { key: 'part', label: 'Part' },
];

const source = (
  instance: string,
  part: string,
  over: Partial<LogSourceListing> = {},
): LogSourceListing => ({
  id: `${instance}/${part}`,
  label: `${instance}/${part}`,
  labels: { instance, part },
  state: 'streaming',
  selected: true,
  pinned: false,
  replay: 'live',
  ...over,
});

const APP_1 = 'worker-1/app';
const PROXY_1 = 'worker-1/proxy';
const APP_2 = 'worker-2/app';
const SOURCES: readonly LogSourceListing[] = [
  source('worker-1', 'app'),
  source('worker-1', 'proxy'),
  source('worker-2', 'app'),
];
// A chip says its source's label until the source has written a line: then it says what the log's Source column says (the values of the dimensions that vary), as the kit's strip does.
const NAMES = ['worker-1/app', 'worker-1/proxy', 'worker-2/app'];
const WORDS: Readonly<Record<string, string>> = {
  'worker-1 · app': 'worker-1/app',
  'worker-1 · proxy': 'worker-1/proxy',
  'worker-2 · app': 'worker-2/app',
};

const summaryOf = (patch: Partial<LogSummary> = {}): LogSummary => ({
  total: 3,
  selected: 3,
  streaming: 3,
  waiting: 0,
  pending: 0,
  failed: 0,
  failureClass: '',
  limit: 20,
  ceiling: 100,
  revision: 1,
  catalogStopped: false,
  ...patch,
});

const rowOf = (listed: LogSourceListing, patch: Partial<LogSourceRow> = {}): LogSourceRow => ({
  id: listed.id,
  label: listed.label ?? listed.id,
  labels: listed.labels ?? {},
  state: listed.state ?? 'streaming',
  selected: listed.selected ?? true,
  pinned: listed.pinned ?? false,
  kind: 'log',
  default: true,
  ...patch,
});

type Calls = {
  readonly catalog: LogSourceCatalog;
  readonly list: Mock<LogSourceCatalog['list']>;
  readonly facetValues: Mock<LogSourceCatalog['facetValues']>;
  readonly select: Mock<LogSourceCatalog['select']>;
};

/** The calls of a catalog: `list` answers the page the test gives, `select` answers a new revision. */
function catalogOf(page: Partial<LogSourcePage> = {}): Calls {
  let revision = 1;
  const list = vi.fn<LogSourceCatalog['list']>(async () =>
    Promise.resolve({
      sources: SOURCES.map((listed) => rowOf(listed)),
      next: undefined,
      revision: 1,
      total: 3,
      matching: 3,
      ...page,
    }),
  );
  const facetValues = vi.fn<LogSourceCatalog['facetValues']>(async () =>
    Promise.resolve({ values: [{ value: 'worker-3' }], next: undefined }),
  );
  const select = vi.fn<LogSourceCatalog['select']>(async (_selection, limit) => {
    revision += 1;
    return Promise.resolve({ revision, limit: limit ?? 20 });
  });
  return { catalog: { list, facetValues, select }, list, facetValues, select };
}

type Mounted = {
  readonly store: PanelStore;
  readonly streams: LogStreams;
  readonly feed: FakeFeed;
  readonly session: Session;
};

function mount(
  feed: FakeFeed,
  options: { readonly selection?: LogSourceSelection; readonly limit?: number } = {},
): Mounted {
  const store = createPanelStore();
  store.registerTool(LOGS_TOOL);
  store.syncPlugins([{ id: 'acme', tools: [] }]);
  const streams = createLogStreams(store);
  streams.attach();
  const opened = streams.open(
    {
      plugin: 'acme',
      id: 'item/orders-api/app',
      title: 'orders-api/app',
      scope: 'north',
      open: () => feed,
    },
    options.selection === undefined && options.limit === undefined ? undefined : options,
  );
  const session = store.getSnapshot().sessions[opened?.id ?? ''];
  if (session === undefined) {
    throw new Error('the session did not open');
  }

  render(
    <ThemeProvider>
      <BodyFrame>
        <LogsBody streams={streams} session={session} visible />
      </BodyFrame>
    </ThemeProvider>,
  );
  reportBox();
  return { store, streams, feed, session };
}

/** A feed of a set of sources: it lists them, says its counts and has the calls of a catalog. */
function setFeed(
  listing: readonly LogSourceListing[] = SOURCES,
  calls: Calls = catalogOf(),
  summary: LogSummary | undefined = summaryOf(),
): { readonly feed: FakeFeed; readonly calls: Calls } {
  return {
    feed: fakeFeed({
      state: 'streaming',
      sources: listing,
      dimensions: DIMENSIONS,
      ...(summary === undefined ? {} : { summary }),
      catalog: calls.catalog,
    }),
    calls,
  };
}

const frames = (count = 30) => {
  act(() => {
    vi.advanceTimersByTime(16 * count);
  });
};

/** Time passes, and the promises that are due are settled. */
const later = async (ms = 0) => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
};

const strip = () => screen.queryByRole('group', { name: 'Sources' });
const chips = () => within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button');
const chip = (name: string): HTMLElement => {
  const found = within(screen.getByRole('group', { name: 'Sources' }))
    .getAllByRole('button')
    .find((button) => button.textContent === name || button.textContent === WORDS[name]);
  if (found === undefined) {
    throw new Error(`No chip says ${name}`);
  }

  return found;
};

const pressed = () => chips().map((button) => button.getAttribute('aria-pressed'));
const status = () => screen.getByRole('group', { name: 'Session status' });
/** What the note of the status strip says: the region is always in the strip, empty at rest. */
const said = () => within(status()).getByRole('status').textContent;
const cells = () =>
  [...document.querySelectorAll('[role="row"][data-n] [role="gridcell"]:nth-child(3)')].map(
    (cell) => cell.textContent,
  );
/** A chip is pressed and the strip reports it 300 ms after the last press. */
const press = (name: string) => {
  fireEvent.click(chip(name));
  act(() => {
    vi.advanceTimersByTime(300);
  });
};

const summaryButton = () => screen.getByRole('button', { name: /sources/ });
const dialog = () => screen.getByRole('dialog', { name: 'Sources' });

/** The box of the strip is too narrow for the chips: the strip is the summary button. Call it before the view is mounted. */
const narrowBox = () => {
  boxWidth = 10;
};

/** The menu of a chip opens, as a right press opens it. */
const contextMenu = (name: string) => {
  fireEvent.contextMenu(chip(name), { button: 2, clientX: 10, clientY: 10 });
};

const entry = (name: string) => screen.getByRole('menuitem', { name });

describe('the strip of sources', () => {
  it('is not drawn for a feed with one source: there is nothing to choose among', () => {
    const { feed } = setFeed(
      [SOURCES[0]],
      undefined,
      summaryOf({ total: 1, streaming: 1, selected: 1 }),
    );
    mount(feed);
    expect(strip()).toBeNull();
    expect(document.querySelector('[data-ov-part="source-chips"]')).toBeNull();
  });

  it('is drawn for a feed that lists more than one source: a chip for each, in the filter row, named for the group', () => {
    const { feed } = setFeed();
    mount(feed);
    expect(chips().map((button) => button.textContent)).toEqual(NAMES);
    expect(
      within(screen.getByRole('group', { name: 'Log filters' })).getByRole('group', {
        name: 'Sources',
      }),
    ).toBeTruthy();
  });

  it('is drawn for a feed that lists one source and says its catalog holds more, as the one control that opens the picker', () => {
    const { feed } = setFeed(
      [SOURCES[0]],
      undefined,
      summaryOf({ total: 340, streaming: 1, selected: 1 }),
    );
    mount(feed);
    expect(strip()).toBeNull();
    expect(summaryButton().textContent).toBe('1 of 1 sources');
    expect(summaryButton().getAttribute('aria-haspopup')).toBe('dialog');
  });

  it('is the one control that opens the picker for a feed that says how many sources stream and not how many there are, whatever room there is: what it lists may be a part of its catalog', () => {
    const { feed } = setFeed(
      SOURCES,
      undefined,
      summaryOf({ total: undefined, selected: undefined, streaming: 3 }),
    );
    mount(feed);
    expect(strip()).toBeNull();
    expect(screen.getByRole('button', { name: '3 streaming' }).getAttribute('aria-haspopup')).toBe(
      'dialog',
    );
  });

  it('is drawn as that control for a feed of unknown size that lists one source, or none: the rest of its catalog is behind the picker', () => {
    const { feed } = setFeed(
      [SOURCES[0]],
      undefined,
      summaryOf({ total: undefined, selected: undefined, streaming: 1 }),
    );
    mount(feed);
    expect(screen.getByRole('button', { name: '1 streaming' }).getAttribute('aria-haspopup')).toBe(
      'dialog',
    );
    cleanup();
    const none = setFeed(
      [],
      undefined,
      summaryOf({ total: undefined, selected: undefined, streaming: 0 }),
    );
    mount(none.feed);
    expect(screen.getByRole('button', { name: '0 streaming' }).getAttribute('aria-haspopup')).toBe(
      'dialog',
    );
  });

  it('is chips for a feed with calls that says no summary at all: nothing says its listing is a part of a catalog', () => {
    const feed = fakeFeed({
      state: 'streaming',
      sources: SOURCES,
      dimensions: DIMENSIONS,
      catalog: catalogOf().catalog,
    });
    mount(feed);
    expect(chips().map((button) => button.textContent)).toEqual(NAMES);
  });

  it('appears while the session is open when the feed lists a second source', () => {
    const feed = fakeFeed({
      state: 'streaming',
      sources: [SOURCES[0]],
      dimensions: DIMENSIONS,
      catalog: catalogOf().catalog,
    });
    mount(feed);
    expect(document.querySelector('[data-ov-part="source-chips"]')).toBeNull();
    act(() => {
      feed.set({ sources: SOURCES });
    });
    expect(chips()).toHaveLength(3);
  });

  it("adds no listener to the feed: the registry's, and the view's two, are all it has", () => {
    const { feed } = setFeed();
    mount(feed);
    expect(feed.listeners()).toBe(3);
  });

  it('shows the sources that are selected as pressed, and a source the feed lists and has not selected as not', () => {
    const { feed } = setFeed([
      source('worker-1', 'app'),
      source('worker-1', 'proxy', { state: 'available', selected: false }),
      source('worker-2', 'app', { state: 'waiting', selected: true }),
    ]);
    mount(feed);
    expect(pressed()).toEqual(['true', 'false', 'true']);
  });

  it("says a state in words and in a glyph, never in colour alone, in the chip's tip: waiting says why in the feed's words, and a failed one how it failed", () => {
    const { feed } = setFeed(
      [
        source('worker-1', 'app'),
        source('worker-1', 'proxy', { state: 'failed', message: 'Forbidden', code: 'FORBIDDEN' }),
        source('worker-2', 'app', { state: 'waiting', waitingReason: 'limit' }),
      ],
      undefined,
      summaryOf({ waiting: 1, failed: 1, streaming: 1 }),
    );
    mount(feed);
    expect(chip('worker-1 · proxy').getAttribute('data-ov-tip')).toContain('Failed: Forbidden');
    expect(chip('worker-2 · app').getAttribute('data-ov-tip')).toContain(
      'Waiting: limit 20 reached',
    );
  });

  it("says why a source is held back after failures in the tip of its chip, in the host's words when the feed gave none, and says the feed's own words when it gave some", () => {
    const { feed } = setFeed(
      [
        source('worker-1', 'app'),
        source('worker-1', 'proxy', { state: 'waiting', waitingReason: 'breaker' }),
        source('worker-2', 'app', {
          state: 'waiting',
          waitingReason: 'breaker',
          message: 'Held back by the plugin',
        }),
      ],
      undefined,
      summaryOf({ waiting: 2, streaming: 1 }),
    );
    mount(feed);
    expect(chip('worker-1 · proxy').getAttribute('data-ov-tip')).toContain(
      'Waiting: held back until the failures stop',
    );
    expect(chip('worker-2 · app').getAttribute('data-ov-tip')).toContain(
      'Waiting: Held back by the plugin',
    );
  });
});

describe('a chip pressed', () => {
  it("leaves the source out at once, and asks the feed to select the sources without it: it is added to the selection's exclusions", () => {
    const { feed, calls } = setFeed();
    mount(feed);
    press('worker-2 · app');
    expect(pressed()).toEqual(['true', 'true', 'false']);
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(calls.select).toHaveBeenCalledWith(
      { rules: [{ defaultsOnly: true }], include: [], exclude: [APP_2] },
      undefined,
    );
  });

  it('takes the source back by taking it out of the exclusions, and shows it on at once', async () => {
    const { feed, calls } = setFeed();
    mount(feed);
    press('worker-2 · app');
    await later();
    press('worker-2 · app');
    expect(pressed()).toEqual(['true', 'true', 'true']);
    expect(calls.select).toHaveBeenLastCalledWith(
      { rules: [{ defaultsOnly: true }], include: [], exclude: [] },
      undefined,
    );
  });

  it('pins a source that no rule takes when it is turned on: it is listed, not selected and not left out', () => {
    const { feed, calls } = setFeed([
      source('worker-1', 'app'),
      source('worker-1', 'proxy', { state: 'available', selected: false }),
      source('worker-2', 'app'),
    ]);
    mount(feed);
    press('worker-1 · proxy');
    expect(pressed()).toEqual(['true', 'true', 'true']);
    expect(calls.select).toHaveBeenCalledWith(
      { rules: [{ defaultsOnly: true }], include: [PROXY_1], exclude: [] },
      undefined,
    );
  });

  it('names what a fixed selection streams: a source is left out of it by forgetting its name, and taken by naming it', async () => {
    const { feed, calls } = setFeed();
    mount(feed, { selection: { rules: [], include: [APP_1, PROXY_1, APP_2], exclude: [] } });
    press('worker-1 · proxy');
    expect(calls.select).toHaveBeenLastCalledWith(
      { rules: [], include: [APP_1, APP_2], exclude: [] },
      undefined,
    );
    await later();
    press('worker-1 · proxy');
    expect(calls.select).toHaveBeenLastCalledWith(
      { rules: [], include: [APP_1, APP_2, PROXY_1], exclude: [] },
      undefined,
    );
  });

  it('keeps the chip as the person left it while the feed has not answered, and until it says so: the chips never flip back on the way', async () => {
    const { feed, calls } = setFeed();
    const answer = Promise.withResolvers<{ revision: number; limit: number }>();
    calls.select.mockReturnValueOnce(answer.promise);
    mount(feed);
    press('worker-2 · app');
    await later(500);
    expect(pressed()).toEqual(['true', 'true', 'false']);
    // The feed lists the source as it was until it has applied the selection.
    act(() => {
      answer.resolve({ revision: 2, limit: 20 });
    });
    await later();
    expect(pressed()).toEqual(['true', 'true', 'false']);
    act(() => {
      feed.set({
        sources: [
          source('worker-1', 'app'),
          source('worker-1', 'proxy'),
          source('worker-2', 'app', { state: 'available', selected: false }),
        ],
        summary: summaryOf({ revision: 2, selected: 2, streaming: 2 }),
      });
    });
    expect(pressed()).toEqual(['true', 'true', 'false']);
  });

  it('shows what the feed says once its summary has the revision the answer named, even when that is not what was asked', async () => {
    const { feed } = setFeed();
    mount(feed);
    press('worker-2 · app');
    await later();
    // The feed answered with revision 2 but kept the source: its listing is the truth after the revision.
    act(() => {
      feed.set({ summary: summaryOf({ revision: 2 }) });
    });
    expect(pressed()).toEqual(['true', 'true', 'true']);
  });

  it('puts the chips back as they were, and tells the person in the strip, when the feed refuses', async () => {
    const { feed, calls } = setFeed();
    calls.select.mockRejectedValueOnce(new Error('The plugin cannot change the sources'));
    mount(feed);
    press('worker-2 · app');
    expect(pressed()).toEqual(['true', 'true', 'false']);
    await later();
    expect(pressed()).toEqual(['true', 'true', 'true']);
    expect(within(status()).getByRole('status').textContent).toBe(
      'The sources were not changed: The plugin cannot change the sources.',
    );
  });

  it('says nothing more of a refusal once the person asks for another change, and the next selection starts from what the feed last accepted', async () => {
    const { feed, calls } = setFeed();
    calls.select.mockRejectedValueOnce(new Error('no'));
    mount(feed);
    press('worker-2 · app');
    await later();
    expect(said()).toBe('The sources were not changed: no.');
    press('worker-1 · proxy');
    expect(said()).toBe('');
    expect(calls.select).toHaveBeenLastCalledWith(
      { rules: [{ defaultsOnly: true }], include: [], exclude: [PROXY_1] },
      undefined,
    );
  });

  it('keeps the focus on the chip it was pressed on, and the strip is the same strip: nothing is drawn again from nothing', () => {
    const { feed } = setFeed();
    mount(feed);
    const box = document.querySelector('[data-ov-part="source-chips"]');
    const target = chip('worker-2 · app');
    target.focus();
    press('worker-2 · app');
    expect(document.querySelector('[data-ov-part="source-chips"]')).toBe(box);
    expect(document.activeElement).toBe(chip('worker-2 · app'));
  });
});

describe('the menu of a chip', () => {
  it('has "Show only this", which selects that one source, pinned, and nothing else', () => {
    const { feed, calls } = setFeed();
    mount(feed);
    contextMenu('worker-1 · proxy');
    fireEvent.click(entry('Show only this'));
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(calls.select).toHaveBeenCalledWith(
      { rules: [], include: [PROXY_1], exclude: [] },
      undefined,
    );
    expect(pressed()).toEqual(['false', 'true', 'false']);
  });

  it('has "Show all", which keeps the pins and the rules of the selection, adds the default rule and forgets the exclusions: a source that was turned on is not dropped from the selection by it', async () => {
    const { feed, calls } = setFeed([
      source('worker-1', 'app'),
      source('worker-1', 'proxy', { state: 'available', selected: false }),
      source('worker-2', 'app'),
    ]);
    mount(feed);
    press('worker-1 · proxy');
    await later();
    // The feed applied the pin: the source is selected and named.
    act(() => {
      feed.set({
        sources: [
          source('worker-1', 'app'),
          source('worker-1', 'proxy', { pinned: true }),
          source('worker-2', 'app'),
        ],
        summary: summaryOf({ revision: 2 }),
      });
    });
    press('worker-2 · app');
    await later();
    act(() => {
      feed.set({
        sources: [
          source('worker-1', 'app'),
          source('worker-1', 'proxy', { pinned: true }),
          source('worker-2', 'app', { state: 'available', selected: false }),
        ],
        summary: summaryOf({ selected: 2, streaming: 2, revision: 3 }),
      });
    });
    expect(pressed()).toEqual(['true', 'true', 'false']);
    contextMenu('worker-1 · app');
    fireEvent.click(entry('Show all'));
    expect(calls.select).toHaveBeenLastCalledWith(
      { rules: [{ defaultsOnly: true }], include: [PROXY_1], exclude: [] },
      undefined,
    );
    expect(pressed()).toEqual(['true', 'true', 'true']);
  });

  it('has "Show all" turn on at once a listed source that the default rule does not take, by pinning it: the entry is not one that does nothing', () => {
    const { feed, calls } = setFeed([
      source('worker-1', 'app'),
      source('worker-1', 'proxy', { state: 'available', selected: false }),
      source('worker-2', 'app'),
    ]);
    mount(feed);
    expect(pressed()).toEqual(['true', 'false', 'true']);
    contextMenu('worker-1 · app');
    fireEvent.click(entry('Show all'));
    expect(pressed()).toEqual(['true', 'true', 'true']);
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(calls.select).toHaveBeenCalledWith(
      { rules: [{ defaultsOnly: true }], include: [PROXY_1], exclude: [] },
      undefined,
    );
  });

  it('has "Show all" disabled, and says why, while every source is shown: it would change nothing', () => {
    const { feed, calls } = setFeed();
    mount(feed);
    contextMenu('worker-1 · app');
    const all = entry('Show all');
    expect(all.getAttribute('aria-disabled')).toBe('true');
    expect(all.getAttribute('data-ov-tip')).toBe('Every source is shown');
    fireEvent.click(all);
    expect(calls.select).not.toHaveBeenCalled();
  });

  it('hides the lines of the sources that were removed when "Show only this" is chosen on another source: what they wrote is still in the log, and is not what was asked to see', () => {
    const { feed } = setFeed([
      source('worker-1', 'app'),
      source('worker-1', 'proxy', { state: 'removed', selected: false }),
      source('worker-2', 'app'),
    ]);
    mount(feed);
    act(() => {
      feed.push(2, PROXY_1);
      feed.push(2, APP_1);
      feed.push(2, APP_2);
    });
    frames();
    expect(cells()).toHaveLength(6);
    contextMenu('worker-1 · app');
    fireEvent.click(entry('Show only this'));
    frames();
    expect(cells()).toHaveLength(2);
  });

  it('shows again the lines of a source that was removed and that the reader hid when "Show all" is chosen: all of them are shown', async () => {
    const { feed } = setFeed([
      source('worker-1', 'app'),
      source('worker-1', 'proxy', { state: 'removed', selected: false }),
      source('worker-2', 'app'),
    ]);
    mount(feed);
    act(() => {
      feed.push(2, PROXY_1);
      feed.push(2, APP_1);
      feed.push(2, APP_2);
    });
    frames();
    press('worker-1 · proxy');
    press('worker-2 · app');
    frames();
    expect(cells()).toHaveLength(2);
    await later();
    contextMenu('worker-1 · app');
    fireEvent.click(entry('Show all'));
    frames();
    expect(cells()).toHaveLength(6);
  });

  it('is what the kit says it is when a presses leave one source on: that is a press, not "only this", and leaves the rules and the exclusions of the sources it turned off', () => {
    const { feed, calls } = setFeed(
      [source('worker-1', 'app'), source('worker-1', 'proxy')],
      undefined,
      summaryOf({ total: 2, streaming: 2, selected: 2 }),
    );
    mount(feed);
    press('worker-1 · app');
    expect(calls.select).toHaveBeenCalledWith(
      { rules: [{ defaultsOnly: true }], include: [], exclude: [APP_1] },
      undefined,
    );
  });

  it('has "Retry" for a source that failed, and not for the others', () => {
    const { feed } = setFeed(
      [
        source('worker-1', 'app'),
        source('worker-1', 'proxy', { state: 'failed', message: 'Forbidden', code: 'FORBIDDEN' }),
        source('worker-2', 'app'),
      ],
      undefined,
      summaryOf({ failed: 1, streaming: 2 }),
    );
    mount(feed);
    contextMenu('worker-1 · app');
    expect(screen.queryByRole('menuitem', { name: 'Retry' })).toBeNull();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    contextMenu('worker-1 · proxy');
    expect(entry('Retry')).toBeTruthy();
  });

  it('pins a failed source again when "Retry" is chosen: the pin is what asks for another try', () => {
    const { feed, calls } = setFeed(
      [
        source('worker-1', 'app'),
        source('worker-1', 'proxy', { state: 'failed', message: 'Forbidden', code: 'FORBIDDEN' }),
        source('worker-2', 'app'),
      ],
      undefined,
      summaryOf({ failed: 1, streaming: 2 }),
    );
    mount(feed);
    contextMenu('worker-1 · proxy');
    fireEvent.click(entry('Retry'));
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(calls.select).toHaveBeenCalledWith(
      { rules: [{ defaultsOnly: true }], include: [PROXY_1], exclude: [] },
      undefined,
    );
  });

  it('takes the pin of a failed source away and puts it back when it was pinned already: a pin that does not change asks for nothing', async () => {
    const { feed, calls } = setFeed(
      [
        source('worker-1', 'app'),
        source('worker-1', 'proxy', { state: 'failed', message: 'Forbidden', pinned: true }),
        source('worker-2', 'app'),
      ],
      undefined,
      summaryOf({ failed: 1, streaming: 2 }),
    );
    const fixed: LogSourceSelection = { rules: [], include: [APP_1, PROXY_1, APP_2], exclude: [] };
    mount(feed, { selection: fixed });
    contextMenu('worker-1 · proxy');
    fireEvent.click(entry('Retry'));
    await later();
    // The first call is the host's own, when it opened the target with the selection it had; then the pin is taken away, and put back.
    expect(calls.select.mock.calls.map(([selection]) => selection)).toEqual([
      fixed,
      { rules: [], include: [APP_1, APP_2], exclude: [] },
      { rules: [], include: [APP_1, APP_2, PROXY_1], exclude: [] },
    ]);
  });

  it('shows the source that is retried as on while the calls run: it does not go off between the pin that is taken away and the pin that is put back', async () => {
    const pinned = (patch: Partial<LogSourceListing> = {}) =>
      source('worker-1', 'proxy', {
        state: 'failed',
        message: 'Forbidden',
        code: 'FORBIDDEN',
        pinned: true,
        ...patch,
      });
    const { feed, calls } = setFeed(
      [source('worker-1', 'app'), pinned(), source('worker-2', 'app')],
      undefined,
      summaryOf({ failed: 1, streaming: 2 }),
    );
    const fixed: LogSourceSelection = { rules: [], include: [APP_1, PROXY_1, APP_2], exclude: [] };
    const unpin = Promise.withResolvers<{ revision: number; limit: number }>();
    const pin = Promise.withResolvers<{ revision: number; limit: number }>();
    // The first call is the host's own, when it opened the target with the selection it had.
    calls.select
      .mockResolvedValueOnce({ revision: 2, limit: 20 })
      .mockReturnValueOnce(unpin.promise)
      .mockReturnValueOnce(pin.promise);
    mount(feed, { selection: fixed });
    await later();
    contextMenu('worker-1 · proxy');
    fireEvent.click(entry('Retry'));
    act(() => {
      unpin.resolve({ revision: 3, limit: 20 });
    });
    await later();
    // The feed took the pin away: it lists the source as not selected until the pin is put back.
    act(() => {
      feed.set({
        sources: [
          source('worker-1', 'app'),
          source('worker-1', 'proxy', { state: 'available', selected: false }),
          source('worker-2', 'app'),
        ],
        summary: summaryOf({ selected: 2, streaming: 2, revision: 3 }),
      });
    });
    expect(calls.select).toHaveBeenCalledTimes(3);
    expect(pressed()).toEqual(['true', 'true', 'true']);
    act(() => {
      pin.resolve({ revision: 4, limit: 20 });
    });
    await later();
    act(() => {
      feed.set({
        sources: [
          source('worker-1', 'app'),
          pinned({ state: 'connecting', message: undefined, code: undefined }),
          source('worker-2', 'app'),
        ],
        summary: summaryOf({ revision: 4 }),
      });
    });
    expect(pressed()).toEqual(['true', 'true', 'true']);
  });
});

describe('the lines of the sources that are turned off', () => {
  it('are not drawn, and are drawn again when the source is turned on: they stay in the log', async () => {
    const { feed } = setFeed();
    mount(feed);
    act(() => {
      feed.push(3, APP_1);
      feed.push(3, APP_2);
    });
    frames();
    expect(cells()).toHaveLength(6);
    press('worker-2 · app');
    frames();
    expect(new Set(cells())).toEqual(new Set(['worker-1 · app']));
    expect(cells()).toHaveLength(3);
    await later();
    press('worker-2 · app');
    frames();
    expect(cells()).toHaveLength(6);
  });

  it('say that no line is from the shown sources when every source is turned off, and offer to choose them', () => {
    const { feed } = setFeed();
    mount(feed);
    act(() => {
      feed.push(2, APP_1);
    });
    frames();
    press('worker-1 · app');
    press('worker-1 · proxy');
    press('worker-2 · app');
    frames();
    expect(cells()).toHaveLength(0);
    const empty = screen
      .getAllByRole('status')
      .find((element) => element.textContent?.includes('No lines from the shown sources'));
    expect(empty).toBeTruthy();
    expect(within(empty!).getByRole('button', { name: 'Choose sources' })).toBeTruthy();
  });

  it('stay hidden when the source the person turned off is no longer listed: a catalog of more than fifty sources lists only the ones that are selected', async () => {
    const { feed, calls } = setFeed(
      [source('worker-1', 'app'), source('worker-2', 'app')],
      undefined,
      summaryOf({ total: 340, streaming: 2, selected: 2 }),
    );
    mount(feed);
    act(() => {
      feed.push(2, APP_1);
      feed.push(2, APP_2);
    });
    frames();
    expect(cells()).toHaveLength(4);
    fireEvent.click(summaryButton());
    await later(10);
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Clear' }));
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Apply' }));
    await later();
    expect(calls.select).toHaveBeenCalledWith({ rules: [], include: [], exclude: [] }, 20);
    // The feed no longer lists a source that is not selected.
    act(() => {
      feed.set({
        sources: [],
        summary: summaryOf({ total: 340, streaming: 0, selected: 0, revision: 2 }),
      });
    });
    frames();
    expect(cells()).toHaveLength(0);
    act(() => {
      feed.set({
        sources: [source('worker-2', 'app')],
        summary: summaryOf({ total: 340, streaming: 1, selected: 1, revision: 3 }),
      });
    });
    frames();
    // Only the instance varies among the sources the view has heard of, so that is what the Source column says.
    expect(new Set(cells())).toEqual(new Set(['worker-2']));
  });

  it('stay drawn when a source that is still selected is no longer listed: a catalog of four hundred lists a part of its sources, and one that left the list is not turned off by that', () => {
    const { feed } = setFeed(
      [source('worker-1', 'app'), source('worker-2', 'app'), source('worker-3', 'app')],
      undefined,
      summaryOf({ total: 400, selected: 300, streaming: 20 }),
    );
    mount(feed);
    act(() => {
      feed.push(2, 'worker-1/app');
      feed.push(2, 'worker-2/app');
      feed.push(2, 'worker-3/app');
    });
    frames();
    expect(cells()).toHaveLength(6);
    act(() => {
      feed.set({ sources: [source('worker-1', 'app'), source('worker-3', 'app')] });
    });
    frames();
    expect(cells()).toHaveLength(6);
  });

  it('stay hidden when the person turned the source off and it is no longer listed: the selection leaves it out', async () => {
    const { feed } = setFeed(
      [source('worker-1', 'app'), source('worker-2', 'app'), source('worker-3', 'app')],
      undefined,
      summaryOf({ total: 3, streaming: 3 }),
    );
    mount(feed);
    act(() => {
      feed.push(2, 'worker-1/app');
      feed.push(2, 'worker-2/app');
      feed.push(2, 'worker-3/app');
    });
    frames();
    press('worker-2');
    await later();
    act(() => {
      feed.set({
        sources: [source('worker-1', 'app'), source('worker-3', 'app')],
        summary: summaryOf({ total: 3, selected: 2, streaming: 2, revision: 2 }),
      });
    });
    frames();
    expect(cells()).toHaveLength(4);
  });

  it('are drawn for a source that was removed, until the person turns it off: it is gone from the catalog, and what it wrote is still worth reading', async () => {
    const { feed, calls } = setFeed([
      source('worker-1', 'app'),
      source('worker-1', 'proxy', { state: 'removed', selected: false }),
      source('worker-2', 'app'),
    ]);
    mount(feed);
    act(() => {
      feed.push(2, PROXY_1);
      feed.push(2, APP_1);
    });
    frames();
    expect(cells()).toHaveLength(4);
    expect(pressed()).toEqual(['true', 'true', 'true']);
    press('worker-1 · proxy');
    frames();
    expect(cells()).toHaveLength(2);
    // It is left out of the selection, so that it stays off if it comes back with the same id. There is nothing to stop.
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(calls.select).toHaveBeenLastCalledWith(
      { rules: [{ defaultsOnly: true }], include: [], exclude: [PROXY_1] },
      undefined,
    );
    await later();
    press('worker-1 · proxy');
    frames();
    expect(cells()).toHaveLength(4);
    // It stops being left out, and is never pinned: it is gone from the catalog, and it is shown for what it wrote.
    expect(calls.select).toHaveBeenCalledTimes(2);
    expect(calls.select).toHaveBeenLastCalledWith(
      { rules: [{ defaultsOnly: true }], include: [], exclude: [] },
      undefined,
    );
  });

  it('stay hidden when a source that the person turned off while it was gone comes back to the catalog with the same id, and are drawn when the person turns it on: it is off as the selection says, and not as the reader hid it', async () => {
    const { feed, calls } = setFeed([
      source('worker-1', 'app'),
      source('worker-1', 'proxy', { state: 'removed', selected: false }),
      source('worker-2', 'app'),
    ]);
    mount(feed);
    act(() => {
      feed.push(2, PROXY_1);
      feed.push(2, APP_1);
    });
    frames();
    press('worker-1 · proxy');
    await later();
    // It comes back, and the selection leaves it out: the feed lists it as not selected.
    act(() => {
      feed.set({
        sources: [
          source('worker-1', 'app'),
          source('worker-1', 'proxy', { state: 'available', selected: false }),
          source('worker-2', 'app'),
        ],
        summary: summaryOf({ selected: 2, streaming: 2, revision: 2 }),
      });
    });
    frames();
    expect(pressed()).toEqual(['true', 'false', 'true']);
    expect(cells()).toHaveLength(2);
    press('worker-1 · proxy');
    await later();
    expect(calls.select).toHaveBeenLastCalledWith(
      { rules: [{ defaultsOnly: true }], include: [], exclude: [] },
      undefined,
    );
    act(() => {
      feed.set({
        sources: [
          source('worker-1', 'app'),
          source('worker-1', 'proxy'),
          source('worker-2', 'app'),
        ],
        summary: summaryOf({ revision: 3 }),
      });
    });
    frames();
    expect(pressed()).toEqual(['true', 'true', 'true']);
    expect(cells()).toHaveLength(4);
  });
});

describe('a feed with several sources and no calls to change them', () => {
  const noCatalog = () =>
    fakeFeed({
      state: 'streaming',
      sources: SOURCES.map(({ id, label, labels, state }) => ({ id, label, labels, state })),
      dimensions: DIMENSIONS,
    });

  it('has the chips as a filter of the view alone: every source is on, a press hides its lines, and the feed is asked for nothing', () => {
    const feed = noCatalog();
    mount(feed);
    expect(pressed()).toEqual(['true', 'true', 'true']);
    act(() => {
      feed.push(2, APP_1);
      feed.push(2, APP_2);
    });
    frames();
    expect(cells()).toHaveLength(4);
    press('worker-2 · app');
    frames();
    expect(pressed()).toEqual(['true', 'true', 'false']);
    expect(new Set(cells())).toEqual(new Set(['worker-1 · app']));
    press('worker-2 · app');
    frames();
    expect(cells()).toHaveLength(4);
  });

  it('has "Show only this" and "Show all", and no "Retry": there is no one to retry with', () => {
    const feed = noCatalog();
    mount(feed);
    fireEvent.contextMenu(chip('worker-1 · proxy'), { button: 2, clientX: 10, clientY: 10 });
    fireEvent.click(screen.getByRole('menuitem', { name: 'Show only this' }));
    expect(pressed()).toEqual(['false', 'true', 'false']);
    fireEvent.contextMenu(chip('worker-1 · proxy'), { button: 2, clientX: 10, clientY: 10 });
    expect(screen.queryByRole('menuitem', { name: 'Retry' })).toBeNull();
    fireEvent.click(screen.getByRole('menuitem', { name: 'Show all' }));
    expect(pressed()).toEqual(['true', 'true', 'true']);
  });

  it('shows a source that the feed lists later, as on', () => {
    const feed = noCatalog();
    mount(feed);
    press('worker-2 · app');
    act(() => {
      feed.set({ sources: [...SOURCES, source('worker-3', 'app')] });
    });
    expect(pressed()).toEqual(['true', 'true', 'false', 'true']);
  });

  it('has no picker when the chips fit, and a feed that lists no source and says no total has no strip', () => {
    mount(noCatalog());
    expect(screen.queryByRole('button', { name: /sources$/ })).toBeNull();
    cleanup();
    mount(fakeFeed({ state: 'streaming' }));
    expect(document.querySelector('[data-ov-part="source-chips"]')).toBeNull();
  });

  describe('and the chips do not fit', () => {
    beforeEach(() => {
      narrowBox();
    });

    const pick = async (feed: FakeFeed) => {
      mount(feed);
      fireEvent.click(summaryButton());
      await later(10);
    };

    const ticks = () =>
      within(dialog())
        .getAllByRole('option')
        .map((option) => option.getAttribute('aria-selected'));
    const search = async (text: string) => {
      fireEvent.change(within(dialog()).getByRole('searchbox', { name: 'Search Sources' }), {
        target: { value: text },
      });
      await later(200);
    };

    it('is the summary button, which says how many of the listed sources the view draws, and opens a picker over them', async () => {
      await pick(noCatalog());
      expect(summaryButton().textContent).toBe('3 of 3 sources');
      expect(ticks()).toEqual(['true', 'true', 'true']);
    });

    it('has the values of each dimension from the listing, with how many sources have each: the lists of its filters are not empty', async () => {
      await pick(noCatalog());
      fireEvent.click(within(dialog()).getByRole('button', { name: /Instance/ }));
      await later(10);
      // The value of the dimension and its count, not a row of the list that is named for the same instance.
      const values = screen
        .getAllByRole('option')
        .filter((option) => !(option.textContent ?? '').includes('/'));
      expect(values.map((option) => option.textContent)).toEqual(['worker-12', 'worker-21']);
    });

    it('narrows the rows to the listed sources that hold what is typed', async () => {
      await pick(noCatalog());
      expect(ticks()).toHaveLength(3);
      await search('proxy');
      const rows = within(dialog()).getAllByRole('option');
      expect(rows).toHaveLength(1);
      expect(rows[0]?.textContent).toContain(PROXY_1);
    });

    it('hides the lines of the sources that were unticked when Apply is pressed, and draws them again when they are ticked and applied', async () => {
      const feed = noCatalog();
      await pick(feed);
      act(() => {
        feed.push(2, APP_1);
        feed.push(2, APP_2);
      });
      frames();
      expect(cells()).toHaveLength(4);
      fireEvent.click(within(dialog()).getAllByRole('option')[2] ?? document.body);
      fireEvent.click(within(dialog()).getByRole('button', { name: 'Apply' }));
      await later();
      frames();
      expect(new Set(cells())).toEqual(new Set(['worker-1 · app']));
      expect(summaryButton().textContent).toBe('2 of 3 sources');
      fireEvent.click(summaryButton());
      await later(10);
      expect(ticks()).toEqual(['true', 'true', 'false']);
      fireEvent.click(within(dialog()).getAllByRole('option')[2] ?? document.body);
      fireEvent.click(within(dialog()).getByRole('button', { name: 'Apply' }));
      await later();
      frames();
      expect(cells()).toHaveLength(4);
    });

    it('keeps what was chosen as a selection, and judges every source the feed lists by it, now and later: a rule covers a source listed later, and a source no rule covers is not drawn', async () => {
      const feed = noCatalog();
      await pick(feed);
      act(() => {
        feed.push(2, APP_1);
        feed.push(2, APP_2);
      });
      frames();
      fireEvent.click(within(dialog()).getByRole('button', { name: 'Clear' }));
      await search('worker-1');
      fireEvent.click(within(dialog()).getByRole('button', { name: 'Select all 2 matching' }));
      fireEvent.click(within(dialog()).getByRole('button', { name: 'Apply' }));
      await later();
      frames();
      expect(cells()).toHaveLength(2);
      act(() => {
        feed.set({
          sources: [...SOURCES, source('worker-1', 'extra'), source('worker-3', 'app')].map(
            ({ id, label, labels, state }) => ({ id, label, labels, state }),
          ),
        });
        feed.push(2, 'worker-1/extra');
        feed.push(2, 'worker-3/app');
      });
      frames();
      expect(cells()).toHaveLength(4);
      // The next time the picker opens it ticks the rows as the rule says, and not as a list of what was shown.
      fireEvent.click(summaryButton());
      await later(10);
      expect(ticks()).toEqual(['true', 'true', 'false', 'true', 'false']);
    });
  });
});

describe('the summary button and its picker', () => {
  it('says how many of the whole catalog stream, how many more match, with the limit, and how many failed', () => {
    const { feed } = setFeed(
      SOURCES,
      undefined,
      summaryOf({
        total: 340,
        selected: 340,
        streaming: 20,
        waiting: 318,
        failed: 2,
        failureClass: 'FORBIDDEN',
      }),
    );
    mount(feed);
    expect(summaryButton().textContent).toBe(
      '20 of 340 sources · 318 more match (limit 20) · 2 failed',
    );
  });

  it('says only how many stream when nothing waits and nothing failed, and is a Tab stop like every control', () => {
    const { feed } = setFeed(
      SOURCES,
      undefined,
      summaryOf({ total: 340, selected: 20, streaming: 20 }),
    );
    mount(feed);
    expect(summaryButton().textContent).toBe('20 of 20 sources');
    expect(summaryButton().getAttribute('tabindex')).not.toBe('-1');
  });

  it('opens a dialog that asks the feed for the first page with the abort signal, and draws what it answers: a row for each source', async () => {
    const { feed, calls } = setFeed(SOURCES, undefined, summaryOf({ total: 340 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    expect(calls.list).toHaveBeenCalledTimes(1);
    const [query, cursor, signal] = calls.list.mock.calls[0] ?? [];
    expect(query).toEqual({ text: '', where: [], states: undefined });
    expect(cursor).toBeUndefined();
    expect(signal).toBeInstanceOf(AbortSignal);
    expect(within(dialog()).getAllByRole('option')).toHaveLength(3);
  });

  it('asks for what is typed after the pause in typing, and cancels the request that it replaces', async () => {
    const { feed, calls } = setFeed(SOURCES, undefined, summaryOf({ total: 340 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    fireEvent.change(within(dialog()).getByRole('searchbox', { name: 'Search Sources' }), {
      target: { value: 'proxy' },
    });
    await later(200);
    expect(calls.list).toHaveBeenLastCalledWith(
      { text: 'proxy', where: [], states: undefined },
      undefined,
      expect.any(AbortSignal),
    );
    const first = calls.list.mock.calls[0]?.[2];
    expect(first?.aborted).toBe(true);
  });

  it('passes the values chosen of a dimension as a filter of the query', async () => {
    const calls = catalogOf({
      facets: [
        {
          key: 'instance',
          values: [
            { value: 'worker-1', count: 2 },
            { value: 'worker-2', count: 1 },
          ],
          more: false,
        },
      ],
    });
    const { feed } = setFeed(SOURCES, calls, summaryOf({ total: 340 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    fireEvent.click(within(dialog()).getByRole('button', { name: /Instance/ }));
    await later(10);
    // The value of the dimension, not a row of the list that is named for the same instance.
    const value = screen
      .getAllByRole('option', { name: /worker-2/ })
      .find((option) => !(option.textContent ?? '').includes('/'));
    if (value === undefined) {
      throw new Error('The dimension lists no value worker-2');
    }

    fireEvent.click(value);
    await later(10);
    expect(calls.list).toHaveBeenLastCalledWith(
      { text: '', where: [{ key: 'instance', values: ['worker-2'] }], states: undefined },
      undefined,
      expect.any(AbortSignal),
    );
  });

  it('pages the values of a dimension that has more than it listed through the feed, with the abort signal', async () => {
    const calls = catalogOf({
      facets: [{ key: 'instance', values: [{ value: 'worker-1', count: 2 }], more: true }],
    });
    const { feed } = setFeed(SOURCES, calls, summaryOf({ total: 340 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    fireEvent.click(within(dialog()).getByRole('button', { name: /Instance/ }));
    await later(10);
    fireEvent.click(screen.getByRole('button', { name: 'More values' }));
    await later(10);
    expect(calls.facetValues).toHaveBeenCalledWith(
      'instance',
      '',
      undefined,
      expect.any(AbortSignal),
    );
  });

  it("starts from the session's selection: a row the selection takes is ticked, and one it leaves out is not", async () => {
    const calls = catalogOf();
    const { feed } = setFeed(SOURCES, calls, summaryOf({ total: 340 }));
    mount(feed, { selection: { rules: [], include: [APP_1], exclude: [] } });
    fireEvent.click(summaryButton());
    await later(10);
    expect(
      within(dialog())
        .getAllByRole('option')
        .map((option) => option.getAttribute('aria-selected')),
    ).toEqual(['true', 'false', 'false']);
  });

  it('says the selection that is applied in its footer, and that changes are not applied while the draft differs', async () => {
    const { feed } = setFeed(
      SOURCES,
      undefined,
      summaryOf({ total: 340, selected: 20, streaming: 20 }),
    );
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    expect(within(dialog()).getByText('20 of 340 selected, 20 stream (limit 20)')).toBeTruthy();
    fireEvent.click(within(dialog()).getAllByRole('option')[0]);
    await later();
    // Rewritten for the first real run of LOGS-MS (evidence 10-c-picker-limit-40-draft): the sentence that says the changes are not applied is the first one of the footer.
    expect(
      within(dialog()).getByText('Changes not applied. 20 of 340 selected, 20 stream (limit 20)'),
    ).toBeTruthy();
  });

  it('says in the button and in the footer how many more match, with the limit, when sources wait, and offers to raise the limit to the number selected, up to what the feed allows', async () => {
    const { feed, calls } = setFeed(
      SOURCES,
      undefined,
      summaryOf({ total: 340, selected: 340, streaming: 20, waiting: 320, ceiling: 100 }),
    );
    mount(feed);
    expect(summaryButton().textContent).toBe('20 of 340 sources · 320 more match (limit 20)');
    fireEvent.click(summaryButton());
    await later(10);
    expect(
      within(dialog()).getByText('340 of 340 selected, 20 stream, 320 more match (limit 20)'),
    ).toBeTruthy();
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Raise limit to 100' }));
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Apply' }));
    await later();
    expect(calls.select).toHaveBeenCalledWith(DEFAULT_SELECTION, 100);
  });

  it('bounds the limit field by one and the ceiling the summary says', async () => {
    const { feed } = setFeed(SOURCES, undefined, summaryOf({ total: 340, limit: 20, ceiling: 60 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    const field = within(dialog()).getByRole('spinbutton', { name: 'Streams at once' });
    expect(field.getAttribute('aria-valuemin')).toBe('1');
    expect(field.getAttribute('aria-valuemax')).toBe('60');
    expect((field as HTMLInputElement).value).toBe('20');
  });

  it('says the list of sources is no longer updated in its footer when the feed stopped following its catalog', async () => {
    const { feed } = setFeed(
      SOURCES,
      undefined,
      summaryOf({ total: 340, selected: 20, streaming: 20, catalogStopped: true }),
    );
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    expect(
      within(dialog()).getByText(
        '20 of 340 selected, 20 stream (limit 20). The list of sources is no longer updated',
      ),
    ).toBeTruthy();
  });

  it('tells the feed the selection and the limit on Apply, and nothing on Cancel; the selection it keeps is the one it applied', async () => {
    const { feed, calls } = setFeed(SOURCES, undefined, summaryOf({ total: 340 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Clear' }));
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Cancel' }));
    await later();
    expect(calls.select).not.toHaveBeenCalled();
    fireEvent.click(summaryButton());
    await later(10);
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Clear' }));
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Apply' }));
    await later();
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(calls.select).toHaveBeenCalledWith({ rules: [], include: [], exclude: [] }, 20);
    fireEvent.click(summaryButton());
    await later(10);
    expect(
      within(dialog())
        .getAllByRole('option')
        .map((option) => option.getAttribute('aria-selected')),
    ).toEqual(['false', 'false', 'false']);
  });

  it('asks the feed for the rows in view again when the revision of its summary changes while it is open', async () => {
    const { feed, calls } = setFeed(SOURCES, undefined, summaryOf({ total: 340, revision: 1 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    expect(calls.list).toHaveBeenCalledTimes(1);
    act(() => {
      feed.set({ summary: summaryOf({ total: 340, revision: 2 }) });
    });
    await later(10);
    expect(calls.list.mock.calls.length).toBeGreaterThan(1);
  });

  it('restores a refused Apply: the selection the picker starts from the next time is the one the feed accepted, and the strip says so', async () => {
    const { feed, calls } = setFeed(SOURCES, undefined, summaryOf({ total: 340 }));
    calls.select.mockRejectedValueOnce(new Error('too many sources'));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Clear' }));
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Apply' }));
    await later();
    expect(within(status()).getByRole('status').textContent).toBe(
      'The sources were not changed: too many sources.',
    );
    fireEvent.click(summaryButton());
    await later(10);
    expect(
      within(dialog())
        .getAllByRole('option')
        .map((option) => option.getAttribute('aria-selected')),
    ).toEqual(['true', 'true', 'true']);
  });

  it('offers "Retry" for a row that failed, through the menu of the row, and for no other row: it asks the feed as the chip\'s Retry does, and the dialog stays open', async () => {
    const failed = source('worker-1', 'proxy', {
      state: 'failed',
      message: 'Forbidden',
      code: 'FORBIDDEN',
    });
    const listing = [source('worker-1', 'app'), failed, source('worker-2', 'app')];
    const calls = catalogOf({ sources: listing.map((listed) => rowOf(listed)) });
    const { feed } = setFeed(listing, calls, summaryOf({ total: 340, failed: 1, streaming: 2 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    const rows = within(dialog()).getAllByRole('option');
    fireEvent.contextMenu(rows[0] ?? document.body, { button: 2, clientX: 10, clientY: 10 });
    expect(screen.queryByRole('menuitem', { name: 'Retry' })).toBeNull();
    fireEvent.contextMenu(rows[1] ?? document.body, { button: 2, clientX: 10, clientY: 10 });
    fireEvent.click(entry('Retry'));
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(calls.select).toHaveBeenCalledWith(
      { rules: [{ defaultsOnly: true }], include: [PROXY_1], exclude: [] },
      undefined,
    );
    expect(dialog()).toBeTruthy();
  });
});

describe('when nothing streams', () => {
  const stalled = { failureClass: 'FORBIDDEN', failed: 20, message: 'Forbidden' };

  it('says that no source is streaming, how many failed and why, in the place of the list, with a way to choose sources', () => {
    const { feed } = setFeed(
      SOURCES,
      undefined,
      summaryOf({ total: 340, streaming: 0, selected: 20, failed: 20 }),
    );
    mount(feed);
    act(() => {
      feed.set({ stalled });
    });
    frames();
    const empty = screen
      .getAllByRole('status')
      .find((element) => element.textContent?.includes('No source is streaming'));
    expect(empty?.textContent).toContain('No source is streaming · 20 failed: Forbidden');
    expect(empty?.textContent).not.toContain('Waiting for lines');
    expect(within(empty!).getByRole('button', { name: 'Choose sources' })).toBeTruthy();
  });

  it('says why, and that it tries again, where it said "Connecting…" while every source is opened again after a failure', () => {
    const { feed } = setFeed(
      SOURCES,
      undefined,
      summaryOf({ total: 2, selected: 2, streaming: 2, failureClass: 'unavailable' }),
    );
    mount(feed);
    act(() => {
      feed.set({
        state: 'starting',
        retrying: { failureClass: 'unavailable', message: 'The source could not be reached' },
      });
    });
    frames();
    expect(screen.getByText('The source could not be reached. Retrying…')).toBeTruthy();
    expect(screen.queryByText('Connecting…')).toBeNull();
  });

  it('opens the picker when "Choose sources" is pressed and the strip is the summary', async () => {
    const { feed } = setFeed(
      SOURCES,
      undefined,
      summaryOf({ total: 340, streaming: 0, selected: 20, failed: 20 }),
    );
    mount(feed);
    act(() => {
      feed.set({ stalled });
    });
    frames();
    const empty = screen
      .getAllByRole('status')
      .find((element) => element.textContent?.includes('No source is streaming'))!;
    fireEvent.click(within(empty).getByRole('button', { name: 'Choose sources' }));
    await later(10);
    expect(dialog()).toBeTruthy();
  });

  it('puts the person on the chips when "Choose sources" is pressed and the strip is chips', () => {
    const { feed } = setFeed();
    mount(feed);
    act(() => {
      feed.set({ stalled });
    });
    frames();
    const empty = screen
      .getAllByRole('status')
      .find((element) => element.textContent?.includes('No source is streaming'))!;
    fireEvent.click(within(empty).getByRole('button', { name: 'Choose sources' }));
    expect(chips()).toContain(document.activeElement);
  });

  it('puts the person on the chip that is the Tab stop of the strip, the one that last had the focus and not the first, when "Choose sources" is pressed and the strip is chips', () => {
    const { feed } = setFeed();
    mount(feed);
    act(() => {
      feed.set({ stalled });
    });
    frames();
    const [first, second] = chips();
    first?.focus();
    fireEvent.keyDown(first ?? document.body, { key: 'ArrowRight' });
    expect(document.activeElement).toBe(second);
    second?.blur();
    const empty = screen
      .getAllByRole('status')
      .find((element) => element.textContent?.includes('No source is streaming'))!;
    fireEvent.click(within(empty).getByRole('button', { name: 'Choose sources' }));
    expect(document.activeElement).toBe(second);
  });

  it('says nothing of it once a source streams again', () => {
    const { feed } = setFeed();
    mount(feed);
    act(() => {
      feed.set({ stalled });
    });
    frames();
    expect(screen.queryByText(/No source is streaming/)).not.toBeNull();
    act(() => {
      feed.set({ stalled: undefined });
    });
    frames();
    expect(screen.queryByText(/No source is streaming/)).toBeNull();
  });
});

// The first real run of LOGS-MS (evidence 22-j-nologs-web-logs): the cluster refused the logs of the sources of a workload (24 of 60 failed). The scheduler held promotions back after failures of one class in a row, so the 36 that
// waited did not wait for a slot, and the strip said "0 of 60 sources · 36 more match (limit 20) · 24 failed", the footer of the picker said the same with the limit, and the picker offered "Raise limit to 60". What the host says
// comes from the feed's own words: the class in the summary, why each source it lists waits, and the sentence of a source that failed.
describe('when failures hold the sources back', () => {
  const DENIED = 'Access to the logs was denied.';
  /** A catalog of sixty of which the feed lists three: one failed, two wait, and the feed says it is the failures that hold them. */
  const held = [
    source('worker-1', 'app', { state: 'failed', message: DENIED, code: 'FORBIDDEN' }),
    source('worker-1', 'proxy', { state: 'waiting', waitingReason: 'breaker' }),
    source('worker-2', 'app', { state: 'waiting', waitingReason: 'breaker' }),
  ];
  const counts = summaryOf({
    total: 60,
    selected: 60,
    streaming: 0,
    waiting: 36,
    failed: 24,
    failureClass: 'FORBIDDEN',
    limit: 20,
  });
  const emptyNotice = () =>
    screen
      .getAllByRole('status')
      .find((element) => element.textContent?.includes('No source is streaming'));
  /** The summary button: the list that has nothing to say offers "Choose sources" as a button too, which the name of the button must not match. */
  const trigger = () => screen.getByRole('button', { name: /^\d+ of \d+ sources/ });

  it('says in the summary button how many failed and why, and how many are held back, and not that the limit holds them', () => {
    const { feed } = setFeed(held, undefined, counts);
    mount(feed);
    expect(trigger().textContent).toBe(
      '0 of 60 sources · 24 failed: Access to the logs was denied · 36 held back',
    );
  });

  it('says it in the footer of the picker with no limit as the reason, offers no higher limit, and says first that changes are not applied once the draft differs', async () => {
    const { feed } = setFeed(held, undefined, counts);
    mount(feed);
    fireEvent.click(trigger());
    await later(10);
    expect(
      within(dialog()).getByText(
        '60 of 60 selected, 0 stream, 24 failed: Access to the logs was denied, 36 held back',
      ),
    ).toBeTruthy();
    expect(within(dialog()).queryByRole('button', { name: /Raise limit/ })).toBeNull();
    fireEvent.click(within(dialog()).getAllByRole('option')[0]);
    await later();
    expect(
      within(dialog()).getByText(
        'Changes not applied. 60 of 60 selected, 0 stream, 24 failed: Access to the logs was denied, 36 held back',
      ),
    ).toBeTruthy();
  });

  it('says in the place of the list that no source is streaming, how many failed and why, and how many are held back, with a way to choose sources: the stalled fact is not there while sources wait', () => {
    const { feed } = setFeed(held, undefined, counts);
    mount(feed);
    frames();
    const empty = emptyNotice();
    expect(empty?.textContent).toContain(
      'No source is streaming · 24 failed: Access to the logs was denied · 36 held back',
    );
    expect(empty?.textContent).not.toContain('Waiting for lines');
    expect(within(empty!).getByRole('button', { name: 'Choose sources' })).toBeTruthy();
  });

  it('says what it said while the limit is why sources wait, though the feed carries the class of failures that did not stop the session', () => {
    const limited = [
      source('worker-1', 'app'),
      source('worker-1', 'proxy', { state: 'failed', message: DENIED, code: 'FORBIDDEN' }),
      source('worker-2', 'app', { state: 'waiting', waitingReason: 'limit' }),
    ];
    const { feed } = setFeed(
      limited,
      undefined,
      summaryOf({
        total: 60,
        selected: 60,
        streaming: 20,
        waiting: 36,
        failed: 4,
        failureClass: 'FORBIDDEN',
      }),
    );
    mount(feed);
    frames();
    expect(trigger().textContent).toBe('20 of 60 sources · 36 more match (limit 20) · 4 failed');
    expect(emptyNotice()).toBeUndefined();
  });

  it('goes back to the words of the limit when a source streams again, and the notice of the list goes', () => {
    const { feed } = setFeed(held, undefined, counts);
    mount(feed);
    frames();
    expect(emptyNotice()).toBeTruthy();
    act(() => {
      feed.set({
        sources: [
          source('worker-1', 'app', { state: 'failed', message: DENIED, code: 'FORBIDDEN' }),
          source('worker-1', 'proxy'),
          source('worker-2', 'app', { state: 'waiting', waitingReason: 'limit' }),
        ],
        summary: summaryOf({ ...counts, streaming: 20, waiting: 16, revision: 2 }),
      });
    });
    frames();
    expect(trigger().textContent).toBe('20 of 60 sources · 16 more match (limit 20) · 24 failed');
    expect(emptyNotice()).toBeUndefined();
  });
});

describe('when the session ended', () => {
  it('says how it ended in the status strip, after the state, as the feed worded it', () => {
    const { feed } = setFeed();
    mount(feed);
    act(() => {
      feed.set({ state: 'ended', endMessage: 'The read ended: 3 sources were not read.' });
    });
    frames();
    expect(statusBarText()).toContain('Stream ended');
    expect(said()).toBe('The read ended: 3 sources were not read.');
  });

  it('says nothing of an end that carried no words: the region is there, and empty', () => {
    const { feed } = setFeed();
    mount(feed);
    expect(said()).toBe('');
    act(() => {
      feed.set({ state: 'ended' });
    });
    frames();
    expect(said()).toBe('');
  });

  it('says nothing of an end while the session runs, though the feed holds the words of one', () => {
    const { feed } = setFeed();
    mount(feed);
    act(() => {
      feed.set({ endMessage: 'The read ended: 3 sources were not read.' });
    });
    frames();
    expect(said()).toBe('');
  });

  it("says how it ended and not a refusal that came before it: the person's news is over with the session", async () => {
    const { feed, calls } = setFeed();
    calls.select.mockRejectedValueOnce(new Error('The plugin cannot change the sources'));
    mount(feed);
    press('worker-2 · app');
    await later();
    expect(said()).toBe('The sources were not changed: The plugin cannot change the sources.');
    act(() => {
      feed.set({ state: 'ended', endMessage: 'The read ended.' });
    });
    frames();
    expect(said()).toBe('The read ended.');
  });
});

describe('when the session is over', () => {
  /** Two sources write two lines each, and the view has read them. */
  const written = (feed: FakeFeed) => {
    act(() => {
      feed.push(2, APP_1);
      feed.push(2, APP_2);
    });
    frames();
  };

  it('has the chips as a filter of the view alone once the session ended: a press hides the lines of its source and asks the feed nothing, and the words of the end stay', async () => {
    const { feed, calls } = setFeed();
    mount(feed);
    written(feed);
    expect(cells()).toHaveLength(4);
    act(() => {
      feed.set({ state: 'ended', endMessage: 'The read ended.' });
    });
    frames();
    press('worker-2 · app');
    await later();
    frames();
    expect(pressed()).toEqual(['true', 'true', 'false']);
    expect(new Set(cells())).toEqual(new Set(['worker-1 · app']));
    expect(said()).toBe('The read ended.');
    press('worker-2 · app');
    await later();
    frames();
    expect(pressed()).toEqual(['true', 'true', 'true']);
    expect(cells()).toHaveLength(4);
    expect(calls.select).not.toHaveBeenCalled();
    expect(said()).toBe('The read ended.');
  });

  it('is the same for a session that was stopped: its stream is closed, and the registry says it ended', async () => {
    const { feed, calls } = setFeed();
    const { streams, session } = mount(feed);
    written(feed);
    act(() => {
      streams.stopOf(session.id)?.();
    });
    frames();
    press('worker-2 · app');
    await later();
    frames();
    expect(pressed()).toEqual(['true', 'true', 'false']);
    expect(new Set(cells())).toEqual(new Set(['worker-1 · app']));
    expect(calls.select).not.toHaveBeenCalled();
    expect(said()).toBe('');
  });

  it("is the same for a session that its plugin's unload kept: its stream is closed, and the lines it had read are what the filter is over", async () => {
    const { feed, calls } = setFeed();
    const { store } = mount(feed);
    written(feed);
    act(() => {
      store.syncPlugins([]);
    });
    frames();
    press('worker-2 · app');
    await later();
    frames();
    expect(pressed()).toEqual(['true', 'true', 'false']);
    expect(new Set(cells())).toEqual(new Set(['worker-1 · app']));
    expect(calls.select).not.toHaveBeenCalled();
  });

  it('is the same for a feed that failed', async () => {
    const { feed, calls } = setFeed();
    mount(feed);
    written(feed);
    act(() => {
      feed.set({ state: 'failed', cause: { stage: 'session', message: 'The plugin stopped.' } });
    });
    frames();
    press('worker-2 · app');
    await later();
    frames();
    expect(pressed()).toEqual(['true', 'true', 'false']);
    expect(new Set(cells())).toEqual(new Set(['worker-1 · app']));
    expect(calls.select).not.toHaveBeenCalled();
  });

  it('has "Show only this" and "Show all" in the menu of a chip, and no "Retry": no one is left to retry with', () => {
    const { feed, calls } = setFeed(
      [
        source('worker-1', 'app'),
        source('worker-1', 'proxy', { state: 'failed', message: 'Forbidden', code: 'FORBIDDEN' }),
        source('worker-2', 'app'),
      ],
      undefined,
      summaryOf({ failed: 1, streaming: 2 }),
    );
    mount(feed);
    act(() => {
      feed.set({ state: 'ended' });
    });
    frames();
    contextMenu('worker-1 · proxy');
    expect(screen.queryByRole('menuitem', { name: 'Retry' })).toBeNull();
    fireEvent.click(entry('Show only this'));
    expect(pressed()).toEqual(['false', 'true', 'false']);
    contextMenu('worker-1 · app');
    fireEvent.click(entry('Show all'));
    expect(pressed()).toEqual(['true', 'true', 'true']);
    expect(calls.select).not.toHaveBeenCalled();
  });

  it('starts from what the strip showed while the session ran: a source the person turned off stays off, and its lines stay hidden, until the person turns it on', async () => {
    const { feed, calls } = setFeed();
    mount(feed);
    written(feed);
    press('worker-2 · app');
    await later();
    // The feed applied it: it lists the source as not selected.
    act(() => {
      feed.set({
        sources: [
          source('worker-1', 'app'),
          source('worker-1', 'proxy'),
          source('worker-2', 'app', { state: 'available', selected: false }),
        ],
        summary: summaryOf({ selected: 2, streaming: 2, revision: 2 }),
      });
    });
    frames();
    expect(pressed()).toEqual(['true', 'true', 'false']);
    act(() => {
      feed.set({ state: 'ended' });
    });
    frames();
    expect(pressed()).toEqual(['true', 'true', 'false']);
    expect(new Set(cells())).toEqual(new Set(['worker-1 · app']));
    press('worker-2 · app');
    frames();
    expect(pressed()).toEqual(['true', 'true', 'true']);
    expect(cells()).toHaveLength(4);
    expect(calls.select).toHaveBeenCalledTimes(1);
  });

  it("tells the feed nothing of a change that waits for its turn when the session ends, and says nothing of the refusal that comes back after the end: the person's presses stand in the view", async () => {
    const { feed, calls } = setFeed();
    const answer = Promise.withResolvers<{ revision: number; limit: number }>();
    calls.select.mockReturnValueOnce(answer.promise);
    mount(feed);
    written(feed);
    press('worker-1 · app');
    press('worker-2 · app');
    act(() => {
      feed.set({ state: 'ended', endMessage: 'The read ended.' });
    });
    frames();
    act(() => {
      answer.reject(new Error('The log session has ended.'));
    });
    await later();
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(said()).toBe('The read ended.');
    expect(pressed()).toEqual(['false', 'true', 'false']);
    expect(cells()).toHaveLength(0);
  });

  it('has a picker over the sources it lists, for the view alone: the feed is not asked for a page, and Apply hides the lines of the sources that were unticked', async () => {
    narrowBox();
    const { feed, calls } = setFeed();
    mount(feed);
    written(feed);
    act(() => {
      feed.set({ state: 'ended' });
    });
    frames();
    expect(summaryButton().textContent).toBe('3 of 3 sources');
    fireEvent.click(summaryButton());
    await later(10);
    expect(calls.list).not.toHaveBeenCalled();
    expect(
      within(dialog())
        .getAllByRole('option')
        .map((option) => option.getAttribute('aria-selected')),
    ).toEqual(['true', 'true', 'true']);
    fireEvent.click(within(dialog()).getAllByRole('option')[2] ?? document.body);
    fireEvent.click(within(dialog()).getByRole('button', { name: 'Apply' }));
    await later();
    frames();
    expect(new Set(cells())).toEqual(new Set(['worker-1 · app']));
    expect(summaryButton().textContent).toBe('2 of 3 sources');
    expect(calls.select).not.toHaveBeenCalled();
  });
});

describe('when the feed stopped following its catalog', () => {
  it('says so in the status strip, as chips do not have the footer of the picker: the sources it lists are not updated any more', () => {
    const { feed } = setFeed();
    mount(feed);
    expect(said()).toBe('');
    act(() => {
      feed.set({ summary: summaryOf({ catalogStopped: true }) });
    });
    frames();
    expect(said()).toBe('The list of sources is no longer updated.');
  });

  it('leaves the sentence of a refusal in front of it, and says it again once the refusal is gone', async () => {
    const { feed, calls } = setFeed(SOURCES, undefined, summaryOf({ catalogStopped: true }));
    calls.select.mockRejectedValueOnce(new Error('no'));
    mount(feed);
    expect(said()).toBe('The list of sources is no longer updated.');
    press('worker-2 · app');
    await later();
    expect(said()).toBe('The sources were not changed: no.');
    press('worker-2 · app');
    expect(said()).toBe('The list of sources is no longer updated.');
  });

  it('says nothing of it once the session ended: there is nothing left to follow', () => {
    const { feed } = setFeed(SOURCES, undefined, summaryOf({ catalogStopped: true }));
    mount(feed);
    act(() => {
      feed.set({ state: 'ended' });
    });
    frames();
    expect(said()).toBe('');
  });
});

describe('the set of sources whose lines the view does not draw', () => {
  const hook = (feed: FakeFeed) =>
    renderHook(() =>
      useLogSources({
        feed,
        status: feed,
        initial: DEFAULT_SELECTION,
        select: async () => Promise.resolve({ revision: 2, limit: 20 }),
        root: { current: null },
      }),
    );

  it('is the same set while its members do not change, whatever the feed publishes, and a new one when a member does: the view draws its buffer again for a new set', () => {
    const feed = fakeFeed({
      state: 'streaming',
      sources: [
        source('worker-1', 'app'),
        source('worker-1', 'proxy', { state: 'available', selected: false }),
      ],
      dimensions: DIMENSIONS,
      summary: summaryOf({ total: 2, selected: 1, streaming: 1 }),
      catalog: catalogOf().catalog,
    });
    const { result } = hook(feed);
    const first = result.current.hiddenSources;
    expect([...first]).toEqual([PROXY_1]);
    act(() => {
      feed.set({
        sources: [
          source('worker-1', 'app'),
          source('worker-1', 'proxy', { state: 'available', selected: false }),
        ],
      });
    });
    expect(result.current.hiddenSources).toBe(first);
    act(() => {
      feed.set({ sources: [source('worker-1', 'app'), source('worker-1', 'proxy')] });
    });
    expect(result.current.hiddenSources).not.toBe(first);
    expect([...result.current.hiddenSources]).toEqual([]);
  });
});
