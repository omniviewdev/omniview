// The strip of sources in the filter row of a log: chips while they all fit, one summary button that opens the picker when they do not, and a debounced report of what the reader turned on and off.
// jsdom has no layout and no canvas, so the box's width is a number the test sets (and tells the one ResizeObserver of), and the width of a text is seven pixels a character: what is asserted is
// which of the two the strip shows for a width, that the focus stays on it across the switch, and what it reports and when.
import {
  act,
  fireEvent,
  render as renderOnly,
  screen,
  within,
  type RenderResult,
} from '@testing-library/react';
import { Activity, useState, type ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LogFeedDimension, LogFeedSource } from '../../log/types';
import { MenuHost, type MenuItem } from '../Menu';
import { PagedPicker } from '../PagedPicker';
import { chipWidth, HYSTERESIS, rowWidth } from './fit';
import { SourceChips, type SourceChipsChange } from './SourceChips';

const DIMENSIONS: readonly LogFeedDimension[] = [
  { key: 'instance', label: 'Instance' },
  { key: 'part', label: 'Part' },
];

const source = (
  instance: string,
  part: string,
  over: Partial<LogFeedSource> = {},
): LogFeedSource => ({
  id: `${instance}/${part}`,
  label: `${instance}/${part}`,
  state: 'streaming',
  labels: { instance, part },
  ...over,
});

const SOURCES: readonly LogFeedSource[] = [
  source('worker-1', 'app'),
  source('worker-1', 'proxy'),
  source('worker-2', 'app'),
];
const NAMES = ['worker-1 · app', 'worker-1 · proxy', 'worker-2 · app'];

/** The width of a text: seven pixels a character, which is what the canvas of these tests says. */
const textWidth = (text: string) => text.length * 7;
const widthOfNames = (names: readonly string[], marked: readonly boolean[] = []) =>
  names.map((name, index) => chipWidth(textWidth(name), marked[index] ?? false));
const total = (names: readonly string[], marked: readonly boolean[] = []) =>
  rowWidth(widthOfNames(names, marked));

let boxWidth = 0;
/** How many times the box's width was asked for: when the page was changed since the last time, each ask makes the engine lay it out. */
let reads = 0;
const watchers: Array<{
  readonly callback: (entries: Array<{ readonly target: Element }>) => void;
  readonly observed: Element[];
}> = [];
const measured: string[] = [];

beforeEach(() => {
  boxWidth = 0;
  reads = 0;
  watchers.length = 0;
  measured.length = 0;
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
  vi.stubGlobal(
    'ResizeObserver',
    class {
      readonly watcher: (typeof watchers)[number];

      constructor(callback: (entries: Array<{ readonly target: Element }>) => void) {
        this.watcher = { callback, observed: [] };
        watchers.push(this.watcher);
      }

      observe(element: Element) {
        this.watcher.observed.push(element);
      }

      unobserve(element: Element) {
        this.watcher.observed.splice(this.watcher.observed.indexOf(element), 1);
      }

      disconnect() {
        this.watcher.observed.length = 0;
      }
    },
  );
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function clientWidth(
    this: Element,
  ) {
    if (this.getAttribute('data-ov-part') !== 'source-chips') {
      return 0;
    }

    reads += 1;
    return boxWidth;
  });
  // jsdom has no canvas: this one measures seven pixels a character, and remembers what it was asked.
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(function getContext() {
    return {
      font: '',
      measureText: (text: string) => {
        measured.push(text);
        return { width: textWidth(text) };
      },
    } as unknown as CanvasRenderingContext2D;
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

/** The engine has laid the page out and tells the observers that watch a box: it does so once when an observer starts to watch a box that has a size, and again for each change of the box. */
const report = () => {
  act(() => {
    for (const watcher of watchers) {
      if (watcher.observed.length > 0) {
        watcher.callback(watcher.observed.map((target) => ({ target })));
      }
    }
  });
};

/** The box is `width` px wide now, and its observer says so. */
const resize = (width: number) => {
  boxWidth = width;
  report();
};

/** The strip drawn in a page that was laid out: its observer tells the box it started to watch, as an engine's does. */
const render = (ui: ReactElement): RenderResult => {
  const view = renderOnly(ui);
  report();
  return view;
};

const advance = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

type HarnessProps = {
  readonly sources?: readonly LogFeedSource[];
  readonly shown?: readonly string[];
  readonly onShownChange?: (change: SourceChipsChange) => void;
  readonly menuItems?: (source: LogFeedSource) => readonly MenuItem[];
  readonly onOpenChange?: (open: boolean) => void;
  readonly total?: number | undefined;
  readonly partial?: boolean | undefined;
};

/** The strip written the way a host writes it: the host holds what is shown, and what the strip reports becomes it. */
function Harness({
  sources = SOURCES,
  shown: first = ['worker-1/app', 'worker-1/proxy', 'worker-2/app'],
  onShownChange,
  menuItems,
  onOpenChange,
  total,
  partial,
}: HarnessProps) {
  const [shown, setShown] = useState<ReadonlySet<string>>(new Set(first));
  return (
    <MenuHost>
      <button type="button">before</button>
      <SourceChips
        label="Sources"
        sources={sources}
        dimensions={DIMENSIONS}
        shown={shown}
        total={total}
        partial={partial}
        onShownChange={(change) => {
          onShownChange?.(change);
          setShown(
            (previous) =>
              new Set([...previous, ...change.on].filter((id) => !change.off.includes(id))),
          );
        }}
        menuItems={menuItems}
        picker={
          <PagedPicker
            label="Sources"
            trigger="3 of 40 sources"
            selection={{ rules: [], include: [], exclude: [] }}
            onApply={() => undefined}
            loadPage={async () => ({
              rows: [{ id: 'worker-1/app', label: 'worker-1/app' }],
              matching: 1,
            })}
            onOpenChange={onOpenChange}
          />
        }
      />
    </MenuHost>
  );
}

const group = () => screen.getByRole('group', { name: 'Sources' });
const chips = () => within(group()).getAllByRole('button');
const chip = (name: string) => within(group()).getByRole('button', { name });
/** The chip at a place, which the test says is there. */
const chipAt = (index: number): HTMLElement => {
  const found = chips().at(index);
  if (found === undefined) {
    throw new Error(`No chip at ${String(index)}`);
  }

  return found;
};

const summary = () => screen.getByRole('button', { name: '3 of 40 sources' });
const box = () => document.querySelector<HTMLElement>('[data-ov-part="source-chips"]');

describe('SourceChips: the chips', () => {
  it('draws a chip for each source while they all fit, one roving group named by its label, with the words of the source and one tab stop', () => {
    boxWidth = 10_000;
    render(<Harness shown={['worker-1/app', 'worker-2/app']} />);
    expect(chips().map((button) => button.textContent)).toEqual(NAMES);
    // Pressed is shown.
    expect(chips().map((button) => button.getAttribute('aria-pressed'))).toEqual([
      'true',
      'false',
      'true',
    ]);
    expect(chips().filter((button) => button.getAttribute('tabindex') === '0')).toHaveLength(1);
    expect(screen.queryByRole('button', { name: '3 of 40 sources' })).toBeNull();
  });

  it('gives a source the hue of its value of the first dimension that varies, and the words of the dimensions that vary, as the rows of the log do', () => {
    boxWidth = 10_000;
    render(<Harness />);
    expect(chips().map((button) => button.getAttribute('data-ov-hue'))).toEqual([
      'blue',
      'blue',
      'purple',
    ]);
  });

  it('says the full name of a source in its tooltip, so that the words may be the part of it that tells them apart', () => {
    boxWidth = 10_000;
    render(<Harness />);
    expect(chip('worker-1 · proxy').getAttribute('data-ov-tip')).toBe('worker-1/proxy');
  });

  it('draws nothing for no source', () => {
    boxWidth = 10_000;
    const { container } = render(<Harness sources={[]} />);
    expect(container.querySelector('[data-ov-part="source-chips"]')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
  });

  it('moves the focus between the chips with the arrows, Home and End, one tab stop for the whole group', () => {
    boxWidth = 10_000;
    render(<Harness />);
    act(() => {
      chips()[0]?.focus();
    });
    fireEvent.keyDown(chipAt(0), { key: 'ArrowRight' });
    expect(document.activeElement).toBe(chips()[1]);
    fireEvent.keyDown(chipAt(1), { key: 'End' });
    expect(document.activeElement).toBe(chips()[2]);
    fireEvent.keyDown(chipAt(2), { key: 'Home' });
    expect(document.activeElement).toBe(chips()[0]);
    expect(chips().filter((button) => button.getAttribute('tabindex') === '0')).toHaveLength(1);
  });
});

describe('SourceChips: the state of a source', () => {
  const cases: ReadonlyArray<
    readonly [LogFeedSource['state'], string, string | undefined, string | undefined]
  > = [
    ['connecting', 'Connecting', undefined, 'loader-circle'],
    ['reconnecting', 'Reconnecting', 'attempt 3 of the stream broke', 'loader-circle'],
    ['waiting', 'Waiting', 'limit 20 reached', 'clock'],
    ['pending', 'Pending', undefined, 'clock'],
    ['ended', 'Ended', 'No previous instance', 'circle-minus'],
    ['failed', 'Failed', 'Forbidden', 'status-error'],
    ['removed', 'Removed', undefined, 'circle-minus'],
  ];

  it.each(cases)(
    'says %s with a glyph on the chip and, in words, in its tooltip and its description: it is never colour alone',
    (state, word, message, glyph) => {
      boxWidth = 10_000;
      render(
        <Harness
          sources={[
            source('worker-1', 'app', { state, message }),
            source('worker-1', 'proxy'),
            source('worker-2', 'app'),
          ]}
        />,
      );
      const marked = chipAt(0);
      expect(marked.querySelector('[data-ov-glyph]')?.getAttribute('data-ov-glyph')).toBe(glyph);
      const said = message === undefined ? word : `${word}: ${message}`;
      expect(marked.getAttribute('data-ov-tip')).toBe(`worker-1/app\n${said}`);
      expect(marked.getAttribute('data-ov-state')).toBe(state);
      expect(
        document.getElementById(marked.getAttribute('aria-describedby') ?? '')?.textContent,
      ).toBe(said);
      // The name of the chip is its words: the state is its description.
      expect(marked.getAttribute('aria-label')).toBeNull();
      expect(marked.textContent).toBe('worker-1 · app');
    },
  );

  it('draws no mark for a source that streams or is only available, and no description', () => {
    boxWidth = 10_000;
    render(
      <Harness
        sources={[source('worker-1', 'app'), source('worker-2', 'app', { state: 'available' })]}
        shown={['worker-1/app']}
      />,
    );
    // A source that is only in the catalog is not one the log has heard of: its words are its name.
    expect(chips().map((button) => button.textContent)).toEqual(['worker-1/app', 'worker-2/app']);
    for (const button of chips()) {
      expect(button.querySelector('[data-ov-glyph]')).toBeNull();
      expect(button.getAttribute('aria-describedby')).toBeNull();
      expect(button.getAttribute('data-ov-tip')).toBe(button.textContent);
    }
  });
});

describe('SourceChips: chips or one summary button', () => {
  it('shows the chips while they fit the box, to the pixel, and one summary button that says what the caller says when they do not', () => {
    boxWidth = total(NAMES);
    render(<Harness />);
    expect(chips()).toHaveLength(3);
    resize(total(NAMES) - 1);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    expect(summary().getAttribute('aria-haspopup')).toBe('dialog');
  });

  it('counts the glyph of a source that has a state among what the chips need', () => {
    const sources = [
      source('worker-1', 'app', { state: 'failed', message: 'Forbidden' }),
      source('worker-1', 'proxy'),
      source('worker-2', 'app'),
    ];
    boxWidth = total(NAMES, [true, false, false]);
    render(<Harness sources={sources} />);
    expect(chips()).toHaveLength(3);
    resize(total(NAMES, [true, false, false]) - 1);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
  });

  it('goes back to the chips only when they fit with 24 px to spare, and not before', () => {
    const need = total(NAMES);
    boxWidth = need - 1;
    render(<Harness />);
    // Measured with the first render: a box that is too narrow starts as the summary.
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    resize(need);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    resize(need + HYSTERESIS - 1);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    resize(need + HYSTERESIS);
    expect(chips()).toHaveLength(3);
    // And once the chips are back, they stay until they no longer fit.
    resize(need);
    expect(chips()).toHaveLength(3);
    resize(need - 1);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
  });

  it('makes the chips again for a source that was added, and measures the new text only', () => {
    boxWidth = 10_000;
    const strip = (sources: readonly LogFeedSource[]) => (
      <MenuHost>
        <SourceChips
          label="Sources"
          sources={sources}
          dimensions={DIMENSIONS}
          shown={new Set()}
          onShownChange={() => undefined}
          picker={
            <PagedPicker
              label="Sources"
              trigger="3 of 40 sources"
              selection={{ rules: [], include: [], exclude: [] }}
              onApply={() => undefined}
              loadPage={async () => ({ rows: [] })}
            />
          }
        />
      </MenuHost>
    );
    const { rerender } = render(strip(SOURCES));
    const before = measured.length;
    expect(before).toBeGreaterThan(0);
    // The same listing again measures nothing: a text is measured once.
    rerender(strip([...SOURCES]));
    expect(measured).toHaveLength(before);
    rerender(strip([...SOURCES, source('worker-3', 'app')]));
    expect(chips()).toHaveLength(4);
    expect(measured.slice(before)).toEqual(['worker-3 · app']);
  });

  it('watches the box and nothing else, with one observer', () => {
    boxWidth = 10_000;
    render(<Harness />);
    expect(watchers).toHaveLength(1);
    expect(watchers[0]?.observed).toEqual([box()]);
    resize(5);
    resize(10_000);
    expect(watchers).toHaveLength(1);
  });

  it('keeps the focus on the control across the switch: the chip that had it hands it to the summary button, and the summary button to a chip', () => {
    const need = total(NAMES);
    boxWidth = need;
    render(<Harness />);
    act(() => {
      chips()[1]?.focus();
    });
    expect(document.activeElement).toBe(chips()[1]);
    resize(need - 1);
    expect(document.activeElement).toBe(summary());
    resize(need + HYSTERESIS);
    expect(chips()).toContain(document.activeElement);
  });

  it('takes no focus when it had none', () => {
    const need = total(NAMES);
    boxWidth = need;
    render(<Harness />);
    act(() => {
      screen.getByRole('button', { name: 'before' }).focus();
    });
    resize(need - 1);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'before' }));
    resize(need + HYSTERESIS);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'before' }));
  });

  it('opens the picker the caller gave from the summary button, and does not go back to the chips while it is open', async () => {
    const need = total(NAMES);
    boxWidth = need - 1;
    const onOpenChange = vi.fn();
    render(<Harness onOpenChange={onOpenChange} />);
    fireEvent.click(summary());
    expect(screen.getByRole('dialog', { name: 'Sources' })).toBeTruthy();
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
    resize(need + 1000);
    expect(screen.getByRole('dialog', { name: 'Sources' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    // The picker is gone, and with it the reason to stay: the chips come back.
    fireEvent.keyDown(screen.getByRole('listbox', { name: 'Sources' }), { key: 'Escape' });
    await act(async () => {
      await Promise.resolve();
    });
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
    expect(chips()).toHaveLength(3);
  });

  it('goes back to the chips when the picker is taken away while it is open: the summary does not stay for a picker that is gone', () => {
    const need = total(NAMES);
    boxWidth = need - 1;
    const onOpenChange = vi.fn();
    const view = render(<Harness onOpenChange={onOpenChange} />);
    fireEvent.click(summary());
    expect(screen.getByRole('dialog', { name: 'Sources' })).toBeTruthy();
    // No source is left: the strip is not drawn, and the picker goes with it.
    view.rerender(<Harness sources={[]} onOpenChange={onOpenChange} />);
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
    view.rerender(<Harness onOpenChange={onOpenChange} />);
    boxWidth = need + HYSTERESIS;
    resize(boxWidth);
    expect(chips()).toHaveLength(3);
  });
});

describe('SourceChips: what the strip asks of the page', () => {
  // A strip that is drawn in a commit and asks the engine how wide its box is in the same commit (a layout effect) makes the engine lay the page out in the middle of it. When the strip mounts in a frame in which something else
  // changes the page before the frame's own layout (a log that gets its Source column in the next commit of the frame: the Logs probe's `appears`), that is a layout more than the frame needs. The width is asked of the box when
  // its observer reports it, which an engine does after it laid the page out and before it paints.
  it('asks how wide its box is when its observer reports it and not while it is drawn', () => {
    boxWidth = total(NAMES) - 1;
    renderOnly(<Harness />);
    expect(reads).toBe(0);
    // A box that has not been measured has no width, and nothing is decided for it.
    expect(chips()).toHaveLength(3);
    report();
    expect(reads).toBeGreaterThan(0);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    expect(summary()).toBeTruthy();
  });

  it('does not ask again when its listing changes: other sources do not make the box wider or narrower', () => {
    boxWidth = 10_000;
    const view = render(<Harness />);
    const asked = reads;
    view.rerender(<Harness sources={[...SOURCES, source('worker-3', 'app')]} />);
    expect(chips()).toHaveLength(4);
    view.rerender(
      <Harness sources={SOURCES.map((one) => ({ ...one, state: 'waiting' as const }))} />,
    );
    expect(chips()).toHaveLength(3);
    expect(reads).toBe(asked);
  });

  it('watches nothing and asks nothing of a strip that is the summary whatever room the box has: its width decides nothing there', () => {
    boxWidth = 10_000;
    render(<Harness total={340} />);
    expect(summary()).toBeTruthy();
    expect(watchers.flatMap((watcher) => watcher.observed)).toEqual([]);
    expect(reads).toBe(0);
  });

  it('starts to watch the box when its listing becomes the whole catalog, and decides when the observer reports it', () => {
    boxWidth = 10_000;
    const view = render(<Harness total={340} />);
    view.rerender(<Harness total={3} />);
    expect(watchers.flatMap((watcher) => watcher.observed)).toEqual([box()]);
    report();
    expect(chips()).toHaveLength(3);
  });
});

describe('SourceChips: a listing that is part of the catalog', () => {
  const stripIn = (container: HTMLElement) =>
    container.querySelector('[data-ov-part="source-chips"]');

  it('is the one summary button, whatever room the box has, when the catalog has more sources than the listing: the chips are the whole catalog, and the picker is the way to the rest', () => {
    boxWidth = 10_000;
    render(<Harness total={340} />);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    expect(summary().getAttribute('aria-haspopup')).toBe('dialog');
  });

  it('is the summary for a catalog that has sources and a listing that has none: nothing is selected, and the picker is how to select', () => {
    boxWidth = 10_000;
    render(<Harness sources={[]} total={340} />);
    expect(summary()).toBeTruthy();
  });

  it.each([3, 2, undefined])(
    'shows the chips when the listing is all of the catalog: a total of %s (a source that is gone is listed while its lines are held, beyond the total)',
    (total) => {
      boxWidth = 10_000;
      render(<Harness total={total} />);
      expect(chips()).toHaveLength(3);
      expect(screen.queryByRole('button', { name: '3 of 40 sources' })).toBeNull();
    },
  );

  it('goes back to the chips when the catalog is the listing again, with the room to spare, and to the summary when it grows', () => {
    boxWidth = 10_000;
    const view = render(<Harness total={340} />);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    view.rerender(<Harness total={3} />);
    // The box was not watched while the strip was the summary whatever the room: the observer reports it when it starts to.
    report();
    expect(chips()).toHaveLength(3);
    view.rerender(<Harness total={41} />);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    expect(summary()).toBeTruthy();
  });

  it('draws nothing for one source when the catalog has no more, as the mock shows the strip for more than one, watches and reads nothing for it, and is the summary when the catalog has more', () => {
    boxWidth = 10_000;
    const one = [source('worker-1', 'app')];
    const alone = render(<Harness sources={one} shown={['worker-1/app']} />);
    expect(stripIn(alone.container)).toBeNull();
    alone.unmount();
    const counted = render(<Harness sources={one} shown={['worker-1/app']} total={1} />);
    expect(stripIn(counted.container)).toBeNull();
    counted.unmount();
    // A strip that is not drawn is not measured: no box to watch, and nothing asked of the page.
    expect(watchers.flatMap((watcher) => watcher.observed)).toEqual([]);
    expect(reads).toBe(0);
    render(<Harness sources={one} shown={['worker-1/app']} total={5} />);
    expect(summary()).toBeTruthy();
  });

  it('is the one summary button, whatever room the box has, when the producer says the listing is only part of its catalog and does not say how many sources it has in all', () => {
    boxWidth = 10_000;
    render(<Harness partial />);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    expect(summary().getAttribute('aria-haspopup')).toBe('dialog');
  });

  it('is the summary for a part of a catalog of unknown size that lists one source or none: the picker is the way to the rest', () => {
    boxWidth = 10_000;
    const alone = render(
      <Harness sources={[source('worker-1', 'app')]} shown={['worker-1/app']} partial />,
    );
    expect(summary()).toBeTruthy();
    alone.unmount();
    render(<Harness sources={[]} partial />);
    expect(summary()).toBeTruthy();
  });

  it('goes back to the chips when the producer no longer says the listing is part of the catalog, with the room to spare', () => {
    boxWidth = 10_000;
    const view = render(<Harness partial />);
    expect(screen.queryByRole('group', { name: 'Sources' })).toBeNull();
    view.rerender(<Harness />);
    report();
    expect(chips()).toHaveLength(3);
  });
});

describe('SourceChips: what a press reports', () => {
  it('turns the chip over at once on the screen, and reports 300 ms after the last press, the sources turned on and off', () => {
    boxWidth = 10_000;
    const onShownChange = vi.fn();
    render(<Harness shown={['worker-1/app']} onShownChange={onShownChange} />);
    fireEvent.click(chip('worker-1 · app'));
    expect(chip('worker-1 · app').getAttribute('aria-pressed')).toBe('false');
    advance(299);
    expect(onShownChange).not.toHaveBeenCalled();
    fireEvent.click(chip('worker-2 · app'));
    advance(299);
    expect(onShownChange).not.toHaveBeenCalled();
    advance(1);
    expect(onShownChange).toHaveBeenCalledTimes(1);
    expect(onShownChange).toHaveBeenCalledWith({ on: ['worker-2/app'], off: ['worker-1/app'] });
    expect(chips().map((button) => button.getAttribute('aria-pressed'))).toEqual([
      'false',
      'false',
      'true',
    ]);
  });

  it('reports nothing when the presses of the burst put every chip back as it was', () => {
    boxWidth = 10_000;
    const onShownChange = vi.fn();
    render(<Harness shown={['worker-1/app']} onShownChange={onShownChange} />);
    fireEvent.click(chip('worker-1 · app'));
    fireEvent.click(chip('worker-1 · app'));
    expect(chip('worker-1 · app').getAttribute('aria-pressed')).toBe('true');
    advance(1000);
    expect(onShownChange).not.toHaveBeenCalled();
  });

  it('reports one burst after another, each from what the caller says is shown by then', () => {
    boxWidth = 10_000;
    const onShownChange = vi.fn();
    render(<Harness shown={[]} onShownChange={onShownChange} />);
    fireEvent.click(chip('worker-1 · app'));
    advance(300);
    fireEvent.click(chip('worker-1 · proxy'));
    advance(300);
    expect(onShownChange.mock.calls).toEqual([
      [{ on: ['worker-1/app'], off: [] }],
      [{ on: ['worker-1/proxy'], off: [] }],
    ]);
    expect(chips().map((button) => button.getAttribute('aria-pressed'))).toEqual([
      'true',
      'true',
      'false',
    ]);
  });

  it('reports nothing for a burst that was not finished when the strip went', () => {
    boxWidth = 10_000;
    const onShownChange = vi.fn();
    const { unmount } = render(<Harness shown={[]} onShownChange={onShownChange} />);
    fireEvent.click(chip('worker-1 · app'));
    unmount();
    advance(1000);
    expect(onShownChange).not.toHaveBeenCalled();
  });

  it('reports a press that was waiting when the view was hidden once it is shown again, and the chip shows what was pressed until then: the host never keeps what the chip no longer says', () => {
    boxWidth = 10_000;
    const onShownChange = vi.fn();
    const strip = (mode: 'visible' | 'hidden') => (
      <Activity mode={mode}>
        <Harness shown={['worker-1/app']} onShownChange={onShownChange} />
      </Activity>
    );
    const view = render(strip('visible'));
    fireEvent.click(chip('worker-1 · app'));
    advance(100);
    // A hidden view releases its effects, and its timer with them.
    view.rerender(strip('hidden'));
    advance(1000);
    expect(onShownChange).not.toHaveBeenCalled();
    view.rerender(strip('visible'));
    expect(chip('worker-1 · app').getAttribute('aria-pressed')).toBe('false');
    advance(299);
    expect(onShownChange).not.toHaveBeenCalled();
    advance(1);
    expect(onShownChange).toHaveBeenCalledTimes(1);
    expect(onShownChange).toHaveBeenCalledWith({ on: [], off: ['worker-1/app'] });
    expect(chip('worker-1 · app').getAttribute('aria-pressed')).toBe('false');
    // Nothing is waiting now: the next press is its own burst.
    fireEvent.click(chip('worker-1 · app'));
    advance(300);
    expect(onShownChange).toHaveBeenLastCalledWith({ on: ['worker-1/app'], off: [] });
  });
});

describe('SourceChips: the menu of a chip', () => {
  const open = (name: string) => {
    fireEvent.contextMenu(chip(name), { button: 2, clientX: 10, clientY: 10 });
  };

  const entry = (name: string) => screen.getByRole('menuitem', { name });

  it('has "Show only this" and "Show all", which report at once and take back the presses that were waiting', () => {
    boxWidth = 10_000;
    const onShownChange = vi.fn();
    render(<Harness shown={['worker-1/app', 'worker-2/app']} onShownChange={onShownChange} />);
    fireEvent.click(chip('worker-2 · app'));
    open('worker-1 · proxy');
    expect(screen.getByRole('menu')).toBeTruthy();
    expect(entry('Show only this')).toBeTruthy();
    expect(entry('Show all')).toBeTruthy();
    fireEvent.click(entry('Show only this'));
    expect(onShownChange).toHaveBeenCalledTimes(1);
    expect(onShownChange).toHaveBeenCalledWith({
      on: ['worker-1/proxy'],
      off: ['worker-1/app', 'worker-2/app'],
      action: 'only',
    });
    advance(1000);
    expect(onShownChange).toHaveBeenCalledTimes(1);
    expect(chips().map((button) => button.getAttribute('aria-pressed'))).toEqual([
      'false',
      'true',
      'false',
    ]);

    open('worker-2 · app');
    fireEvent.click(entry('Show all'));
    expect(onShownChange).toHaveBeenLastCalledWith({
      on: ['worker-1/app', 'worker-2/app'],
      off: [],
      action: 'all',
    });
    expect(chips().every((button) => button.getAttribute('aria-pressed') === 'true')).toBe(true);
  });

  it('leaves out of "Show all" a source that is gone, and has no "Show all" to say when every source is shown', () => {
    boxWidth = 10_000;
    const onShownChange = vi.fn();
    const sources = [
      source('worker-1', 'app'),
      source('worker-1', 'proxy'),
      source('worker-2', 'app', { state: 'removed' }),
    ];
    render(<Harness sources={sources} shown={['worker-1/app']} onShownChange={onShownChange} />);
    open('worker-1 · app');
    fireEvent.click(entry('Show all'));
    expect(onShownChange).toHaveBeenCalledWith({ on: ['worker-1/proxy'], off: [], action: 'all' });
    open('worker-1 · app');
    expect(entry('Show all').getAttribute('aria-disabled')).toBe('true');
  });

  // LOGS-MS S4b: a host that turns the reports into a choice of sources needs to tell "only this" (one source pinned) and "all" (the default sources) from presses that happen to leave one source on or turn every one on.
  it('says which action a report was only for the two entries of the menu, and says nothing for presses, however they add up', () => {
    boxWidth = 10_000;
    const onShownChange = vi.fn();
    render(<Harness shown={['worker-1/app', 'worker-1/proxy']} onShownChange={onShownChange} />);
    fireEvent.click(chip('worker-1 · app'));
    advance(400);
    expect(onShownChange).toHaveBeenCalledTimes(1);
    expect(onShownChange.mock.calls[0]?.[0]).toEqual({ on: [], off: ['worker-1/app'] });
    expect(onShownChange.mock.calls[0]?.[0]).not.toHaveProperty('action');
    fireEvent.click(chip('worker-1 · app'));
    fireEvent.click(chip('worker-2 · app'));
    advance(400);
    expect(onShownChange.mock.calls[1]?.[0]).toEqual({
      on: ['worker-1/app', 'worker-2/app'],
      off: [],
    });
    expect(onShownChange.mock.calls[1]?.[0]).not.toHaveProperty('action');
  });

  it('puts the entries of the caller after its own, for the source the menu was opened on', () => {
    boxWidth = 10_000;
    const retry = vi.fn();
    const opened = vi.fn();
    const sources = [
      source('worker-1', 'app', { state: 'failed', message: 'Forbidden' }),
      source('worker-1', 'proxy'),
      source('worker-2', 'app'),
    ];
    render(
      <Harness
        sources={sources}
        shown={['worker-1/app', 'worker-1/proxy', 'worker-2/app']}
        menuItems={(entryOf) => [
          ...(entryOf.state === 'failed'
            ? [{ kind: 'action' as const, id: 'retry', label: 'Retry', onSelect: retry }]
            : []),
          { kind: 'action', id: 'open', label: `Open ${entryOf.id}`, onSelect: opened },
        ]}
      />,
    );
    open('worker-1 · app');
    expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual(
      expect.arrayContaining(['Show only this', 'Show all', 'Retry', 'Open worker-1/app']),
    );
    fireEvent.click(entry('Retry'));
    expect(retry).toHaveBeenCalledTimes(1);
    open('worker-2 · app');
    expect(screen.queryByRole('menuitem', { name: 'Retry' })).toBeNull();
    fireEvent.click(entry('Open worker-2/app'));
    expect(opened).toHaveBeenCalledTimes(1);
  });
});
