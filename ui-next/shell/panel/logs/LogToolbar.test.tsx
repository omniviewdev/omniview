import { ThemeProvider } from '@omniviewdev/kit';
import { installPopover, teardown } from '../../notices/testing';
import { PaneSeatProvider, type PaneSeat } from '../panes/room';
import { BodyFrame, statusBarText } from '../testing';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler, type ReactElement } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, type PanelStore, type Session } from '../../core/panel';
import { createLogStreams, type LogStreams } from './LogStreams';
import { LogsBody } from './LogsBody';
import { fakeFeed, type FakeFeed } from './testing';
import { LOGS_TOOL } from './tool';

// The toolbar of a Logs session (P1b-4a): the controls the kit's log view has, drawn as the mock draws its Logs body toolbar, over the feed the registry holds. jsdom has no layout, so the geometry the list
// reads is stubbed (as the kit's own tests do) and time is the test's; what is asserted is the toolbar's contract: its buttons, names, states and reasons, what each does to the view and to the stream, what
// it costs while it is not on screen, and that its state is the session's.

const LIST = { height: 625, header: 25, row: 24 };
const isList = (element: Element) => element.getAttribute('role') === 'grid';
const isProbe = (element: Element) =>
  element.getAttribute('aria-hidden') === 'true' &&
  element.parentElement !== null &&
  isList(element.parentElement);

beforeAll(() => {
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

/** The height the toolbar's column has, which jsdom cannot lay out: 0 says nothing is known (every button is shown, as in a body that is not laid out). */
const column = { height: 0 };
const written: string[] = [];
let clipboardWorks = true;

beforeEach(() => {
  installPopover();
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
  vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  written.length = 0;
  clipboardWorks = true;
  column.height = 0;
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: {
      writeText: async (text: string) => {
        if (!clipboardWorks) {
          throw new Error('NotAllowedError');
        }

        written.push(text);
      },
    },
  });
  Object.defineProperty(document, 'execCommand', { configurable: true, value: () => false });
});

afterEach(() => {
  cleanup();
  teardown();
  vi.useRealTimers();
  vi.restoreAllMocks();
  Reflect.deleteProperty(navigator, 'clipboard');
  Reflect.deleteProperty(document, 'execCommand');
});

type Mounted = {
  readonly store: PanelStore;
  readonly feed: FakeFeed;
  readonly commits: () => number;
  readonly show: (visible: boolean, seat?: PaneSeat) => void;
};

function mount(
  options: {
    readonly state?: 'starting' | 'streaming' | 'ended' | 'failed';
    readonly sources?: ReadonlyArray<{ readonly id: string; readonly label?: string }>;
    readonly stream?: boolean;
    readonly countLines?: FakeFeed['countLines'];
  } = {},
): Mounted {
  const store = createPanelStore();
  store.registerTool(LOGS_TOOL);
  store.syncPlugins([{ id: 'acme', tools: [] }]);
  const streams: LogStreams = createLogStreams(store);
  streams.attach();
  const feed = fakeFeed({
    state: options.state ?? 'streaming',
    ...(options.sources === undefined ? {} : { sources: options.sources }),
    countLines: options.countLines,
  });
  const opened =
    options.stream === false
      ? store.openSession({
          tool: 'logs',
          plugin: 'acme',
          title: 'orders-api/app',
          scope: 'north',
          state: 'ended',
          cause: 'Restored from the last session.',
        })
      : streams.open({
          plugin: 'acme',
          id: 'item/orders-api/app',
          title: 'orders-api/app',
          scope: 'north',
          open: () => feed,
        });
  const id = opened === undefined ? '' : 'id' in opened ? opened.id : '';
  const first: Session | undefined = store.getSnapshot().sessions[id];
  if (first === undefined) {
    throw new Error('the session did not open');
  }

  let commits = 0;
  const body = (visible: boolean, seat: PaneSeat | null = null): ReactElement => (
    <ThemeProvider>
      <PaneSeatProvider value={seat}>
        <Profiler
          id="body"
          onRender={() => {
            commits += 1;
          }}
        >
          <LogsBody
            streams={streams}
            session={store.getSnapshot().sessions[id] ?? first}
            visible={visible}
          />
        </Profiler>
      </PaneSeatProvider>
    </ThemeProvider>
  );
  const view = render(body(true), { wrapper: BodyFrame });
  return {
    store,
    feed,
    commits: () => commits,
    show: (visible, seat) => {
      act(() => {
        view.rerender(body(visible, seat));
      });
    },
  };
}

const frames = (count = 1) => {
  act(() => {
    vi.advanceTimersByTime(16 * count);
  });
};

const feedLines = (feed: FakeFeed, count: number) => {
  act(() => {
    feed.push(count);
    vi.advanceTimersByTime(16);
  });
};

const toolbar = () => screen.getByRole('toolbar', { name: 'Logs tools' });
const button = (name: string) => within(toolbar()).getByRole('button', { name });
/** More actions, open: its entries by what they say. */
const more = (): HTMLElement => {
  if (screen.queryByRole('menu', { name: 'Logs actions' }) === null) {
    fireEvent.click(button('More actions'));
  }

  return screen.getByRole('menu', { name: 'Logs actions' });
};
const entry = (name: string | RegExp) => within(more()).getByRole('menuitem', { name });
const choose = (name: string | RegExp) => {
  fireEvent.click(entry(name));
};
const isUtc = () => document.querySelector('[data-ov-timestamps="utc"]') !== null;
const note = () =>
  within(screen.getByRole('group', { name: 'Session status' })).getByRole('status').textContent;
const strip = () => {
  // The strip's numbers are told at most four times a second: let the clock run out and the frame it asks for tell them.
  frames(1);
  act(() => {
    vi.advanceTimersByTime(300);
  });
  frames(2);
  return `${screen.getByRole('group', { name: 'Session status' }).textContent ?? ''} ${statusBarText()}`;
};

const rowCount = () => screen.getByRole('grid').getAttribute('aria-rowcount');
const settle = async () => {
  // A copy is an asynchronous write: the promises settle in microtasks, the confirmation is a state of the next render.
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });
};

const IN_ROW = ['Follow', 'Pause log updates', 'Wrap lines', 'Clear', 'More actions'];
const names = () =>
  within(toolbar())
    .getAllByRole('button')
    .map((one) => one.getAttribute('aria-label'));

describe('the tools of a log', () => {
  it('stand in the one row of the log, a toolbar of a row: what is reached for while a log runs, and More actions for the rest', () => {
    mount();
    expect(names()).toEqual(IN_ROW);
    expect(toolbar().getAttribute('aria-orientation')).toBe('horizontal');
    expect(screen.getByRole('group', { name: 'Log filters' })).toContainElement(toolbar());
    expect(
      within(more())
        .getAllByRole('menuitem')
        .map((one) => one.textContent),
    ).toEqual([
      'Show timestamps in UTC',
      'Copy (There are no lines yet)',
      'Export (There are no lines yet)',
    ]);
  });

  it('are one Tab stop with the arrows of a row: the arrows stop at the ends, Home and End go to them', () => {
    mount();
    expect(IN_ROW.filter((name) => button(name).tabIndex === 0)).toEqual(['Follow']);
    button('Follow').focus();
    fireEvent.keyDown(button('Follow'), { key: 'ArrowRight' });
    expect(document.activeElement).toBe(button('Pause log updates'));
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'ArrowLeft' });
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(button('Follow'));
    fireEvent.keyDown(button('Follow'), { key: 'End' });
    expect(document.activeElement).toBe(button('More actions'));
    fireEvent.keyDown(button('More actions'), { key: 'Home' });
    expect(document.activeElement).toBe(button('Follow'));
  });

  it('gives each button its name as its tooltip, and a button that cannot apply its reason on a second line', () => {
    mount();
    expect(button('Follow').getAttribute('data-ov-tip')).toBe('Follow');
    expect(button('Clear').getAttribute('data-ov-tip')).toBe('Clear\nThere are no lines yet');
  });

  it('is not drawn for a session that has no stream: there is nothing in it to follow, pause, clear or copy', () => {
    mount({ stream: false });
    expect(screen.queryByRole('toolbar', { name: 'Logs tools' })).toBeNull();
  });
});

describe('what a button that cannot apply says', () => {
  it('keeps Clear for lines: unavailable, focusable, with the reason as its description, and a press does nothing', () => {
    const { feed } = mount();
    for (const name of ['Clear']) {
      const one = button(name);
      expect(one.getAttribute('aria-disabled')).toBe('true');
      expect(one.hasAttribute('disabled')).toBe(false);
      expect(one.getAttribute('aria-describedby')).not.toBeNull();
      expect(document.getElementById(one.getAttribute('aria-describedby') ?? '')?.textContent).toBe(
        'There are no lines yet',
      );
      fireEvent.click(one);
    }

    feedLines(feed, 5);
    expect(button('Clear').getAttribute('aria-disabled')).toBeNull();
    expect(entry('Copy').getAttribute('aria-disabled')).toBeNull();
  });

  it("cannot Pause a stream that ended, and says so in the mock's words", () => {
    const { feed } = mount();
    expect(button('Pause log updates').getAttribute('aria-disabled')).toBeNull();
    act(() => {
      feed.set({ state: 'ended' });
    });
    frames(1);
    expect(button('Pause log updates').getAttribute('aria-disabled')).toBe('true');
    expect(
      document.getElementById(button('Pause log updates').getAttribute('aria-describedby') ?? '')
        ?.textContent,
    ).toBe('The stream has ended');
    fireEvent.click(button('Pause log updates'));
    expect(feed.controls()).toBe(0);
  });

  it('keeps Follow and the timestamps available whatever the stream does', () => {
    const { feed } = mount({ state: 'failed' });
    frames(2);
    expect(button('Follow').getAttribute('aria-disabled')).toBeNull();
    expect(entry('Show timestamps in UTC').getAttribute('aria-disabled')).toBeNull();
    expect(feed.controls()).toBe(0);
  });
});

describe('Pause log updates', () => {
  it("holds the stream's reads and says it is pressed; the view draws no more, and the strip counts the lines that wait (the mock: Paused, N new lines waiting)", () => {
    const { feed } = mount();
    feedLines(feed, 20);
    fireEvent.click(button('Pause log updates'));
    frames(1);
    expect(feed.getSnapshot().paused).toBe(true);
    expect(button('Pause log updates').getAttribute('aria-pressed')).toBe('true');
    feedLines(feed, 35);
    frames(30);
    expect(rowCount()).toBe('21');
    expect(strip()).toContain('Paused · 35 new lines');
  });

  it('lets them through when pressed again: the lines that waited are drawn, and the button is not pressed', () => {
    const { feed } = mount();
    feedLines(feed, 20);
    fireEvent.click(button('Pause log updates'));
    feedLines(feed, 35);
    fireEvent.click(button('Pause log updates'));
    frames(5);
    expect(feed.getSnapshot().paused).toBe(false);
    expect(button('Pause log updates').getAttribute('aria-pressed')).toBe('false');
    expect(rowCount()).toBe('56');
  });

  it("is pressed when the strip's Resume lifts it, and when the stream is paused by anyone: it reads the stream's pause", () => {
    const { feed } = mount();
    feedLines(feed, 5);
    act(() => {
      feed.pause();
    });
    frames(1);
    expect(button('Pause log updates').getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    frames(1);
    expect(button('Pause log updates').getAttribute('aria-pressed')).toBe('false');
  });

  it('toggles from what the stream is when it is pressed, not from what was last drawn: two presses before React draws again hold it and let it go', () => {
    const { feed } = mount();
    feedLines(feed, 20);
    const pause = button('Pause log updates');
    act(() => {
      pause.click();
      pause.click();
    });
    expect(feed.getSnapshot().paused).toBe(false);
    expect(feed.controls()).toBe(2);
    expect(button('Pause log updates').getAttribute('aria-pressed')).toBe('false');
  });

  it('costs one commit to hold the stream and one to let it go', () => {
    const { feed, commits } = mount();
    feedLines(feed, 20);
    frames(30);
    const before = commits();
    fireEvent.click(button('Pause log updates'));
    expect(commits() - before).toBe(1);
    const held = commits();
    fireEvent.click(button('Pause log updates'));
    expect(commits() - held).toBe(1);
  });
});

describe('Follow', () => {
  it('is pressed while the view follows; pressed again it stops following where the list is, and the strip says it is scrolled back', () => {
    const { feed } = mount();
    feedLines(feed, 100);
    expect(button('Follow').getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(button('Follow'));
    frames(1);
    expect(button('Follow').getAttribute('aria-pressed')).toBe('false');
    feedLines(feed, 10);
    expect(strip()).toContain('10 new linesJump to latest');
  });

  it('toggles from what the view is when it is pressed: two presses before React draws again stop following and follow again', () => {
    const { feed } = mount();
    feedLines(feed, 100);
    const follow = button('Follow');
    act(() => {
      follow.click();
      follow.click();
    });
    frames(2);
    expect(button('Follow').getAttribute('aria-pressed')).toBe('true');
  });

  it('follows again at the end of the log when pressed, and says so', () => {
    const { feed } = mount();
    feedLines(feed, 100);
    fireEvent.click(button('Follow'));
    feedLines(feed, 10);
    fireEvent.click(button('Follow'));
    frames(3);
    expect(button('Follow').getAttribute('aria-pressed')).toBe('true');
    expect(strip()).toContain('Following');
    expect(rowCount()).toBe('111');
  });

  it("is not pressed when the reader scrolls away: it reads the view's own following", () => {
    const { feed } = mount();
    feedLines(feed, 200);
    const list = screen.getByRole('grid');
    act(() => {
      fireEvent.wheel(list, { deltaY: -120 });
    });
    frames(1);
    expect(button('Follow').getAttribute('aria-pressed')).toBe('false');
  });
});

describe('Clear', () => {
  it('forgets the lines the view holds: the stream is neither paused nor closed, and the lines that come after are drawn', () => {
    const { feed } = mount();
    feedLines(feed, 60);
    expect(rowCount()).toBe('61');
    fireEvent.click(button('Clear'));
    frames(2);
    expect(rowCount()).toBe('1');
    expect(feed.getSnapshot().paused).toBe(false);
    expect(feed.closed()).toBe(0);
    expect(feed.controls()).toBe(0);
    expect(button('Clear').getAttribute('aria-disabled')).toBe('true');
    feedLines(feed, 4);
    expect(rowCount()).toBe('5');
    expect(button('Clear').getAttribute('aria-disabled')).toBeNull();
  });

  it('says no line and nothing dropped on the strip', () => {
    const { feed } = mount();
    feedLines(feed, 60);
    fireEvent.click(button('Clear'));
    expect(strip()).toContain('· 0 lines ·');
    expect(strip()).not.toContain('dropped');
  });
});

describe('Copy', () => {
  it('writes every line the list draws, a line each, with the source of each (its label, as the Source column names it), and says how many it wrote', async () => {
    const { feed } = mount({
      sources: [
        { id: 'orders-api/app', label: 'app' },
        { id: 'orders-api/sidecar', label: 'sidecar' },
      ],
    });
    act(() => {
      feed.push(2, 'orders-api/app');
      feed.push(1, 'orders-api/sidecar');
      vi.advanceTimersByTime(16);
    });
    // Lines of several sources are held 150 ms after the frame that read them.
    frames(10);
    choose('Copy');
    await settle();
    expect(written).toHaveLength(1);
    const lines = (written[0] ?? '').split('\n');
    expect(lines).toHaveLength(3);
    expect(lines[0]).toMatch(/ app {2}line 1$/);
    expect(lines[2]).toMatch(/ sidecar {2}line 3$/);
    expect(screen.getByText('3 lines copied')).toBeInTheDocument();
  });

  it("writes every line the list draws when some are selected: the keyboard's copy is the selection's, and the mock's Copy writes the lines of its view (shell-panel.js 2063-2070)", async () => {
    const { feed } = mount();
    feedLines(feed, 10);
    const rowsDrawn = screen
      .queryAllByRole('row')
      .filter((row) => row.getAttribute('data-n') !== null);
    fireEvent.click(rowsDrawn[2]);
    fireEvent.click(rowsDrawn[4], { shiftKey: true });
    choose('Copy');
    await settle();
    expect((written[0] ?? '').split('\n')).toHaveLength(10);
    expect(screen.getByText('10 lines copied')).toBeInTheDocument();
  });

  it('says so in the log for two seconds, counted from the last copy', async () => {
    const { feed } = mount();
    feedLines(feed, 3);
    choose('Copy');
    await settle();
    expect(note()).toBe('3 lines copied');
    act(() => {
      vi.advanceTimersByTime(1500);
    });
    choose('Copy');
    await settle();
    act(() => {
      vi.advanceTimersByTime(1900);
    });
    expect(note()?.trim()).toBe('3 lines copied');
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(note()).toBe('');
  });

  it('announces a second copy of the same lines again: the text of the live region changes', async () => {
    const { feed } = mount();
    feedLines(feed, 3);
    choose('Copy');
    await settle();
    const first = note();
    choose('Copy');
    await settle();
    expect(note()).not.toBe(first);
    expect(note()?.trim()).toBe('3 lines copied');
  });

  it('says it could not when the clipboard is not there, and does not confirm', async () => {
    const { feed } = mount();
    feedLines(feed, 3);
    clipboardWorks = false;
    choose('Copy');
    await settle();
    expect(screen.getByText(/^Couldn't copy\./)).toBeInTheDocument();
  });

  it('writes the lines the level filter lets through and no others: what is hidden is not drawn and is not copied', async () => {
    const { feed } = mount();
    feedLines(feed, 5);
    fireEvent.click(screen.getByRole('radio', { name: 'Error+' }));
    frames(2);
    expect(entry(/^Copy/).getAttribute('aria-disabled')).toBe('true');
    expect(entry(/^Copy/).textContent).toBe('Copy (No lines match the filters)');
    // The lines are held, so they can be cleared.
    expect(button('Clear').getAttribute('aria-disabled')).toBeNull();
  });
});

describe('Show timestamps in UTC', () => {
  const STAMP = '2024-01-15T10:30:00.123Z';
  const clocks = (): string[] =>
    screen
      .queryAllByRole('row')
      .filter((row) => row.getAttribute('data-n') !== null)
      .map((row) => row.querySelector('[data-ov-tip]')?.textContent ?? '');
  const lines = (feed: FakeFeed) => {
    act(() => {
      feed.push(3, 'source/main', STAMP);
      vi.advanceTimersByTime(16);
    });
  };

  it("is not pressed at first: the rows show the viewer's own clock, with no mark of a zone", () => {
    const { feed } = mount();
    lines(feed);
    expect(isUtc()).toBe(false);
    expect(clocks()).toHaveLength(3);
    expect(clocks().every((clock) => /^\d\d:\d\d:\d\d\.\d{3}$/.test(clock))).toBe(true);
  });

  it("is pressed, and the rows show UTC with its Z; pressed again the viewer's own clock is back, and every line stayed", () => {
    const { feed } = mount();
    lines(feed);
    choose(/^Show timestamps/);
    frames(1);
    expect(isUtc()).toBe(true);
    expect(clocks()).toEqual(['10:30:00.123Z', '10:30:00.123Z', '10:30:00.123Z']);
    expect(rowCount()).toBe('4');
    choose(/^Show timestamps/);
    frames(1);
    expect(isUtc()).toBe(false);
    expect(clocks().every((clock) => !clock.endsWith('Z'))).toBe(true);
    expect(rowCount()).toBe('4');
  });

  it('is the clock a copy writes: the rows and the copy say the same time', async () => {
    const { feed } = mount();
    lines(feed);
    choose(/^Show timestamps/);
    choose('Copy');
    await settle();
    expect((written[0] ?? '').split('\n').every((line) => line.startsWith('10:30:00.123Z '))).toBe(
      true,
    );
    choose(/^Show timestamps/);
    frames(1);
    choose('Copy');
    await settle();
    // Two copies, the second in the viewer's own clock: each line starts with the clock its own row shows (whatever the time zone of the machine).
    expect(written).toHaveLength(2);
    const shown = clocks();
    const copied = written[1]?.split('\n') ?? [];
    expect(shown).toHaveLength(3);
    expect(shown.some((clock) => clock.endsWith('Z'))).toBe(false);
    expect(copied).toHaveLength(shown.length);
    copied.forEach((line, index) => {
      expect(line.startsWith(`${shown[index] ?? '?'} `)).toBe(true);
    });
  });
});

// Wrap lines (LOGS-MS D11, the mock's third button): the choice is the session's, it goes to the kit's list as its `wrap`, and the list draws each line as one row or as the rows its characters make.
describe('Wrap lines', () => {
  const list = () => screen.getByRole('grid');

  it("is not pressed at first, and the list does not wrap: every line is one row, as the mock's list is", () => {
    mount();
    expect(button('Wrap lines').getAttribute('aria-pressed')).toBe('false');
    expect(list().getAttribute('data-ov-wrap')).toBeNull();
  });

  it('is pressed, and the list wraps; pressed again it does not, and every line stayed', () => {
    const { feed } = mount();
    feedLines(feed, 5);
    fireEvent.click(button('Wrap lines'));
    frames(1);
    expect(button('Wrap lines').getAttribute('aria-pressed')).toBe('true');
    expect(list().getAttribute('data-ov-wrap')).toBe('true');
    expect(rowCount()).toBe('6');
    fireEvent.click(button('Wrap lines'));
    frames(1);
    expect(button('Wrap lines').getAttribute('aria-pressed')).toBe('false');
    expect(list().getAttribute('data-ov-wrap')).toBeNull();
    expect(rowCount()).toBe('6');
  });

  it('is available whatever the stream does: with no line yet it can be pressed, and the lines that come are drawn wrapped', () => {
    const { feed } = mount();
    expect(button('Wrap lines').getAttribute('aria-disabled')).toBeNull();
    fireEvent.click(button('Wrap lines'));
    feedLines(feed, 3);
    expect(list().getAttribute('data-ov-wrap')).toBe('true');
    expect(rowCount()).toBe('4');
  });
});

// The lines over time: the strip is the kit's, and the choice to see it is the session's, as Wrap lines is.
describe('Lines over time', () => {
  const counts = () => screen.queryByRole('slider', { name: /^Lines over time/ });
  const countLines: FakeFeed['countLines'] = async () => ({
    fromUs: 0,
    stepUs: 1_000_000,
    steps: [[3, 0, 0, 0, 0, 0, 0]],
  });

  it('stand over the lines until the reader hides them, and stay hidden while the log is not on screen', async () => {
    const { feed, show } = mount({ countLines });
    feedLines(feed, 3);
    await settle();
    expect(counts()?.getAttribute('aria-label')).toBe('Lines over time: 3 lines');
    choose('Hide lines over time');
    expect(counts()).toBeNull();
    show(false);
    show(true);
    await settle();
    expect(counts()).toBeNull();
    choose('Show lines over time');
    frames(1);
    await settle();
    expect(counts()).not.toBeNull();
  });

  it('have no entry for a log that cannot count its lines', () => {
    mount();
    expect(within(more()).queryByRole('menuitem', { name: /lines over time$/ })).toBeNull();
  });
});

describe("the session's own state", () => {
  it('keeps what the session chose while it is not on screen and when it comes back: UTC, a pause, Follow off, a clear', () => {
    const { feed, show } = mount();
    feedLines(feed, 100);
    choose(/^Show timestamps/);
    fireEvent.click(button('Wrap lines'));
    fireEvent.click(button('Pause log updates'));
    fireEvent.click(button('Follow'));
    frames(1);
    show(false);
    show(true);
    frames(2);
    expect(isUtc()).toBe(true);
    expect(button('Wrap lines').getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('grid').getAttribute('data-ov-wrap')).toBe('true');
    expect(button('Pause log updates').getAttribute('aria-pressed')).toBe('true');
    expect(button('Follow').getAttribute('aria-pressed')).toBe('false');
    expect(feed.getSnapshot().paused).toBe(true);
  });

  it('is its own: another session of the Logs tool has its own toolbar and its own choices', () => {
    const first = mount();
    choose(/^Show timestamps/);
    fireEvent.click(button('Wrap lines'));
    cleanup();
    const second = mount();
    expect(isUtc()).toBe(false);
    expect(button('Wrap lines').getAttribute('aria-pressed')).toBe('false');
    expect(first.feed).not.toBe(second.feed);
  });
});

describe('a toolbar that is not on screen', () => {
  it('holds no listener of its own on the stream and does no work: the stream goes on, nothing is drawn, no timer runs', () => {
    const { feed, show, commits } = mount();
    feedLines(feed, 100);
    // The registry's listener and the view's two; the toolbar reads the view, not the stream.
    expect(feed.listeners()).toBe(3);
    show(false);
    expect(feed.listeners()).toBe(1);
    const commitsAtHide = commits();
    const reads = feed.reads();
    for (let second = 0; second < 5; second += 1) {
      act(() => {
        feed.push(10_000);
        vi.advanceTimersByTime(1_000);
      });
    }

    expect(commits()).toBe(commitsAtHide);
    expect(feed.reads()).toBe(reads);
    expect(vi.getTimerCount()).toBe(0);
    show(true);
    expect(feed.listeners()).toBe(3);
  });

  it("lets go of the confirmation's clock while it is hidden", async () => {
    const { feed, show } = mount();
    feedLines(feed, 3);
    choose('Copy');
    await settle();
    expect(vi.getTimerCount()).toBeGreaterThan(0);
    show(false);
    expect(vi.getTimerCount()).toBe(0);
  });
});

// jsdom has no layout: the width of the row is the test's, and so is the observer that tells it.
describe('the status bar', () => {
  it('has the numbers of the log with the keyboard, and none of one that stands beside it', () => {
    const { feed, show } = mount();
    feedLines(feed, 3);
    show(true, { index: 0, count: 2, active: true });
    expect(statusBarText()).toMatch(/^Following/);
    show(true, { index: 0, count: 2, active: false });
    expect(statusBarText()).toBe('');
  });
});

describe('a narrow row', () => {
  let width = 1400;
  const observers = new Set<() => void>();
  const resize = (next: number) => {
    width = next;
    act(() => {
      for (const tell of observers) {
        tell();
      }
    });
  };

  beforeEach(() => {
    width = 1400;
    // What stands in the row is 60 px wide for each control it holds, one thing beside the other.
    const wide = (one: Element | null): number =>
      (one?.querySelectorAll('button, input, [role="radio"]').length ?? 0) * 60;
    vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([
      new DOMRect(0, 0, 1, 1),
    ] as unknown as DOMRectList);
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function box(
      this: Element,
    ) {
      let left = 0;
      for (let one = this.previousElementSibling; one !== null; one = one.previousElementSibling) {
        left += wide(one);
      }

      return new DOMRect(left, 0, wide(this), 20);
    });
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
      configurable: true,
      get: () => width,
    });
    vi.stubGlobal(
      'ResizeObserver',
      class {
        private readonly tell: () => void;
        constructor(tell: (entries: readonly unknown[]) => void) {
          this.tell = () => {
            tell([]);
          };
        }
        observe(): void {
          observers.add(this.tell);
        }
        unobserve(): void {
          // Nothing is kept for one element.
        }
        disconnect(): void {
          observers.delete(this.tell);
        }
      },
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    Reflect.deleteProperty(HTMLElement.prototype, 'clientWidth');
    observers.clear();
  });

  it('has Clear behind More actions, where it does the same, and gives it back', () => {
    const { feed } = mount();
    feedLines(feed, 5);
    resize(850);
    expect(names()).toEqual(['Follow', 'Pause log updates', 'More actions']);
    choose('Clear');
    frames(1);
    expect(rowCount()).toBe('1');
    resize(1400);
    expect(names()).toEqual(IN_ROW);
  });

  it('has the way to the next match behind More actions where the sources need its room', () => {
    const { feed } = mount({ sources: [{ id: 'a' }, { id: 'b' }] });
    act(() => {
      feed.push(4, 'a');
    });
    frames(20);
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search logs' }), {
      target: { value: 'line' },
    });
    frames(20);
    expect(screen.getByText('4 of 4')).toBeInTheDocument();
    resize(700);
    expect(screen.queryByRole('button', { name: 'Previous match' })).toBeNull();
    choose('Previous match');
    frames(2);
    expect(screen.getByText('3 of 4')).toBeInTheDocument();
    choose('Next match');
    frames(2);
    expect(screen.getByText('4 of 4')).toBeInTheDocument();
  });

  it('keeps the keyboard in the tools when the button that has it goes behind More actions, and takes it from nowhere else', () => {
    mount();
    button('Clear').focus();
    resize(700);
    expect(document.activeElement).toBe(button('More actions'));
    const search = screen.getByRole('searchbox', { name: 'Search logs' });
    search.focus();
    resize(1400);
    resize(700);
    expect(document.activeElement).toBe(search);
  });
});
