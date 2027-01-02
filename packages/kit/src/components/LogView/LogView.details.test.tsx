// The details of a line and the strip of the lines over time, over a feed that can read and count its lines. jsdom has no layout, so the geometry the list reads is stubbed on the elements that report it, as in LogView.test.tsx, and time is the test's.
import { act, fireEvent, render, within, type RenderResult } from '@testing-library/react';
import { Activity } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LogFeed, LogFeedLevel, LogFeedLineDetail } from '../../log/types';
import { LogView, type LogViewProps } from './LogView';
import { SyntheticFeed, type SyntheticFeedOptions } from './syntheticFeed';

const LIST = { height: 625, header: 25, row: 24 };
const STRIP = { width: 1000 };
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
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
    configurable: true,
    get: function get(this: HTMLElement) {
      return this.dataset.ovPart === 'log-counts' ? STRIP.width : 0;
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
  // A page can capture a pointer; jsdom cannot.
  Object.assign(HTMLElement.prototype, {
    setPointerCapture: function capture(this: HTMLElement, id: number) {
      this.dataset.captured = String(id);
    },
    hasPointerCapture: function has(this: HTMLElement, id: number) {
      return this.dataset.captured === String(id);
    },
  });
});

afterAll(() => {
  for (const name of [
    'clientHeight',
    'clientWidth',
    'offsetHeight',
    'setPointerCapture',
    'hasPointerCapture',
  ]) {
    Reflect.deleteProperty(HTMLElement.prototype, name);
  }
});

const written = vi.fn<(text: string) => Promise<void>>();

beforeEach(() => {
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
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
  written.mockReset().mockResolvedValue(undefined);
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: written } });
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const pass = async (ms = 200) => act(async () => vi.advanceTimersByTimeAsync(ms));

const START = Date.UTC(2024, 0, 15, 10, 30, 0);
const SECOND = 1000;

type Written = readonly [second: number, text: string, level?: LogFeedLevel, source?: string];

/** A view in UTC over a log with the lines. */
async function open(
  lines: readonly Written[],
  { options, ...props }: Partial<LogViewProps> & { readonly options?: SyntheticFeedOptions } = {},
) {
  let now = START;
  const feed = new SyntheticFeed({ countsBy: 10 * SECOND, clock: () => now, ...options });
  const write = (more: readonly Written[]) => {
    feed.push(
      more.map(([second, text, level = 'info', source]) => {
        now = START + second * SECOND;
        return feed.line(text, level, source);
      }),
    );
  };
  write(lines);
  const view = render(<LogView label="Logs" feed={feed} timestamps="utc" {...props} />);
  await pass();
  return { view, feed, write, list: within(view.container).getByRole('grid') };
}

const row = (view: RenderResult, n: number) => {
  const found = view.container.querySelector<HTMLElement>(`[role="row"][data-n="${String(n)}"]`);
  if (found === null) {
    throw new Error(`No row ${String(n)}`);
  }

  return found;
};
const details = (view: RenderResult) =>
  within(view.container).queryByRole('complementary', { name: 'Line details' });
const strip = (view: RenderResult) =>
  within(view.container).queryByRole('slider', { name: /^Lines over time/ });
/** The names and values of the details, in order. */
const facts = (view: RenderResult) =>
  [...details(view)!.querySelectorAll('dt')].map((name) => [
    name.textContent,
    name.nextElementSibling?.querySelector('[data-ov-syntax]')?.textContent ??
      name.nextElementSibling?.textContent,
  ]);

describe('the details of a line', () => {
  const LINES: readonly Written[] = [
    [0, 'order placed id=8841 user=ada', 'info'],
    [1, 'no room left path=/var/data', 'error'],
    [2, 'served', 'info'],
  ];

  it('open with a click: the time with its date, the level, the source, the message, and the fields with their colors', async () => {
    const { view } = await open(LINES, {
      options: {
        sources: [
          { id: 'source/main', label: 'orders/app', labels: { part: 'app' }, state: 'streaming' },
        ],
        dimensions: [{ key: 'part', label: 'Part' }],
      },
    });
    expect(details(view)).toBeNull();
    fireEvent.click(row(view, 2));
    await pass();
    const panel = within(details(view)!);
    expect(panel.getByText('ERROR')).toBeTruthy();
    expect(panel.getByText('2024-01-15 10:30:01.000Z')).toBeTruthy();
    expect(panel.getByText('no room left')).toBeTruthy();
    expect(facts(view)).toEqual([
      ['Source', 'orders/app'],
      ['Part', 'app'],
      ['path', '/var/data'],
    ]);
    expect(panel.getByText('/var/data').dataset.ovSyntax).toBe('string');
  });

  it('open with Enter, go with the arrows, and close with Escape, which leaves the focus on the list', async () => {
    const { view, list } = await open(LINES);
    list.focus();
    expect(fireEvent.keyDown(list, { key: 'Enter' })).toBe(true);
    fireEvent.keyDown(list, { key: 'Home' });
    expect(fireEvent.keyDown(list, { key: 'Enter' })).toBe(false);
    await pass();
    expect(facts(view)).toContainEqual(['user', 'ada']);

    fireEvent.keyDown(list, { key: 'ArrowDown' });
    await pass();
    expect(facts(view)).toContainEqual(['path', '/var/data']);

    within(details(view)!).getByRole('button', { name: 'Copy line' }).focus();
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(details(view)).toBeNull();
    expect(document.activeElement).toBe(list);
  });

  it('do not open for a range of lines, for words that a drag selected, and in an excerpt', async () => {
    const { view } = await open(LINES);
    fireEvent.click(row(view, 1), { shiftKey: true });
    expect(details(view)).toBeNull();

    const selection = vi
      .spyOn(window, 'getSelection')
      .mockReturnValue({ isCollapsed: false } as Selection);
    fireEvent.click(row(view, 1));
    expect(details(view)).toBeNull();
    selection.mockRestore();
    view.unmount();

    const part = await open(LINES, { excerpt: 5 });
    fireEvent.click(row(part.view, 1));
    fireEvent.keyDown(part.list, { key: 'Enter' });
    expect(details(part.view)).toBeNull();
  });

  it('copy a value, a field with its name, and the line as a row is copied', async () => {
    const { view } = await open(LINES);
    fireEvent.click(row(view, 1));
    await pass();
    const panel = within(details(view)!);
    for (const name of ['Copy value of id', 'Copy id and value', 'Copy line']) {
      fireEvent.click(panel.getByRole('button', { name }));
      await pass();
    }

    expect(written.mock.calls.map(([text]) => text)).toEqual([
      '8841',
      'id=8841',
      '10:30:00.000Z INFO  source/main  order placed id=8841 user=ada',
    ]);
    expect(panel.getByText('Line copied')).toBeTruthy();

    written.mockRejectedValueOnce(new Error('denied'));
    fireEvent.click(panel.getByRole('button', { name: 'Copy value of user' }));
    await pass();
    expect(panel.getByText('Could not copy.')).toBeTruthy();
  });

  it('say when the fields are not all there, cannot be read, or are gone, and show what the view has of the line', async () => {
    const feed = new SyntheticFeed();
    const answers: Array<() => Promise<LogFeedLineDetail | undefined>> = [
      async () => ({
        format: 'json',
        message: '',
        fields: [{ name: 'a', value: '', color: 0 }],
        cut: true,
      }),
      async () => {
        throw new Error('away');
      },
      async () => undefined,
    ];
    const reading: LogFeed = { ...feed, readLine: async (seq) => answers[seq - 1]!() };
    feed.push([feed.line('{"a":""}'), feed.line('two'), feed.line('three')]);
    const view = render(<LogView label="Read" feed={reading} />);
    await pass();
    const list = view.getByRole('grid');
    fireEvent.click(within(list).getByText('{"a":""}').closest('[role="row"]')!);
    await pass();
    const said = () => details(view)!.textContent;
    expect(said()).toContain('{"a":""}');
    expect(facts(view)).toContainEqual(['Format', 'JSON']);
    expect(said()).toContain('The line has more than is listed here.');
    fireEvent.keyDown(list, { key: 'ArrowDown' });
    await pass();
    expect(said()).toContain('two');
    expect(said()).toContain('The fields of this line could not be read.');
    fireEvent.keyDown(list, { key: 'ArrowDown' });
    await pass();
    expect(said()).toContain('three');
    expect(said()).toContain('This line is no longer held, so its fields cannot be read.');
  });

  it('show the line alone where the feed cannot read one', async () => {
    const { view } = await open(LINES, { options: { countsBy: undefined } });
    fireEvent.click(row(view, 1));
    await pass();
    expect(details(view)!.textContent).toContain('order placed id=8841 user=ada');
    expect(facts(view)).toEqual([['Source', 'source/main']]);
  });
});

describe('the lines over time', () => {
  // A bar is ten seconds.
  const LINES: readonly Written[] = [
    [0, 'one'],
    [5, 'two', 'warn'],
    [12, 'three', 'error'],
    [14, 'four', 'error', 'source/other'],
    [45, 'five'],
  ];
  const TWO = { sources: ['source/main', 'source/other'] };

  it('are a strip that says what it has, and each bar what it has and when', async () => {
    const { view } = await open(LINES);
    expect(strip(view)!.getAttribute('aria-label')).toBe(
      'Lines over time: 5 lines, 2 errors, 1 warning',
    );
    expect(strip(view)!.getAttribute('aria-valuetext')).toBe('10:30:40Z to 10:30:50Z: 1 line');
    fireEvent.keyDown(strip(view)!, { key: 'Home' });
    expect(strip(view)!.getAttribute('aria-valuetext')).toBe(
      '10:30:00Z to 10:30:10Z: 2 lines, 1 warning',
    );
  });

  it('have the lines that show: those of the level, of the sources that are not hidden, and after a clear', async () => {
    const { view, feed, write } = await open(LINES, { options: TWO });
    const says = () => strip(view)?.getAttribute('aria-label');
    fireEvent.click(view.getByRole('radio', { name: 'Error+' }));
    expect(says()).toBe('Lines over time: 2 lines, 2 errors');
    fireEvent.click(view.getByRole('radio', { name: 'All' }));

    view.rerender(
      <LogView
        label="Logs"
        feed={feed}
        timestamps="utc"
        hiddenSources={new Set(['source/other'])}
      />,
    );
    await pass();
    expect(says()).toBe('Lines over time: 4 lines, 1 error, 1 warning');

    write([[50, 'six']]);
    await pass(1100);
    expect(says()).toBe('Lines over time: 5 lines, 1 error, 1 warning');
  });

  it('are not counted while the log is not shown, and are brought up to date when it is', async () => {
    const feed = new SyntheticFeed({ countsBy: 10 * SECOND, clock: () => START });
    const count = vi.fn(feed.countLines);
    const counting: LogFeed = { ...feed, countLines: count };
    feed.push([feed.line('one')]);
    const shown = (mode: 'visible' | 'hidden') => (
      <Activity mode={mode}>
        <LogView label="Logs" feed={counting} />
      </Activity>
    );
    const view = render(shown('visible'));
    await pass();
    view.rerender(shown('hidden'));
    await pass();
    const before = count.mock.calls.length;
    feed.push([feed.line('two')]);
    await pass(10_000);
    expect(count).toHaveBeenCalledTimes(before);
    view.rerender(shown('visible'));
    await pass(1100);
    expect(strip(view)!.getAttribute('aria-label')).toBe('Lines over time: 2 lines');
  });

  it('go to the time of a bar with a click, a drag and the keys', async () => {
    const many: readonly Written[] = Array.from({ length: 100 }, (_, index) => [
      index * 10,
      `line ${String(index + 1)}`,
    ]);
    const { view, list } = await open(many);
    const active = () =>
      view.container
        .querySelector(`[id="${list.getAttribute('aria-activedescendant') ?? ''}"]`)
        ?.getAttribute('data-n');
    const bars = strip(view)!;
    // 100 bars share 1000 px.
    fireEvent.click(bars, { clientX: 305 });
    await pass();
    expect(active()).toBe('31');

    fireEvent.pointerDown(bars, { button: 0, pointerId: 1, clientX: 305 });
    fireEvent.pointerMove(bars, { pointerId: 1, clientX: 505 });
    await pass();
    expect(active()).toBe('51');
    // Past the end of the strip it is at its last bar.
    fireEvent.pointerMove(bars, { pointerId: 1, clientX: 5000 });
    await pass();
    expect(active()).toBe('100');

    fireEvent.keyDown(bars, { key: 'Home' });
    fireEvent.keyDown(bars, { key: 'ArrowRight' });
    fireEvent.keyDown(bars, { key: 'Enter' });
    await pass();
    expect(active()).toBe('2');
  });

  it('are not there for a log with no times, for a feed that cannot count, in an excerpt, and where they are not wanted', async () => {
    const feed = new SyntheticFeed({ countsBy: SECOND });
    feed.push([{ ...feed.line('no time'), timestamp: '' }]);
    const views = [
      render(<LogView label="No time" feed={feed} />),
      (await open(LINES, { options: { countsBy: undefined } })).view,
      (await open(LINES, { excerpt: 4 })).view,
      (await open(LINES, { histogram: false })).view,
    ];
    await pass(2000);
    for (const view of views) {
      expect(strip(view)).toBeNull();
    }
  });
});
