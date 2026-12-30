// The six levels of the log view: what a row says of each (its glyph, its word, its `data-ov-level`), what the level choice keeps at each threshold, and how a fatal line is read and written. jsdom has no layout: the geometry the
// list reads is stubbed, and time is the test's.
import { act, fireEvent, render, within, type RenderResult } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { entryText } from '../../log/logViewModel';
import type { LineEntry, LogLevel } from '../../log/types';
import { SEVERITY_PRESENTATION } from '../../signals/severity';
import { LogView } from './LogView';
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

afterAll(() => {
  Reflect.deleteProperty(HTMLElement.prototype, 'clientHeight');
  Reflect.deleteProperty(HTMLElement.prototype, 'offsetHeight');
});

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
});

afterEach(() => {
  vi.useRealTimers();
});

const frame = (count = 12) => {
  act(() => {
    vi.advanceTimersByTime(16 * count);
  });
};

const LEVELS = [
  'trace',
  'debug',
  'info',
  'warn',
  'error',
  'fatal',
] as const satisfies readonly LogLevel[];
/** The glyph each level draws: the severity scale's, one for each. */
const GLYPHS = ['activity', 'bug', 'status-info', 'status-warning', 'status-error', 'octagon-x'];

/** A log with a line of each level, quietest to loudest, and a last line that says none. */
function mount(
  extra: ReadonlyArray<{ readonly text: string; readonly level?: LogLevel | undefined }> = [],
) {
  const feed = new SyntheticFeed({ rate: 0, clock: () => Date.parse('2024-01-15T10:30:00.000Z') });
  feed.push([
    ...LEVELS.map((level) => feed.line(`a ${level} line`, level)),
    feed.line('a line with no level'),
    ...extra.map(({ text, level }) => feed.line(text, level)),
  ]);
  const view = render(<LogView label="worker-0 · app" feed={feed} />);
  frame();
  return view;
}

const rowsOf = (view: RenderResult) =>
  [...view.container.querySelectorAll('[role="row"][data-n]')] as HTMLElement[];
const levelCell = (row: Element) => row.querySelector('[role="gridcell"]:nth-child(2)');
const texts = (view: RenderResult) =>
  rowsOf(view).map((row) => row.querySelector('[role="gridcell"]:last-child')?.textContent);
const choose = (view: RenderResult, name: string) => {
  fireEvent.click(view.getByRole('radio', { name }));
  frame();
};

describe('a row of each level', () => {
  it('says its level in data-ov-level, its word in its level cell and draws the glyph of the step, which no other level draws', () => {
    const view = mount();
    const rows = rowsOf(view);
    expect(rows.map((row) => row.getAttribute('data-ov-level'))).toEqual([...LEVELS, null]);
    expect(rows.slice(0, 6).map((row) => levelCell(row)?.textContent)).toEqual([
      'TRACE',
      'DEBUG',
      'INFO',
      'WARN',
      'ERROR',
      'FATAL',
    ]);
    const glyphs = rows
      .slice(0, 6)
      .map((row) => levelCell(row)?.querySelector('svg')?.getAttribute('data-ov-glyph'));
    expect(glyphs).toEqual(GLYPHS);
    expect(new Set(glyphs).size).toBe(6);
    expect(glyphs).toEqual(
      [
        SEVERITY_PRESENTATION.trace,
        SEVERITY_PRESENTATION.debug,
        SEVERITY_PRESENTATION.info,
        SEVERITY_PRESENTATION.warning,
        SEVERITY_PRESENTATION.error,
        SEVERITY_PRESENTATION.fatal,
      ].map((look) => look.glyph),
    );
  });

  it("never leaves the level to the glyph or the colour alone: the word is the cell's text, the glyph is decorative, and a line with no level says so in a named image", () => {
    const view = mount();
    const rows = rowsOf(view);
    for (const row of rows.slice(0, 6)) {
      const cell = levelCell(row);
      expect(cell?.textContent?.trim().length).toBeGreaterThan(0);
      expect(cell?.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
    }

    expect(within(row(rows, 6)).getByRole('img', { name: 'No level' })).toBeTruthy();
  });

  it('is as light as a row was: the same three cells, and for the five outline and two-tone glyphs the same elements as a row of any other level of its kind (HLT-3)', () => {
    const view = mount();
    const rows = rowsOf(view);
    const elements = (at: number) => 1 + row(rows, at).querySelectorAll('*').length;
    // The row, three cells and the glyph with its paints: one path for trace, debug and fatal, two for the two-tone info, warn and error.
    expect(LEVELS.map((_, at) => elements(at))).toEqual([
      1 + 3 + 2,
      1 + 3 + 2,
      1 + 3 + 3,
      1 + 3 + 3,
      1 + 3 + 3,
      1 + 3 + 2,
    ]);
    for (const each of rows) {
      expect(each.getAttribute('style')).toBeNull();
    }
  });

  it('reads the level of a line the feed gave none from its text, and a fatal is a fatal and not an error', () => {
    const view = mount([
      { text: 'FATAL: out of memory' },
      { text: 'panic: runtime error' },
      { text: '{"level":"critical","msg":"x"}' },
      { text: 'TRACE leave handler' },
    ]);
    expect(
      rowsOf(view)
        .slice(7)
        .map((each) => each.getAttribute('data-ov-level')),
    ).toEqual(['fatal', 'fatal', 'fatal', 'trace']);
  });
});

describe('the level choice', () => {
  it('has five choices over the six levels, and All is the one that is on', () => {
    const view = mount();
    const group = view.getByRole('radiogroup', { name: 'Minimum level' });
    const radios = within(group).getAllByRole('radio');
    expect(radios.map((radio) => radio.textContent)).toEqual([
      'All',
      'Debug+',
      'Info+',
      'Warn+',
      'Error+',
    ]);
    expect(radios.map((radio) => radio.getAttribute('aria-checked'))).toEqual([
      'true',
      'false',
      'false',
      'false',
      'false',
    ]);
  });

  it.each([
    [
      'All',
      [
        'a trace line',
        'a debug line',
        'a info line',
        'a warn line',
        'a error line',
        'a fatal line',
        'a line with no level',
      ],
    ],
    [
      'Debug+',
      [
        'a debug line',
        'a info line',
        'a warn line',
        'a error line',
        'a fatal line',
        'a line with no level',
      ],
    ],
    [
      'Info+',
      ['a info line', 'a warn line', 'a error line', 'a fatal line', 'a line with no level'],
    ],
    ['Warn+', ['a warn line', 'a error line', 'a fatal line']],
    ['Error+', ['a error line', 'a fatal line']],
  ])(
    '%s keeps the lines at that level and above, a fatal with an error and a line that says no level as an info',
    (choice, expected) => {
      const view = mount();
      choose(view, choice);
      expect(texts(view)).toEqual(expected);
    },
  );

  it('moves with the arrows, one choice at a time and never past the ends, and Home and End go to the ends', () => {
    const view = mount();
    const checked = () =>
      view.container.querySelector('[role="radio"][aria-checked="true"]')?.textContent;
    const group = view.getByRole('radiogroup', { name: 'Minimum level' });
    view.getByRole('radio', { name: 'All' }).focus();
    fireEvent.keyDown(group, { key: 'ArrowRight' });
    expect(checked()).toBe('Debug+');
    fireEvent.keyDown(group, { key: 'End' });
    expect(checked()).toBe('Error+');
    fireEvent.keyDown(group, { key: 'ArrowRight' });
    expect(checked()).toBe('Error+');
    fireEvent.keyDown(group, { key: 'ArrowLeft' });
    expect(checked()).toBe('Warn+');
    fireEvent.keyDown(group, { key: 'Home' });
    expect(checked()).toBe('All');
  });
});

describe('a line as it is copied', () => {
  const line = (level: LogLevel | undefined): LineEntry => ({
    kind: 'line',
    n: 1,
    seq: 1,
    source: '',
    timestamp: '',
    text: 'x',
    level,
    runs: undefined,
  });

  it('says every level in capitals of five letters at most, and pads them to five when a source is named', () => {
    expect(LEVELS.map((level) => entryText(line(level)))).toEqual([
      'TRACE x',
      'DEBUG x',
      'INFO x',
      'WARN x',
      'ERROR x',
      'FATAL x',
    ]);
    expect(LEVELS.map((level) => entryText(line(level), 'app'))).toEqual([
      'TRACE app  x',
      'DEBUG app  x',
      'INFO  app  x',
      'WARN  app  x',
      'ERROR app  x',
      'FATAL app  x',
    ]);
  });
});

/** The row at `index`, or a failure that names it. */
function row(rows: readonly HTMLElement[], index: number): HTMLElement {
  const found = rows[index];
  if (found === undefined) {
    throw new Error(`no row ${String(index)}`);
  }

  return found;
}
