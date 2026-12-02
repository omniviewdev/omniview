// What the host may say in the log view besides the lines (LOGS-MS S4b): why nothing is drawn, in the place of the list's own words, and a sentence in the status strip. The view cannot know either (why no source streams,
// how a session ended, that a change of sources was refused): the host does, and passes the sentence. jsdom has no layout: the geometry the list reads is stubbed, time is the test's.
import { act, fireEvent, render, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LogFeedSource } from '../../log/types';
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
const strip = (view: ReturnType<typeof render>) => view.getByRole('group', { name: 'Session status' });
/** The status the list says (its empty words). The strip's note is a status too, and is always in the strip. */
const listStatus = (view: ReturnType<typeof render>): HTMLElement => {
  const found = view.getAllByRole('status').filter((element) => element.closest('[aria-label="Session status"]') === null);
  const [only] = found;
  if (only === undefined || found.length > 1) {
    throw new Error(`The list has ${String(found.length)} statuses, not one`);
  }

  return only;
};

describe('LogView: the notice of an empty list', () => {
  it('says it in the place of the list\'s own words when no line is held, and offers to choose sources when the host can', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const onSourcesChange = vi.fn();
    const view = render(<LogView label="worker" feed={feed} emptyNotice={NOTICE} onSourcesChange={onSourcesChange} />);
    frame();
    const list = listStatus(view);
    expect(within(list).getByText(NOTICE)).toBeTruthy();
    expect(list.textContent).not.toContain('Waiting for lines');
    fireEvent.click(within(list).getByRole('button', { name: 'Choose sources' }));
    expect(onSourcesChange).toHaveBeenCalledTimes(1);
  });

  it('offers nothing to choose when the host gave nothing to ask', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const view = render(<LogView label="worker" feed={feed} emptyNotice={NOTICE} />);
    frame();
    expect(within(listStatus(view)).getByText(NOTICE)).toBeTruthy();
    expect(view.queryByRole('button', { name: 'Choose sources' })).toBeNull();
  });

  it('is the list\'s own words again when the host takes the notice back', () => {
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
    const hidden = render(<LogView label="worker" feed={feed} emptyNotice={NOTICE} hiddenSources={new Set(PAIR.map((source) => source.id))} onSourcesChange={() => undefined} />);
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
  it('says the host\'s sentence in the strip, as a polite status, after the state', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR, state: 'ended' });
    const view = render(<LogView label="worker" feed={feed} statusNote="The read ended: 3 sources were not read." />);
    frame();
    const note = within(strip(view)).getByRole('status');
    expect(note.textContent).toBe('The read ended: 3 sources were not read.');
    expect(strip(view).textContent).toContain('Stream ended');
    expect(strip(view).textContent?.indexOf('Stream ended')).toBeLessThan(strip(view).textContent?.indexOf('The read ended') ?? -1);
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

  it('puts the host\'s sentence into the region that was there, and takes it out again: the same element all along, with no tip of an empty text', () => {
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
    const view = render(<LogView label="worker" feed={feed} statusNote="The sources were not changed: the session is closed." />);
    frame();
    expect(within(strip(view)).getByRole('status').textContent).toBe('The sources were not changed: the session is closed.');
    view.rerender(<LogView label="worker" feed={feed} statusNote="Another sentence." />);
    frame();
    expect(within(strip(view)).getByRole('status').textContent).toBe('Another sentence.');
    view.rerender(<LogView label="worker" feed={feed} />);
    frame();
    expect(within(strip(view)).getByRole('status').textContent).toBe('');
  });

  it('gives the whole sentence as the tip of a note the strip had to cut, and keeps the strip one line', () => {
    const feed = new SyntheticFeed({ rate: 0, sources: PAIR });
    const sentence = 'The sources were not changed: the plugin answered that the selection names more sources than a session may.';
    const view = render(<LogView label="worker" feed={feed} statusNote={sentence} />);
    frame();
    expect(within(strip(view)).getByRole('status').getAttribute('data-ov-tip')).toBe(sentence);
  });
});
