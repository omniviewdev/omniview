// The examples of the log view as the parts page meets them. The page mounts every example in one commit, and ExampleStage mounts what an example holds only when it comes near
// the screen: the feed an example reads from, and what it does to the feed, must start with the view and not with the page, or what an example SHOWS depends on how long it
// waited offscreen (a pause that came before the view read anything, a gap reported before the first lines were read, a 20,000-line fixture nobody looked at).
import { act, render, within, type RenderResult } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import * as examples from './LogView.examples';
import * as parity from './LogView.parity.examples';
import { SyntheticFeed } from './syntheticFeed';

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
    let width = 0;
    let height = isProbe(this) ? LIST.row : 0;
    // A list that wraps measures its message cell, and draws no row until it has: here the cell is as wide as 100,000 characters of 8 px, so that no line is broken or cut and the rows say the lines the examples hold, which is what these tests read.
    const probe = this.getAttribute('data-ov-probe');
    if (probe === 'width') {
      width = 800_000;
    } else if (probe === 'char') {
      width = 800;
    } else if (probe === 'line') {
      height = 18;
    }

    return {
      x: 0,
      y: 0,
      top: 0,
      left: 0,
      right: width,
      bottom: height,
      width,
      height,
      toJSON: () => ({}),
    };
  };
});

/** The statuses the list says (its empty and opening words). The strip's note is a status too, and is always in the strip, empty at rest. */
const listStatuses = (view: RenderResult): HTMLElement[] =>
  view
    .queryAllByRole('status')
    .filter((element) => element.closest('[aria-label="Session status"]') === null);
const listStatus = (view: RenderResult): HTMLElement => {
  const [only, ...more] = listStatuses(view);
  if (only === undefined || more.length > 0) {
    throw new Error(
      `The list has ${String(more.length + (only === undefined ? 0 : 1))} statuses, not one`,
    );
  }

  return only;
};

/** The observers the stage made, each with the callback it was given: the page decides when one intersects. */
const observers: Array<{
  readonly callback: IntersectionObserverCallback;
  readonly observer: IntersectionObserver;
}> = [];

beforeEach(() => {
  observers.length = 0;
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
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      observe = vi.fn();
      unobserve = vi.fn();
      disconnect = vi.fn();

      constructor(callback: IntersectionObserverCallback) {
        // The observer the callback is handed back is this one, as it is in a browser.
        observers.push({ callback, observer: this as unknown as IntersectionObserver });
      }
    },
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

/** Time passes, a frame at a time: the page is scrolled in no frame of it. */
const wait = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

/** The reader scrolls to the example: its stage comes near the screen and mounts what it holds. */
const scrollToIt = () => {
  const entry: IntersectionObserverEntry = {
    isIntersecting: true,
    intersectionRatio: 1,
    target: document.body,
    time: 0,
    rootBounds: null,
    boundingClientRect: document.body.getBoundingClientRect(),
    intersectionRect: document.body.getBoundingClientRect(),
  };
  act(() => {
    for (const { callback, observer } of observers) {
      callback([entry], observer);
    }
  });
};

const strip = (view: RenderResult) =>
  view.getByRole('group', { name: 'Session status' }).textContent ?? '';
const rowKinds = (view: RenderResult) =>
  [...view.container.querySelectorAll('[role="row"][data-n]')].map(
    (row) => row.getAttribute('data-ov-kind') ?? 'line',
  );

describe('an example nobody has scrolled to', () => {
  it('makes no feed for ManyLines and starts no stream for Streaming: the page mounts every example, and an offscreen one holds nothing', () => {
    const emit = vi.spyOn(SyntheticFeed.prototype, 'emit');
    const start = vi.spyOn(SyntheticFeed.prototype, 'start');
    const many = render(<examples.ManyLines />);
    const streaming = render(<examples.Streaming />);
    wait(2000);
    expect(emit).not.toHaveBeenCalled();
    expect(start).not.toHaveBeenCalled();
    expect(many.container.querySelector('[role="grid"]')).toBeNull();

    scrollToIt();
    expect(emit).toHaveBeenCalledWith(20_000);
    expect(start).toHaveBeenCalledTimes(1);
    expect(streaming.container.querySelector('[role="grid"]')).not.toBeNull();
  });

  it('stops the stream of Streaming when it unmounts', () => {
    const stop = vi.spyOn(SyntheticFeed.prototype, 'stop');
    const view = render(<examples.Streaming />);
    scrollToIt();
    stop.mockClear();
    view.unmount();
    expect(stop).toHaveBeenCalled();
  });
});

describe('what an example shows does not depend on how long it waited offscreen', () => {
  it('Paused shows its first 120 lines and holds the 340 that came after the pause', () => {
    const view = render(<examples.Paused />);
    // Far longer than any timer the example might have started with the page.
    wait(5000);
    scrollToIt();
    wait(1000);
    expect(strip(view)).toContain('120 lines');
    expect(strip(view)).toContain('Paused, 340 new lines waiting');
    expect(rowKinds(view).length).toBeGreaterThan(20);
  });

  it('DroppedLines puts the marker between its first 12 lines and its last 5', () => {
    const view = render(<examples.DroppedLines />);
    wait(5000);
    scrollToIt();
    wait(1000);
    expect(rowKinds(view)).toEqual([
      ...Array.from({ length: 12 }, () => 'line'),
      'gap',
      ...Array.from({ length: 5 }, () => 'line'),
    ]);
  });

  it('the same two examples show the same when the reader is already there as the page loads', () => {
    // The stage mounts at once when the example is on screen at load (the observer reports it in the same turn): the order of things is the same.
    const paused = render(<examples.Paused />);
    scrollToIt();
    wait(1000);
    expect(strip(paused)).toContain('Paused, 340 new lines waiting');
    const dropped = render(<examples.DroppedLines />);
    scrollToIt();
    wait(1000);
    expect(rowKinds(dropped)).toContain('gap');
  });
});

describe('the examples of a list that wraps (LOGS-MS D11)', () => {
  const messages = (view: RenderResult) =>
    [...view.container.querySelectorAll('[role="row"][data-n] > [role="gridcell"]:last-child')].map(
      (cell) => cell.textContent ?? '',
    );

  it('mount nothing until they come near the screen, and then a list that wraps, with the lines it is shown for', () => {
    const views = [
      render(<examples.WrappedLines />),
      render(<examples.WrappedCappedLine />),
      render(<examples.WrappedWideCharacters />),
    ];
    wait(2000);
    for (const view of views) {
      expect(view.container.querySelector('[role="grid"]')).toBeNull();
    }

    scrollToIt();
    wait(1000);
    expect(
      views.map((view) =>
        view.container.querySelector('[role="grid"]')?.getAttribute('data-ov-wrap'),
      ),
    ).toEqual(['true', 'true', 'true']);
  });

  it('hold what each is for: lines wider than the stage, a line of more than 50 rows at the width of any stage (240 columns), and a tab, a wide and a combining character', () => {
    const [lines, capped, wide] = [
      render(<examples.WrappedLines />),
      render(<examples.WrappedCappedLine />),
      render(<examples.WrappedWideCharacters />),
    ];
    scrollToIt();
    wait(1000);
    expect(messages(lines).filter((text) => text.length > 400).length).toBeGreaterThanOrEqual(3);
    expect(Math.max(...messages(capped).map((text) => text.length))).toBeGreaterThan(50 * 240);
    const texts = messages(wide);
    expect(texts.some((text) => text.includes('\t'))).toBe(true);
    expect(texts.some((text) => /[\u3040-\u30ff]/.test(text))).toBe(true);
    expect(texts.some((text) => text.includes('e\u0301'))).toBe(true);
  });
});

describe('the Sources example', () => {
  it("mounts nothing until it comes near the screen, and then shows a Source column for the three sources it follows: their names as text, a hue each in the series' order", () => {
    const view = render(<examples.Sources />);
    wait(2000);
    expect(view.container.querySelector('[role="grid"]')).toBeNull();
    scrollToIt();
    wait(1000);
    const grid = view.getByRole('grid');
    expect(
      within(grid)
        .getAllByRole('columnheader')
        .map((head) => head.textContent),
    ).toEqual(['Time', 'Level', 'Source', 'Message']);
    // The source cell is the third of a row; the text cell holds hues of its own, the ANSI spans.
    const chips = [
      ...grid.querySelectorAll(
        '[role="row"][data-n] > [role="gridcell"]:nth-child(3) [data-ov-hue]',
      ),
    ];
    const names = (hue: string) =>
      new Set(
        chips
          .filter((chip) => chip.getAttribute('data-ov-hue') === hue)
          .map((chip) => chip.textContent),
      );
    expect(names('blue')).toEqual(new Set(['app']));
    expect(names('purple')).toEqual(new Set(['sidecar']));
    // The third has no label: its id is its name, whole for a reader of the screen, and cut from its start on screen.
    expect(names('cyan')).toEqual(new Set(['orders-7d8c6f49b-f8q4m/init-migrations']));
  });
});

describe('the examples of a log of several sources (LOGS-MS)', () => {
  /** The text of one column of the rows that are mounted, from the first row to the last: 1 is the clock, 3 the Source column. */
  const column = (view: RenderResult, index: number) =>
    [...view.container.querySelectorAll('[role="row"][data-n]')].map(
      (row) =>
        row.querySelector(`[role="gridcell"]:nth-child(${String(index)})`)?.textContent ?? '',
    );

  it('SourcesInOrder: the lines reached the feed out of order, and the view shows them in the order of their clocks, with the values of the dimensions that vary and one hue for each group', () => {
    const accepted = vi.spyOn(SyntheticFeed.prototype, 'push');
    const view = render(<examples.SourcesInOrder />);
    scrollToIt();
    wait(1000);
    const arrived = accepted.mock.calls.flatMap(([lines]) => [...lines]);
    expect(arrived).toHaveLength(300);
    expect(
      arrived.some(
        (line, index) =>
          index > 0 && Date.parse(line.timestamp) < Date.parse(arrived[index - 1]?.timestamp ?? ''),
      ),
    ).toBe(true);
    const clocks = column(view, 1);
    expect(clocks.length).toBeGreaterThan(20);
    expect(clocks).toEqual([...clocks].sort());
    const chips = [
      ...view.container.querySelectorAll(
        '[role="row"][data-n] > [role="gridcell"]:nth-child(3) [data-ov-hue]',
      ),
    ];
    const hues = new Map<string, Set<string | null>>();
    for (const chip of chips) {
      // Rewritten for the first real run of LOGS-MS (evidence 24): the three groups start `orders-7d8c6f49b-`, which the column leaves out, so it says the word that tells them apart.
      expect(chip.textContent).toMatch(/^(?:f8q4m|x2k9z|t5w8c) · (?:app|sidecar)$/);
      const group = (chip.textContent ?? '').split(' · ')[0] ?? '';
      hues.set(group, (hues.get(group) ?? new Set()).add(chip.getAttribute('data-ov-hue')));
    }

    expect(hues.size).toBe(3);
    expect([...hues.values()].every((set) => set.size === 1)).toBe(true);
    expect(new Set([...hues.values()].map((set) => [...set][0])).size).toBe(3);
  });

  it('OpeningHold: says how far the first screen is while it waits for the sources it started, and shows the lines when they have caught up or 3 s have gone', () => {
    const view = render(<examples.OpeningHold />);
    scrollToIt();
    wait(200);
    expect(
      within(listStatus(view)).getByText('Loading the latest lines of 0 of 3 sources…'),
    ).toBeTruthy();
    expect(rowKinds(view)).toEqual([]);
    wait(1000);
    // The words of the list change at most once a second: the change is said when the second is over.
    wait(100);
    expect(
      within(listStatus(view)).getByText('Loading the latest lines of 1 of 3 sources…'),
    ).toBeTruthy();
    wait(1000);
    wait(100);
    expect(
      within(listStatus(view)).getByText('Loading the latest lines of 2 of 3 sources…'),
    ).toBeTruthy();
    expect(rowKinds(view)).toEqual([]);
    // The third source never says its replay is over: the first screen is shown as it stands, at 3 s.
    wait(1500);
    expect(listStatuses(view)).toHaveLength(0);
    expect(rowKinds(view).length).toBeGreaterThan(20);
  });

  it('SourceJoinsLate: a source that joined after the log began has a marker row, and its latest lines follow as one block', () => {
    const view = render(<examples.SourceJoinsLate />);
    scrollToIt();
    wait(2000);
    const rows = [...view.container.querySelectorAll('[role="row"][data-n]')];
    const kinds = rows.map((row) => row.getAttribute('data-ov-kind') ?? 'line');
    const marker = kinds.indexOf('marker');
    expect(marker).toBeGreaterThan(0);
    expect(rows[marker]?.textContent).toContain('joined: its latest 4 lines follow');
    expect(kinds.slice(marker + 1)).toEqual(['line', 'line', 'line', 'line']);
    const names = column(view, 3);
    expect(new Set(names.slice(marker + 1)).size).toBe(1);
    expect(names.slice(0, marker)).not.toContain(names[marker + 1]);
  });

  it('HiddenSources: every source is hidden, the list says so and offers Choose sources, and the host answers by showing them', () => {
    const view = render(<examples.HiddenSources />);
    scrollToIt();
    wait(1000);
    expect(rowKinds(view)).toEqual([]);
    expect(within(listStatus(view)).getByText('No lines from the shown sources')).toBeTruthy();
    // The host's answer is a state change that React renders when the act ends, and the view applies it in the frame that follows.
    act(() => {
      view.getByRole('button', { name: 'Choose sources' }).click();
    });
    wait(100);
    expect(listStatuses(view)).toHaveLength(0);
    expect(rowKinds(view).length).toBeGreaterThan(20);
  });
});

describe('the PushedOutput example', () => {
  const messages = (view: RenderResult) =>
    [...view.container.querySelectorAll('[role="row"][data-n] > [role="gridcell"]:last-child')].map(
      (cell) => cell.textContent ?? '',
    );

  it('starts nothing until it comes near the screen, then pushes a line every 600 ms and says the stream ended after the fifth, with its lines still there', () => {
    const view = render(<examples.PushedOutput />);
    wait(5000);
    expect(view.container.querySelector('[role="grid"]')).toBeNull();

    scrollToIt();
    wait(100);
    expect(messages(view)).toEqual([]);
    wait(600);
    expect(messages(view)).toEqual(['building orders-api']);
    wait(1200);
    expect(messages(view)).toHaveLength(3);
    expect(strip(view)).not.toContain('Stream ended');
    wait(3000);
    expect(messages(view)).toEqual([
      'building orders-api',
      'compiling 14 packages',
      'src/watch/loop.go:97:2: "retries" is declared and not used',
      'src/main.go:42:9: undefined: renderPage',
      'build failed: 1 error',
    ]);
    expect(strip(view)).toContain('Stream ended');
  });

  it('stops pushing when it unmounts', () => {
    const view = render(<examples.PushedOutput />);
    scrollToIt();
    wait(700);
    view.unmount();
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe('the fixtures of the log parity probe', () => {
  // packages/kit/probes/log-probe.mjs stages these three at the size of the mock's Logs tool and compares them with the mock's own measurement of the same lines.
  it("mount nothing until they come near the screen, as every example does, and then hold the 90, 110 and 100 lines of the mock's three scenarios", () => {
    const emit = vi.spyOn(SyntheticFeed.prototype, 'push');
    const views = [render(<parity.List />), render(<parity.Find />), render(<parity.Keys />)];
    wait(2000);
    expect(emit).not.toHaveBeenCalled();
    for (const view of views) {
      expect(view.container.querySelector('[role="grid"]')).toBeNull();
    }

    scrollToIt();
    wait(1000);
    expect(
      views.map((view) =>
        view.container.querySelector('[role="grid"]')?.getAttribute('aria-rowcount'),
      ),
    ).toEqual(['91', '111', '101']);
  });

  it("end the way the mock's list does: following, with the newest line last (a level cycle of ten, `request` on every third line)", () => {
    const view = render(<parity.List />);
    scrollToIt();
    wait(1000);
    expect(strip(view)).toContain('Following');
    const rows = [...view.container.querySelectorAll('[role="row"][data-n]')];
    const last = rows.at(-1);
    // Line 90 (index 89): 89 is not a multiple of three, and 89 % 10 = 9, an info line.
    expect(last?.querySelector('[role="gridcell"]:last-child')?.textContent).toBe(
      'worker 4 reconciled 89 objects',
    );
    expect(last?.getAttribute('data-ov-level')).toBe('info');
    expect(rows.at(-2)?.getAttribute('data-ov-level')).toBe('debug');
    expect(rows.at(-3)?.querySelector('[role="gridcell"]:last-child')?.textContent).toBe(
      'request 87 served in 79 ms',
    );
  });

  it("has a Sources fixture: the list scenario's 90 lines written by three sources in turn, so the Source column shows (the probe stages it at the size of the mock's tool)", () => {
    const view = render(<parity.Sources />);
    scrollToIt();
    wait(1000);
    expect(view.container.querySelector('[role="grid"]')?.getAttribute('aria-rowcount')).toBe('91');
    expect(
      within(view.getByRole('grid'))
        .getAllByRole('columnheader')
        .map((head) => head.textContent),
    ).toEqual(['Time', 'Level', 'Source', 'Message']);
    const rows = [...view.container.querySelectorAll('[role="row"][data-n]')];
    // Line n is written by source (n - 1) modulo 3, and the lines are the list scenario's own: the last is `worker 4 reconciled 89 objects`.
    const names = ['app', 'sidecar', 'orders-7d8c6f49b-f8q4m/init-migrations'];
    expect(
      rows.map((row) => row.querySelector('[role="gridcell"]:nth-child(3)')?.textContent),
    ).toEqual(rows.map((row) => names[(Number(row.getAttribute('data-n')) - 1) % 3]));
    expect(rows.at(-1)?.querySelector('[role="gridcell"]:last-child')?.textContent).toBe(
      'worker 4 reconciled 89 objects',
    );
  });
});

describe('AllLevels', () => {
  it('shows the six levels, each with a glyph and a word of its own, and reads the level of the lines that say none from their text', () => {
    const view = render(<examples.AllLevels />);
    scrollToIt();
    wait(1000);
    const rows = [...view.container.querySelectorAll('[role="row"][data-n]')];
    // The feed says the first six; the view reads trace, debug, warn and two fatals from the text of the next five, and the last line has none.
    expect(rows.map((row) => row.getAttribute('data-ov-level'))).toEqual([
      'trace',
      'debug',
      'info',
      'warn',
      'error',
      'fatal',
      'trace',
      'debug',
      'warn',
      'fatal',
      'fatal',
      null,
    ]);
    const levelCell = (row: Element) => row.querySelector('[role="gridcell"]:nth-child(2)');
    expect(rows.slice(0, 6).map((row) => levelCell(row)?.textContent)).toEqual([
      'TRACE',
      'DEBUG',
      'INFO',
      'WARN',
      'ERROR',
      'FATAL',
    ]);
    expect(
      rows
        .slice(0, 6)
        .map((row) => levelCell(row)?.querySelector('svg')?.getAttribute('data-ov-glyph')),
    ).toEqual(['activity', 'bug', 'status-info', 'status-warning', 'status-error', 'octagon-x']);
  });
});
