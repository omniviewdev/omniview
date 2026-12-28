// A line that is JSON: the row says its message and then its other fields; the line as it was written is one prop away, and is what a copy gives. jsdom has no layout: the geometry the list reads is stubbed, and time is the test's.
import { act, fireEvent, render, within, type RenderResult } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { LogView, type LogViewProps } from './LogView';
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

const AT = '2024-01-15T10:30:00.000Z';
const REQUEST = `{"level":"info","ts":"${AT}","msg":"request","method":"GET","path":"/a b","status":200,"tags":["x"]}`;

function mount(texts: readonly string[], props: Partial<LogViewProps> = {}) {
  const feed = new SyntheticFeed({ rate: 0, clock: () => Date.parse(AT) });
  feed.push(texts.map((text) => feed.line(text, 'info')));
  const view = render(<LogView label="worker-0 · app" feed={feed} {...props} />);
  act(() => {
    vi.advanceTimersByTime(200);
  });
  return view;
}

/** What each line's message cell says. */
const said = (view: RenderResult) =>
  [...view.container.querySelectorAll('[role="row"][data-n] [data-ov-selectable]')].map(
    (cell) => cell.textContent,
  );

describe('a line that is JSON', () => {
  it('says its message, then its other fields, without the level and the time the row already says', () => {
    expect(said(mount([REQUEST, '{"message":"up","port":8080}']))).toEqual([
      'request method=GET path="/a b" status=200 tags=["x"]',
      'up port=8080',
    ]);
  });

  it('keeps a level that is not what the row says, and a time that is more than a second from it: a line is written a moment before the log takes it', () => {
    const at = (time: string) =>
      `{"severity":"error","timestamp":"${time}","msg":"late","time":1700000000}`;
    const kept = 'late severity=error time=1700000000';
    expect(
      said(
        mount([
          at('2024-01-15T10:29:59.999Z'),
          at('2024-01-15T10:30:01.000Z'),
          at('2024-01-15T10:29:58.999Z'),
          at('2024-01-15T10:30:01.001Z'),
        ]),
      ),
    ).toEqual([
      kept,
      kept,
      'late severity=error timestamp=2024-01-15T10:29:58.999Z time=1700000000',
      'late severity=error timestamp=2024-01-15T10:30:01.001Z time=1700000000',
    ]);
  });

  it('says every number as it was written', () => {
    const line =
      '{"msg":"n","huge":1e400,"version":1.10,"long":123456789012345.678901,"id":9007199254740993,"nested":{"a":[1.0]}}';
    expect(said(mount([line]))).toEqual([
      'n huge=1e400 version=1.10 long=123456789012345.678901 id=9007199254740993 nested={"a":[1.0]}',
    ]);
  });

  it('is left as written when it has no message by a usual name, when it is not JSON, and when a name stands twice', () => {
    const lines = [
      '{"event":"request","status":200}',
      '{"msg":"cut',
      '{"msg":"twice","a":1,"a":2}',
      '{"msg":{"nested":true}}',
      'plain text {"msg":"inside"}',
    ];
    expect(said(mount(lines))).toEqual(lines);
  });

  it('keeps control, line and direction characters escaped in the message, the names and the values', () => {
    const line =
      String.raw`{"msg":"a\nb\u001b","user":"\u202eadmin","k\nk":{"in":"` + '\u202e' + '"}}';
    expect(said(mount([line]))).toEqual([
      String.raw`a\nb\u001b user=\u202eadmin "k\nk"={"in":"\u202e"}`,
    ]);
  });

  it('is left as written while "Raw JSON" is pressed, and is copied as written either way', () => {
    const view = mount([REQUEST]);
    const raw = within(view.container).getByRole('button', { name: 'Raw JSON' });
    const grid = within(view.container).getByRole('grid');
    fireEvent.click(grid.querySelector('[role="row"][data-n]')!);
    let copied = '';
    fireEvent.copy(grid, {
      clipboardData: {
        setData: (_type: string, text: string) => {
          copied = text;
        },
      },
    });
    expect(copied).toContain(REQUEST);
    fireEvent.click(raw);
    expect(raw.getAttribute('aria-pressed')).toBe('true');
    expect(said(view)).toEqual([REQUEST]);
  });

  it('offers "Raw JSON" only for a log that has such a line and does not wrap, since a wrapped line is as written', () => {
    expect(
      within(mount(['{"event":"x"}', 'plain']).container).queryByRole('button', {
        name: 'Raw JSON',
      }),
    ).toBeNull();
    const wrapped = mount([REQUEST], { wrap: true });
    expect(within(wrapped.container).queryByRole('button', { name: 'Raw JSON' })).toBeNull();
  });

  it('finds and marks what the row says, though the written line does not hold it', () => {
    const line = String.raw`{"msg":"user \"bob\" left","place":"caf\u00e9","status":200}`;
    for (const query of ['"bob"', 'café', 'status=200', 'left place']) {
      const view = mount([line, 'other'], { defaultQuery: query });
      expect(said(view)[0]).toBe('user "bob" left place=café status=200');
      expect(
        [...view.container.querySelectorAll('[data-ov-mark]')]
          .map((mark) => mark.textContent)
          .join(''),
      ).toBe(query);
      view.unmount();
    }
  });

  it('draws the line as written when the match is only in what was written, and searches only that while "Raw JSON" is pressed', () => {
    const written = mount([REQUEST], { defaultQuery: '"status":' });
    expect(said(written)).toEqual([REQUEST]);
    expect(written.container.querySelector('[data-ov-mark]')?.textContent).toBe('"status":');
    written.unmount();
    const view = mount([REQUEST], { defaultQuery: 'status=200' });
    expect(view.container.querySelector('[data-ov-mark]')).not.toBeNull();
    fireEvent.click(within(view.container).getByRole('button', { name: 'Raw JSON' }));
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(view.container.querySelector('[data-ov-mark]')).toBeNull();
  });

  it('is left as written in a part of another page, which has no "Raw JSON"', () => {
    expect(said(mount([REQUEST], { excerpt: 5 }))).toEqual([REQUEST]);
  });
});
