// `excerpt`: the last lines of a log as a part of another page. jsdom has no layout, so the height itself is the stylesheet's and is looked at in a browser; here it is what is drawn, and what it is told.
import { act, render, type RenderResult } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPushLogFeed } from '../../log/pushFeed';
import type { LogFeedLevel, LogFeedLine } from '../../log/types';
import { LogView } from './LogView';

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

const frame = () => {
  act(() => {
    vi.advanceTimersByTime(200);
  });
};

const line = (seq: number, text: string, level?: LogFeedLevel): LogFeedLine => ({
  seq,
  source: '',
  timestamp: '2024-01-15T10:30:00.120Z',
  level,
  text,
});
const heads = (view: RenderResult) =>
  view.getAllByRole('columnheader').map((head) => head.textContent);

describe('LogView: an excerpt', () => {
  it('draws the lines and none of the controls around them, and says how many rows it may take', () => {
    const feed = createPushLogFeed();
    feed.push([line(1, 'one'), line(2, 'two')]);
    const view = render(<LogView label="worker" feed={feed} excerpt={12} />);
    frame();
    expect(view.queryByRole('group', { name: 'Log filters' })).toBeNull();
    expect(view.queryByRole('searchbox')).toBeNull();
    expect(view.queryByText('Following')).toBeNull();
    expect(view.getByText('two')).toBeTruthy();
    const root = view.getByRole('group', { name: 'Log, worker' });
    expect(root.getAttribute('data-ov-excerpt')).toBe('true');
    expect(root.style.getPropertyValue('--_most')).toBe('12');
  });

  it.each([false, true])(
    'has a level column from the first line that has a level, and keeps it (wrap: %s)',
    (wrap) => {
      const feed = createPushLogFeed();
      feed.push([line(1, 'one')]);
      const view = render(<LogView label="worker" feed={feed} excerpt={12} wrap={wrap} />);
      frame();
      expect(heads(view)).toEqual(['Time', 'Message']);
      expect(view.getByRole('grid').getAttribute('aria-colcount')).toBe('2');
      act(() => {
        feed.push([line(2, 'two', 'error')]);
      });
      frame();
      expect(heads(view)).toEqual(['Time', 'Level', 'Message']);
      act(() => {
        feed.push([line(3, 'three')]);
      });
      frame();
      expect(heads(view)).toEqual(['Time', 'Level', 'Message']);
    },
  );

  it.each([false, true])('has no time column until a line has a time (wrap: %s)', (wrap) => {
    const feed = createPushLogFeed();
    feed.push([{ ...line(1, 'one'), timestamp: '' }]);
    const view = render(<LogView label="worker" feed={feed} excerpt={12} wrap={wrap} />);
    frame();
    expect(heads(view)).toEqual(['Message']);
    expect(view.getByRole('grid').getAttribute('aria-colcount')).toBe('1');
    act(() => {
      feed.push([line(2, 'two')]);
    });
    frame();
    expect(heads(view)).toEqual(['Time', 'Message']);
  });

  it('leaves a whole log its level column', () => {
    const feed = createPushLogFeed();
    feed.push([line(1, 'one')]);
    const view = render(<LogView label="worker" feed={feed} />);
    frame();
    expect(heads(view)).toEqual(['Time', 'Level', 'Message']);
  });

  it('still says why there is no line', () => {
    const feed = createPushLogFeed();
    feed.setState('failed', { stage: 'source', message: 'Forbidden' });
    const view = render(<LogView label="worker" feed={feed} excerpt={12} />);
    frame();
    expect(view.getByRole('alert').textContent).toContain('Forbidden');
  });
});
