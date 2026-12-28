// What the host may say in the log view besides the lines (LOGS-MS S4b): why nothing is drawn, in the place of the list's own words, and a sentence in the status strip. The view cannot know either (why no source streams,
// how a session ended, that a change of sources was refused): the host does, and passes the sentence. jsdom has no layout: the geometry the list reads is stubbed, time is the test's.
import { act, fireEvent, render, within, type RenderResult } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LogFeedSource, LogFeedSourceState } from '../../log/types';
import { LogView } from './LogView';
import { createLogViewControls } from './LogViewControls';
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
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const frame = (count = 12) => {
  act(() => {
    vi.advanceTimersByTime(16 * count);
  });
};

const PAIR: readonly LogFeedSource[] = [
  { id: 'worker-1/app', label: 'worker-1/app', state: 'streaming' },
  { id: 'worker-2/app', label: 'worker-2/app', state: 'streaming' },
];

const NOTICE = 'No source is streaming · 2 failed: Forbidden';
const strip = (view: ReturnType<typeof render>) =>
  view.getByRole('group', { name: 'Session status' });
/** What the strip shows of the sources that are not read, and what its live region has told of them: empty while there is nothing. */
const unread = (view: ReturnType<typeof render>) =>
  strip(view).querySelector('[data-ov-part="log-unread"]')?.textContent ?? '';
const heard = (view: ReturnType<typeof render>) =>
  strip(view).querySelector('[aria-live="polite"]')?.textContent ?? '';
/** The status the list says (its empty words). The strip's note is a status too, and is always in the strip. */
const listStatus = (view: ReturnType<typeof render>): HTMLElement => {
  const found = view
    .getAllByRole('status')
    .filter((element) => element.closest('[aria-label="Session status"]') === null);
  const [only] = found;
  if (only === undefined || found.length > 1) {
    throw new Error(`The list has ${String(found.length)} statuses, not one`);
  }

  return only;
};

describe('LogView: the notice of an empty list', () => {
  it("says it in the place of the list's own words when no line is held, and offers to choose sources when the host can", () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const onSourcesChange = vi.fn();
    const view = render(
      <LogView label="worker" feed={feed} emptyNotice={NOTICE} onSourcesChange={onSourcesChange} />,
    );
    frame();
    const list = listStatus(view);
    expect(within(list).getByText(NOTICE)).toBeTruthy();
    expect(list.textContent).not.toContain('Waiting for lines');
    fireEvent.click(within(list).getByRole('button', { name: 'Choose sources' }));
    expect(onSourcesChange).toHaveBeenCalledTimes(1);
  });

  it('says "No answer yet." when a log is still starting after ten seconds with nothing to show, and its own words once it starts', () => {
    const feed = new SyntheticFeed({ rate: 0, state: 'starting' });
    const view = render(<LogView label="worker" feed={feed} />);
    frame();
    expect(within(listStatus(view)).getByText('Connecting…')).toBeTruthy();
    act(() => {
      vi.advanceTimersByTime(10_000);
    });
    expect(within(listStatus(view)).getByText('No answer yet.')).toBeTruthy();
    act(() => {
      feed.setState('streaming');
    });
    frame();
    expect(within(listStatus(view)).getByText('Waiting for lines…')).toBeTruthy();
  });

  it('offers nothing to choose when the host gave nothing to ask', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const view = render(<LogView label="worker" feed={feed} emptyNotice={NOTICE} />);
    frame();
    expect(within(listStatus(view)).getByText(NOTICE)).toBeTruthy();
    expect(view.queryByRole('button', { name: 'Choose sources' })).toBeNull();
  });

  it("is the list's own words again when the host takes the notice back", () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const view = render(<LogView label="worker" feed={feed} emptyNotice={NOTICE} />);
    frame();
    view.rerender(<LogView label="worker" feed={feed} />);
    frame();
    expect(listStatus(view).textContent).toBe('Waiting for lines…');
  });

  it('gives way to what the view can say better: the sources that are hidden, which hold every line it has', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    feed.emit(20);
    const hidden = render(
      <LogView
        label="worker"
        feed={feed}
        emptyNotice={NOTICE}
        hiddenSources={new Set(PAIR.map((source) => source.id))}
        onSourcesChange={() => undefined}
      />,
    );
    frame();
    expect(within(listStatus(hidden)).getByText('No lines from the shown sources')).toBeTruthy();
    expect(hidden.queryByText(NOTICE)).toBeNull();
  });

  it('is not shown once a line is drawn: the notice is for a list that has nothing to draw', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const view = render(<LogView label="worker" feed={feed} emptyNotice={NOTICE} />);
    frame();
    expect(view.queryByText(NOTICE)).not.toBeNull();
    act(() => {
      feed.push([feed.line('first line', 'info', 'worker-1/app')]);
    });
    frame();
    expect(view.queryByText(NOTICE)).toBeNull();
  });
});

describe('LogView: the note of the status strip', () => {
  it("says the host's sentence in the strip, as a polite status, after the state", () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR, state: 'ended' });
    const view = render(
      <LogView label="worker" feed={feed} statusNote="The read ended: 3 sources were not read." />,
    );
    frame();
    const note = within(strip(view)).getByRole('status');
    expect(note.textContent).toBe('The read ended: 3 sources were not read.');
    expect(strip(view).textContent).toContain('Stream ended');
    expect(strip(view).textContent?.indexOf('Stream ended')).toBeLessThan(
      strip(view).textContent?.indexOf('The read ended') ?? -1,
    );
  });

  it('has the region at rest, empty, and for a note that is only white space: a live region that appears together with its text is not announced, so it is there before the text is', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const view = render(<LogView label="worker" feed={feed} />);
    frame();
    expect(within(strip(view)).getByRole('status').textContent).toBe('');
    view.rerender(<LogView label="worker" feed={feed} statusNote="   " />);
    frame();
    expect(within(strip(view)).getByRole('status').textContent).toBe('');
  });

  it("puts the host's sentence into the region that was there, and takes it out again: the same element all along, with no tip of an empty text", () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const view = render(<LogView label="worker" feed={feed} />);
    frame();
    const region = within(strip(view)).getByRole('status');
    view.rerender(<LogView label="worker" feed={feed} statusNote="The read ended." />);
    frame();
    expect(within(strip(view)).getByRole('status')).toBe(region);
    expect(region.textContent).toBe('The read ended.');
    view.rerender(<LogView label="worker" feed={feed} />);
    frame();
    expect(within(strip(view)).getByRole('status')).toBe(region);
    expect(region.textContent).toBe('');
    expect(region.hasAttribute('data-ov-tip')).toBe(false);
  });

  it('changes with what the host says and goes when the host takes it back', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const view = render(
      <LogView
        label="worker"
        feed={feed}
        statusNote="The sources were not changed: the session is closed."
      />,
    );
    frame();
    expect(within(strip(view)).getByRole('status').textContent).toBe(
      'The sources were not changed: the session is closed.',
    );
    view.rerender(<LogView label="worker" feed={feed} statusNote="Another sentence." />);
    frame();
    expect(within(strip(view)).getByRole('status').textContent).toBe('Another sentence.');
    view.rerender(<LogView label="worker" feed={feed} />);
    frame();
    expect(within(strip(view)).getByRole('status').textContent).toBe('');
  });

  it('gives the whole sentence as the tip of a note the strip had to cut, and keeps the strip one line', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const sentence =
      'The sources were not changed: the plugin answered that the selection names more sources than a session may.';
    const view = render(<LogView label="worker" feed={feed} statusNote={sentence} />);
    frame();
    expect(within(strip(view)).getByRole('status').getAttribute('data-ov-tip')).toBe(sentence);
  });
});

// The first real run of LOGS-MS (evidence 17-h-job-once-logs): the two sources of a finished batch ran to the end and the session went on, as a follow does, so the strip read `10 lines · No rate · Following` over two chips that said ended. When every
// source the feed lists has ended (none is waiting, pending, connecting, streaming, reconnecting or failed) and the session is not over, the strip says so in its note, in the place of the rate and of Following. Follow and Pause
// are the view's own: they stay as they are.
describe('LogView: a follow session whose sources have all ended', () => {
  const SENTENCE = 'Every source has ended';
  const listed = (id: string, state: LogFeedSourceState | undefined): LogFeedSource => ({
    id,
    label: id,
    ...(state === undefined ? {} : { state }),
  });
  /** A feed that lists these sources and holds a line of the first two, so that the strip counts lines. */
  const following = (...sources: readonly LogFeedSource[]) => {
    const feed = new SyntheticFeed({ rate: 0, sources });
    feed.push([
      feed.line('first line', 'info', sources[0]?.id),
      feed.line('second line', 'info', sources[1]?.id),
    ]);
    return feed;
  };

  const note = (view: RenderResult) => within(strip(view)).getByRole('status').textContent;
  const said = (view: RenderResult) => strip(view).textContent ?? '';

  it('says so in the strip, politely, in the place of the rate and of Following', () => {
    const view = render(
      <LogView label="worker" feed={following(listed('a', 'ended'), listed('b', 'ended'))} />,
    );
    frame(70);
    expect(unread(view)).toBe(SENTENCE);
    expect(heard(view)).toBe(SENTENCE);
    expect(said(view)).toContain('2 lines');
    expect(said(view)).not.toContain('Following');
    expect(said(view)).not.toContain('No rate');
    expect(said(view)).not.toContain('lines/s');
  });

  it('goes away when a source streams again, and the strip reads as it did, and comes back when they have all ended again', () => {
    const feed = following(listed('a', 'ended'), listed('b', 'ended'));
    const view = render(<LogView label="worker" feed={feed} />);
    frame();
    expect(unread(view)).toBe(SENTENCE);
    act(() => {
      feed.setSources([listed('a', 'ended'), listed('b', 'streaming')]);
    });
    frame();
    expect(unread(view)).toBe('');
    expect(said(view)).toContain('Following');
    act(() => {
      feed.setSources([listed('a', 'ended'), listed('b', 'ended')]);
    });
    frame();
    expect(unread(view)).toBe(SENTENCE);
    expect(said(view)).not.toContain('Following');
  });

  it.each(['streaming', undefined] as const)(
    'is not said while another source is %s: the session has something left to follow',
    (other) => {
      const view = render(
        <LogView label="worker" feed={following(listed('a', 'ended'), listed('b', other))} />,
      );
      frame();
      expect(unread(view)).toBe('');
      expect(said(view)).toContain('Following');
    },
  );

  it('does not count a source that is only available (in the catalog, not selected) or one that was removed: they are not what the session follows', () => {
    const view = render(
      <LogView
        label="worker"
        feed={following(listed('a', 'ended'), listed('b', 'available'), listed('c', 'removed'))}
      />,
    );
    frame();
    expect(unread(view)).toBe(SENTENCE);
  });

  it.each([
    [['removed', 'removed'], 'No source is left'],
    [['available', 'removed'], 'No source is selected'],
  ] as const)(
    'says no rate and no Following when the session follows no source: %j',
    (states, sentence) => {
      const view = render(
        <LogView label="worker" feed={following(listed('a', states[0]), listed('b', states[1]))} />,
      );
      frame();
      expect(unread(view)).toBe(sentence);
      expect(said(view)).not.toContain('Following');
      expect(said(view)).not.toContain('No rate');
    },
  );

  it('is not said for a session that is over: the strip says what it said, that the stream ended', () => {
    const feed = new SyntheticFeed({
      rate: 0,
      sources: [listed('a', 'ended'), listed('b', 'ended')],
      state: 'ended',
    });
    const view = render(<LogView label="worker" feed={feed} />);
    frame();
    expect(note(view)).toBe('');
    expect(unread(view)).toBe('');
    expect(said(view)).toContain('Stream ended');
  });

  it("leaves the host's sentence in the note, and the view still does not read as following; the sentence is back when the host takes its own back", () => {
    const feed = following(listed('a', 'ended'), listed('b', 'ended'));
    const view = render(
      <LogView label="worker" feed={feed} statusNote="The sources were not changed." />,
    );
    frame();
    expect(note(view)).toBe('The sources were not changed.');
    expect(unread(view)).toBe('');
    expect(said(view)).not.toContain('Following');
    view.rerender(<LogView label="worker" feed={feed} />);
    frame();
    expect(note(view)).toBe('');
    expect(unread(view)).toBe(SENTENCE);
  });

  it('leaves Follow and Pause as they are: the view still follows the end, a pause still holds the lines and says so, and the way back to the end is still offered', () => {
    const controls = createLogViewControls();
    const feed = following(listed('a', 'ended'), listed('b', 'ended'));
    const view = render(<LogView label="worker" feed={feed} controls={controls} />);
    frame();
    expect(controls.getSnapshot()).toMatchObject({ following: true, paused: false });
    act(() => {
      controls.pause(true);
    });
    frame();
    expect(controls.getSnapshot().paused).toBe(true);
    expect(said(view)).toContain('Paused');
    expect(unread(view)).toBe(SENTENCE);
    expect(view.getByRole('button', { name: 'Resume' })).toBeTruthy();
    act(() => {
      controls.pause(false);
      controls.follow(false);
    });
    frame();
    expect(controls.getSnapshot()).toMatchObject({ following: false, paused: false });
    expect(said(view)).toContain('Scrolled back');
    expect(unread(view)).toBe(SENTENCE);
    expect(view.getByRole('button', { name: 'Jump to latest' })).toBeTruthy();
  });
});

// A source that is being opened, is coming back or has failed writes nothing: a strip that read `0.0 lines/s · Following` then said the log was quiet, which nobody knows.
describe('LogView: a follow session with sources that are not read', () => {
  const listed = (id: string, state: LogFeedSourceState): LogFeedSource => ({
    id,
    label: id,
    state,
  });
  it('says what the sources wait for where each of those that are not read waits to start, however it is being tried, and not that it reconnects', () => {
    const between = (waiting: string | undefined): LogFeedSource => ({
      id: `s-${waiting ?? 'none'}`,
      state: 'reconnecting',
      ...(waiting === undefined ? {} : { labels: { waiting } }),
    });
    const said = (...sources: readonly LogFeedSource[]) => {
      const feed = new SyntheticFeed({ rate: 0, sources });
      feed.push([feed.line('a line of the run before', 'info', sources[0]!.id)]);
      const view = render(<LogView label="worker" feed={feed} />);
      frame();
      const note = unread(view);
      view.unmount();
      return note;
    };

    expect(said(between('CrashLoopBackOff'))).toBe('Waiting to start: CrashLoopBackOff');
    expect(
      said(between('CrashLoopBackOff'), {
        id: 'b',
        state: 'pending',
        labels: { waiting: 'ImagePullBackOff' },
      }),
    ).toBe('Waiting to start: CrashLoopBackOff, ImagePullBackOff');
    // One that is tried again for another reason keeps the word of the trying.
    expect(said(between('CrashLoopBackOff'), between(undefined))).toBe('Reconnecting…');
  });

  const strips = (...states: readonly LogFeedSourceState[]) => {
    const feed = new SyntheticFeed({
      rate: 0,
      sources: states.map((state, index) => listed(`s${String(index)}`, state)),
    });
    feed.push([feed.line('first line', 'info', 's0')]);
    const view = render(<LogView label="worker" feed={feed} />);
    frame();
    return { feed, view, note: () => unread(view), said: () => strip(view).textContent ?? '' };
  };

  it.each([
    [['reconnecting'], 'Reconnecting…'],
    [['failed', 'reconnecting', 'connecting'], 'Reconnecting…'],
    [['connecting', 'failed'], 'Connecting…'],
    [['waiting', 'pending'], 'Waiting…'],
    [['failed', 'failed'], 'Every source has failed'],
    [['ended', 'failed'], 'Every source has ended or failed'],
  ] as const)('says no rate and no Following while none is read: %j', (states, sentence) => {
    const { note, said } = strips(...states);
    expect(note()).toBe(sentence);
    expect(said()).toContain('1 line');
    expect(said()).not.toContain('Following');
    expect(said()).not.toContain('lines/s');
    expect(said()).not.toContain('No rate');
  });

  it.each([
    [['streaming', 'failed'], '1 of 2 sources is not read'],
    [['streaming', 'reconnecting', 'waiting', 'ended', 'available'], '2 of 4 sources are not read'],
  ] as const)(
    'says how many are not read beside the rate and Following: %j',
    (states, sentence) => {
      const { note, said } = strips(...states);
      expect(note()).toBe(sentence);
      expect(said()).toContain('Following');
    },
  );

  it('puts the sentence after the numbers, so that they do not move when it comes and goes', () => {
    const { said } = strips('streaming', 'failed');
    expect(said().indexOf('1 of 2 sources')).toBeGreaterThan(said().indexOf('1 line'));
  });

  it('tells a screen reader only what has stayed so for a second: a restart that goes through its states is not read out', () => {
    const { feed, view, note } = strips('streaming', 'streaming');
    const list = (state: LogFeedSourceState) => {
      act(() => {
        feed.setSources([listed('s0', 'streaming'), listed('s1', state)]);
      });
      frame();
    };

    for (let round = 0; round < 4; round += 1) {
      list('reconnecting');
      expect(note()).toBe('1 of 2 sources is not read');
      list('streaming');
      expect(note()).toBe('');
      expect(heard(view)).toBe('');
    }

    list('failed');
    expect(heard(view)).toBe('');
    frame(60);
    expect(heard(view)).toBe('1 of 2 sources is not read');
  });

  it('reads as it did once a source that was coming back streams', () => {
    const { feed, note, said } = strips('reconnecting');
    act(() => {
      feed.setSources([listed('s0', 'streaming')]);
    });
    frame();
    expect(note()).toBe('');
    expect(said()).toContain('Following');
  });
});
