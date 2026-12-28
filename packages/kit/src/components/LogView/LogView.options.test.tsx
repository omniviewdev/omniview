// The `readOptions` slot of the log view's filter row (the host's Since and Previous, LOGS-MS 4.5), and what a view carries over when its feed is another one (the host reads the log again with other options, LOGS-MS 3.3): the
// level the reader chose and the search the reader typed. jsdom has no layout: the geometry the list reads is stubbed, and time is the test's.
import { act, fireEvent, render, within, type RenderResult } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LogFeedDimension, LogFeedSource } from '../../log/types';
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

const DIMENSIONS: readonly LogFeedDimension[] = [{ key: 'part', label: 'Part' }];
const source = (part: string): LogFeedSource => ({
  id: `worker/${part}`,
  label: `worker/${part}`,
  state: 'streaming',
  labels: { part },
});
const SOURCES: readonly LogFeedSource[] = [source('app'), source('proxy')];

const strip = () => (
  <SourceChips
    label="Sources"
    sources={SOURCES}
    dimensions={DIMENSIONS}
    shown={new Set(SOURCES.map((entry) => entry.id))}
    onShownChange={() => undefined}
    picker={
      <PagedPicker
        label="Sources"
        trigger="2 of 2 sources"
        selection={{ rules: [], include: [], exclude: [] }}
        onApply={() => undefined}
        loadPage={async () => ({ rows: [] })}
      />
    }
  />
);

const filters = (view: RenderResult) => view.getByRole('group', { name: 'Log filters' });
const texts = (view: RenderResult) =>
  [...view.container.querySelectorAll('[role="row"][data-n] [role="gridcell"]:last-child')].map(
    (cell) => cell.textContent,
  );

describe('LogView: the readOptions slot', () => {
  it('puts the controls of what the feed is read with in the filter row, in one group after the level filter and before the strip of sources', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: SOURCES, dimensions: DIMENSIONS });
    const view = render(
      <LogView
        label="worker"
        feed={feed}
        sources={strip()}
        readOptions={
          <>
            <button type="button">Since</button>
            <button type="button">Previous</button>
          </>
        }
      />,
    );
    const [find, level, options, chips, ...more] = [...filters(view).children];
    expect(more).toHaveLength(0);
    expect(level?.getAttribute('aria-label')).toBe('Minimum level');
    expect(find).not.toBe(level);
    expect(options?.getAttribute('data-ov-part')).toBe('read-options');
    expect(
      within(options as HTMLElement)
        .getAllByRole('button')
        .map((button) => button.textContent),
    ).toEqual(['Since', 'Previous']);
    expect(chips?.getAttribute('data-ov-part')).toBe('source-chips');
  });

  it('draws the row as it did when the slot is left out: no group, nothing in its place', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: SOURCES, dimensions: DIMENSIONS });
    const without = render(<LogView label="worker" feed={feed} />);
    const plain = [...filters(without).children].map(
      (child) =>
        child.getAttribute('data-ov-part') ?? child.getAttribute('aria-label') ?? child.className,
    );
    without.unmount();

    const view = render(
      <LogView
        label="worker"
        feed={new SyntheticFeed({ rate: 0, sources: SOURCES, dimensions: DIMENSIONS })}
        readOptions={undefined}
      />,
    );
    expect(
      [...filters(view).children].map(
        (child) =>
          child.getAttribute('data-ov-part') ?? child.getAttribute('aria-label') ?? child.className,
      ),
    ).toEqual(plain);
    expect(view.container.querySelector('[data-ov-part="read-options"]')).toBeNull();
  });
});

describe('LogView: another feed (the host read the log again)', () => {
  const ui = (feed: SyntheticFeed) => <LogView label="worker" feed={feed} />;
  const lineOf = (feed: SyntheticFeed, text: string, level: 'info' | 'error') =>
    feed.line(text, level, 'worker/app');

  it('starts with the level the reader chose: the level filter reads as it did and the lines of the new feed are filtered by it', () => {
    const first = new SyntheticFeed({ rate: 0 });
    const view = render(ui(first));
    fireEvent.click(view.getByRole('radio', { name: 'Error+' }));
    expect(view.getByRole('radio', { name: 'Error+' }).getAttribute('aria-checked')).toBe('true');

    const second = new SyntheticFeed({ rate: 0 });
    second.push([lineOf(second, 'a fine line', 'info'), lineOf(second, 'a bad line', 'error')]);
    view.rerender(ui(second));
    frame();
    expect(view.getByRole('radio', { name: 'Error+' }).getAttribute('aria-checked')).toBe('true');
    expect(view.getByRole('radio', { name: 'All' }).getAttribute('aria-checked')).toBe('false');
    expect(texts(view)).toEqual(['a bad line']);
  });

  it('lets the reader change the level of the new feed, and starts the next feed from that', () => {
    const first = new SyntheticFeed({ rate: 0 });
    const view = render(ui(first));
    fireEvent.click(view.getByRole('radio', { name: 'Error+' }));
    const second = new SyntheticFeed({ rate: 0 });
    view.rerender(ui(second));
    fireEvent.click(view.getByRole('radio', { name: 'Warn+' }));
    const third = new SyntheticFeed({ rate: 0 });
    view.rerender(ui(third));
    expect(view.getByRole('radio', { name: 'Warn+' }).getAttribute('aria-checked')).toBe('true');
  });

  it('starts with the level All, as a view does, when the reader never chose one or took the filter off with the button of the empty list', () => {
    const first = new SyntheticFeed({ rate: 0 });
    first.push([lineOf(first, 'a fine line', 'info')]);
    const view = render(ui(first));
    frame();
    fireEvent.click(view.getByRole('radio', { name: 'Error+' }));
    frame();
    fireEvent.click(view.getByRole('button', { name: 'Clear filters' }));
    const second = new SyntheticFeed({ rate: 0 });
    view.rerender(ui(second));
    expect(view.getByRole('radio', { name: 'All' }).getAttribute('aria-checked')).toBe('true');
  });

  it('starts with the search the reader typed (the view kept it as it kept it for the first feed)', () => {
    const first = new SyntheticFeed({ rate: 0 });
    const view = render(ui(first));
    fireEvent.change(view.getByRole('searchbox'), { target: { value: 'bad' } });
    const second = new SyntheticFeed({ rate: 0 });
    second.push([lineOf(second, 'a fine line', 'info'), lineOf(second, 'a bad line', 'error')]);
    view.rerender(ui(second));
    frame();
    frame();
    expect((view.getByRole('searchbox') as HTMLInputElement).value).toBe('bad');
    // The new feed's lines are searched for it: its one line that says it is the one match.
    expect(within(filters(view)).getByText('1 of 1')).toBeTruthy();
  });
});
