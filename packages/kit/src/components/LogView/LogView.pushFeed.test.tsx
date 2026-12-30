// The log view over a push feed: what a producer that pushes lines gets from it (`createPushLogFeed`). jsdom has no layout, so the geometry the list reads is stubbed on the elements that report it, as in LogView.test.tsx, and time is
// the test's.
import { act, render, type RenderResult } from '@testing-library/react';
import { Activity } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPushLogFeed } from '../../log/pushFeed';
import type { LogFeedLine } from '../../log/types';
import { LogView } from './LogView';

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

const line = (seq: number, text: string, level?: LogFeedLine['level']): LogFeedLine => ({
  seq,
  source: '',
  timestamp: '2026-12-08T10:30:00Z',
  text,
  level,
});
const frame = (count = 1) => {
  act(() => {
    vi.advanceTimersByTime(16 * count);
  });
};

/** The message of each row the list draws, in order. */
const messages = (view: RenderResult) =>
  [...view.container.querySelectorAll('[role="row"][data-n]')].map(
    (row) => row.querySelector('[role="gridcell"]:last-child')?.textContent,
  );

describe('LogView over a push feed', () => {
  it('shows no line of a log whose access ended while it was hidden, from the moment it is shown again', () => {
    const pushed = createPushLogFeed();
    let revoked = false;
    const listeners = new Set<() => void>();
    const feed = {
      ...pushed,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      },
      getSnapshot: () => (revoked ? gone : pushed.getSnapshot()),
    };
    const gone = { state: 'failed', paused: false, cause: undefined, revoked: true } as const;
    pushed.push([line(1, 'a secret')]);
    const shown = (mode: 'visible' | 'hidden') => (
      <Activity mode={mode}>
        <LogView label="orders-api output" feed={feed} />
      </Activity>
    );
    const view = render(shown('visible'));
    frame();
    expect(messages(view)).toEqual(['a secret']);
    view.rerender(shown('hidden'));

    revoked = true;
    for (const listener of listeners) {
      listener();
    }

    // No frame runs between the view being shown and this look at it.
    view.rerender(shown('visible'));

    expect(messages(view)).toEqual([]);
    expect(view.container.textContent).not.toContain('a secret');
  });
  it('shows the lines that were pushed before it mounted, in the order they were pushed', () => {
    const feed = createPushLogFeed();
    feed.push([line(1, 'compiling', 'info'), line(2, 'main.go:3:1: undefined: x', 'error')]);
    const view = render(<LogView label="orders-api output" feed={feed} />);
    frame();
    expect(messages(view)).toEqual(['compiling', 'main.go:3:1: undefined: x']);
  });

  it('shows lines pushed after it mounted, one frame later, however many came in the frame', () => {
    const feed = createPushLogFeed();
    const view = render(<LogView label="orders-api output" feed={feed} />);
    frame();
    expect(messages(view)).toEqual([]);
    act(() => {
      feed.push([line(1, 'one')]);
      feed.push([line(2, 'two'), line(3, 'three')]);
    });
    frame();
    expect(messages(view)).toEqual(['one', 'two', 'three']);
  });

  it("says the producer's state in its strip: a stream that ended reads ended, and its lines stay", () => {
    const feed = createPushLogFeed();
    feed.push([line(1, 'done')]);
    const view = render(<LogView label="orders-api output" feed={feed} />);
    frame();
    act(() => {
      feed.setState('ended');
    });
    frame();
    expect(view.getByRole('group', { name: 'Session status' }).textContent).toContain(
      'Stream ended',
    );
    expect(messages(view)).toEqual(['done']);
  });

  it('says what the producer lost: a marker, in the place the dropped lines would have been, with how many', () => {
    const feed = createPushLogFeed();
    const view = render(<LogView label="orders-api output" feed={feed} />);
    frame();
    act(() => {
      feed.push([line(1, 'before')]);
    });
    frame();
    act(() => {
      feed.drop(30);
      feed.push([line(32, 'after')]);
    });
    frame();
    const rows = [...view.container.querySelectorAll('[role="row"][data-n]')];
    expect(rows.map((row) => row.getAttribute('data-ov-kind') ?? 'line')).toEqual([
      'line',
      'gap',
      'line',
    ]);
    expect(rows[1]?.textContent).toBe('30 lines dropped');
    expect(messages(view)).toEqual(['before', '30 lines dropped', 'after']);
  });

  it("says what the bound dropped, as the view's own: the lines the feed let go of while it held them for a reader that was not reading", () => {
    const feed = createPushLogFeed({ maxHeld: 5 });
    feed.push(
      Array.from({ length: 8 }, (_, index) => line(index + 1, `line ${String(index + 1)}`)),
    );
    const view = render(<LogView label="orders-api output" feed={feed} />);
    frame();
    const rows = [...view.container.querySelectorAll('[role="row"][data-n]')];
    expect(rows[0]?.textContent).toBe('3 lines dropped');
    expect(messages(view)).toEqual([
      '3 lines dropped',
      'line 4',
      'line 5',
      'line 6',
      'line 7',
      'line 8',
    ]);
  });
});
