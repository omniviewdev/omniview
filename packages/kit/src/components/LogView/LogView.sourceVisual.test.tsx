// The visual of a source (`LogFeedSource.visual`) is drawn where a person chooses sources, in the strip of chips and in the picker, and never in the log: a line costs what it cost before a source had one, in markup and in what
// changes it. jsdom has no layout: the geometry the list reads is stubbed, time is the test's, and the strip's canvas is the one stand-in it needs.
import { act, render, within, type RenderResult } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LogFeedDimension, LogFeedSource } from '../../log/types';
import type { VisualRef } from '../../shared';
import { PagedPicker } from '../PagedPicker';
import { SourceChips } from '../SourceChips';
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

const bare = (instance: string, part: string): LogFeedSource => ({
  id: `${instance}/${part}`,
  label: `${instance}/${part}`,
  state: 'streaming',
  labels: { instance, part },
});
const FIRST = bare('worker-1', 'app');
const SECOND = bare('worker-1', 'proxy');
const THIRD = bare('worker-2', 'app');
const BARE: readonly LogFeedSource[] = [FIRST, SECOND, THIRD];
const withVisual = (visual: VisualRef | undefined): readonly LogFeedSource[] =>
  BARE.map((entry) => ({ ...entry, visual }));
const SERVER: VisualRef = {
  visual: 'res:["acme","north","items","item-1"]#container/app',
  type: 'type:acme/items',
  fallback: 'server',
};
/** The same instant for every line of every feed: a row's markup holds its time, and two feeds must not differ by the clock. */
const T0 = Date.UTC(2026, 0, 2, 3, 4, 5);

const strip = (sources: readonly LogFeedSource[]) => (
  <SourceChips
    label="Sources"
    sources={sources}
    dimensions={DIMENSIONS}
    shown={new Set(sources.map((entry) => entry.id))}
    onShownChange={() => undefined}
    picker={
      <PagedPicker
        label="Sources"
        trigger="3 of 3 sources"
        selection={{ rules: [], include: [], exclude: [] }}
        onApply={() => undefined}
        loadPage={async () => ({ rows: [] })}
      />
    }
  />
);

function mount(sources: readonly LogFeedSource[]) {
  const feed = new SyntheticFeed({ rate: 0, sources, dimensions: DIMENSIONS, clock: () => T0 });
  feed.push([
    feed.line('first line', 'info', 'worker-2/app'),
    feed.line('second line', 'warn', 'worker-1/app'),
    feed.line('third line', 'error', 'worker-1/proxy'),
  ]);
  const view = render(<LogView label="worker" feed={feed} sources={strip(sources)} />);
  frame();
  return { feed, view };
}

/** A row's markup without its id: React makes a new one for each mount, and nothing of a source is in it. */
const markupOf = (view: RenderResult) =>
  [...view.container.querySelectorAll('[role="row"][data-n]')].map((row) =>
    row.outerHTML.replace(/ id="[^"]*"/g, ''),
  );
const chipsOf = (view: RenderResult) =>
  within(view.getByRole('group', { name: 'Sources' })).getAllByRole('button');
const glyphsIn = (root: Element) =>
  [...root.querySelectorAll('[data-ov-glyph]')].map((glyph) => glyph.getAttribute('data-ov-glyph'));

describe('LogView: the visual of a source', () => {
  it('adds nothing to a line of the log: its rows are the same markup whether the sources have a visual or not', () => {
    const plain = mount(BARE);
    const expected = markupOf(plain.view);
    expect(expected).toHaveLength(3);
    plain.view.unmount();

    const drawn = mount(withVisual(SERVER));
    expect(markupOf(drawn.view)).toEqual(expected);
  });

  it("changes no row when only a source's visual changes: the strip draws it, the log is not touched", () => {
    const { view, feed } = mount(withVisual(SERVER));
    const grid = view.container.querySelector('[role="grid"]');
    if (grid === null) {
      throw new Error('the log drew no grid');
    }

    const watcher = new MutationObserver(() => undefined);
    watcher.observe(grid, {
      subtree: true,
      childList: true,
      attributes: true,
      characterData: true,
    });

    view.rerender(
      <LogView
        label="worker"
        feed={feed}
        sources={strip(withVisual({ ...SERVER, visual: 'res:another#container/app' }))}
      />,
    );
    frame();

    expect(watcher.takeRecords()).toEqual([]);
    watcher.disconnect();
  });

  it('draws it in each chip of a source that has one, before its words, and in no chip of a source that has none; a glyph the registry lacks is the generic one and never throws', () => {
    const sources: readonly LogFeedSource[] = [
      { ...FIRST, visual: SERVER },
      SECOND,
      { ...THIRD, visual: { visual: 'res:x', fallback: 'not-a-glyph' as VisualRef['fallback'] } },
    ];
    const { view } = mount(sources);
    expect(chipsOf(view).map(glyphsIn)).toEqual([['server'], [], ['box']]);
  });
});
