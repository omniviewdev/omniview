// The view with its controls, the host's and nothing else in one row (`oneRow`): no drawn column heads, no status strip. The numbers go to the element the host names, and what must not be missed (a pause, a list that is scrolled
// back, a note) stays in the view. jsdom has no layout: the geometry the list reads is stubbed, and time is the test's.
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactElement } from 'react';
import { MenuHost } from '../Menu';
import { LogView, type LogViewProps } from './LogView';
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

/** The width of the row; a change is told as a browser's observer tells it. */
let width = 1400;
const observers = new Set<() => void>();
const resize = (next: number) => {
  width = next;
  act(() => {
    for (const tell of observers) {
      tell();
    }
  });
};

beforeEach(() => {
  width = 1400;
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
    configurable: true,
    get: () => width,
  });
  vi.stubGlobal('ResizeObserver', function observer(tell: () => void) {
    return {
      observe: () => observers.add(tell),
      unobserve: () => undefined,
      disconnect: () => observers.delete(tell),
    };
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(HTMLElement.prototype, 'clientWidth');
  observers.clear();
  document.body.replaceChildren();
});

const seat = (): HTMLElement => document.body.appendChild(document.createElement('output'));
const draw = (props: Partial<LogViewProps> & Pick<LogViewProps, 'feed' | 'oneRow'>) => {
  const element = (more: Partial<LogViewProps> = {}): ReactElement => (
    <MenuHost>
      <LogView label="app" {...props} {...more} />
    </MenuHost>
  );
  const view = render(element());
  frame();
  return {
    ...view,
    again: (more: Partial<LogViewProps>) => {
      view.rerender(element(more));
    },
  };
};

describe('one row', () => {
  it('holds the start, the search, the level, how the log is read and the tools in that order', () => {
    const feed = new SyntheticFeed({ rate: 0 });
    draw({
      feed,
      readOptions: <button type="button">Latest lines</button>,
      oneRow: {
        start: <span>prod-eu</span>,
        end: () => <button type="button">Tools</button>,
        status: null,
      },
    });
    const row = screen.getByRole('group', { name: 'Log filters' });
    const at = [
      within(row).getByText('prod-eu'),
      within(row).getByRole('searchbox', { name: 'Search logs' }),
      within(row).getByRole('radiogroup', { name: 'Minimum level' }),
      within(row).getByRole('button', { name: 'Latest lines' }),
      within(row).getByRole('button', { name: 'Tools' }),
    ];
    for (const [index, element] of at.slice(1).entries()) {
      expect(
        (at[index]?.compareDocumentPosition(element) ?? 0) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    }
  });

  it('keeps the heads of the columns for a screen reader', () => {
    const feed = new SyntheticFeed({ rate: 0 });
    draw({ feed, oneRow: { status: null } });
    expect(screen.getAllByRole('columnheader').map((one) => one.textContent)).toEqual([
      'Time',
      'Level',
      'Message',
    ]);
  });

  it('writes the numbers in the seat, and moves them when another seat is given', () => {
    const feed = new SyntheticFeed({ rate: 0 });
    const one = seat();
    const view = draw({ feed, oneRow: { status: one } });
    act(() => {
      feed.push(['a', 'b'].map((text) => feed.line(text, 'info')));
    });
    frame(40);
    expect(one.textContent).toContain('Following');
    expect(one.textContent).toContain('2 lines');
    expect(view.container.textContent).not.toContain('2 lines');
    view.again({ oneRow: { status: null } });
    expect(one.childNodes).toHaveLength(0);
  });

  it('says a pause in the view with the way to end it, whoever has the seat', () => {
    const feed = new SyntheticFeed({ rate: 0 });
    const controls = createLogViewControls();
    draw({ feed, controls, oneRow: { status: null } });
    const pane = screen.getByRole('group', { name: 'Session status' });
    expect(within(pane).queryByRole('button')).toBeNull();
    act(() => {
      controls.pause(true);
      feed.push(['a', 'b', 'c'].map((text) => feed.line(text, 'info')));
    });
    frame(40);
    expect(pane.textContent).toContain('Paused · 3 new lines');
    fireEvent.click(within(pane).getByRole('button', { name: 'Resume' }));
    frame(40);
    expect(pane.textContent).not.toContain('Paused');
    expect(within(pane).queryByRole('button')).toBeNull();
  });

  it('says the host’s note in the view', () => {
    const feed = new SyntheticFeed({ rate: 0 });
    draw({ feed, statusNote: 'Exported 3 lines', oneRow: { status: null } });
    expect(
      within(screen.getByRole('group', { name: 'Session status' })).getByRole('status').textContent,
    ).toBe('Exported 3 lines');
  });

  it('makes a menu of the levels where the row is narrow, keeps the level and tells the host', () => {
    const feed = new SyntheticFeed({ rate: 0 });
    draw({ feed, oneRow: { status: null, end: (room) => <span>{room}</span> } });
    fireEvent.click(screen.getByRole('radio', { name: 'Warn+' }));
    expect(screen.getByText('wide')).toBeTruthy();
    resize(980);
    expect(screen.queryByRole('radiogroup')).toBeNull();
    expect(screen.getByText('narrow')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Warn+' }));
    fireEvent.click(screen.getByRole('menuitemradio', { name: 'Error+' }));
    frame();
    resize(700);
    expect(screen.getByText('tight')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Next match' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Minimum level: Error+' }));
    expect(screen.getByRole('menuitemradio', { name: 'Error+' }).getAttribute('aria-checked')).toBe(
      'true',
    );
    resize(1400);
    expect(screen.getByRole('radio', { name: 'Error+' }).getAttribute('aria-checked')).toBe('true');
  });

  it('gives the choice of JSON as it is written to the controls, once a line of JSON was drawn', () => {
    const feed = new SyntheticFeed({ rate: 0 });
    const controls = createLogViewControls();
    draw({ feed, controls, oneRow: { status: null } });
    expect(controls.getSnapshot().asWritten).toBeUndefined();
    act(() => {
      feed.push([feed.line('{"level":"info","msg":"hello","port":80}', 'info')]);
    });
    frame();
    expect(controls.getSnapshot().asWritten).toBe(false);
    expect(screen.queryByRole('button', { name: 'Raw JSON' })).toBeNull();
    act(() => {
      controls.showAsWritten(true);
    });
    frame();
    expect(controls.getSnapshot().asWritten).toBe(true);
    expect(screen.getByRole('grid').textContent).toContain('"port":80');
  });
});
