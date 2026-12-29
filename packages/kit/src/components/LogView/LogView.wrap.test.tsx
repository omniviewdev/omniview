// The log view with `wrap` (LOGS-MS D11, MNR-L1): a long line takes the rows its characters make at the columns of the message cell instead of scrolling sideways. jsdom has no layout, so the geometry the list
// reads is stubbed on the elements that report it: the probe of the row height, and the three probes of the message cell (its width, a character cell, a line of its text), which the view measures once and
// again when they resize. What is asserted is what the DOM holds: the rows and their heights, the text a row draws of a line that is cut, the control that expands it and that it is a Tab stop, the
// rows the DOM is asked to measure, where the list scrolls to when the width changes, and that a view without `wrap` is the DOM it always was (the structure below was recorded from the view before wrap existed).
import { act, fireEvent, render, within, type RenderResult } from '@testing-library/react';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { Profiler, type ReactElement } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { LogView } from './LogView';
import { LogWrappedRow, type LogWrappedRowProps } from './LogWrappedRow';
import { SyntheticFeed } from './syntheticFeed';

const LIST = { height: 625, header: 25, row: 24 };
const CLOCK = () => Date.parse('2024-01-15T10:30:00.000Z');
/** What the message cell measures: 640 px of width, a character cell of 8 px and a line of text of 18 px are 80 columns. The tests change it, and fire the observers. */
const CELL = { width: 640, char: 8, line: 18 };
/** The height of the text of a line as the DOM draws it, whatever the box that clips it (the block's scroll height), by the line's `data-n`, in px; and the `data-n` of every row whose text was read. */
const bodies = new Map<number, number>();
const bodyReads: number[] = [];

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
  // jsdom has no layout, and no max-height: a box is as tall as its text, which a browser's is not. The block of the text is capped by its stylesheet at the rows its row was given (`max-height: --_rows x a line`), so
  // its box never says it is taller than the rows that were estimated; only its scroll height says how tall its text is. The stubs are what a browser answers: the box capped, the scroll height whole.
  Object.defineProperty(Element.prototype, 'scrollHeight', {
    configurable: true,
    get: function get(this: Element) {
      if (!this.hasAttribute('data-ov-body')) {
        return 0;
      }

      const n = Number(this.closest('[data-n]')?.getAttribute('data-n'));
      bodyReads.push(n);
      return bodies.get(n) ?? 0;
    },
  });
  Element.prototype.getBoundingClientRect = function rect(this: Element) {
    let width = 0;
    let height = isProbe(this) ? LIST.row : 0;
    const probe = this.getAttribute('data-ov-probe');
    if (probe === 'width') {
      width = CELL.width;
    } else if (probe === 'char') {
      // The probe is 100 characters wide.
      width = CELL.char * 100;
    } else if (probe === 'line') {
      height = CELL.line;
    } else if (this.hasAttribute('data-ov-body')) {
      const row = this.closest<HTMLElement>('[data-n]');
      const cap = Number(row?.style.getPropertyValue('--_rows')) * CELL.line;
      height = Math.min(
        bodies.get(Number(row?.getAttribute('data-n'))) ?? 0,
        Number.isFinite(cap) ? cap : Number.POSITIVE_INFINITY,
      );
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

/** The resize observers the list made, with what they watch: the test says when something resized. */
const observers = new Set<ResizeObserverCallback>();

beforeEach(() => {
  CELL.width = 640;
  CELL.char = 8;
  CELL.line = 18;
  bodies.clear();
  bodyReads.length = 0;
  observers.clear();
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
    'ResizeObserver',
    class {
      observe = vi.fn();
      unobserve = vi.fn();
      disconnect: () => void;

      constructor(callback: ResizeObserverCallback) {
        observers.add(callback);
        this.disconnect = () => {
          observers.delete(callback);
        };
      }
    },
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

/** Something the list watches resized (the width of the message cell, or the font): every observer is told. */
const resized = () => {
  act(() => {
    for (const callback of [...observers]) {
      callback([], undefined as unknown as ResizeObserver);
    }
  });
};

const frame = (count = 1) => {
  act(() => {
    vi.advanceTimersByTime(16 * count);
  });
};

/** A change the feed makes, and the frames that follow it. */
const run = (change: () => void, frames = 1) => {
  act(() => {
    change();
    vi.advanceTimersByTime(16 * frames);
  });
};

/** The list's scroll offset and content height are the test's, as in LogView.test.tsx: a write to `scrollTop` is kept, and a scroll event says the reader moved. */
function stubScroll(list: HTMLElement) {
  let top = 0;
  let height = 0;
  Object.defineProperty(list, 'scrollTop', {
    configurable: true,
    get: () => top,
    set: (value: number) => {
      top = value;
    },
  });
  Object.defineProperty(list, 'scrollHeight', { configurable: true, get: () => height });
  return {
    setContent: (value: number) => {
      height = value;
    },
    scrollTo: (value: number) => {
      act(() => {
        top = value;
        fireEvent.scroll(list);
      });
    },
    top: () => top,
  };
}

function mount(
  options: {
    readonly texts?: readonly string[];
    readonly wrap?: boolean | undefined;
    readonly feed?: SyntheticFeed;
    readonly defaultQuery?: string;
    readonly statusNote?: string;
    readonly onCommit?: () => void;
  } = {},
) {
  const feed = options.feed ?? new SyntheticFeed({ rate: 0, clock: CLOCK });
  if (options.texts !== undefined) {
    feed.push(options.texts.map((text) => feed.line(text, 'info')));
  }

  const ui = (
    wrap: boolean | undefined = options.wrap,
    statusNote: string | undefined = options.statusNote,
  ): ReactElement => (
    <Profiler id="log" onRender={() => options.onCommit?.()}>
      {wrap === undefined ? (
        <LogView
          label="worker-0 · app"
          feed={feed}
          defaultQuery={options.defaultQuery}
          statusNote={statusNote}
        />
      ) : (
        <LogView
          label="worker-0 · app"
          feed={feed}
          wrap={wrap}
          defaultQuery={options.defaultQuery}
          statusNote={statusNote}
        />
      )}
    </Profiler>
  );
  const view = render(ui());
  frame(2);
  const list = within(view.container).getByRole('grid');
  const scroll = stubScroll(list);
  return { view, feed, list, scroll, ui };
}

const rowsOf = (view: RenderResult) =>
  [...view.container.querySelectorAll('[role="row"][data-n]')] as HTMLElement[];
const row = (view: RenderResult, n: number): HTMLElement => {
  const found = rowsOf(view).find((candidate) => candidate.getAttribute('data-n') === String(n));
  if (found === undefined) {
    throw new Error(`no row ${String(n)}`);
  }

  return found;
};

const custom = (element: HTMLElement, name: string) => element.style.getPropertyValue(name);
/** The two blocks the rows sit in, from the first row: the window (moved to the first mounted row) and the sizer (as high as every row). */
const blocksOf = (view: RenderResult) => {
  const window = rowsOf(view)[0]?.parentElement;
  const sizer = window?.parentElement;
  if (window === null || window === undefined || sizer === null || sizer === undefined) {
    throw new Error('no rows');
  }

  return { window, sizer };
};

/** The rule: a line of N characters is ceil(N / columns) rows, the density's 24 px for the first and 18 for each after it. */
const heightAt = (text: string, columns: number) =>
  24 + (Math.max(1, Math.ceil(text.length / columns)) - 1) * 18;
const varied = (count: number, from = 0): string[] =>
  Array.from(
    { length: count },
    (_, index) => `${String(from + index)}:${'x'.repeat(((from + index) * 53) % 440)}`,
  );
const placed = (texts: readonly string[], columns: number) => {
  const tops: number[] = [];
  let total = 0;
  for (const text of texts) {
    tops.push(total);
    total += heightAt(text, columns);
  }

  return { tops, total };
};

/** The elements of a tree, one to a line with its attributes in order, the text of each, and the children indented: what a person's DOM is, without the pixels, the hashes of the class names, the ids and the zone of the clock. */
function structureOf(element: Element, depth = 0): string {
  const attributes = [...element.attributes]
    .map((attribute) => {
      let value = attribute.value;
      if (attribute.name === 'id' || attribute.name === 'aria-activedescendant') {
        value = '#';
      }

      if (attribute.name === 'class') {
        value = value
          .split(' ')
          .map((name) => name.replace(/^[A-Za-z]*_([A-Za-z]+)_\w+$/, '$1'))
          .join(' ');
      }

      return `${attribute.name}=${JSON.stringify(value)}`;
    })
    .sort();
  const own = [...element.childNodes]
    .filter((node) => node.nodeType === 3)
    .map((node) => (node.textContent ?? '').replace(/^\d\d:\d\d:\d\d\.\d{3}Z?$/, '<clock>'))
    .join('');
  const lines = [
    `${'  '.repeat(depth)}<${element.tagName.toLowerCase()}${attributes.map((attribute) => ` ${attribute}`).join('')}>${own === '' ? '' : ` ${JSON.stringify(own)}`}`,
  ];
  // A glyph is a picture: its paths are not the structure.
  if (element.tagName.toLowerCase() !== 'svg') {
    for (const child of element.children) {
      lines.push(structureOf(child, depth + 1));
    }
  }

  return lines.join('\n');
}

/** The list of `recorded`, as the view drew it before wrap existed (the pixels, the hashes of the names of the classes, the ids and the zone of the clock are not in it). */
const GOLDEN_PLAIN = [
  '<div aria-colcount="3" aria-label="Log lines, worker-0 · app" aria-multiselectable="true" aria-rowcount="7" class="list" data-ov-part="log-list" data-ov-scroll-region="" role="grid" tabindex="0">',
  '  <div class="canvas">',
  '    <div aria-rowindex="1" class="header" role="row">',
  '      <span class="head" data-ov-column="time" role="columnheader"> "Time"',
  '      <span class="head" data-ov-column="level" role="columnheader"> "Level"',
  '      <span class="head" data-ov-column="message" role="columnheader"> "Message"',
  '    <div class="sizer" style="--_count: 6;">',
  '      <div class="window" style="--_start: 0;">',
  '        <div aria-rowindex="2" class="marker" data-n="1" data-ov-kind="gap" id="#" role="row">',
  '          <span aria-colspan="3" class="markerCell" role="gridcell"> "5 lines dropped"',
  '            <svg aria-hidden="true" class="root" data-ov-glyph="status-info" data-ov-size="16" viewBox="0 0 24 24">',
  '        <div aria-rowindex="3" class="row" data-n="2" data-ov-level="info" id="#" role="row">',
  '          <span class="time" data-ov-tip="2024-01-15T10:30:00.000Z" role="gridcell"> "<clock>"',
  '          <span class="level" role="gridcell"> "INFO"',
  '            <svg aria-hidden="true" class="root" data-ov-glyph="status-info" data-ov-size="16" viewBox="0 0 24 24">',
  '          <span class="text" data-ov-selectable="true" role="gridcell"> "first line"',
  '        <div aria-rowindex="4" class="row" data-n="3" data-ov-level="error" id="#" role="row">',
  '          <span class="time" data-ov-tip="2024-01-15T10:30:00.000Z" role="gridcell"> "<clock>"',
  '          <span class="level" role="gridcell"> "ERROR"',
  '            <svg aria-hidden="true" class="root" data-ov-glyph="status-error" data-ov-size="16" viewBox="0 0 24 24">',
  '          <span class="text" data-ov-selectable="true" role="gridcell"> "second  line"',
  '            <span data-ov-hue="red"> "red"',
  '        <div aria-rowindex="5" class="row" data-n="4" id="#" role="row">',
  '          <span class="time" data-ov-tip="2024-01-15T10:30:00.000Z" role="gridcell"> "<clock>"',
  '          <span class="level" role="gridcell">',
  '            <span aria-label="No level" class="root" role="img"> "—"',
  '          <span class="text" data-ov-selectable="true" role="gridcell"> "third line"',
  '        <div aria-rowindex="6" class="row" data-n="5" data-ov-level="warn" id="#" role="row">',
  '          <span class="time" data-ov-tip="2024-01-15T10:30:00.000Z" role="gridcell"> "<clock>"',
  '          <span class="level" role="gridcell"> "WARN"',
  '            <svg aria-hidden="true" class="root" data-ov-glyph="status-warning" data-ov-size="16" viewBox="0 0 24 24">',
  '          <span class="text" data-ov-selectable="true" role="gridcell"> "yyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyy"',
  '        <div aria-rowindex="7" class="row" data-n="6" data-ov-level="info" id="#" role="row">',
  '          <span class="time" data-ov-tip="2024-01-15T10:30:00.000Z" role="gridcell"> "<clock>"',
  '          <span class="level" role="gridcell"> "INFO"',
  '            <svg aria-hidden="true" class="root" data-ov-glyph="status-info" data-ov-size="16" viewBox="0 0 24 24">',
  '          <span class="text" data-ov-selectable="true" role="gridcell"> "after the gap"',
  '  <div aria-hidden="true" class="probe">',
].join('\n');

const GOLDEN_SOURCES = [
  '<div aria-colcount="4" aria-label="Log lines, worker-0 · app" aria-multiselectable="true" aria-rowcount="3" class="list" data-ov-part="log-list" data-ov-scroll-region="" role="grid" tabindex="0">',
  '  <div class="canvas">',
  '    <div aria-rowindex="1" class="header" role="row">',
  '      <span class="head" data-ov-column="time" role="columnheader"> "Time"',
  '      <span class="head" data-ov-column="level" role="columnheader"> "Level"',
  '      <span class="head" data-ov-column="source" role="columnheader"> "Source"',
  '      <span class="head" data-ov-column="message" role="columnheader"> "Message"',
  '    <div class="sizer" style="--_count: 2;">',
  '      <div class="window" style="--_start: 0;">',
  '        <div aria-rowindex="2" class="row" data-n="1" data-ov-level="info" id="#" role="row">',
  '          <span class="time" data-ov-tip="2024-01-15T10:30:00.000Z" role="gridcell"> "<clock>"',
  '          <span class="level" role="gridcell"> "INFO"',
  '            <svg aria-hidden="true" class="root" data-ov-glyph="status-info" data-ov-size="16" viewBox="0 0 24 24">',
  '          <span class="source" role="gridcell">',
  '            <span class="chip" data-ov-hue="blue">',
  '              <span class="root" data-ov-clip="" data-ov-shape="plain"> "app"',
  '          <span class="text" data-ov-selectable="true" role="gridcell"> "first line"',
  '        <div aria-rowindex="3" class="row" data-n="2" data-ov-level="warn" id="#" role="row">',
  '          <span class="time" data-ov-tip="2024-01-15T10:30:00.000Z" role="gridcell"> "<clock>"',
  '          <span class="level" role="gridcell"> "WARN"',
  '            <svg aria-hidden="true" class="root" data-ov-glyph="status-warning" data-ov-size="16" viewBox="0 0 24 24">',
  '          <span class="source" role="gridcell">',
  '            <span class="chip" data-ov-hue="purple">',
  '              <span class="root" data-ov-clip="" data-ov-shape="plain"> "sidecar"',
  '          <span class="text" data-ov-selectable="true" role="gridcell"> "second line"',
  '  <div aria-hidden="true" class="probe">',
].join('\n');

/** The log the structures were recorded from: four lines (the second with an escape for colour, the third with no level), a marker where five were dropped, and a line after it. */
function recorded(wrap: boolean | undefined) {
  const feed = new SyntheticFeed({ rate: 0, clock: CLOCK });
  feed.push([
    feed.line('first line', 'info'),
    feed.line('second \u001b[31mred\u001b[0m line', 'error'),
    feed.line('third line'),
    feed.line('y'.repeat(60), 'warn'),
  ]);
  feed.drop(5);
  feed.push([feed.line('after the gap', 'info')]);
  return mount({ feed, wrap });
}

describe('a view without wrap', () => {
  it('is the DOM it was before wrap existed: the same rows, cells, attributes and the same two custom properties of the block that holds them', () => {
    const { list } = recorded(undefined);
    expect(structureOf(list)).toBe(GOLDEN_PLAIN);
  });

  it('is that DOM when wrap is false', () => {
    const { list } = recorded(false);
    expect(structureOf(list)).toBe(GOLDEN_PLAIN);
  });

  it('is that DOM with a Source column, too', () => {
    const feed = new SyntheticFeed({
      rate: 0,
      clock: CLOCK,
      sources: [
        { id: 'orders/app', label: 'app' },
        { id: 'orders/sidecar', label: 'sidecar' },
      ],
    });
    feed.push([
      feed.line('first line', 'info', 'orders/app'),
      feed.line('second line', 'warn', 'orders/sidecar'),
    ]);
    const { list } = mount({ feed });
    frame(30);
    expect(structureOf(list)).toBe(GOLDEN_SOURCES);
  });

  it('has no wrap in it: no probe of the message cell, no attribute that says so, no custom property on a row, and no control', () => {
    const { view, list } = mount({ texts: ['x'.repeat(9000), 'short'] });
    expect(list.hasAttribute('data-ov-wrap')).toBe(false);
    expect(list.querySelector('[data-ov-probe]')).toBeNull();
    expect(rowsOf(view).every((candidate) => !candidate.hasAttribute('style'))).toBe(true);
    expect(view.queryByRole('button', { name: /Show (more|less)/ })).toBeNull();
    expect(list.querySelector('[data-ov-body]')).toBeNull();
    expect(custom(blocksOf(view).sizer, '--_count')).toBe('2');
  });
});

describe('a view with wrap', () => {
  it('says so on its list, and has the probes of the message cell that the model is told its columns by', () => {
    const { list } = mount({ texts: ['short'], wrap: true });
    expect(list.getAttribute('data-ov-wrap')).toBe('true');
    const probes = [...list.querySelectorAll('[data-ov-probe]')].map((probe) =>
      probe.getAttribute('data-ov-probe'),
    );
    expect(probes).toEqual(['width', 'char', 'line']);
    // They are in a row that no one reads and that takes no room.
    expect(
      list.querySelector('[data-ov-probe="width"]')?.closest('[aria-hidden="true"]'),
    ).not.toBeNull();
  });

  it('has a row as high as the rows its text makes at 80 columns, and a block as high as all of them', () => {
    const texts = ['short', 'x'.repeat(200), 'y'.repeat(80), 'z'.repeat(81)];
    const { view } = mount({ texts, wrap: true });
    const rows = rowsOf(view);
    expect(rows.map((candidate) => custom(candidate, '--_h'))).toEqual(['24', '60', '24', '42']);
    expect(rows.map((candidate) => custom(candidate, '--_rows'))).toEqual(['1', '3', '1', '2']);
    const { window, sizer } = blocksOf(view);
    expect(custom(sizer, '--_total')).toBe('150');
    expect(custom(window, '--_top')).toBe('0');
    expect(custom(window, '--_cols')).toBe('80');
    // No count and no first row: a wrapped list is not windowed by them.
    expect(custom(sizer, '--_count')).toBe('');
    expect(custom(window, '--_start')).toBe('');
  });

  it('draws the text of a line in a block of its own in the message cell, and nothing else of the row changes', () => {
    const { view } = mount({ texts: ['first line'], wrap: true });
    const cells = [...row(view, 1).querySelectorAll(':scope > [role="gridcell"]')];
    expect(cells.length).toBe(3);
    const message = cells.at(-1);
    // The text is selectable, and the control after it is not: the attribute is on the block of the text.
    expect(message?.hasAttribute('data-ov-selectable')).toBe(false);
    expect(message?.querySelector('[data-ov-body]')?.hasAttribute('data-ov-selectable')).toBe(true);
    expect(message?.querySelector('[data-ov-body]')?.textContent).toBe('first line');
    expect(message?.textContent).toBe('first line');
    expect(row(view, 1).getAttribute('aria-rowindex')).toBe('2');
  });

  it('gives a marker one row, as it always was: no custom property, no body', () => {
    const feed = new SyntheticFeed({ rate: 0, clock: CLOCK });
    feed.push([feed.line('x'.repeat(300), 'info')]);
    feed.drop(7);
    feed.push([feed.line('y'.repeat(300), 'info')]);
    const { view } = mount({ feed, wrap: true });
    const marker = rowsOf(view).find(
      (candidate) => candidate.getAttribute('data-ov-kind') === 'gap',
    );
    expect(marker?.hasAttribute('style')).toBe(false);
    expect(marker?.querySelector('[data-ov-body]')).toBeNull();
    expect(marker?.textContent).toBe('7 lines dropped');
    expect(custom(blocksOf(view).sizer, '--_total')).toBe(String(78 + 24 + 78));
  });

  it('is the structure of a view without wrap again when wrap is taken away, and wrapped again when it is given back', () => {
    const { view, list, ui } = mount({ texts: ['x'.repeat(300), 'short'], wrap: true });
    expect(list.hasAttribute('data-ov-wrap')).toBe(true);
    view.rerender(ui(false));
    frame(2);
    expect(list.hasAttribute('data-ov-wrap')).toBe(false);
    expect(list.querySelector('[data-ov-probe]')).toBeNull();
    expect(rowsOf(view).every((candidate) => !candidate.hasAttribute('style'))).toBe(true);
    expect(custom(blocksOf(view).sizer, '--_count')).toBe('2');
    view.rerender(ui(true));
    frame(2);
    expect(list.hasAttribute('data-ov-wrap')).toBe(true);
    expect(rowsOf(view).map((candidate) => custom(candidate, '--_h'))).toEqual(['78', '24']);
  });
});

describe('a line of more than 50 rows', () => {
  const long = 'k'.repeat(8000);

  it('draws 50 rows of its text, and nothing more of it, and a control after them', () => {
    const { view, scroll } = mount({ texts: ['before', long, 'after'], wrap: true });
    // The line before the long one is mounted when the view is at the top of the log: at the end it is more than the overscan above the view.
    scroll.setContent(24 + 924 + 24);
    scroll.scrollTo(0);
    const cut = row(view, 2);
    expect(custom(cut, '--_h')).toBe('924');
    expect(custom(cut, '--_rows')).toBe('50');
    expect(cut.querySelector('[data-ov-body]')?.textContent).toBe('k'.repeat(4000));
    const control = within(cut).getByRole('button', { name: 'Show more' });
    expect(control.getAttribute('aria-expanded')).toBe('false');
    expect(row(view, 1).querySelector('button')).toBeNull();
  });

  it('is not a Tab stop: the list is the one stop of the grid, and the control is reached through it, by Enter on the active line or by the pointer', () => {
    const { view } = mount({ texts: [long], wrap: true });
    const control = view.getByRole('button', { name: 'Show more' }) as HTMLButtonElement;
    expect(control.tagName).toBe('BUTTON');
    expect(control.type).toBe('button');
    expect(control.tabIndex).toBe(-1);
  });

  it('is expanded and cut again by Enter on the active line, which the list answers, and Enter on a line that is not cut is left alone', () => {
    const { view, list, scroll } = mount({ texts: ['before', long, 'after'], wrap: true });
    scroll.setContent(24 + 924 + 24);
    scroll.scrollTo(0);
    list.focus();
    fireEvent.click(row(view, 2).querySelector<HTMLElement>('[data-ov-body]')!);
    // The key is taken: it toggled the line.
    expect(fireEvent.keyDown(list, { key: 'Enter' })).toBe(false);
    expect(custom(row(view, 2), '--_rows')).toBe('100');
    expect(within(row(view, 2)).getByRole('button', { name: 'Show less' })).toBeTruthy();
    expect(fireEvent.keyDown(list, { key: 'Enter' })).toBe(false);
    expect(custom(row(view, 2), '--_h')).toBe('924');
    fireEvent.click(row(view, 1).querySelector<HTMLElement>('[data-ov-body]')!);
    expect(fireEvent.keyDown(list, { key: 'Enter' })).toBe(true);
    expect(custom(row(view, 1), '--_h')).toBe('24');
  });

  it('says on the active row that the line is cut and that Enter shows more, and when it is drawn whole that Enter shows less: the accessible description of the row', () => {
    const { view, list, scroll } = mount({ texts: ['before', long], wrap: true });
    // The line before the long one is mounted when the view is at the top of the log: at the end it is more than the overscan above the view.
    scroll.setContent(24 + 924);
    scroll.scrollTo(0);
    expect(row(view, 2).hasAttribute('aria-description')).toBe(false);
    fireEvent.click(row(view, 2).querySelector<HTMLElement>('[data-ov-body]')!);
    expect(row(view, 2).getAttribute('aria-description')).toBe(
      'This line is cut after 50 rows. Press Enter to show more.',
    );
    fireEvent.keyDown(list, { key: 'Enter' });
    expect(row(view, 2).getAttribute('aria-description')).toBe(
      'This line is shown whole. Press Enter to show less.',
    );
    // An active row with no control has no description, and a row with a control that is not active has none.
    fireEvent.click(row(view, 1).querySelector<HTMLElement>('[data-ov-body]')!);
    expect(row(view, 1).hasAttribute('aria-description')).toBe(false);
    expect(row(view, 2).hasAttribute('aria-description')).toBe(false);
  });

  it('puts the focus on the list when its control is pressed, and the list keeps it when the row leaves the window: the keys of the list go on working', () => {
    const { view, list, scroll } = mount({ texts: [long, ...varied(300)], wrap: true });
    scroll.setContent(100_000);
    scroll.scrollTo(0);
    const control = view.getByRole('button', { name: 'Show more' });
    // The press of a pointer focuses a button in most engines.
    control.focus();
    fireEvent.click(control);
    expect(document.activeElement).toBe(list);
    scroll.scrollTo(100_000);
    expect(rowsOf(view).some((candidate) => candidate.getAttribute('data-n') === '1')).toBe(false);
    expect(document.activeElement).toBe(list);
  });

  it('is expanded by its control: all of its text, 100 rows and a control that says "Show less", and cut again by it', () => {
    const { view } = mount({ texts: ['before', long, 'after'], wrap: true });
    fireEvent.click(view.getByRole('button', { name: 'Show more' }));
    const open = row(view, 2);
    expect(custom(open, '--_h')).toBe(String(24 + 99 * 18 + 18));
    expect(custom(open, '--_rows')).toBe('100');
    expect(open.querySelector('[data-ov-body]')?.textContent).toBe(long);
    const control = within(open).getByRole('button', { name: 'Show less' });
    expect(control.getAttribute('aria-expanded')).toBe('true');
    expect(custom(blocksOf(view).sizer, '--_total')).toBe(String(24 + 1824 + 24));
    // The same element, so the focus a reader had on it is still on it.
    fireEvent.click(control);
    expect(custom(row(view, 2), '--_h')).toBe('924');
    expect(row(view, 2).querySelector('[data-ov-body]')?.textContent).toBe('k'.repeat(4000));
    expect(within(row(view, 2)).getByRole('button', { name: 'Show more' })).toBe(control);
  });

  it('stops following when it is expanded at the end of the log, and puts the list where the reader was in it: the rows the expansion adds are below, and the strip offers the way back', () => {
    const texts = [...varied(30), long];
    const { view, scroll } = mount({ texts, wrap: true });
    const before = placed(texts.slice(0, 30), 80).total;
    scroll.setContent(before + 924);
    expect(view.queryByRole('button', { name: 'Jump to latest' })).toBeNull();
    fireEvent.click(view.getByRole('button', { name: 'Show more' }));
    // The view was the last 600 px of the line of 924: 324 px into it, and it is there still.
    expect(scroll.top()).toBe(before + 324);
    expect(view.getByRole('button', { name: 'Jump to latest' })).toBeTruthy();
  });

  it('does not select the row it is in: the control is its own', () => {
    const { view } = mount({ texts: [long], wrap: true });
    fireEvent.click(view.getByRole('button', { name: 'Show more' }));
    expect(
      rowsOf(view).some((candidate) => candidate.getAttribute('aria-selected') === 'true'),
    ).toBe(false);
    // A click on the text still selects the line.
    fireEvent.click(row(view, 1).querySelector<HTMLElement>('[data-ov-body]')!);
    expect(row(view, 1).getAttribute('aria-selected')).toBe('true');
  });

  it('keeps the control with the line when the head goes, and draws no control for a line that fits', () => {
    const feed = new SyntheticFeed({ rate: 0, clock: CLOCK });
    feed.push([feed.line('a', 'info'), feed.line(long, 'info'), feed.line('b', 'info')]);
    const { view, scroll } = mount({ feed, wrap: true });
    expect(view.getAllByRole('button', { name: 'Show more' }).length).toBe(1);
    // At the end of the log the view holds the last 600 px of the line of 924 px and the line after it; the line before it is more than the overscan above the view.
    expect(row(view, 3).querySelector('button')).toBeNull();
    scroll.setContent(24 + 924 + 24);
    scroll.scrollTo(0);
    expect(row(view, 1).querySelector('button')).toBeNull();
  });

  it('draws the colours of a line that is cut up to the cut, and marks the match in what is drawn', () => {
    const feed = new SyntheticFeed({ rate: 0, clock: CLOCK });
    feed.push([
      feed.line(`\u001b[31m${'r'.repeat(3000)}\u001b[0m${'g'.repeat(5000)} needle`, 'info'),
    ]);
    const { view } = mount({ feed, wrap: true, defaultQuery: 'rrr' });
    frame(4);
    const body = row(view, 1).querySelector<HTMLElement>('[data-ov-body]')!;
    expect(body.textContent?.length).toBe(4000);
    expect(body.querySelector('[data-ov-hue="red"]')?.textContent?.length).toBeLessThanOrEqual(
      3000,
    );
    expect(body.querySelector('[data-ov-mark]')).not.toBeNull();
  });
});

describe('a line the DOM is asked to measure', () => {
  const tabbed = `a\tb ${'x'.repeat(100)}`;

  it('is measured once, when its row mounts: the row is as high as the DOM says, and no read is made again however the row is drawn or mounted', () => {
    bodies.set(2, 72);
    const texts = ['plain', tabbed, ...varied(120)];
    const { view, feed, scroll } = mount({ texts, wrap: true });
    scroll.setContent(100_000);
    // The reader goes to the top of the log, where the line is: its row mounts, and the DOM is asked.
    scroll.scrollTo(0);
    expect(custom(row(view, 2), '--_h')).toBe('78');
    expect(bodyReads.filter((n) => n === 2)).toEqual([2]);
    // Drawn again, for a search, a selection and lines that arrive.
    fireEvent.click(row(view, 2));
    run(() => {
      feed.push([feed.line('more', 'info')]);
    });
    expect(bodyReads.filter((n) => n === 2)).toEqual([2]);
    // Scrolled out of the window and back into it: the row is mounted again, and the DOM is not asked.
    scroll.scrollTo(100_000);
    expect(rowsOf(view).some((candidate) => candidate.getAttribute('data-n') === '2')).toBe(false);
    scroll.scrollTo(0);
    expect(custom(row(view, 2), '--_h')).toBe('78');
    expect(bodyReads.filter((n) => n === 2)).toEqual([2]);
  });

  it('asks nothing of a line of one-cell characters', () => {
    const { view } = mount({ texts: ['plain', 'x'.repeat(200)], wrap: true });
    expect(bodyReads).toEqual([]);
    expect(rowsOf(view).map((candidate) => custom(candidate, '--_h'))).toEqual(['24', '60']);
  });

  it('is asked again when the columns change: its rows were for another width', () => {
    bodies.set(1, 72);
    const { view } = mount({ texts: [tabbed], wrap: true });
    expect(custom(row(view, 1), '--_h')).toBe('78');
    bodies.set(1, 54);
    CELL.width = 400;
    resized();
    expect(bodyReads.filter((n) => n === 1)).toEqual([1, 1]);
    expect(custom(row(view, 1), '--_h')).toBe('60');
  });
});

describe('a wide line that is drawn in more rows than its characters make', () => {
  // Every character of these is two cells: 3,000 of them are 75 rows at 80 columns as drawn, and 38 by their count.
  const wide = '日'.repeat(3000);

  it('is as tall as it is drawn, not as the rows that were estimated for it: a box with a max-height says no more than its estimate, the scroll height of its text says how tall the text is', () => {
    bodies.set(1, 4 * 18);
    const { view } = mount({ texts: ['日'.repeat(160)], wrap: true });
    // 160 units are 2 rows by count, and the browser draws them in 4 (320 cells at 80 columns): the third and the fourth are not clipped.
    expect(custom(row(view, 1), '--_rows')).toBe('4');
    expect(custom(row(view, 1), '--_h')).toBe(String(24 + 3 * 18));
  });

  it('keeps its control when it measures taller than 50 rows: an estimate of 38 rows is not a line that fits', () => {
    bodies.set(1, 75 * 18);
    const { view } = mount({ texts: [wide], wrap: true });
    const cut = row(view, 1);
    expect(custom(cut, '--_rows')).toBe('50');
    expect(custom(cut, '--_h')).toBe('924');
    expect(within(cut).getByRole('button', { name: 'Show more' })).toBeTruthy();
  });

  it('is not clipped once it is expanded and measured again: the block of its text is as tall as the rows it draws, and the row says "Show less"', () => {
    const long = '日'.repeat(6000);
    // Cut, it draws a hundred rows of it and shows 50; drawn whole it is 150 rows at 80 columns, where its count says 75.
    bodies.set(1, 100 * 18);
    const { view } = mount({ texts: [long], wrap: true });
    expect(custom(row(view, 1), '--_h')).toBe('924');
    bodies.set(1, 150 * 18);
    fireEvent.click(view.getByRole('button', { name: 'Show more' }));
    const open = row(view, 1);
    expect(custom(open, '--_rows')).toBe('150');
    expect(custom(open, '--_h')).toBe(String(24 + 149 * 18 + 18));
    expect(open.querySelector('[data-ov-body]')?.textContent).toBe(long);
    expect(within(open).getByRole('button', { name: 'Show less' })).toBeTruthy();
  });
});

describe('a view with wrap that is resized', () => {
  it('is laid out again for the columns the message cell has now: a row is as high as its text makes at 50 columns', () => {
    const { view } = mount({ texts: ['short', 'x'.repeat(200)], wrap: true });
    expect(rowsOf(view).map((candidate) => custom(candidate, '--_h'))).toEqual(['24', '60']);
    CELL.width = 400;
    resized();
    expect(rowsOf(view).map((candidate) => custom(candidate, '--_h'))).toEqual(['24', '78']);
    expect(custom(blocksOf(view).window, '--_cols')).toBe('50');
    expect(custom(blocksOf(view).sizer, '--_total')).toBe('102');
  });

  it('is laid out once for a change the observers tell of more than once, and not for a width that is not a column more', () => {
    const commits = vi.fn();
    const { view } = mount({ texts: ['x'.repeat(200)], wrap: true, onCommit: commits });
    commits.mockClear();
    CELL.width = 645;
    resized();
    expect(commits).not.toHaveBeenCalled();
    expect(custom(blocksOf(view).window, '--_cols')).toBe('80');
    CELL.width = 480;
    resized();
    expect(commits).toHaveBeenCalledTimes(1);
    expect(custom(blocksOf(view).window, '--_cols')).toBe('60');
  });

  it('keeps a reader at the end at the end: the list is asked for it again when the content is another height', () => {
    const texts = varied(200);
    const { scroll } = mount({ texts, wrap: true });
    scroll.setContent(5000);
    CELL.width = 400;
    resized();
    expect(scroll.top()).toBe(5000);
    scroll.setContent(7000);
    CELL.width = 960;
    resized();
    expect(scroll.top()).toBe(7000);
  });

  it('keeps a reader who scrolled back on the line they were looking at, how far into it they were, when the width changes', () => {
    const texts = varied(400);
    const { scroll } = mount({ texts, wrap: true });
    scroll.setContent(100_000);
    const at = texts.findIndex((text, index) => index >= 200 && Math.ceil(text.length / 80) >= 4);
    const before = placed(texts, 80);
    scroll.scrollTo((before.tops[at] ?? 0) + 25);
    CELL.width = 320;
    resized();
    const after = placed(texts, 40);
    expect(scroll.top()).toBe(
      (after.tops[at] ?? 0) + Math.min(25, heightAt(texts[at] ?? '', 40) - 1),
    );
  });
});

describe('a view with wrap that has no width', () => {
  /** What the list measures while it is hidden (`display: none`) or before it has been laid out: nothing has a size. */
  const hide = () => {
    CELL.width = 0;
    CELL.char = 0;
    CELL.line = 0;
  };

  const show = () => {
    CELL.width = 640;
    CELL.char = 8;
    CELL.line = 18;
  };

  it('keeps its rows when it is hidden and shown again: a hidden list measures no width, and nothing is laid out again or drawn again', () => {
    const commits = vi.fn();
    const { view } = mount({
      texts: ['short', 'x'.repeat(200), 'y'.repeat(500)],
      wrap: true,
      onCommit: commits,
    });
    const heights = () => rowsOf(view).map((candidate) => custom(candidate, '--_h'));
    expect(heights()).toEqual(['24', '60', '132']);
    commits.mockClear();
    hide();
    resized();
    expect(commits).not.toHaveBeenCalled();
    expect(heights()).toEqual(['24', '60', '132']);
    expect(custom(blocksOf(view).window, '--_cols')).toBe('80');
    show();
    resized();
    expect(commits).not.toHaveBeenCalled();
    expect(heights()).toEqual(['24', '60', '132']);
  });

  it('draws no row until the list has a width, and draws it cut when it has one: a list that has no width has no columns to break a line at', () => {
    hide();
    const { view } = mount({ texts: ['k'.repeat(8000)], wrap: true });
    expect(rowsOf(view)).toHaveLength(0);
    expect(view.container.querySelector('[data-ov-columns]')).toBeNull();
    show();
    resized();
    expect(rowsOf(view).map((candidate) => custom(candidate, '--_h'))).toEqual(['924']);
    expect(row(view, 1).querySelector('[data-ov-body]')?.textContent).toHaveLength(4000);
  });

  it('draws a line cut in every commit when wrap is turned on over the lines the view holds: the commit that turns it on has no rows, and the one that measures the list has them', () => {
    const widest: number[] = [];
    const onCommit = () => {
      widest.push(
        Math.max(
          0,
          ...[...document.querySelectorAll('[data-ov-body]')].map(
            (body) => body.textContent?.length ?? 0,
          ),
        ),
      );
    };

    const { view, ui } = mount({ texts: ['short', 'k'.repeat(8000)], wrap: false, onCommit });
    widest.length = 0;
    view.rerender(ui(true));
    frame(2);
    expect(widest.length).toBeGreaterThan(0);
    expect(Math.max(...widest)).toBeLessThanOrEqual(4000);
    expect(row(view, 2).querySelector('[data-ov-body]')?.textContent).toHaveLength(4000);
  });
});

describe('a view with wrap whose log is too tall for its long lines to show 50 rows', () => {
  /**
   * 20,000 lines of 60 characters in a message cell of one column: each is 60 rows, so it is cut at the cap and is 24 + 18 x cap px, and the rows together pass the 16,000,000 px an engine scrolls above a cap of 43 (20,000 x 798 px is 15,960,000, and 20,000 x 816 is
   * 16,320,000).
   */
  const tall = Array.from({ length: 20_000 }, () => 'k'.repeat(60));
  const WORDS = 'Long lines show 43 rows: the log is too tall for more';
  const note = (view: RenderResult) =>
    within(within(view.container).getByRole('group', { name: 'Session status' })).getByRole(
      'status',
    );

  beforeEach(() => {
    CELL.width = 8;
  });

  it('says so in the note of the strip, with how many rows a long line shows: the words are in the region the strip already has, and stay the same for as long as the cap is', () => {
    const { view } = mount({ texts: tall, wrap: true });
    const region = note(view);
    expect(region.textContent).toBe(WORDS);
    frame(4);
    expect(note(view)).toBe(region);
    expect(region.textContent).toBe(WORDS);
  });

  it('says it when the lines are too tall and no more when they are not: a wider list shows 50 rows of a long line again, and the note is gone', () => {
    const { view } = mount({ texts: tall, wrap: true });
    expect(note(view).textContent).toBe(WORDS);
    CELL.width = 640;
    resized();
    expect(note(view).textContent).toBe('');
  });

  it('changes the number at most once a second, and says the last one: a log that grows while it is too tall lowers the cap a row at a time, and a screen reader says every change of the words of a polite status', () => {
    const { view, feed } = mount({ texts: tall, wrap: true });
    expect(note(view).textContent).toBe(WORDS);
    // 100 more lines of the same kind: 20,100 lines of 24 + 18 x 43 px are over the bound, and the cap is 42.
    run(() => {
      feed.push(Array.from({ length: 100 }, () => feed.line('k'.repeat(60), 'info')));
    });
    expect(note(view).textContent).toBe(WORDS);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(note(view).textContent).toBe('Long lines show 42 rows: the log is too tall for more');
  });

  it('leaves the note to the host when it has one, and says it when the host has none again', () => {
    const { view, ui } = mount({
      texts: tall,
      wrap: true,
      statusNote: 'The read ended: 3 sources were not read.',
    });
    expect(note(view).textContent).toBe('The read ended: 3 sources were not read.');
    view.rerender(ui(true, ''));
    expect(note(view).textContent).toBe(WORDS);
  });

  it("gives way to why the log is still when no source is read, keeps to the host's note where there is one, and is back with a source", () => {
    const feed = new SyntheticFeed({
      rate: 0,
      clock: CLOCK,
      sources: [{ id: 'a', state: 'streaming' }],
    });
    const { view, ui } = mount({ texts: tall, wrap: true, feed });
    const strip = () => within(view.container).getByRole('group', { name: 'Session status' });
    const why = () => strip().querySelector('[data-ov-part="log-unread"]')?.textContent ?? '';
    expect(note(view).textContent).toBe(WORDS);
    run(() => {
      feed.setSources([{ id: 'a', label: 'a', state: 'removed' }]);
    });
    expect(why()).toBe('No source is left');
    expect(note(view).textContent).toBe('');
    view.rerender(ui(true, 'The sources were not changed.'));
    expect(note(view).textContent).toBe('The sources were not changed.');
    expect(why()).toBe('');
    view.rerender(ui(true, ''));
    run(() => {
      feed.setSources([{ id: 'a', label: 'a', state: 'streaming' }]);
    });
    expect(note(view).textContent).toBe(WORDS);
  });

  it('says nothing of a list that does not wrap, which has no rows to cut', () => {
    const { view } = mount({ texts: tall, wrap: false });
    expect(note(view).textContent).toBe('');
  });
});

describe('a view with wrap that is found in, followed and copied from', () => {
  it('shows the line of the next match: the list scrolls to put it in the middle of the view', () => {
    const texts = varied(400);
    texts[250] = `${texts[250] ?? ''} needle`;
    const { view, scroll } = mount({ texts, wrap: true, defaultQuery: 'needle' });
    scroll.setContent(100_000);
    frame(6);
    fireEvent.click(view.getByRole('button', { name: 'Next match' }));
    const all = placed(texts, 80);
    const top = all.tops[250] ?? 0;
    const height = heightAt(texts[250] ?? '', 80);
    expect(scroll.top()).toBe(top + height / 2 - 600 / 2);
  });

  it('expands the line of a match that is past what is drawn of it, and puts the row that holds the match in the middle of the view', () => {
    const texts = [...varied(30), `${'k'.repeat(8000)} needle`, ...varied(30, 30)];
    const { view, scroll } = mount({ texts, wrap: true, defaultQuery: 'needle' });
    scroll.setContent(100_000);
    frame(6);
    fireEvent.click(view.getByRole('button', { name: 'Next match' }));
    const top = placed(texts.slice(0, 30), 80).total;
    // 8,007 characters are 101 rows at 80 columns and the match is the 101st; the line is drawn whole, under "Show less".
    const open = row(view, 31);
    expect(custom(open, '--_rows')).toBe('101');
    expect(within(open).getByRole('button', { name: 'Show less' })).toBeTruthy();
    expect(open.querySelector('[data-ov-mark]')).not.toBeNull();
    expect(scroll.top()).toBe(top + 3 + 100 * 18 + 18 / 2 - 600 / 2);
  });

  it('is copied as a view without wrap is: the lines the reader selected, whatever rows they are drawn in', () => {
    const texts = varied(30);
    const wrapped = mount({ texts, wrap: true });
    const plain = mount({ texts, wrap: false });
    const copied: string[] = [];
    for (const { view, list, scroll } of [wrapped, plain]) {
      scroll.setContent(100_000);
      scroll.scrollTo(0);
      fireEvent.click(row(view, 3));
      fireEvent.click(row(view, 6), { shiftKey: true });
      const setData = vi.fn();
      fireEvent.copy(list, { clipboardData: { setData } });
      copied.push(String(setData.mock.calls[0]?.[1]));
    }

    expect(copied[0]).toBe(copied[1]);
    expect(copied[0]?.split('\n').length).toBe(4);
  });
});

describe('a view with wrap renders as a view without it does (HLT-2, MNR-L2, MNR-L3)', () => {
  /** The `data-n` of every row a mutation touched: the rows that were drawn again, added or removed. */
  function rowsTouched(view: RenderResult, work: () => void): Set<string> {
    const changed = new Set<string>();
    const note = (element: Element | null) => {
      const n = element?.closest('[data-n]')?.getAttribute('data-n');
      if (n != null) {
        changed.add(n);
      }
    };

    const record = (records: readonly MutationRecord[]) => {
      for (const entry of records) {
        note(entry.target instanceof Element ? entry.target : entry.target.parentElement);
        for (const node of [...entry.addedNodes, ...entry.removedNodes]) {
          if (node instanceof Element) {
            note(node);
            node.querySelectorAll('[data-n]').forEach(note);
          }
        }
      }
    };

    const observer = new MutationObserver(record);
    observer.observe(view.container, {
      subtree: true,
      childList: true,
      attributes: true,
      characterData: true,
    });
    work();
    record(observer.takeRecords());
    observer.disconnect();
    return changed;
  }

  it('draws only the new rows for lines that are appended: the rows that were there are not touched', () => {
    const texts = varied(8);
    const { view, feed } = mount({ texts, wrap: true });
    const touched = rowsTouched(view, () => {
      run(() => {
        feed.push([feed.line('new one', 'info'), feed.line('x'.repeat(250), 'info')]);
      });
    });
    expect([...touched].sort()).toEqual(['10', '9']);
  });

  it('commits once for a frame however many batches arrive in it', () => {
    const commits = vi.fn();
    const { feed } = mount({ texts: varied(20), wrap: true, onCommit: commits });
    commits.mockClear();
    run(() => {
      for (let batch = 0; batch < 20; batch += 1) {
        feed.push(varied(50, 100 + batch * 50).map((text) => feed.line(text, 'info')));
      }
    });
    expect(commits).toHaveBeenCalledTimes(1);
  });

  it('commits twice for a frame that mounts wide lines, however many, and takes the rows that come into the window after their measure into the frames after it: never a third commit in a frame (the exception to one commit a frame)', () => {
    const commits = vi.fn();
    const { view, feed } = mount({ texts: [], wrap: true, onCommit: commits });
    // The DOM draws each of these in one row where the count says three: the list is shorter once they are measured, and more rows come into the window.
    for (let n = 1; n <= 60; n += 1) {
      bodies.set(n, 18);
    }

    commits.mockClear();
    run(() => {
      feed.push(
        Array.from({ length: 60 }, (_, index) =>
          feed.line(`${String(index)}\t${'x'.repeat(200)}`, 'info'),
        ),
      );
    });
    // The commit of the frame, and the one more that the measure of its rows takes.
    expect(commits).toHaveBeenCalledTimes(2);
    for (let next = 0; next < 6; next += 1) {
      commits.mockClear();
      frame();
      expect(commits.mock.calls.length).toBeLessThanOrEqual(2);
    }

    expect(rowsOf(view).length).toBeGreaterThan(20);
    expect(view.container.querySelectorAll('[data-ov-measure]')).toHaveLength(0);
  });

  it('mounts the rows in view and a few more, whatever the log holds, at 100,000 lines', () => {
    const feed = new SyntheticFeed({ rate: 0, clock: CLOCK });
    feed.emit(100_000);
    const { view } = mount({ feed, wrap: true });
    // 600 px of rows that are one or two lines (a line of the synthetic feed is a few dozen characters, a few hundred a few times in a thousand), and the overscan of 10 at each side, in steps of four.
    expect(rowsOf(view).length).toBeLessThanOrEqual(26 + 2 * 10 + 2 * 3);
    expect(rowsOf(view).length).toBeGreaterThan(20);
  });

  it('mounts the rows that hold the overscan when every line is 924 px: three rows, and not twenty-eight bodies of 4,000 characters', () => {
    const texts = Array.from({ length: 300 }, () => 'k'.repeat(5000));
    const { view, scroll } = mount({ texts, wrap: true });
    scroll.setContent(300 * 924);
    scroll.scrollTo(150 * 924 + 100);
    // The view is 600 px, and the overscan is 240 px at each side (ten rows of 24 px), rounded out to steps of 96 px: the first of the three lines holds the top of that, and the last holds the bottom.
    expect(rowsOf(view).map((candidate) => candidate.getAttribute('data-n'))).toEqual([
      '150',
      '151',
      '152',
    ]);
  });
});

describe('the rules of a view with wrap', () => {
  const css = readFile(path.join(import.meta.dirname, 'LogView.module.css'), 'utf8');
  const rule = async (selector: string) => declarationsOf(await css, selector);
  /** A rule of the list that wraps: every one is under its own attribute, so a list that does not wrap is the list it was. */
  const wrapped = async (selector = '') => rule(`.list[data-ov-wrap='true']${selector}`);

  it('breaks a line anywhere, so that it takes the rows the arithmetic says: at the character, spaces kept, and no rule of punctuation in the way', async () => {
    const text = await wrapped(' .text');
    expect(text['white-space']).toBe('break-spaces');
    expect(text['word-break']).toBe('break-all');
    expect(text['line-break']).toBe('anywhere');
    expect(text.flex).toBe('1 1 0');
    expect(text['padding-block']).toBe('calc((var(--_row) - var(--ov-lh-18)) / 2)');
  });

  it('draws the text in a block that is exactly the columns wide once they are known, so that the browser breaks where the model counted, and no more rows than it was given', async () => {
    const body = await wrapped(' .body');
    expect(body['max-height']).toBe('calc(var(--_rows, 1) * var(--ov-lh-18))');
    expect(body.overflow).toBe('hidden');
    // Half a px more than the cells: a width that the layout rounds up by a 64th at the last column still has them.
    expect((await wrapped(' .window[data-ov-columns] .body')).width).toBe(
      'calc(var(--_cols, 1) * 1ch + 0.5px)',
    );
  });

  it('has the height of each row from the model, and the height of the content and the place of the window', async () => {
    expect((await wrapped(' .row')).height).toBe('calc(var(--_h, 24) * 1px)');
    expect((await wrapped(' .sizer')).height).toBe('calc(var(--_total, 0) * 1px)');
    expect((await wrapped(' .window'))['inset-block-start']).toBe('calc(var(--_top, 0) * 1px)');
  });

  it('does not scroll sideways, and keeps the room of the scrollbar so that its coming does not change the columns', async () => {
    const list = await wrapped();
    expect(list['overflow-x']).toBe('hidden');
    expect(list['scrollbar-gutter']).toBe('stable');
    expect((await wrapped(' .canvas')).width).toBe('100%');
  });

  it("draws the control as a link in the interface's own type, one line high, with the focus ring of every control", async () => {
    const more = await rule('.more');
    expect(more.color).toBe('var(--ov-link)');
    expect(more.height).toBe('var(--ov-lh-18)');
    expect(more['font-family']).toBe('var(--ov-font-ui)');
    expect((await rule('.more:focus-visible')).outline).toBe('2px solid var(--ov-focus-ring)');
  });

  it('measures a character cell as 100 of its own width in the font of the message, and a line of text as the line height of it, in a row that takes no room', async () => {
    expect((await rule('.charProbe')).width).toBe('100ch');
    expect((await rule('.lineProbe')).height).toBe('var(--ov-lh-18)');
    const probe = await rule('.wrapProbe');
    expect(probe.visibility).toBe('hidden');
    expect(probe.height).toBe('0');
  });
});

describe('the row of a line that is cut', () => {
  const entry = {
    kind: 'line',
    n: 1,
    seq: 1,
    source: '',
    timestamp: '',
    text: 'k'.repeat(8000),
    level: undefined,
    runs: undefined,
  } as const;
  const props: LogWrappedRowProps = {
    entry,
    id: 'row-1',
    position: 2,
    selected: false,
    current: false,
    active: false,
    pattern: undefined,
    sourceColumn: false,
    timeColumn: true,
    levelColumn: true,
    source: undefined,
    timestamps: 'local',
    height: 924,
    rows: 50,
    control: 'more',
    refused: false,
    cut: 4000,
    measure: false,
  };

  it('says why the line cannot be expanded beside its control, in a status the row already has when there is nothing to say: a live region that appears together with its words is not announced', () => {
    const view = render(<LogWrappedRow {...props} />);
    const status = within(view.container).getByRole('status');
    expect(status.textContent).toBe('');
    view.rerender(<LogWrappedRow {...props} refused />);
    expect(within(view.container).getByRole('status')).toBe(status);
    expect(status.textContent).toBe('The log is too tall to expand this line.');
    expect(status.previousElementSibling?.matches('button')).toBe(true);
    view.rerender(<LogWrappedRow {...props} />);
    expect(status.textContent).toBe('');
  });

  it('has no status in a row that has no control', () => {
    const view = render(
      <LogWrappedRow {...props} control={undefined} height={24} rows={1} cut={0} />,
    );
    expect(within(view.container).queryByRole('status')).toBeNull();
    expect(view.container.querySelector('button')).toBeNull();
  });
});
