import { MenuHost, ThemeProvider } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { createPanelStore, type PanelStore, type Session } from '../../core/panel';
import { installPopover, teardown } from '../../notices/testing';
import { DEFAULT_SELECTION, type LogSourceCatalog, type LogSourcePage, type LogSourceRow, type LogSourceSelection } from './catalog';
import type { LogSourceListing, LogSummary } from './feed';
import { createLogStreams, type LogStreams } from './LogStreams';
import { LogsBody } from './LogsBody';
import { fakeFeed, type FakeFeed } from './testing';
import { LOGS_TOOL } from './tool';

// The sources of a Logs session in the host's body (LOGS-MS S4b): the strip of sources in the log's filter row, the picker over the feed's catalog, the choice the person makes and what the feed is told of it, the lines of the
// sources that are turned off, and what the log says when nothing streams or the session ended. A feed of a set of sources is a `fakeFeed` that lists sources, says its counts and has the three calls of a catalog, which the test
// answers; nothing here names a kind of source: the sources are invented and the words come from the feed. jsdom has no layout: the geometry the list reads is stubbed, the strip's box has no width (so it shows chips, unless the
// listing is part of a larger catalog), and time is the test's.

const LIST = { height: 625, header: 25, row: 24 };
const isList = (element: Element) => element.getAttribute('role') === 'grid';
const isProbe = (element: Element) => element.getAttribute('aria-hidden') === 'true' && element.parentElement !== null && isList(element.parentElement);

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
    return { x: 0, y: 0, top: 0, left: 0, right: 0, bottom: height, width: 0, height, toJSON: () => ({}) };
  };
});

afterAll(teardown);

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'requestAnimationFrame', 'cancelAnimationFrame', 'performance', 'Date'] });
  // jsdom has no canvas: the strip measures a text with an estimate of its own.
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const DIMENSIONS = [
  { key: 'instance', label: 'Instance' },
  { key: 'part', label: 'Part' },
];

const source = (instance: string, part: string, over: Partial<LogSourceListing> = {}): LogSourceListing => ({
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
const SOURCES: readonly LogSourceListing[] = [source('worker-1', 'app'), source('worker-1', 'proxy'), source('worker-2', 'app')];
// A chip says its source's label until the source has written a line: then it says what the log's Source column says (the values of the dimensions that vary), as the kit's strip does.
const NAMES = ['worker-1/app', 'worker-1/proxy', 'worker-2/app'];
const WORDS: Readonly<Record<string, string>> = { 'worker-1 · app': 'worker-1/app', 'worker-1 · proxy': 'worker-1/proxy', 'worker-2 · app': 'worker-2/app' };

const summaryOf = (patch: Partial<LogSummary> = {}): LogSummary => ({ total: 3, selected: 3, streaming: 3, waiting: 0, pending: 0, failed: 0, failureClass: '', limit: 20, ceiling: 100, revision: 1, catalogStopped: false, ...patch });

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
  const list = vi.fn<LogSourceCatalog['list']>(async () => Promise.resolve({ sources: SOURCES.map((listed) => rowOf(listed)), next: undefined, revision: 1, total: 3, matching: 3, ...page }));
  const facetValues = vi.fn<LogSourceCatalog['facetValues']>(async () => Promise.resolve({ values: [{ value: 'worker-3' }], next: undefined }));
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

function mount(feed: FakeFeed, options: { readonly selection?: LogSourceSelection; readonly limit?: number } = {}): Mounted {
  const store = createPanelStore();
  store.registerTool(LOGS_TOOL);
  store.syncPlugins([{ id: 'acme', tools: [] }]);
  const streams = createLogStreams(store);
  streams.attach();
  const opened = streams.open({ plugin: 'acme', id: 'item/orders-api/app', title: 'orders-api/app', scope: 'north', open: () => feed }, options.selection === undefined && options.limit === undefined ? undefined : options);
  const session = store.getSnapshot().sessions[opened?.id ?? ''];
  if (session === undefined) {
    throw new Error('the session did not open');
  }

  render(
    <ThemeProvider>
      <MenuHost>
        <LogsBody streams={streams} session={session} visible />
      </MenuHost>
    </ThemeProvider>,
  );
  return { store, streams, feed, session };
}

/** A feed of a set of sources: it lists them, says its counts and has the calls of a catalog. */
function setFeed(listing: readonly LogSourceListing[] = SOURCES, calls: Calls = catalogOf(), summary: LogSummary | undefined = summaryOf()): { readonly feed: FakeFeed; readonly calls: Calls } {
  return { feed: fakeFeed({ state: 'streaming', sources: listing, dimensions: DIMENSIONS, ...(summary === undefined ? {} : { summary }), catalog: calls.catalog }), calls };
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
const cells = () => [...document.querySelectorAll('[role="row"][data-n] [role="gridcell"]:nth-child(3)')].map((cell) => cell.textContent);
/** A chip is pressed and the strip reports it 300 ms after the last press. */
const press = (name: string) => {
  fireEvent.click(chip(name));
  act(() => {
    vi.advanceTimersByTime(300);
  });
};

const summaryButton = () => screen.getByRole('button', { name: /sources/ });
const dialog = () => screen.getByRole('dialog', { name: 'Sources' });

describe('the strip of sources', () => {
  it('is not drawn for a feed with one source: there is nothing to choose among', () => {
    const { feed } = setFeed([SOURCES[0]], undefined, summaryOf({ total: 1, streaming: 1, selected: 1 }));
    mount(feed);
    expect(strip()).toBeNull();
    expect(document.querySelector('[data-ov-part="source-chips"]')).toBeNull();
  });

  it('is drawn for a feed that lists more than one source: a chip for each, in the filter row, named for the group', () => {
    const { feed } = setFeed();
    mount(feed);
    expect(chips().map((button) => button.textContent)).toEqual(NAMES);
    expect(within(screen.getByRole('group', { name: 'Log filters' })).getByRole('group', { name: 'Sources' })).toBeTruthy();
  });

  it('is drawn for a feed that lists one source and says its catalog holds more, as the one control that opens the picker', () => {
    const { feed } = setFeed([SOURCES[0]], undefined, summaryOf({ total: 340, streaming: 1, selected: 1 }));
    mount(feed);
    expect(strip()).toBeNull();
    expect(summaryButton().textContent).toBe('1 of 1 sources');
    expect(summaryButton().getAttribute('aria-haspopup')).toBe('dialog');
  });

  it('appears while the session is open when the feed lists a second source', () => {
    const feed = fakeFeed({ state: 'streaming', sources: [SOURCES[0]], dimensions: DIMENSIONS, catalog: catalogOf().catalog });
    mount(feed);
    expect(document.querySelector('[data-ov-part="source-chips"]')).toBeNull();
    act(() => {
      feed.set({ sources: SOURCES });
    });
    expect(chips()).toHaveLength(3);
  });

  it('adds no listener to the feed: the registry\'s, and the view\'s two, are all it has', () => {
    const { feed } = setFeed();
    mount(feed);
    expect(feed.listeners()).toBe(3);
  });

  it('shows the sources that are selected as pressed, and a source the feed lists and has not selected as not', () => {
    const { feed } = setFeed([source('worker-1', 'app'), source('worker-1', 'proxy', { state: 'available', selected: false }), source('worker-2', 'app', { state: 'waiting', selected: true })]);
    mount(feed);
    expect(pressed()).toEqual(['true', 'false', 'true']);
  });

  it('says a state in words and in a glyph, never in colour alone, in the chip\'s tip: waiting says why in the feed\'s words, and a failed one how it failed', () => {
    const { feed } = setFeed([source('worker-1', 'app'), source('worker-1', 'proxy', { state: 'failed', message: 'Forbidden', code: 'FORBIDDEN' }), source('worker-2', 'app', { state: 'waiting', waitingReason: 'limit' })], undefined, summaryOf({ waiting: 1, failed: 1, streaming: 1 }));
    mount(feed);
    expect(chip('worker-1 · proxy').getAttribute('data-ov-tip')).toContain('Failed: Forbidden');
    expect(chip('worker-2 · app').getAttribute('data-ov-tip')).toContain('Waiting: limit 20 reached');
  });
});

describe('a chip pressed', () => {
  it('leaves the source out at once, and asks the feed to select the sources without it: it is added to the selection\'s exclusions', () => {
    const { feed, calls } = setFeed();
    mount(feed);
    press('worker-2 · app');
    expect(pressed()).toEqual(['true', 'true', 'false']);
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(calls.select).toHaveBeenCalledWith({ rules: [{ defaultsOnly: true }], include: [], exclude: [APP_2] }, undefined);
  });

  it('takes the source back by taking it out of the exclusions, and shows it on at once', async () => {
    const { feed, calls } = setFeed();
    mount(feed);
    press('worker-2 · app');
    await later();
    press('worker-2 · app');
    expect(pressed()).toEqual(['true', 'true', 'true']);
    expect(calls.select).toHaveBeenLastCalledWith({ rules: [{ defaultsOnly: true }], include: [], exclude: [] }, undefined);
  });

  it('pins a source that no rule takes when it is turned on: it is listed, not selected and not left out', () => {
    const { feed, calls } = setFeed([source('worker-1', 'app'), source('worker-1', 'proxy', { state: 'available', selected: false }), source('worker-2', 'app')]);
    mount(feed);
    press('worker-1 · proxy');
    expect(pressed()).toEqual(['true', 'true', 'true']);
    expect(calls.select).toHaveBeenCalledWith({ rules: [{ defaultsOnly: true }], include: [PROXY_1], exclude: [] }, undefined);
  });

  it('names what a fixed selection streams: a source is left out of it by forgetting its name, and taken by naming it', async () => {
    const { feed, calls } = setFeed();
    mount(feed, { selection: { rules: [], include: [APP_1, PROXY_1, APP_2], exclude: [] } });
    press('worker-1 · proxy');
    expect(calls.select).toHaveBeenLastCalledWith({ rules: [], include: [APP_1, APP_2], exclude: [] }, undefined);
    await later();
    press('worker-1 · proxy');
    expect(calls.select).toHaveBeenLastCalledWith({ rules: [], include: [APP_1, APP_2, PROXY_1], exclude: [] }, undefined);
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
      feed.set({ sources: [source('worker-1', 'app'), source('worker-1', 'proxy'), source('worker-2', 'app', { state: 'available', selected: false })], summary: summaryOf({ revision: 2, selected: 2, streaming: 2 }) });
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
    expect(within(status()).getByRole('status').textContent).toBe('The sources were not changed: The plugin cannot change the sources.');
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
    expect(calls.select).toHaveBeenLastCalledWith({ rules: [{ defaultsOnly: true }], include: [], exclude: [PROXY_1] }, undefined);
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
  const open = (name: string) => {
    fireEvent.contextMenu(chip(name), { button: 2, clientX: 10, clientY: 10 });
  };

  const entry = (name: string) => screen.getByRole('menuitem', { name });

  it('has "Show only this", which selects that one source, pinned, and nothing else', () => {
    const { feed, calls } = setFeed();
    mount(feed);
    open('worker-1 · proxy');
    fireEvent.click(entry('Show only this'));
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(calls.select).toHaveBeenCalledWith({ rules: [], include: [PROXY_1], exclude: [] }, undefined);
    expect(pressed()).toEqual(['false', 'true', 'false']);
  });

  it('has "Show all", which restores the default rule', async () => {
    const { feed, calls } = setFeed();
    mount(feed);
    press('worker-2 · app');
    await later();
    open('worker-1 · app');
    fireEvent.click(entry('Show all'));
    expect(calls.select).toHaveBeenLastCalledWith(DEFAULT_SELECTION, undefined);
    expect(pressed()).toEqual(['true', 'true', 'true']);
  });

  it('is what the kit says it is when a presses leave one source on: that is a press, not "only this", and leaves the rules and the exclusions of the sources it turned off', () => {
    const { feed, calls } = setFeed([source('worker-1', 'app'), source('worker-1', 'proxy')], undefined, summaryOf({ total: 2, streaming: 2, selected: 2 }));
    mount(feed);
    press('worker-1 · app');
    expect(calls.select).toHaveBeenCalledWith({ rules: [{ defaultsOnly: true }], include: [], exclude: [APP_1] }, undefined);
  });

  it('has "Retry" for a source that failed, and not for the others', () => {
    const { feed } = setFeed([source('worker-1', 'app'), source('worker-1', 'proxy', { state: 'failed', message: 'Forbidden', code: 'FORBIDDEN' }), source('worker-2', 'app')], undefined, summaryOf({ failed: 1, streaming: 2 }));
    mount(feed);
    open('worker-1 · app');
    expect(screen.queryByRole('menuitem', { name: 'Retry' })).toBeNull();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    open('worker-1 · proxy');
    expect(entry('Retry')).toBeTruthy();
  });

  it('pins a failed source again when "Retry" is chosen: the pin is what asks for another try', () => {
    const { feed, calls } = setFeed([source('worker-1', 'app'), source('worker-1', 'proxy', { state: 'failed', message: 'Forbidden', code: 'FORBIDDEN' }), source('worker-2', 'app')], undefined, summaryOf({ failed: 1, streaming: 2 }));
    mount(feed);
    open('worker-1 · proxy');
    fireEvent.click(entry('Retry'));
    expect(calls.select).toHaveBeenCalledTimes(1);
    expect(calls.select).toHaveBeenCalledWith({ rules: [{ defaultsOnly: true }], include: [PROXY_1], exclude: [] }, undefined);
  });

  it('takes the pin of a failed source away and puts it back when it was pinned already: a pin that does not change asks for nothing', async () => {
    const { feed, calls } = setFeed([source('worker-1', 'app'), source('worker-1', 'proxy', { state: 'failed', message: 'Forbidden', pinned: true }), source('worker-2', 'app')], undefined, summaryOf({ failed: 1, streaming: 2 }));
    const fixed: LogSourceSelection = { rules: [], include: [APP_1, PROXY_1, APP_2], exclude: [] };
    mount(feed, { selection: fixed });
    open('worker-1 · proxy');
    fireEvent.click(entry('Retry'));
    await later();
    // The first call is the host's own, when it opened the target with the selection it had; then the pin is taken away, and put back.
    expect(calls.select.mock.calls.map(([selection]) => selection)).toEqual([
      fixed,
      { rules: [], include: [APP_1, APP_2], exclude: [] },
      { rules: [], include: [APP_1, APP_2, PROXY_1], exclude: [] },
    ]);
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
    const empty = screen.getAllByRole('status').find((element) => element.textContent?.includes('No lines from the shown sources'));
    expect(empty).toBeTruthy();
    expect(within(empty!).getByRole('button', { name: 'Choose sources' })).toBeTruthy();
  });

  it('stay hidden when the source the person turned off is no longer listed: a catalog of more than fifty sources lists only the ones that are selected', async () => {
    const { feed, calls } = setFeed([source('worker-1', 'app'), source('worker-2', 'app')], undefined, summaryOf({ total: 340, streaming: 2, selected: 2 }));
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
      feed.set({ sources: [], summary: summaryOf({ total: 340, streaming: 0, selected: 0, revision: 2 }) });
    });
    frames();
    expect(cells()).toHaveLength(0);
    act(() => {
      feed.set({ sources: [source('worker-2', 'app')], summary: summaryOf({ total: 340, streaming: 1, selected: 1, revision: 3 }) });
    });
    frames();
    // Only the instance varies among the sources the view has heard of, so that is what the Source column says.
    expect(new Set(cells())).toEqual(new Set(['worker-2']));
  });

  it('are drawn for a source that was removed, until the person turns it off: it is gone from the catalog, and what it wrote is still worth reading', async () => {
    const { feed, calls } = setFeed([source('worker-1', 'app'), source('worker-1', 'proxy', { state: 'removed', selected: false }), source('worker-2', 'app')]);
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
    expect(calls.select).not.toHaveBeenCalled();
    await later();
    press('worker-1 · proxy');
    frames();
    expect(cells()).toHaveLength(4);
    expect(calls.select).not.toHaveBeenCalled();
  });
});

describe('a feed with several sources and no calls to change them', () => {
  const noCatalog = () => fakeFeed({ state: 'streaming', sources: SOURCES.map(({ id, label, labels, state }) => ({ id, label, labels, state })), dimensions: DIMENSIONS });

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
});

describe('the summary button and its picker', () => {
  it('says how many of the whole catalog stream, how many more match, with the limit, and how many failed', () => {
    const { feed } = setFeed(SOURCES, undefined, summaryOf({ total: 340, selected: 340, streaming: 20, waiting: 318, failed: 2, failureClass: 'FORBIDDEN' }));
    mount(feed);
    expect(summaryButton().textContent).toBe('20 of 340 sources · 318 more match (limit 20) · 2 failed');
  });

  it('says only how many stream when nothing waits and nothing failed, and is a Tab stop like every control', () => {
    const { feed } = setFeed(SOURCES, undefined, summaryOf({ total: 340, selected: 20, streaming: 20 }));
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
    fireEvent.change(within(dialog()).getByRole('searchbox', { name: 'Search Sources' }), { target: { value: 'proxy' } });
    await later(200);
    expect(calls.list).toHaveBeenLastCalledWith({ text: 'proxy', where: [], states: undefined }, undefined, expect.any(AbortSignal));
    const first = calls.list.mock.calls[0]?.[2];
    expect(first?.aborted).toBe(true);
  });

  it('passes the values chosen of a dimension as a filter of the query', async () => {
    const calls = catalogOf({
      facets: [{ key: 'instance', values: [{ value: 'worker-1', count: 2 }, { value: 'worker-2', count: 1 }], more: false }],
    });
    const { feed } = setFeed(SOURCES, calls, summaryOf({ total: 340 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    fireEvent.click(within(dialog()).getByRole('button', { name: /Instance/ }));
    await later(10);
    // The value of the dimension, not a row of the list that is named for the same instance.
    const value = screen.getAllByRole('option', { name: /worker-2/ }).find((option) => !(option.textContent ?? '').includes('/'));
    if (value === undefined) {
      throw new Error('The dimension lists no value worker-2');
    }

    fireEvent.click(value);
    await later(10);
    expect(calls.list).toHaveBeenLastCalledWith({ text: '', where: [{ key: 'instance', values: ['worker-2'] }], states: undefined }, undefined, expect.any(AbortSignal));
  });

  it('pages the values of a dimension that has more than it listed through the feed, with the abort signal', async () => {
    const calls = catalogOf({ facets: [{ key: 'instance', values: [{ value: 'worker-1', count: 2 }], more: true }] });
    const { feed } = setFeed(SOURCES, calls, summaryOf({ total: 340 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    fireEvent.click(within(dialog()).getByRole('button', { name: /Instance/ }));
    await later(10);
    fireEvent.click(screen.getByRole('button', { name: 'More values' }));
    await later(10);
    expect(calls.facetValues).toHaveBeenCalledWith('instance', '', undefined, expect.any(AbortSignal));
  });

  it('starts from the session\'s selection: a row the selection takes is ticked, and one it leaves out is not', async () => {
    const calls = catalogOf();
    const { feed } = setFeed(SOURCES, calls, summaryOf({ total: 340 }));
    mount(feed, { selection: { rules: [], include: [APP_1], exclude: [] } });
    fireEvent.click(summaryButton());
    await later(10);
    expect(within(dialog()).getAllByRole('option').map((option) => option.getAttribute('aria-selected'))).toEqual(['true', 'false', 'false']);
  });

  it('says the selection that is applied in its footer, and that changes are not applied while the draft differs', async () => {
    const { feed } = setFeed(SOURCES, undefined, summaryOf({ total: 340, selected: 20, streaming: 20 }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    expect(within(dialog()).getByText('20 of 340 selected, 20 stream (limit 20)')).toBeTruthy();
    fireEvent.click(within(dialog()).getAllByRole('option')[0]);
    await later();
    expect(within(dialog()).getByText('20 of 340 selected, 20 stream (limit 20), changes not applied')).toBeTruthy();
  });

  it('says in the button and in the footer how many more match, with the limit, when sources wait, and offers to raise the limit to the number selected, up to what the feed allows', async () => {
    const { feed, calls } = setFeed(SOURCES, undefined, summaryOf({ total: 340, selected: 340, streaming: 20, waiting: 320, ceiling: 100 }));
    mount(feed);
    expect(summaryButton().textContent).toBe('20 of 340 sources · 320 more match (limit 20)');
    fireEvent.click(summaryButton());
    await later(10);
    expect(within(dialog()).getByText('340 of 340 selected, 20 stream, 320 more match (limit 20)')).toBeTruthy();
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
    const { feed } = setFeed(SOURCES, undefined, summaryOf({ total: 340, selected: 20, streaming: 20, catalogStopped: true }));
    mount(feed);
    fireEvent.click(summaryButton());
    await later(10);
    expect(within(dialog()).getByText('20 of 340 selected, 20 stream (limit 20). The list of sources is no longer updated')).toBeTruthy();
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
    expect(within(dialog()).getAllByRole('option').map((option) => option.getAttribute('aria-selected'))).toEqual(['false', 'false', 'false']);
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
    expect(within(status()).getByRole('status').textContent).toBe('The sources were not changed: too many sources.');
    fireEvent.click(summaryButton());
    await later(10);
    expect(within(dialog()).getAllByRole('option').map((option) => option.getAttribute('aria-selected'))).toEqual(['true', 'true', 'true']);
  });
});

describe('when nothing streams', () => {
  const stalled = { failureClass: 'FORBIDDEN', failed: 20, message: 'Forbidden' };

  it('says that no source is streaming, how many failed and why, in the place of the list, with a way to choose sources', () => {
    const { feed } = setFeed(SOURCES, undefined, summaryOf({ total: 340, streaming: 0, selected: 20, failed: 20 }));
    mount(feed);
    act(() => {
      feed.set({ stalled });
    });
    frames();
    const empty = screen.getAllByRole('status').find((element) => element.textContent?.includes('No source is streaming'));
    expect(empty?.textContent).toContain('No source is streaming · 20 failed: Forbidden');
    expect(empty?.textContent).not.toContain('Waiting for lines');
    expect(within(empty!).getByRole('button', { name: 'Choose sources' })).toBeTruthy();
  });

  it('opens the picker when "Choose sources" is pressed and the strip is the summary', async () => {
    const { feed } = setFeed(SOURCES, undefined, summaryOf({ total: 340, streaming: 0, selected: 20, failed: 20 }));
    mount(feed);
    act(() => {
      feed.set({ stalled });
    });
    frames();
    const empty = screen.getAllByRole('status').find((element) => element.textContent?.includes('No source is streaming'))!;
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
    const empty = screen.getAllByRole('status').find((element) => element.textContent?.includes('No source is streaming'))!;
    fireEvent.click(within(empty).getByRole('button', { name: 'Choose sources' }));
    expect(chips()).toContain(document.activeElement);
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

describe('when the session ended', () => {
  it('says how it ended in the status strip, after the state, as the feed worded it', () => {
    const { feed } = setFeed();
    mount(feed);
    act(() => {
      feed.set({ state: 'ended', endMessage: 'The read ended: 3 sources were not read.' });
    });
    frames();
    expect(status().textContent).toContain('Stream ended');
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

  it('says a refusal of a change before it says how the session ended', async () => {
    const { feed, calls } = setFeed();
    calls.select.mockRejectedValueOnce(new Error('The log session is closed.'));
    mount(feed);
    act(() => {
      feed.set({ state: 'ended', endMessage: 'The read ended.' });
    });
    frames();
    press('worker-2 · app');
    await later();
    expect(within(status()).getByRole('status').textContent).toBe('The sources were not changed: The log session is closed.');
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
