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

const DIMENSIONS: readonly LogFeedDimension[] = [
  { key: 'instance', label: 'Instance' },
  { key: 'part', label: 'Part' },
];

const source = (instance: string, part: string): LogFeedSource => ({
  id: `${instance}/${part}`,
  label: `${instance}/${part}`,
  state: 'streaming',
  labels: { instance, part },
});
const SOURCES: readonly LogFeedSource[] = [
  source('worker-1', 'app'),
  source('worker-1', 'proxy'),
  source('worker-2', 'app'),
];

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
        trigger="3 of 3 sources"
        selection={{ rules: [], include: [], exclude: [] }}
        onApply={() => undefined}
        loadPage={async () => ({ rows: [] })}
      />
    }
  />
);

const filters = (view: ReturnType<typeof render>) =>
  view.getByRole('group', { name: 'Log filters' });
const chips = (view: ReturnType<typeof render>) =>
  within(view.getByRole('group', { name: 'Sources' })).getAllByRole('button');
const cells = (view: ReturnType<typeof render>) => [
  ...view.container.querySelectorAll('[role="row"][data-n] [role="gridcell"]:nth-child(3)'),
];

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
    feed.push([
      feed.line('first line', 'info', 'worker-2/app'),
      feed.line('second line', 'info', 'worker-1/app'),
    ]);
    const view = render(<LogView label="worker" feed={feed} sources={strip()} />);
    frame();
    expect(
      cells(view).map((cell) => [
        cell.textContent,
        cell.querySelector('[data-ov-hue]')?.getAttribute('data-ov-hue'),
      ]),
    ).toEqual([
      ['worker-2 · app', 'blue'],
      ['worker-1 · app', 'purple'],
    ]);
    // A source that has not spoken has no hue and no words but its name yet.
    expect(chips(view).map((chip) => [chip.textContent, chip.getAttribute('data-ov-hue')])).toEqual(
      [
        ['worker-1 · app', 'purple'],
        ['worker-1/proxy', null],
        ['worker-2 · app', 'blue'],
      ],
    );
  });

  it('keeps the end of the first value whole when the words are cut, which alone tells two instances of one set apart', () => {
    const names = ['web-6bd746d7c9-5mkbx', 'web-6bd746d7c9-t77rj', 'web-876684b5f4-wkh8q'];
    const sources = names.map((name, index) => source(name, `node-${String(index)}`));
    const feed = new SyntheticFeed({ rate: 0, sources, dimensions: DIMENSIONS });
    feed.push(sources.map(({ id }) => feed.line('up', 'info', id)));
    const view = render(<LogView label="web" feed={feed} />);
    frame();
    expect(
      cells(view).map((cell) =>
        [...cell.querySelectorAll('[data-ov-text]')].map((half) =>
          half.getAttribute('data-ov-text'),
        ),
      ),
    ).toEqual([
      ['6bd746d7c9-', '5mkbx · node-0'],
      ['6bd746d7c9-', 't77rj · node-1'],
      ['876684b5f4-', 'wkh8q · node-2'],
    ]);
  });

  it('keeps the start of the first value where the second is long: a row says which of two instances wrote it', () => {
    const sources = ['primary-0', 'replica-0'].map((instance) =>
      source(instance, 'postgres-exporter'),
    );
    const others = [source('primary-0', 'app')];
    const feed = new SyntheticFeed({
      rate: 0,
      sources: [...sources, ...others],
      dimensions: DIMENSIONS,
    });
    feed.push([...sources, ...others].map(({ id }) => feed.line('up', 'info', id)));
    const view = render(<LogView label="database" feed={feed} />);
    frame();
    const heads = cells(view)
      .slice(0, 2)
      .map((cell) => cell.querySelector('[data-ov-text]')?.getAttribute('data-ov-text'));
    expect(heads).toEqual([
      expect.stringMatching(/^primary-0/),
      expect.stringMatching(/^replica-0/),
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
    expect(chips(view)[1]?.textContent).toBe('worker-1 · proxy');
    expect(chips(view)[1]?.getAttribute('data-ov-hue')).toBe('purple');
  });
});

describe('LogView: the words of a source across the feeds of one log', () => {
  // A log that is read again is the same log to the reader (D9, LOGS-MS 4.4): a source keeps its words while the set of values it is told apart by does not change, whether its sibling is on or off, and whether the new feed
  // has listed it yet. The instances of one set share a long start, so the column leaves it out of each of them while two are known, and says the whole name when one is.
  const MEMBER: readonly LogFeedDimension[] = [{ key: 'member', label: 'Member' }];
  const member = (name: string, state: LogFeedSource['state']): LogFeedSource => ({
    id: `${name}/app`,
    label: `${name}/app`,
    state,
    labels: { member: name },
  });
  const OFF = 'levels-58878c5d56-q28cq';
  const ON = 'levels-58878c5d56-t7v6w';
  const stripOf = (listing: readonly LogFeedSource[]) => (
    <SourceChips
      label="Sources"
      sources={listing}
      dimensions={MEMBER}
      shown={
        new Set(listing.filter((entry) => entry.state !== 'available').map((entry) => entry.id))
      }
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
  const speaking = (listing: readonly LogFeedSource[]): SyntheticFeed => {
    const feed = new SyntheticFeed({ rate: 0, sources: listing, dimensions: MEMBER });
    feed.push(
      listing
        .filter((entry) => entry.state !== 'available')
        .map((entry) => feed.line(`line of ${entry.id}`, 'info', entry.id)),
    );
    return feed;
  };

  const words = (view: ReturnType<typeof render>) => chips(view).map((chip) => chip.textContent);

  it('says the same of a source whose sibling the reader turned off before the log was read again: the new feed lists the sibling as available, and has heard of one source', () => {
    const both = [member(OFF, 'streaming'), member(ON, 'streaming')];
    const view = render(<LogView label="levels" feed={speaking(both)} sources={stripOf(both)} />);
    frame();
    expect(words(view)).toEqual(['q28cq', 't7v6w']);
    const after = [member(OFF, 'available'), member(ON, 'streaming')];
    view.rerender(<LogView label="levels" feed={speaking(after)} sources={stripOf(after)} />);
    frame();
    expect(words(view)).toEqual(['q28cq', 't7v6w']);
  });

  it('says the same while the new feed has listed nothing yet and the strip goes on with the listing of the feed that went', () => {
    const both = [member(OFF, 'streaming'), member(ON, 'streaming')];
    const view = render(<LogView label="levels" feed={speaking(both)} sources={stripOf(both)} />);
    frame();
    const waiting = new SyntheticFeed({ rate: 0, dimensions: MEMBER });
    view.rerender(<LogView label="levels" feed={waiting} sources={stripOf(both)} />);
    frame();
    expect(words(view)).toEqual(['q28cq', 't7v6w']);
  });

  it('keeps what it knows through a second reading: the sibling that was off in the first reading is still a known value in the second', () => {
    const both = [member(OFF, 'streaming'), member(ON, 'streaming')];
    const view = render(<LogView label="levels" feed={speaking(both)} sources={stripOf(both)} />);
    frame();
    const after = [member(OFF, 'available'), member(ON, 'streaming')];
    view.rerender(<LogView label="levels" feed={speaking(after)} sources={stripOf(after)} />);
    frame();
    view.rerender(<LogView label="levels" feed={speaking(after)} sources={stripOf(after)} />);
    frame();
    expect(words(view)).toEqual(['q28cq', 't7v6w']);
  });

  it('does not know a source that the log never heard of: a catalog member that was only listed as available has no say, as in a log that is not read again', () => {
    const first = [member(ON, 'streaming'), member('batch-3a-zzzzz', 'available')];
    const view = render(<LogView label="levels" feed={speaking(first)} sources={stripOf(first)} />);
    frame();
    view.rerender(<LogView label="levels" feed={speaking(first)} sources={stripOf(first)} />);
    frame();
    expect(words(view)).toEqual([`${ON}/app`, 'batch-3a-zzzzz/app']);
  });
});
