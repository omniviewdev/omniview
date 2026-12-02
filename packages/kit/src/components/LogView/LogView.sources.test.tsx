// The `sources` slot of the log view's filter row: where the strip of sources sits, and that a chip in it says what the row of the same source says, because it reads the view's own tags. jsdom has no layout:
// the geometry the list reads is stubbed, time is the test's, and the strip's canvas is the one stand-in it needs.
import { act, render, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LogFeedDimension, LogFeedSource } from '../../log/types';
import { PagedPicker } from '../PagedPicker';
import { SourceChips } from '../SourceChips';
import { LogView } from './LogView';
import { SyntheticFeed } from './syntheticFeed';

const LIST = { height: 625, header: 25, row: 24 };
const isList = (element: Element) => element.getAttribute('role') === 'grid';
const isProbe = (element: Element) => element.getAttribute('aria-hidden') === 'true' && element.parentElement !== null && isList(element.parentElement);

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
    return { x: 0, y: 0, top: 0, left: 0, right: 0, bottom: height, width: 0, height, toJSON: () => ({}) };
  };
});

afterAll(() => {
  Reflect.deleteProperty(HTMLElement.prototype, 'clientHeight');
  Reflect.deleteProperty(HTMLElement.prototype, 'offsetHeight');
});

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'requestAnimationFrame', 'cancelAnimationFrame', 'performance', 'Date'] });
  // jsdom has no canvas: the strip measures with an estimate, and the stand-in says so quietly.
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const frame = (count = 12) => {
  act(() => {
    vi.advanceTimersByTime(16 * count);
  });
};

const DIMENSIONS: readonly LogFeedDimension[] = [
  { key: 'instance', label: 'Instance' },
  { key: 'part', label: 'Part' },
];

const source = (instance: string, part: string): LogFeedSource => ({ id: `${instance}/${part}`, label: `${instance}/${part}`, state: 'streaming', labels: { instance, part } });
const SOURCES: readonly LogFeedSource[] = [source('worker-1', 'app'), source('worker-1', 'proxy'), source('worker-2', 'app')];

const strip = () => (
  <SourceChips
    label="Sources"
    sources={SOURCES}
    dimensions={DIMENSIONS}
    shown={new Set(SOURCES.map((entry) => entry.id))}
    onShownChange={() => undefined}
    picker={<PagedPicker label="Sources" trigger="3 of 3 sources" selection={{ rules: [], include: [], exclude: [] }} onApply={() => undefined} loadPage={async () => ({ rows: [] })} />}
  />
);

const filters = (view: ReturnType<typeof render>) => view.getByRole('group', { name: 'Log filters' });
const chips = (view: ReturnType<typeof render>) => within(view.getByRole('group', { name: 'Sources' })).getAllByRole('button');
const cells = (view: ReturnType<typeof render>) => [...view.container.querySelectorAll('[role="row"][data-n] [role="gridcell"]:nth-child(3)')];

describe('LogView: the sources slot', () => {
  it('puts the strip last in the filter row, after the find bar and the level filter, and changes nothing without it', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: SOURCES, dimensions: DIMENSIONS });
    const without = render(<LogView label="worker" feed={feed} />);
    const plain = [...filters(without).children].map((child) => child.className);
    expect(filters(without).querySelector('[data-ov-part="source-chips"]')).toBeNull();
    without.unmount();

    const other = new SyntheticFeed({ rate: 0, sources: SOURCES, dimensions: DIMENSIONS });
    const view = render(<LogView label="worker" feed={other} sources={strip()} />);
    const children = [...filters(view).children];
    expect(children.slice(0, -1).map((child) => child.className)).toEqual(plain);
    expect(children.at(-1)?.getAttribute('data-ov-part')).toBe('source-chips');
    expect(chips(view)).toHaveLength(3);
  });

  it('gives a chip the hue and the words its source has in the Source column of the log, in the order the view heard of the sources: the chips never disagree with the rows', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: SOURCES, dimensions: DIMENSIONS });
    // The second instance speaks first, so it has the first hue of the series in the log.
    feed.push([feed.line('first line', 'info', 'worker-2/app'), feed.line('second line', 'info', 'worker-1/app')]);
    const view = render(<LogView label="worker" feed={feed} sources={strip()} />);
    frame();
    // Rewritten for the first real run of LOGS-MS (evidence 24): the instances start `worker-`, which the column leaves out, in the rows and in the chips alike.
    expect(cells(view).map((cell) => [cell.textContent, cell.querySelector('[data-ov-hue]')?.getAttribute('data-ov-hue')])).toEqual([
      ['2 · app', 'blue'],
      ['1 · app', 'purple'],
    ]);
    // A source that has not spoken has no hue and no words but its name yet.
    expect(chips(view).map((chip) => [chip.textContent, chip.getAttribute('data-ov-hue')])).toEqual([
      ['1 · app', 'purple'],
      ['worker-1/proxy', null],
      ['2 · app', 'blue'],
    ]);
  });

  it('draws a chip again when its source speaks: the hue and the words it has in the log come to it', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: SOURCES, dimensions: DIMENSIONS });
    feed.push([feed.line('first line', 'info', 'worker-2/app')]);
    const view = render(<LogView label="worker" feed={feed} sources={strip()} />);
    frame();
    expect(chips(view)[1]?.textContent).toBe('worker-1/proxy');
    act(() => {
      feed.push([feed.line('proxy is here', 'info', 'worker-1/proxy')]);
    });
    frame();
    expect(chips(view)[1]?.textContent).toBe('1 · proxy');
    expect(chips(view)[1]?.getAttribute('data-ov-hue')).toBe('purple');
  });
});
