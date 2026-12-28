import { MenuHost, ThemeProvider } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, type PanelStore } from '../../core/panel';
import { installPopover, teardown } from '../../notices/testing';
import type { LogSourceCatalog } from './catalog';
import type { LogOpenOptions, LogSourceListing, LogSupportedOptions, LogTarget } from './feed';
import { createLogStreams, type LogStreams } from './LogStreams';
import { LogsBody } from './LogsBody';
import { fakeFeed, type FakeFeed, type FakeFeedOptions } from './testing';
import { LOGS_TOOL } from './tool';

// Since and Previous in the filter row of a Logs session (LOGS-MS 4.5): a control that the feed says its resource supports and that reads the log again in the same session, with the plugin's own words for it. Against the real
// registry and the host's body, with invented feeds: the plugin is a target whose `open` hands out the feeds a test gives it. What is asserted is what a person sees and does: which controls are drawn, what they say, what pressing
// one does to the log and to the session, what carries over to the new feed, what a refusal leaves, and when the controls cannot be used. jsdom has no layout: the geometry the list reads is stubbed and time is the test's.

const LIST = { height: 625, header: 25, row: 24 };
const isList = (element: Element) => element.getAttribute('role') === 'grid';
const isProbe = (element: Element) =>
  element.getAttribute('aria-hidden') === 'true' &&
  element.parentElement !== null &&
  isList(element.parentElement);

beforeAll(() => {
  // A popover is drawn by the engine's own rule, which jsdom has not: the shared stand-in displays every popover, so the menu is there for a query.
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

const NOW = new Date('2026-12-02T10:00:00.000Z');

beforeEach(() => {
  // The clock starts at NOW: a fake animation frame comes at 16 - ((now - start) % 16) ms, where `start` is the real time of the install, and `setSystemTime(NOW)` left it there, so once the real clock passed NOW the remainder was negative and
  // a frame came 17 to 31 ms later, not within the 16 ms of a frame.
  vi.useFakeTimers({
    now: NOW,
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
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {
        // The strip of sources is told no width: it draws its chips.
      }

      unobserve() {
        // Nothing is watched.
      }

      disconnect() {
        // Nothing is watched.
      }
    },
  );
  // jsdom has no canvas: the strip measures a text with an estimate of its own.
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const BOTH: LogSupportedOptions = {
  since: { label: 'Since' },
  previous: { label: 'Previous instance' },
};

/** A feed that runs and says what its resource supports. */
const running = (over: FakeFeedOptions = {}): FakeFeed =>
  fakeFeed({ state: 'streaming', options: BOTH, ...over });

type Mounted = {
  readonly store: PanelStore;
  readonly streams: LogStreams;
  readonly id: string;
  readonly open: ReturnType<typeof vi.fn<LogTarget['open']>>;
};

/** A session whose target opens the feeds it is given, one for each call. A feed that is an `Error` is a plugin that refuses. */
function mount(feeds: ReadonlyArray<FakeFeed | Error>): Mounted {
  const store = createPanelStore();
  store.registerTool(LOGS_TOOL);
  store.syncPlugins([{ id: 'acme', tools: [] }]);
  const streams = createLogStreams(store);
  streams.attach();
  const queue = [...feeds];
  const open = vi.fn<LogTarget['open']>((): FakeFeed => {
    const next = queue.shift();
    if (next === undefined || next instanceof Error) {
      throw next ?? new Error('the test gave the target no feed');
    }

    return next;
  });
  const opened = streams.open({
    plugin: 'acme',
    id: 'item/orders-api/app',
    title: 'orders-api/app',
    scope: 'north',
    open,
  });
  const id = opened?.id ?? '';
  const session = store.getSnapshot().sessions[id];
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
  return { store, streams, id, open };
}

const frames = (count = 30) => {
  act(() => {
    vi.advanceTimersByTime(16 * count);
  });
};

const group = () => document.querySelector('[data-ov-part="read-options"]');
const since = (): HTMLElement =>
  within(screen.getByRole('group', { name: 'Log filters' })).getByRole('button', {
    name: /^(Since|From|Range)/,
  });
const previous = (name = 'Previous instance'): HTMLElement =>
  within(screen.getByRole('group', { name: 'Log filters' })).getByRole('button', { name });
const status = () => screen.getByRole('group', { name: 'Session status' });
/** What the note of the status strip says: the region is always in the strip, empty at rest. */
const said = () => within(status()).getByRole('status').textContent;
/** What the strip says of the sources that are not read, after its numbers. */
const unread = () => status().querySelector('[data-ov-part="log-unread"]')?.textContent ?? '';
const cells = () =>
  [...document.querySelectorAll('[role="row"][data-n] [role="gridcell"]:last-child')].map(
    (cell) => cell.textContent,
  );
const described = (control: HTMLElement) =>
  document.getElementById(control.getAttribute('aria-describedby') ?? '')?.textContent ?? null;

/** Chooses a range in the menu of the Since control. */
const choose = (name: string) => {
  fireEvent.click(since());
  fireEvent.click(
    within(screen.getByRole('menu', { name: 'Since' })).getByRole('menuitemradio', { name }),
  );
  frames();
};

describe('which controls are drawn', () => {
  it('draws none for a feed that does not say it supports either: no group in the filter row, nothing in its place', () => {
    mount([fakeFeed({ state: 'streaming' })]);
    expect(group()).toBeNull();
    expect(screen.queryByRole('button', { name: /Since/ })).toBeNull();
  });

  it("draws Since alone for a feed that supports a range, with the plugin's own word for it, saying the choice in force", () => {
    mount([running({ options: { since: { label: 'From' } } })]);
    expect(since().textContent).toBe('From: latest lines');
    expect(screen.queryByRole('button', { name: 'Previous instance' })).toBeNull();
  });

  it("draws Previous alone for a feed that supports the previous reading, as a toggle named with the plugin's own label, and off", () => {
    mount([running({ options: { previous: { label: 'Earlier run' } } })]);
    expect(previous('Earlier run').getAttribute('aria-pressed')).toBe('false');
    expect(screen.queryByRole('button', { name: /^Since/ })).toBeNull();
  });

  it('draws both in one group of the filter row, Since first, after the level filter and before the strip of sources', () => {
    mount([running({ sources: [{ id: 'a' }, { id: 'b' }] })]);
    const row = screen.getByRole('group', { name: 'Log filters' });
    const parts = [...row.children].map(
      (child) => child.getAttribute('data-ov-part') ?? child.getAttribute('aria-label'),
    );
    expect(parts.slice(-3)).toEqual(['Minimum level', 'read-options', 'source-chips']);
    expect(
      within(group() as HTMLElement)
        .getAllByRole('button')
        .map((button) => button.textContent),
    ).toEqual(['Since: latest lines', 'Previous instance']);
  });

  it('draws them for a feed that lists one source or none: they are about how the log is read, and not about its sources', () => {
    mount([running({ sources: [{ id: 'a' }] })]);
    expect(group()).not.toBeNull();
    expect(document.querySelector('[data-ov-part="source-chips"]')).toBeNull();
  });
});

describe('Since', () => {
  it("offers the default and five ranges in its menu, the one in force checked, named with the plugin's word", () => {
    mount([running()]);
    fireEvent.click(since());
    const menu = screen.getByRole('menu', { name: 'Since' });
    const items = within(menu).getAllByRole('menuitemradio');
    expect(items.map((item) => item.textContent)).toEqual([
      'Latest lines',
      'Last 5 minutes',
      'Last 15 minutes',
      'Last hour',
      'Last 6 hours',
      'Last 24 hours',
    ]);
    expect(items.map((item) => item.getAttribute('aria-checked'))).toEqual([
      'true',
      'false',
      'false',
      'false',
      'false',
      'false',
    ]);
  });

  it("reads the log again from the time that was chosen: the plugin's open is given it as an absolute time, worked out at the press, and the control says the choice", () => {
    const { open } = mount([running(), running()]);
    choose('Last 15 minutes');
    expect(open).toHaveBeenCalledTimes(2);
    expect(open.mock.calls[1]?.[0]?.since).toEqual(new Date('2026-12-02T09:45:00.000Z'));
    expect(open.mock.calls[1]?.[0]?.previous).toBe(false);
    expect(since().textContent).toBe('Since: last 15 minutes');
    fireEvent.click(since());
    const checked = within(screen.getByRole('menu', { name: 'Since' }))
      .getAllByRole('menuitemradio')
      .filter((item) => item.getAttribute('aria-checked') === 'true');
    expect(checked.map((item) => item.textContent)).toEqual(['Last 15 minutes']);
  });

  it("says in the status strip that the log was read again, in the host's words: once, and it is the note of the session until something newer is said", () => {
    mount([running(), running()]);
    expect(said()).toBe('');
    choose('Last 15 minutes');
    expect(said()).toBe('Read again: last 15 minutes');
  });

  it('goes back to the default with its first choice: the plugin is opened with no time and the note says the latest lines', () => {
    const { open } = mount([running(), running(), running()]);
    choose('Last hour');
    choose('Latest lines');
    expect(open.mock.calls[2]?.[0]?.since).toBeUndefined();
    expect(since().textContent).toBe('Since: latest lines');
    expect(said()).toBe('Read again: latest lines');
  });

  it("reads nothing again for the feed's own tail when it is the choice in force: there is no time to count again", () => {
    const { open } = mount([running(), running()]);
    choose('Latest lines');
    expect(open).toHaveBeenCalledTimes(1);
    expect(said()).toBe('');
  });

  it("reads a range again when it is pressed while it is the choice in force: the time is counted back from the press, the log is the new feed's and the note says it again", () => {
    const { open } = mount([running(), running(), running()]);
    choose('Last 5 minutes');
    expect(open.mock.calls[1]?.[0]?.since).toEqual(new Date('2026-12-02T09:55:00.000Z'));
    expect(said()).toBe('Read again: last 5 minutes');
    act(() => {
      vi.advanceTimersByTime(60 * 60_000);
    });
    expect(said()).toBe('');
    const pressedAt = Date.now();
    choose('Last 5 minutes');
    expect(open).toHaveBeenCalledTimes(3);
    expect(open.mock.calls[2]?.[0]?.since).toEqual(new Date(pressedAt - 5 * 60_000));
    expect(since().textContent).toBe('Since: last 5 minutes');
    expect(said()).toBe('Read again: last 5 minutes');
  });
});

describe('Previous', () => {
  it("reads the log again with the previous instance when it is pressed, is pressed and says the plugin's word in the note; pressed again it reads the log as it was", () => {
    const { open } = mount([running(), running(), running()]);
    fireEvent.click(previous());
    frames();
    expect(open.mock.calls[1]?.[0]).toMatchObject({ previous: true });
    expect(previous().getAttribute('aria-pressed')).toBe('true');
    expect(said()).toBe('Read again: Previous instance');
    fireEvent.click(previous());
    frames();
    expect(open.mock.calls[2]?.[0]).toMatchObject({ previous: false });
    expect(previous().getAttribute('aria-pressed')).toBe('false');
    expect(said()).toBe('Read again: latest lines');
  });

  it('counts the range back from the press of Previous, and not from the press of the range: the time is worked out at each reading, and the note says both', () => {
    const { open } = mount([running(), running(), running()]);
    choose('Last 5 minutes');
    expect(open.mock.calls[1]?.[0]?.since).toEqual(new Date('2026-12-02T09:55:00.000Z'));
    act(() => {
      vi.advanceTimersByTime(30 * 60_000);
    });
    const pressedAt = Date.now();
    fireEvent.click(previous());
    frames();
    expect(open.mock.calls[2]?.[0]?.since).toEqual(new Date(pressedAt - 5 * 60_000));
    expect(open.mock.calls[2]?.[0]?.previous).toBe(true);
    expect(said()).toBe('Read again: last 5 minutes, Previous instance');
  });
});

describe('what the strip says of a reading', () => {
  const sourcesOf = (): LogSourceListing[] => [
    { id: 'a', label: 'a', state: 'streaming', selected: true },
    { id: 'b', label: 'b', state: 'streaming', selected: true },
  ];
  const catalogOf = (): LogSourceCatalog => ({
    list: vi.fn<LogSourceCatalog['list']>(async () =>
      Promise.resolve({ sources: [], next: undefined }),
    ),
    facetValues: vi.fn<LogSourceCatalog['facetValues']>(async () =>
      Promise.resolve({ values: [], next: undefined }),
    ),
    select: vi.fn<LogSourceCatalog['select']>(async () =>
      Promise.resolve({ revision: 2, limit: 20 }),
    ),
  });
  /** Chooses a range with no time passing after the press: what the strip says at once. */
  const pick = (name: string) => {
    fireEvent.click(since());
    fireEvent.click(
      within(screen.getByRole('menu', { name: 'Since' })).getByRole('menuitemradio', { name }),
    );
  };

  it('is that the log was read again for 8 s, as the note of an export is, and then nothing', () => {
    mount([running(), running()]);
    pick('Last 15 minutes');
    expect(said()).toBe('Read again: last 15 minutes');
    act(() => {
      vi.advanceTimersByTime(7999);
    });
    expect(said()).toBe('Read again: last 15 minutes');
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(said()).toBe('');
  });

  it('keeps saying how many older lines were dropped from a range that was read whole: the note of the reading stands beside it for 8 s and does not hide it', () => {
    // A range has no tail, so a long one can reach the view with the feed's own drop in it: the first batch says 50 lines were dropped before the ones it carries.
    const feed = running();
    let said50 = false;
    const range: FakeFeed = {
      ...feed,
      read: (max) => {
        if (said50) {
          return feed.read(max);
        }

        said50 = true;
        return {
          lines: [
            { seq: 1, source: 'a', timestamp: '', text: 'one', level: undefined },
            { seq: 2, source: 'a', timestamp: '', text: 'two', level: undefined },
          ],
          dropped: 50,
          held: 0,
        };
      },
    };
    mount([running(), range]);
    pick('Last hour');
    feed.wake();
    frames();
    const dropped = () => within(status()).getByText(/older lines? dropped/).textContent;
    expect(said()).toBe('Read again: last hour');
    expect(dropped()).toMatch(/50 older lines dropped$/);
    act(() => {
      vi.advanceTimersByTime(8000);
    });
    expect(said()).toBe('');
    expect(dropped()).toMatch(/50 older lines dropped$/);
  });

  it('says the news of a second reading as long as the first: each reading starts its 8 s again', () => {
    mount([running(), running(), running()]);
    pick('Last 15 minutes');
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    fireEvent.click(previous());
    act(() => {
      vi.advanceTimersByTime(7999);
    });
    expect(said()).toBe('Read again: last 15 minutes, Previous instance');
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(said()).toBe('');
  });

  it('says why a reading was refused for 8 s too, and then nothing', () => {
    mount([running(), new Error('Not now')]);
    fireEvent.click(previous());
    expect(said()).toBe('The log was not read again: Not now.');
    act(() => {
      vi.advanceTimersByTime(8000);
    });
    expect(said()).toBe('');
  });

  it('is gone when the reader changes which sources the feed streams: the next change of the sources is the news then', async () => {
    const catalog = catalogOf();
    mount([running({ sources: sourcesOf(), catalog }), running({ sources: sourcesOf(), catalog })]);
    fireEvent.click(previous());
    expect(said()).toBe('Read again: Previous instance');
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button')[0],
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    expect(catalog.select).toHaveBeenCalledTimes(2);
    expect(said()).toBe('');
  });

  it('is gone when the reader turns a source off in the view alone, for a feed that has no calls to change them', () => {
    mount([running({ sources: sourcesOf() }), running({ sources: sourcesOf() })]);
    fireEvent.click(previous());
    expect(said()).toBe('Read again: Previous instance');
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button')[0],
    );
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(said()).toBe('');
  });

  it("says that the list of sources is no longer updated, and not that the log was read again, when the feed stopped following its catalog: the feed's own fact outranks the news", () => {
    const stopped = {
      total: 2,
      selected: 2,
      streaming: 2,
      limit: 20,
      ceiling: 100,
      revision: 1,
      catalogStopped: true,
    };
    mount([running(), running({ sources: sourcesOf(), summary: stopped })]);
    fireEvent.click(previous());
    frames();
    expect(said()).toBe('The list of sources is no longer updated.');
  });
});

describe('what the view keeps across a reading', () => {
  const listed = (id: string): LogSourceListing => ({
    id,
    label: id,
    state: 'streaming',
    selected: true,
  });
  const ended = (id: string): LogSourceListing => ({
    id,
    label: id,
    state: 'ended',
    selected: true,
    message: 'No previous instance',
    replay: 'live',
  });
  const chips = () =>
    within(screen.getByRole('group', { name: 'Sources' }))
      .getAllByRole('button')
      .map((chip) => chip.getAttribute('data-ov-tip')?.split('\n')[0]);
  const control = (name: string) => screen.getByRole('button', { name });

  it("keeps the chips of the sources the feed listed while the new feed lists none, and draws the new feed's own when it lists some: the strip does not go for the time the new feed takes to say its sources", () => {
    const next = running();
    mount([running({ sources: [listed('a'), listed('b')] }), next]);
    expect(chips()).toEqual(['a', 'b']);
    fireEvent.click(previous());
    frames();
    expect(chips()).toEqual(['a', 'b']);
    act(() => {
      next.set({ sources: [listed('c'), listed('d')] });
    });
    expect(chips()).toEqual(['c', 'd']);
  });

  it('says nothing of every source ended from the sources that were kept: the new feed has said nothing of its sources, and the list and the strip are as they are for a feed that was not read again', () => {
    mount([running({ sources: [ended('a'), ended('b')] }), running()]);
    fireEvent.click(previous());
    frames();
    expect(chips()).toEqual(['a', 'b']);
    expect(screen.queryByText(/Every source has ended/)).toBeNull();
    expect(said()).toBe('Read again: Previous instance');
  });

  it('stays paused when the reader had paused the log: the new feed is paused too, and the strip offers Resume', () => {
    const first = running();
    const next = running();
    mount([first, next]);
    fireEvent.click(control('Pause log updates'));
    expect(first.getSnapshot().paused).toBe(true);
    fireEvent.click(previous());
    frames();
    expect(next.getSnapshot().paused).toBe(true);
    expect(control('Pause log updates').getAttribute('aria-pressed')).toBe('true');
    expect(within(status()).getByRole('button', { name: 'Resume' })).toBeTruthy();
  });

  it('does not pause a log that was running: the new feed is as it comes', () => {
    const next = running();
    mount([running(), next]);
    fireEvent.click(previous());
    frames();
    expect(next.getSnapshot().paused).toBe(false);
    expect(control('Pause log updates').getAttribute('aria-pressed')).toBe('false');
  });

  it('stops following when the reader had stopped: the log of the new feed is not drawn at its end, and a reader who was following goes on following', () => {
    mount([running(), running(), running()]);
    expect(control('Follow').getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(previous());
    frames();
    expect(control('Follow').getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(control('Follow'));
    expect(control('Follow').getAttribute('aria-pressed')).toBe('false');
    fireEvent.click(previous());
    frames();
    expect(control('Follow').getAttribute('aria-pressed')).toBe('false');
  });
});

describe('what the strip says of a source across a reading (D9: a source keeps its words while the set of known values does not change)', () => {
  // The two sources are instances of one set: their names share a long start, which the strip leaves out of each of them while both are known (`q28cq`, `t7v6w`), and says whole when one is.
  const NAMES = { off: 'levels-58878c5d56-q28cq', on: 'levels-58878c5d56-t7v6w' };
  const dimensions = [{ key: 'member', label: 'Member' }];
  const instance = (name: string, state: LogSourceListing['state']): LogSourceListing => ({
    id: `${name}/app`,
    label: `${name}/app`,
    state,
    labels: { member: name },
  });
  const words = () =>
    within(screen.getByRole('group', { name: 'Sources' }))
      .getAllByRole('button')
      .map((chip) => chip.textContent);
  const both = (): LogSourceListing[] => [
    instance(NAMES.off, 'streaming'),
    instance(NAMES.on, 'streaming'),
  ];

  it('says the same of the source that stays after the reader turned its sibling off and read the log again: the new feed lists the sibling as available and has heard of one source only', () => {
    const next = running({
      sources: [instance(NAMES.off, 'available'), instance(NAMES.on, 'streaming')],
      dimensions,
    });
    const first = running({ sources: both(), dimensions });
    mount([first, next]);
    first.push(1, `${NAMES.off}/app`);
    first.push(1, `${NAMES.on}/app`);
    frames();
    expect(words()).toEqual(['q28cq', 't7v6w']);
    // The chip of the first instance is turned off: the strip reports it 300 ms after the press.
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button')[0],
    );
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(words()).toEqual(['q28cq', 't7v6w']);
    choose('Last 5 minutes');
    next.push(1, `${NAMES.on}/app`);
    frames();
    expect(words()).toEqual(['q28cq', 't7v6w']);
  });

  it('says the same while the new feed has listed nothing yet and the strip goes on with the listing of the feed that went, and when the new feed lists its own', () => {
    const next = running();
    const first = running({ sources: both(), dimensions });
    mount([first, next]);
    first.push(1, `${NAMES.off}/app`);
    first.push(1, `${NAMES.on}/app`);
    frames();
    choose('Last 5 minutes');
    expect(words()).toEqual(['q28cq', 't7v6w']);
    act(() => {
      next.set({
        sources: [instance(NAMES.off, 'available'), instance(NAMES.on, 'streaming')],
        dimensions,
      });
    });
    frames();
    expect(words()).toEqual(['q28cq', 't7v6w']);
    next.push(1, `${NAMES.on}/app`);
    frames();
    expect(words()).toEqual(['q28cq', 't7v6w']);
  });
});

describe('what the choice of sources keeps across a reading', () => {
  const sourcesOf = (): LogSourceListing[] =>
    ['a', 'b', 'c'].map((id) => ({ id, label: id, state: 'streaming', selected: true }));
  const catalogOf = (select: LogSourceCatalog['select']): LogSourceCatalog => ({
    list: vi.fn<LogSourceCatalog['list']>(async () =>
      Promise.resolve({ sources: [], next: undefined }),
    ),
    facetValues: vi.fn<LogSourceCatalog['facetValues']>(async () =>
      Promise.resolve({ values: [], next: undefined }),
    ),
    select,
  });

  const answering = () =>
    vi.fn<LogSourceCatalog['select']>(async () => Promise.resolve({ revision: 5, limit: 20 }));
  const chip = (id: string): HTMLElement => {
    const found = within(screen.getByRole('group', { name: 'Sources' }))
      .getAllByRole('button')
      .find((one) => one.getAttribute('data-ov-tip')?.split('\n')[0] === id);
    if (found === undefined) {
      throw new Error(`No chip says ${id}`);
    }

    return found;
  };

  const settled = async () => {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
  };

  it('starts the choice of the new feed from the selection the reader had made: a source turned off before the reading is still off when the next is turned off after it', async () => {
    const select = answering();
    mount([
      running({ sources: sourcesOf(), catalog: catalogOf(select) }),
      running({ sources: sourcesOf(), catalog: catalogOf(select) }),
    ]);
    fireEvent.click(chip('a'));
    await settled();
    expect(select.mock.calls.map(([selection]) => selection.exclude)).toEqual([['a']]);
    fireEvent.click(previous());
    frames();
    fireEvent.click(chip('b'));
    await settled();
    // The registry tells the new feed the selection it was opened with, and the press that follows is the next call.
    expect(select.mock.calls.map(([selection]) => [...selection.exclude].sort())).toEqual([
      ['a'],
      ['a'],
      ['a', 'b'],
    ]);
  });

  it('keeps the lines of a source that is gone from the catalog and was turned off out of the log of the new feed: what the reader hid in the view stays hidden after the reading, and the lines of the others are drawn', async () => {
    const gone = (): LogSourceListing[] => [
      { id: 'a', label: 'a', state: 'removed', selected: false },
      { id: 'b', label: 'b', state: 'streaming', selected: true },
      { id: 'c', label: 'c', state: 'streaming', selected: true },
    ];
    const next = running({ sources: sourcesOf().slice(1), catalog: catalogOf(answering()) });
    mount([running({ sources: gone(), catalog: catalogOf(answering()) }), next]);
    fireEvent.click(chip('a'));
    await settled();
    fireEvent.click(previous());
    frames();
    act(() => {
      next.lines([
        { source: 'a', text: 'from a' },
        { source: 'b', text: 'from b' },
      ]);
    });
    frames();
    expect(cells()).toEqual(['from b']);
  });
});

describe('the log after it was read again', () => {
  it("is the new feed's: what the old feed made is gone from the view, and the new feed's lines are there", () => {
    const first = running();
    const next = running();
    mount([first, next]);
    first.push(3);
    frames();
    expect(cells()).toHaveLength(3);
    next.push(2);
    fireEvent.click(previous());
    frames();
    expect(cells()).toEqual(['line 1', 'line 2']);
    expect(first.closed()).toBe(1);
    expect(next.closed()).toBe(0);
  });

  it("keeps the session: the tab's title and place, and the one session that streams, are the ones it had", () => {
    const { store, id } = mount([running(), running()]);
    const before = store.getSnapshot();
    fireEvent.click(previous());
    frames();
    const after = store.getSnapshot();
    expect(after.order).toEqual(before.order);
    expect(after.sessions[id]).toMatchObject({
      id,
      title: 'orders-api/app',
      scope: 'north',
      tool: 'logs',
    });
    expect(Object.keys(after.sessions)).toEqual([id]);
  });

  it('keeps the level filter and the text of the find bar the reader had', () => {
    mount([running(), running()]);
    fireEvent.click(screen.getByRole('radio', { name: 'Error+' }));
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'timeout' } });
    fireEvent.click(previous());
    frames();
    expect(screen.getByRole('radio', { name: 'Error+' }).getAttribute('aria-checked')).toBe('true');
    expect(screen.getByRole<HTMLInputElement>('searchbox').value).toBe('timeout');
  });

  it("keeps Wrap lines and the clock the reader chose: the toolbar says so, and the new feed's list wraps (LOGS-MS D11)", () => {
    mount([running(), running()]);
    fireEvent.click(screen.getByRole('button', { name: 'Wrap lines' }));
    fireEvent.click(screen.getByRole('button', { name: 'Show timestamps in UTC' }));
    expect(screen.getByRole('grid').getAttribute('data-ov-wrap')).toBe('true');
    fireEvent.click(previous());
    frames();
    expect(screen.getByRole('button', { name: 'Wrap lines' }).getAttribute('aria-pressed')).toBe(
      'true',
    );
    expect(
      screen.getByRole('button', { name: 'Show timestamps in UTC' }).getAttribute('aria-pressed'),
    ).toBe('true');
    expect(screen.getByRole('grid').getAttribute('data-ov-wrap')).toBe('true');
  });

  it('keeps hidden the sources the reader hid, for a log whose sources only its own filter hides: their lines are not drawn in the new feed either', () => {
    const listing: LogSourceListing[] = [
      { id: 'a', label: 'a', state: 'streaming' },
      { id: 'b', label: 'b', state: 'streaming' },
    ];
    const first = running({ sources: listing });
    const next = running({ sources: listing });
    mount([first, next]);
    // The chip of `a` is turned off: the strip reports it 300 ms after the press.
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button')[0],
    );
    act(() => {
      vi.advanceTimersByTime(300);
    });
    next.push(2, 'a');
    next.push(2, 'b');
    fireEvent.click(previous());
    frames();
    const chips = within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button');
    expect(chips.map((chip) => chip.getAttribute('aria-pressed'))).toEqual(['false', 'true']);
    expect(cells()).toHaveLength(2);
  });

  it('opens the new feed with the selection and the limit the session had: the sources the reader turned off stay off', async () => {
    const select = vi.fn<LogSourceCatalog['select']>(async () =>
      Promise.resolve({ revision: 2, limit: 30 }),
    );
    const catalog: LogSourceCatalog = {
      list: vi.fn<LogSourceCatalog['list']>(async () =>
        Promise.resolve({ sources: [], next: undefined }),
      ),
      facetValues: vi.fn<LogSourceCatalog['facetValues']>(async () =>
        Promise.resolve({ values: [], next: undefined }),
      ),
      select,
    };
    const listing: LogSourceListing[] = [
      { id: 'a', label: 'a', state: 'streaming', selected: true },
      { id: 'b', label: 'b', state: 'streaming', selected: true },
    ];
    const { open } = mount([
      running({ sources: listing, catalog }),
      running({ sources: listing, catalog }),
    ]);
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button')[0],
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    expect(select).toHaveBeenCalledTimes(1);
    fireEvent.click(previous());
    frames();
    const options: LogOpenOptions | undefined = open.mock.calls[1]?.[0];
    expect(options?.selection?.exclude).toEqual(['a']);
    expect(options?.limit).toBe(30);
  });
});

describe('a reading the plugin refuses', () => {
  it('leaves the log, the session and the control as they were, and says why', () => {
    const first = running();
    const { store, id, open } = mount([first, new Error('The fixture refused to open again')]);
    first.push(3);
    frames();
    fireEvent.click(previous());
    frames();
    expect(open).toHaveBeenCalledTimes(2);
    expect(previous().getAttribute('aria-pressed')).toBe('false');
    expect(previous().getAttribute('aria-disabled')).toBeNull();
    expect(cells()).toEqual(['line 1', 'line 2', 'line 3']);
    expect(first.closed()).toBe(0);
    expect(said()).toBe('The log was not read again: The fixture refused to open again.');
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'running' });
  });

  it('leaves the range as it was, and the menu says it still is: nothing was chosen', () => {
    mount([running(), new Error('The fixture refused to open again')]);
    choose('Last 6 hours');
    expect(since().textContent).toBe('Since: latest lines');
    expect(said()).toBe('The log was not read again: The fixture refused to open again.');
  });

  it('can be tried again: the controls are not left off', () => {
    const first = running();
    const next = running();
    const { open } = mount([first, new Error('Not now'), next]);
    fireEvent.click(previous());
    frames();
    fireEvent.click(previous());
    frames();
    expect(open).toHaveBeenCalledTimes(3);
    expect(previous().getAttribute('aria-pressed')).toBe('true');
    expect(said()).toBe('Read again: Previous instance');
  });
});

describe('while the log that was read again connects', () => {
  it('has both controls off, with the reason, which is told when they are asked for: they do nothing, and are on again when the new feed starts', async () => {
    const next = running({ state: 'starting' });
    const { open } = mount([running(), next]);
    fireEvent.click(previous());
    frames();
    expect(open).toHaveBeenCalledTimes(2);
    for (const control of [since(), previous()]) {
      expect(control.getAttribute('aria-disabled')).toBe('true');
      expect(described(control)).toBe('The log is connecting');
    }

    fireEvent.click(previous());
    fireEvent.click(since());
    expect(screen.queryByRole('menu')).toBeNull();
    expect(open).toHaveBeenCalledTimes(2);
    await act(async () => {
      next.set({ state: 'streaming' });
    });
    for (const control of [since(), previous()]) {
      expect(control.getAttribute('aria-disabled')).toBeNull();
      expect(described(control)).toBeNull();
    }
  });

  it('keeps the controls in the Tab order while they are off: a control that cannot be used is still a control', () => {
    mount([running(), running({ state: 'starting' })]);
    fireEvent.click(previous());
    frames();
    expect(previous().tabIndex).toBeGreaterThanOrEqual(0);
    expect(since().tabIndex).toBeGreaterThanOrEqual(0);
  });

  it("keeps the old log on screen while the new feed starts, and draws the new feed's when it has started: the old feed is closed then, once, and the note says that the log was read again", async () => {
    const first = running();
    const next = running({ state: 'starting' });
    mount([first, next]);
    first.push(3);
    frames();
    expect(cells()).toEqual(['line 1', 'line 2', 'line 3']);
    fireEvent.click(previous());
    frames();
    expect(cells()).toEqual(['line 1', 'line 2', 'line 3']);
    expect(first.closed()).toBe(0);
    expect(said()).toBe('');
    next.push(2);
    await act(async () => {
      next.set({ state: 'streaming' });
    });
    frames();
    expect(cells()).toEqual(['line 1', 'line 2']);
    expect(first.closed()).toBe(1);
    expect(said()).toBe('Read again: Previous instance');
  });

  it('shows what was asked for while the new feed starts, and what the log was read with before when it fails to: the old lines stay, the strip says why, and the controls are on again', async () => {
    const first = running();
    const next = running({ state: 'starting' });
    mount([first, next]);
    first.push(3);
    frames();
    choose('Last 15 minutes');
    // The face says the range that was asked for; the reason the control is off is in the button too (its hidden description), after it.
    expect(since().textContent?.startsWith('Since: last 15 minutes')).toBe(true);
    expect(previous().getAttribute('aria-pressed')).toBe('false');
    expect(since().getAttribute('aria-disabled')).toBe('true');
    await act(async () => {
      next.set({ state: 'failed', cause: { stage: 'create', message: 'No such container' } });
    });
    expect(since().textContent).toBe('Since: latest lines');
    expect(previous().getAttribute('aria-pressed')).toBe('false');
    expect(since().getAttribute('aria-disabled')).toBeNull();
    expect(previous().getAttribute('aria-disabled')).toBeNull();
    expect(cells()).toEqual(['line 1', 'line 2', 'line 3']);
    expect(first.closed()).toBe(0);
    expect(next.closed()).toBe(1);
    expect(said()).toBe('The log was not read again: No such container.');
  });

  it('shows Previous as pressed while the new feed starts, and as it was when it fails to', async () => {
    const next = running({ state: 'starting' });
    mount([running(), next]);
    fireEvent.click(previous());
    frames();
    expect(previous().getAttribute('aria-pressed')).toBe('true');
    expect(previous().getAttribute('aria-disabled')).toBe('true');
    await act(async () => {
      next.set({ state: 'failed', cause: { stage: 'create', message: 'No such container' } });
    });
    expect(previous().getAttribute('aria-pressed')).toBe('false');
    expect(previous().getAttribute('aria-disabled')).toBeNull();
  });

  it('refuses a change of the sources while the log is being read again, and says why in the strip: the feed is asked nothing', async () => {
    const listing: LogSourceListing[] = [
      { id: 'a', label: 'a', state: 'streaming', selected: true },
      { id: 'b', label: 'b', state: 'streaming', selected: true },
    ];
    const select = vi.fn<LogSourceCatalog['select']>(async () =>
      Promise.resolve({ revision: 2, limit: 20 }),
    );
    const catalog: LogSourceCatalog = {
      list: vi.fn<LogSourceCatalog['list']>(async () =>
        Promise.resolve({ sources: [], next: undefined }),
      ),
      facetValues: vi.fn<LogSourceCatalog['facetValues']>(async () =>
        Promise.resolve({ values: [], next: undefined }),
      ),
      select,
    };
    mount([
      running({ sources: listing, catalog }),
      running({ state: 'starting', sources: listing, catalog }),
    ]);
    fireEvent.click(previous());
    frames();
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button')[0],
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    expect(select).not.toHaveBeenCalled();
    expect(said()).toBe('The sources were not changed: The log is being read again.');
  });
});

describe('while the sources are being changed', () => {
  it('has both controls off, with the reason: a reading made now would be of a selection the feed has not taken yet', async () => {
    const pending = Promise.withResolvers<{ revision: number; limit: number }>();
    const catalog: LogSourceCatalog = {
      list: vi.fn<LogSourceCatalog['list']>(async () =>
        Promise.resolve({ sources: [], next: undefined }),
      ),
      facetValues: vi.fn<LogSourceCatalog['facetValues']>(async () =>
        Promise.resolve({ values: [], next: undefined }),
      ),
      select: vi.fn<LogSourceCatalog['select']>(async () => pending.promise),
    };
    const listing: LogSourceListing[] = [
      { id: 'a', label: 'a', state: 'streaming', selected: true },
      { id: 'b', label: 'b', state: 'streaming', selected: true },
    ];
    const { open } = mount([
      running({ sources: listing, catalog }),
      running({ sources: listing, catalog }),
    ]);
    expect(previous().getAttribute('aria-disabled')).toBeNull();
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button')[0],
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    expect(previous().getAttribute('aria-disabled')).toBe('true');
    expect(described(previous())).toBe('The sources are being changed');
    expect(described(since())).toBe('The sources are being changed');
    fireEvent.click(previous());
    expect(open).toHaveBeenCalledTimes(1);
    await act(async () => {
      pending.resolve({ revision: 2, limit: 20 });
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(previous().getAttribute('aria-disabled')).toBeNull();
  });
});

describe('a session that is over', () => {
  it('draws neither control once the feed ended or failed: its log is read again from the resource, as a new session', () => {
    const feed = running();
    mount([feed]);
    expect(group()).not.toBeNull();
    act(() => {
      feed.set({ state: 'ended' });
    });
    expect(group()).toBeNull();
    cleanup();
    const failing = running();
    mount([failing]);
    act(() => {
      failing.set({ state: 'failed', cause: { stage: 'session', message: 'It broke' } });
    });
    expect(group()).toBeNull();
  });

  it("draws neither once it was stopped, or once its plugin's unload ended it: the lines it holds stay readable and nothing is read again", () => {
    const stopped = mount([running()]);
    act(() => {
      stopped.streams.stopOf(stopped.id)?.();
    });
    expect(group()).toBeNull();
    cleanup();
    const held = mount([running()]);
    act(() => {
      held.store.syncPlugins([]);
    });
    expect(group()).toBeNull();
  });
});

describe('what the new feed says of its resource', () => {
  it("keeps the controls drawn, as they were, while the new feed has not said what its resource supports: the plugin's answer comes after the stream is made", () => {
    const next = running({ options: undefined });
    mount([running(), next]);
    fireEvent.click(previous());
    frames();
    expect(since().textContent).toBe('Since: latest lines');
    expect(previous().getAttribute('aria-pressed')).toBe('true');
  });

  it('draws what the new feed says when it says it: a plugin that now names its range another way, and has no previous reading', () => {
    const next = running({ options: undefined });
    mount([running(), next]);
    fireEvent.click(previous());
    frames();
    act(() => {
      next.set({ options: { since: { label: 'Range' } } });
    });
    expect(since().textContent).toBe('Range: latest lines');
    expect(screen.queryByRole('button', { name: 'Previous instance' })).toBeNull();
  });
});

describe('every source ended with no previous reading', () => {
  const ended = (id: string): LogSourceListing => ({
    id,
    label: id,
    state: 'ended',
    selected: true,
    message: 'No previous instance',
    replay: 'live',
  });

  it("says so in the strip and in the empty list, in the feed's own words: the sources ended, they did not fail", () => {
    const listing = [ended('a'), ended('b')];
    mount([running(), running({ sources: listing })]);
    fireEvent.click(previous());
    frames();
    const chips = within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button');
    expect(chips.map((chip) => chip.getAttribute('data-ov-state'))).toEqual(['ended', 'ended']);
    expect(chips.map((chip) => chip.getAttribute('data-ov-tip'))).toEqual([
      'a\nEnded: No previous instance',
      'b\nEnded: No previous instance',
    ]);
    // The strip says it too, in the kit's words: the host sends no note of the reading over them.
    expect(unread()).toBe('Every source has ended');
    expect(said()).toBe('');
    expect(screen.getByText('Every source has ended: No previous instance')).toBeTruthy();
    expect(screen.queryByText(/failed/)).toBeNull();
  });

  it('says only that every source ended when the sources gave different words, and not when one still streams', () => {
    mount([
      running(),
      running({ sources: [ended('a'), { ...ended('b'), message: 'The source finished' }] }),
    ]);
    fireEvent.click(previous());
    frames();
    expect(unread()).toBe('Every source has ended');
    expect(screen.getAllByText('Every source has ended')).toHaveLength(2);
    cleanup();
    mount([
      running(),
      running({
        sources: [
          ended('a'),
          { id: 'b', label: 'b', state: 'streaming', selected: true, replay: 'live' },
        ],
      }),
    ]);
    fireEvent.click(previous());
    frames();
    expect(screen.queryByText(/Every source has ended/)).toBeNull();
    expect(said()).toBe('Read again: Previous instance');
  });
});

describe('what an earlier change of the sources left behind', () => {
  const sourcesOf = (): LogSourceListing[] => [
    { id: 'a', label: 'a', state: 'streaming', selected: true },
    { id: 'b', label: 'b', state: 'streaming', selected: true },
  ];
  const catalogOf = (select: LogSourceCatalog['select']): LogSourceCatalog => ({
    list: vi.fn<LogSourceCatalog['list']>(async () =>
      Promise.resolve({ sources: [], next: undefined }),
    ),
    facetValues: vi.fn<LogSourceCatalog['facetValues']>(async () =>
      Promise.resolve({ values: [], next: undefined }),
    ),
    select,
  });

  it('does not stand in front of the news of a reading that was refused: the refusal of a change of the sources was about another thing the reader asked, and the newest news is what the strip says', async () => {
    const refusing = catalogOf(
      vi.fn<LogSourceCatalog['select']>(async () =>
        Promise.reject(new Error('The sources are read only')),
      ),
    );
    mount([running({ sources: sourcesOf(), catalog: refusing }), new Error('Not now')]);
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button')[0],
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    expect(said()).toBe('The sources were not changed: The sources are read only.');
    fireEvent.click(previous());
    frames();
    expect(said()).toBe('The log was not read again: Not now.');
  });

  it('does not hold the new feed to what the reader turned on and off before it: the sources the new feed lists are what its listing says, and the counts of the old feed do not make the strip wait for a revision the new one never reaches', async () => {
    const answering = catalogOf(
      vi.fn<LogSourceCatalog['select']>(async () => Promise.resolve({ revision: 5, limit: 20 })),
    );
    mount([
      running({
        sources: sourcesOf(),
        catalog: answering,
        summary: { total: 2, selected: 2, streaming: 2, limit: 20, ceiling: 100, revision: 1 },
      }),
      running({
        sources: sourcesOf(),
        catalog: answering,
        summary: { total: 2, selected: 2, streaming: 2, limit: 20, ceiling: 100, revision: 1 },
      }),
    ]);
    const pressed = () =>
      within(screen.getByRole('group', { name: 'Sources' }))
        .getAllByRole('button')
        .map((chip) => chip.getAttribute('aria-pressed'));
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Sources' })).getAllByRole('button')[0],
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    // The reader's change is on the screen until the feed's summary reaches the revision its answer named.
    expect(pressed()).toEqual(['false', 'true']);
    fireEvent.click(previous());
    frames();
    expect(pressed()).toEqual(['true', 'true']);
  });
});
