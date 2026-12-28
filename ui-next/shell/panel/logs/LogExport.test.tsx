import { MenuHost, ThemeProvider } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, type PanelStore } from '../../core/panel';
import { installPopover, teardown } from '../../notices/testing';
import { createLogStreams } from './LogStreams';
import { LogsBody } from './LogsBody';
import type { FileSink, SaveRoute } from './save';
import { fakeFeed, type FakeFeed, type FakeFeedOptions } from './testing';
import { LOGS_TOOL } from './tool';

// Export (LOGS-MS 4.5, D12), through the host's body with a save route of the test's: a tool after Copy with a menu of two formats; the rows Copy would write, the whole log and not the window; a file named for the session and the
// time; a progress note in the strip and a second export refused while one runs; a failure said in the strip. jsdom has no layout (the geometry the list reads is stubbed) and time is the test's.

const LIST = { height: 625, header: 25, row: 24 };
const isList = (element: Element) => element.getAttribute('role') === 'grid';
const isProbe = (element: Element) =>
  element.getAttribute('aria-hidden') === 'true' &&
  element.parentElement !== null &&
  isList(element.parentElement);
const column = { height: 0 };

beforeAll(() => {
  installPopover();
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get: function get(this: HTMLElement) {
      return isList(this)
        ? LIST.height
        : this.getAttribute('data-shell-part') === 'logsTools'
          ? column.height
          : 0;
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
const STAMP = '2024-01-15T10:30:00.123Z';
const FILE = 'orders-api-app-2026-12-02T10-00-00Z';

/**
 * What the export sent over the message channels it made, one entry for each message. The stand-in for the engine's channel delivers a message 1 ms after it was sent, by the clock's own timer (taken before a test spies on the global one, so
 * that a test can say that the export itself set none), and the test's clock drives it as it drives everything else.
 */
const posted: number[] = [];
let clockTimer: typeof setTimeout = setTimeout;

class TimerChannel {
  readonly port1: { onmessage: ((event: unknown) => void) | null; close: () => void } = {
    onmessage: null,
    close: () => undefined,
  };
  readonly port2 = {
    postMessage: () => {
      posted.push(Date.now());
      clockTimer(() => {
        this.port1.onmessage?.({});
      }, 1);
    },
    close: () => undefined,
  };
}

beforeEach(() => {
  // The clock starts at NOW: a fake animation frame comes at 16 - ((now - start) % 16) ms, where `start` is the real time of the install, and `setSystemTime(NOW)` left it there, so once the real clock passed NOW the remainder was negative and
  // the first frame came 17 to 31 ms later and not within the 16 ms a test lets pass.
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
  column.height = 0;
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe = vi.fn();
      unobserve = vi.fn();
      disconnect = vi.fn();
    },
  );
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
  posted.length = 0;
  clockTimer = globalThis.setTimeout;
  vi.stubGlobal('MessageChannel', TimerChannel);
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: {
      writeText: async (text: string) => {
        copied.push(text);
      },
    },
  });
  copied.length = 0;
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  vi.restoreAllMocks();
  Reflect.deleteProperty(navigator, 'clipboard');
});

const copied: string[] = [];

type Saved = {
  readonly name: string;
  readonly type: string;
  readonly parts: string[];
  ended: boolean;
  aborted: boolean;
};

/** A save route that keeps each file it is asked for, a part at a time; `fail` makes the end of a file throw. */
function route(fail?: string): { readonly save: SaveRoute; readonly files: Saved[] } {
  const files: Saved[] = [];
  return {
    files,
    save: async (name, type): Promise<FileSink> => {
      const file: Saved = { name, type, parts: [], ended: false, aborted: false };
      files.push(file);
      return {
        write: (part) => {
          file.parts.push(part);
        },
        finish: async () => {
          if (fail !== undefined) {
            throw new Error(fail);
          }

          file.ended = true;
          return Promise.resolve(name);
        },
        abort: () => {
          file.aborted = true;
        },
      };
    },
  };
}

type Opened = {
  readonly feed: FakeFeed;
  readonly store: PanelStore;
  readonly id: string;
  /** Shows or hides the body, as the panel does when another session or another tool is on screen. */
  readonly show: (visible: boolean) => void;
};

/** The body of a session over a feed, with the registry and the panel it was made in. */
function open(
  save: SaveRoute,
  sources?: ReadonlyArray<{ readonly id: string; readonly label?: string }>,
  status: FakeFeedOptions = {},
): Opened {
  const store = createPanelStore();
  store.registerTool(LOGS_TOOL);
  store.syncPlugins([{ id: 'acme', tools: [] }]);
  const streams = createLogStreams(store);
  streams.attach();
  const feed = fakeFeed({
    state: 'streaming',
    ...(sources === undefined ? {} : { sources }),
    ...status,
  });
  const opened = streams.open({
    plugin: 'acme',
    id: 'item/orders-api/app',
    title: 'orders-api/app',
    scope: 'north',
    open: () => feed,
  });
  const session = store.getSnapshot().sessions[opened?.id ?? ''];
  if (session === undefined) {
    throw new Error('the session did not open');
  }

  const body = (visible: boolean) => (
    <ThemeProvider>
      <MenuHost>
        <LogsBody streams={streams} session={session} visible={visible} save={save} />
      </MenuHost>
    </ThemeProvider>
  );
  const view = render(body(true));
  return {
    feed,
    store,
    id: session.id,
    show: (visible) => {
      view.rerender(body(visible));
    },
  };
}

function mount(
  save: SaveRoute,
  sources?: ReadonlyArray<{ readonly id: string; readonly label?: string }>,
  status: FakeFeedOptions = {},
): FakeFeed {
  return open(save, sources, status).feed;
}

const frames = (count = 1) => {
  act(() => {
    vi.advanceTimersByTime(16 * count);
  });
};

const lines = (feed: FakeFeed, count: number, source = 'source/main') => {
  act(() => {
    feed.push(count, source, STAMP);
    vi.advanceTimersByTime(16);
  });
};

const toolbar = () => screen.getByRole('toolbar', { name: 'Logs tools' });
const button = (name: string) => within(toolbar()).getByRole('button', { name });
const note = () =>
  within(screen.getByRole('group', { name: 'Session status' })).getByRole('status').textContent;
const settle = async () => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
};

const choose = async (format: 'Text' | 'JSON lines') => {
  fireEvent.click(button('Export'));
  fireEvent.click(
    within(screen.getByRole('menu', { name: 'Export logs' })).getByRole('menuitem', {
      name: format,
    }),
  );
  await settle();
};

describe('the Export button', () => {
  it('stands after Copy, with a menu of two formats named Text and JSON lines', () => {
    const { save } = route();
    const feed = mount(save);
    lines(feed, 3);
    expect(
      within(toolbar())
        .getAllByRole('button')
        .map((one) => one.getAttribute('aria-label'))
        .slice(-2),
    ).toEqual(['Copy', 'Export']);
    expect(button('Export').getAttribute('aria-haspopup')).toBe('menu');
    expect(button('Export').querySelector('[data-ov-glyph]')?.getAttribute('data-ov-glyph')).toBe(
      'download',
    );
    fireEvent.click(button('Export'));
    expect(
      within(screen.getByRole('menu', { name: 'Export logs' }))
        .getAllByRole('menuitem')
        .map((item) => item.textContent),
    ).toEqual(['Text', 'JSON lines']);
  });

  it('cannot apply with nothing to write, and says why: no line yet, or a level filter that hides every one', () => {
    const { save, files } = route();
    const feed = mount(save);
    expect(button('Export').getAttribute('aria-disabled')).toBe('true');
    expect(button('Export').getAttribute('data-ov-tip')).toBe('Export\nThere are no lines yet');
    fireEvent.click(button('Export'));
    expect(screen.queryByRole('menu', { name: 'Export logs' })).toBeNull();
    lines(feed, 4);
    fireEvent.click(screen.getByRole('radio', { name: 'Error+' }));
    frames(2);
    expect(button('Export').getAttribute('data-ov-tip')).toBe('Export\nNo lines match the filters');
    expect(files).toEqual([]);
  });
});

describe('an export as text', () => {
  it('writes the file Copy would write, every line, with a line feed after each, named for the session and the time in UTC, and says so in the strip', async () => {
    const { save, files } = route();
    const feed = mount(save);
    lines(feed, 5);
    fireEvent.click(button('Copy'));
    await settle();
    await choose('Text');
    expect(files).toHaveLength(1);
    const file = files[0];
    expect(file?.name).toBe(`${FILE}.log`);
    expect(file?.type).toMatch(/^text\/plain/);
    expect(file?.ended).toBe(true);
    expect(file?.parts.join('')).toBe(`${copied[0] ?? ''}\n`);
    expect(note()).toBe(`Exported 5 lines as ${FILE}.log.`);
  });

  it('writes the clock the rows show: UTC with its Z once the timestamps toggle says so', async () => {
    const { save, files } = route();
    const feed = mount(save);
    lines(feed, 2);
    fireEvent.click(button('Show timestamps in UTC'));
    frames(1);
    await choose('Text');
    expect(
      (files[0]?.parts.join('') ?? '')
        .split('\n')
        .filter(Boolean)
        .every((line) => line.startsWith('10:30:00.123Z ')),
    ).toBe(true);
  });

  it('writes only the lines the level filter lets through, as Copy does', async () => {
    const { save, files } = route();
    const feed = mount(save);
    act(() => {
      feed.lines([
        { text: 'fine', level: 'info' },
        { text: 'broke', level: 'error' },
        { text: 'odd', level: 'warn' },
      ]);
      vi.advanceTimersByTime(16);
    });
    fireEvent.click(screen.getByRole('radio', { name: 'Error+' }));
    frames(2);
    await choose('Text');
    expect(files[0]?.parts.join('')).toBe('ERROR source/main  broke\n');
  });

  it('writes the whole log and not the window: 2,500 lines are three parts, and the strip says how far it is until the file is whole', async () => {
    const { save, files } = route();
    const feed = mount(save);
    lines(feed, 2500);
    await choose('Text');
    expect(files[0]?.parts).toHaveLength(1);
    expect(note()).toMatch(/^Exporting 2,500 lines as text… \d+%$/);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(files[0]?.parts).toHaveLength(3);
    expect(files[0]?.parts.join('').split('\n')).toHaveLength(2501);
    expect(note()).toBe(`Exported 2,500 lines as ${FILE}.log.`);
  });
});

describe('an export as JSON', () => {
  it("writes an object a line with the time, level, source, its name and values and the text, the engine's own rows with the origin system", async () => {
    const { save, files } = route();
    const feed = mount(save, [{ id: 'a', label: 'Orders A' }, { id: 'b' }]);
    // `a` writes a line that is drawn; `b` writes the engine's own line, which the ordering stage still holds when the file is asked for (150 ms): the file has it.
    act(() => {
      feed.lines([{ source: 'a', timestamp: STAMP, text: 'started', level: 'info' }]);
      vi.advanceTimersByTime(200);
    });
    act(() => {
      feed.lines([
        { source: 'b', timestamp: STAMP, text: 'resumed', level: 'info', origin: 'system' },
      ]);
      vi.advanceTimersByTime(16);
    });
    expect(
      screen.getAllByRole('row').filter((row) => row.getAttribute('data-n') !== null),
    ).toHaveLength(1);
    await choose('JSON lines');
    const file = files[0];
    expect(file?.name).toBe(`${FILE}.jsonl`);
    expect(file?.type).toBe('application/x-ndjson');
    const rows = (file?.parts.join('') ?? '')
      .split('\n')
      .filter(Boolean)
      .map((line): unknown => JSON.parse(line));
    expect(rows).toEqual([
      { time: STAMP, level: 'info', source: 'a', label: 'Orders A', labels: {}, text: 'started' },
      {
        time: STAMP,
        level: 'info',
        source: 'b',
        label: 'b',
        labels: {},
        text: 'resumed',
        origin: 'system',
      },
    ]);
  });
});

describe('while an export runs and when it fails', () => {
  it('refuses a second one with a reason: the button is busy and unavailable, a press writes no second file, and it is available again when the file is whole', async () => {
    const { save, files } = route();
    const feed = mount(save);
    lines(feed, 2500);
    await choose('Text');
    expect(button('Export').getAttribute('aria-busy')).toBe('true');
    expect(button('Export').getAttribute('aria-disabled')).toBe('true');
    expect(button('Export').getAttribute('data-ov-tip')).toBe(
      'Export\nAn export is already running',
    );
    fireEvent.click(button('Export'));
    expect(screen.queryByRole('menu', { name: 'Export logs' })).toBeNull();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(files).toHaveLength(1);
    expect(button('Export').getAttribute('aria-disabled')).toBeNull();
    expect(button('Export').getAttribute('aria-busy')).toBeNull();
  });

  it('says in the strip that the file could not be saved, and why, and can be tried again', async () => {
    const { save } = route('the browser refused the file');
    const feed = mount(save);
    lines(feed, 3);
    await choose('JSON lines');
    expect(note()).toBe('Could not export the log: the browser refused the file.');
    expect(button('Export').getAttribute('aria-disabled')).toBeNull();
  });

  it('lets the strip go back to what it said before, a while after the file is whole', async () => {
    const { save } = route();
    const feed = mount(save);
    lines(feed, 3);
    await choose('Text');
    expect(note()).toMatch(/^Exported 3 lines/);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(8000);
    });
    expect(note()).toBe('');
  });
});

describe('behind the More button', () => {
  it('is an item with a submenu of the two formats, unavailable with its reason in its words, and writes the file when a format is chosen', async () => {
    column.height = 79;
    const { save, files } = route();
    const feed = mount(save);
    fireEvent.click(button('More actions'));
    expect(
      within(screen.getByRole('menu', { name: 'Logs actions' }))
        .getByRole('menuitem', { name: 'Export (There are no lines yet)' })
        .getAttribute('aria-disabled'),
    ).toBe('true');
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    lines(feed, 3);
    fireEvent.click(button('More actions'));
    fireEvent.click(
      within(screen.getByRole('menu', { name: 'Logs actions' })).getByRole('menuitem', {
        name: 'Export',
      }),
    );
    fireEvent.click(
      within(screen.getByRole('menu', { name: 'Export' })).getByRole('menuitem', {
        name: 'JSON lines',
      }),
    );
    await settle();
    expect(files[0]?.name).toBe(`${FILE}.jsonl`);
    cleanup();
  });
});

type Chosen = {
  /** The name the route says it saved the file under (the person typed another in the dialog). Default: the one it was offered. */
  readonly name?: string;
  /** The person closes the dialog: the route answers no sink. */
  readonly cancel?: boolean;
  /** The route cannot begin, and says why before it asks anything. */
  readonly refuse?: string;
  /** The end of the file answers no name: the person turned it down at the last step. */
  readonly nameless?: boolean;
};

/** A save route of the kind the native window has: it asks the person first, and its sink's end says what the file was saved as. `sizes` is what the route was told of how long the file would be. */
function dialog(options: Chosen = {}): {
  readonly save: SaveRoute;
  readonly files: Saved[];
  readonly sizes: number[];
} {
  const files: Saved[] = [];
  const sizes: number[] = [];
  return {
    files,
    sizes,
    save: async (name, type, size) => {
      sizes.push(size());
      if (options.refuse !== undefined) {
        throw new Error(options.refuse);
      }

      if (options.cancel === true) {
        return undefined;
      }

      const file: Saved = { name, type, parts: [], ended: false, aborted: false };
      files.push(file);
      return {
        write: async (part) => {
          file.parts.push(part);
          return Promise.resolve();
        },
        finish: async () => {
          file.ended = true;
          return Promise.resolve(options.nameless === true ? undefined : (options.name ?? name));
        },
        abort: () => {
          file.aborted = true;
        },
      };
    },
  };
}

describe('the route that asks the person first', () => {
  it('says in the strip the name the route saved the file under, and not the one it was offered: the person may have chosen another in the dialog', async () => {
    const { save, files } = dialog({ name: 'my-orders.log' });
    const feed = mount(save);
    lines(feed, 3);
    await choose('Text');
    expect(files[0]?.name).toBe(`${FILE}.log`);
    expect(note()).toBe('Exported 3 lines as my-orders.log.');
  });

  it('says nothing when the person cancels the dialog: no note, no file, and Export is there to press again', async () => {
    const { save, files } = dialog({ cancel: true });
    const feed = mount(save);
    lines(feed, 3);
    await choose('Text');
    expect(files).toEqual([]);
    expect(note()).toBe('');
    expect(button('Export').getAttribute('aria-busy')).toBeNull();
    expect(button('Export').getAttribute('aria-disabled')).toBeNull();
  });

  it('says nothing, and not that the log was exported, when the end of the file answers no name: the person turned it down', async () => {
    const { save, files } = dialog({ nameless: true });
    const feed = mount(save);
    lines(feed, 3);
    await choose('Text');
    expect(files[0]?.ended).toBe(true);
    expect(note()).toBe('');
    expect(button('Export').getAttribute('aria-disabled')).toBeNull();
  });

  it('says why the route could not begin, in the strip, and writes nothing: a refusal comes before any part', async () => {
    const { save, files } = dialog({
      refuse:
        'it has about 40,000,000 characters, and this window can save at most 33,554,432 in one write',
    });
    const feed = mount(save);
    lines(feed, 3);
    await choose('Text');
    expect(note()).toBe(
      'Could not export the log: it has about 40,000,000 characters, and this window can save at most 33,554,432 in one write.',
    );
    expect(files).toEqual([]);
    expect(button('Export').getAttribute('aria-disabled')).toBeNull();
  });

  it('tells the route how long the file will be, as an estimate that is at least what it comes to and at most twice that: a route that has to refuse before it writes needs it', async () => {
    const { save, files, sizes } = dialog();
    const feed = mount(save);
    lines(feed, 200);
    await choose('Text');
    await choose('JSON lines');
    const [text, json] = files.map((file) => file.parts.join('').length);
    expect(sizes).toHaveLength(2);
    expect(sizes[0]).toBeGreaterThanOrEqual(text ?? Number.POSITIVE_INFINITY);
    expect(sizes[0]).toBeLessThanOrEqual((text ?? 0) * 2);
    expect(sizes[1]).toBeGreaterThanOrEqual(json ?? Number.POSITIVE_INFINITY);
    expect(sizes[1]).toBeLessThanOrEqual((json ?? 0) * 2);
  });
});

describe('the turn between two chunks', () => {
  it('is a task of the message queue and not a timer of a millisecond: 2,500 lines are three chunks and two messages', async () => {
    const { save, files } = route();
    const feed = mount(save);
    lines(feed, 2500);
    const timer = vi.spyOn(globalThis, 'setTimeout');
    await choose('Text');
    expect(files[0]?.parts).toHaveLength(1);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(files[0]?.parts).toHaveLength(3);
    expect(posted).toHaveLength(2);
    expect(timer.mock.calls.map(([, delay]) => delay)).not.toContain(1);
    expect(note()).toBe(`Exported 2,500 lines as ${FILE}.log.`);
  });

  it('gives up no turn while the page is hidden: the chunks follow each other, no message is sent, and the file is whole at once', async () => {
    const { save, files } = route();
    const feed = mount(save);
    lines(feed, 2500);
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    await choose('Text');
    expect(files[0]?.parts).toHaveLength(3);
    expect(files[0]?.ended).toBe(true);
    expect(posted).toHaveLength(0);
  });
});

describe('an export when the session goes away', () => {
  it('stops at the next chunk and saves nothing when the session is released while the file is written: the file is given up, and no download comes after the tab is gone', async () => {
    const { save, files } = route();
    const { feed, store, id } = open(save);
    lines(feed, 2500);
    await choose('Text');
    expect(files[0]?.parts).toHaveLength(1);
    act(() => {
      store.closeSession(id);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(50);
    });
    expect(files[0]?.parts).toHaveLength(1);
    expect(files[0]?.ended).toBe(false);
    expect(files[0]?.aborted).toBe(true);
  });

  it('keeps writing while the panel hides the body, which is no release: the file is whole, and the strip says so when the body is shown again', async () => {
    const { save, files } = route();
    const { feed, show } = open(save);
    lines(feed, 2500);
    await choose('Text');
    expect(files[0]?.parts).toHaveLength(1);
    act(() => {
      show(false);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(50);
    });
    expect(files[0]?.parts).toHaveLength(3);
    expect(files[0]?.ended).toBe(true);
    act(() => {
      show(true);
    });
    expect(note()).toBe(`Exported 2,500 lines as ${FILE}.log.`);
  });

  it('saves nothing when the session is released while the save dialog is open: the person chooses a path after the tab is gone', async () => {
    const dialog = Promise.withResolvers<FileSink | undefined>();
    const file: Saved = { name: '', type: '', parts: [], ended: false, aborted: false };
    const { feed, store, id } = open(async () => dialog.promise);
    lines(feed, 3);
    await choose('Text');
    act(() => {
      store.closeSession(id);
    });
    dialog.resolve({
      write: (part) => {
        file.parts.push(part);
      },
      finish: async () => {
        file.ended = true;
        return Promise.resolve('orders.log');
      },
      abort: () => {
        file.aborted = true;
      },
    });
    await settle();
    expect(file.parts).toEqual([]);
    expect(file.ended).toBe(false);
    expect(file.aborted).toBe(true);
  });
});

describe('the strip while the session has another word to say', () => {
  const STOPPED = {
    catalogStopped: true,
    total: 1,
    selected: 1,
    streaming: 1,
    waiting: 0,
    pending: 0,
    failed: 0,
    failureClass: '',
    limit: 20,
    ceiling: 100,
    revision: 1,
  };

  it("says the export before it says the session's own word, and says that word again when the export's has gone: the list of sources that is no longer updated is the note until the person exports, and after it", async () => {
    const { save } = route();
    const feed = mount(save, undefined, { summary: STOPPED });
    lines(feed, 3);
    expect(note()).toBe('The list of sources is no longer updated.');
    await choose('Text');
    expect(note()).toBe(`Exported 3 lines as ${FILE}.log.`);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(8000);
    });
    expect(note()).toBe('The list of sources is no longer updated.');
  });
});
