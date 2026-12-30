import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { HoverCardHost } from '../HoverCard';
import { ChipRow, chipRowRun, type ChipRowItem } from './ChipRow';
import * as examples from './ChipRow.examples';

// jsdom has no layout: the width of the box and of the items is given by stubs, and what is asserted is which items are drawn, what the +N chip says, and what the card and the tip carry.

const items = (...names: readonly string[]): readonly ChipRowItem[] =>
  names.map((name) => ({ key: name, label: name, node: <span>{name}</span> }));

/** A box `room` px wide holding items of `width` px. */
function layout(room: number, width: number) {
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(room);
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(width);
}

afterEach(() => {
  Reflect.deleteProperty(HTMLElement.prototype, 'showPopover');
  Reflect.deleteProperty(HTMLElement.prototype, 'hidePopover');
  Reflect.deleteProperty(document, 'fonts');
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('a row that fits', () => {
  it('fits the returning group with the new widths after showing a single chip', () => {
    layout(200, 90);
    const group = items('alpha', 'beta', 'gamma');
    const { rerender } = render(<ChipRow items={group} />);
    expect(screen.getByRole('button').textContent).toBe('+2');
    rerender(<ChipRow items={items('alpha')} />);
    expect(screen.queryByText('alpha')).not.toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
    layout(200, 50);
    rerender(<ChipRow items={group} />);
    expect(screen.queryByText('gamma')).not.toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('draws every item, and no +N chip, where the box has no width to measure', () => {
    render(<ChipRow items={items('alpha', 'beta', 'gamma')} />);
    expect(['alpha', 'beta', 'gamma'].every((name) => screen.queryByText(name) !== null)).toBe(
      true,
    );
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('draws every item when they fit whole', () => {
    layout(400, 90);
    render(<ChipRow items={items('alpha', 'beta', 'gamma')} />);
    expect(screen.queryByText('gamma')).not.toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  });
});

describe('a row that does not fit', () => {
  it('says the items that did not fit as one +N chip, named with their labels in order', () => {
    layout(200, 90);
    render(<ChipRow items={items('alpha', 'beta', 'gamma')} />);
    expect(screen.queryByText('alpha')).not.toBeNull();
    expect(screen.queryByText('beta')).toBeNull();
    const more = screen.getByRole('button', { name: '2 more: beta, gamma' });
    expect(more.textContent).toBe('+2');
  });

  it('lists their labels in the tip where the window has no hover card', () => {
    layout(200, 90);
    render(<ChipRow items={items('alpha', 'beta', 'gamma')} />);
    expect(screen.getByRole('button').getAttribute('data-ov-tip')).toBe('beta\ngamma');
  });

  it('binds a card instead of a tip where the window has the hover card host, and asks to be entered with the Down arrow', () => {
    // jsdom has no Popover API, which the host needs to exist: the card is bound here and never opened.
    HTMLElement.prototype.showPopover = vi.fn();
    HTMLElement.prototype.hidePopover = vi.fn();
    layout(200, 90);
    render(
      <HoverCardHost>
        <ChipRow items={items('alpha', 'beta', 'gamma')} />
      </HoverCardHost>,
    );
    const more = screen.getByRole('button');
    expect(more.hasAttribute('data-ov-card-binding')).toBe(true);
    expect(more.getAttribute('data-ov-card-arrow')).toBe('down');
    expect(more.hasAttribute('data-ov-card-enter')).toBe(true);
    expect(more.hasAttribute('data-ov-tip')).toBe(false);
  });

  it('lets only the last item that shows give way to the line', () => {
    layout(230, 90);
    const { container } = render(<ChipRow items={items('alpha', 'beta', 'gamma')} />);
    const shown = Array.from(container.querySelectorAll('[data-ov-item]'), (item) =>
      item.getAttribute('data-ov-shrink'),
    );
    expect(shown).toEqual([null, 'true']);
  });

  it('measures again when the items change: the ones that arrive are drawn whole first', () => {
    layout(200, 90);
    const { rerender } = render(<ChipRow items={items('alpha', 'beta', 'gamma')} />);
    expect(screen.queryByText('beta')).toBeNull();
    rerender(<ChipRow items={items('alpha', 'delta')} />);
    expect(screen.queryByText('delta')).not.toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  });
});

describe('a row whose sizes went stale', () => {
  const three = items('alpha', 'beta', 'gamma');

  it('measures again when the words of an item change under the same key: a fact that is longer is wider', () => {
    layout(200, 60);
    const { rerender } = render(<ChipRow items={three} />);
    expect(screen.queryByRole('button')).toBeNull();
    vi.restoreAllMocks();
    layout(200, 90);
    rerender(
      <ChipRow items={three.map((item) => ({ ...item, label: `${item.label} and more` }))} />,
    );
    expect(screen.getByRole('button').textContent).toBe('+2');
  });

  it('measures again when the fonts finish loading: a face that arrives after the first layout changes every width', () => {
    const fonts = new EventTarget();
    Object.defineProperty(document, 'fonts', { configurable: true, value: fonts });
    layout(200, 60);
    render(<ChipRow items={three} />);
    expect(screen.queryByRole('button')).toBeNull();
    vi.restoreAllMocks();
    layout(200, 90);
    act(() => {
      fonts.dispatchEvent(new Event('loadingdone'));
    });
    expect(screen.getByRole('button').textContent).toBe('+2');
  });

  it('measures again when an item that shows changes its size by itself: the size of the text was changed', () => {
    type Watch = { readonly callback: ResizeObserverCallback; targets: Element[] };
    const watching: Watch[] = [];
    class FakeResizeObserver {
      private readonly watch: Watch;
      constructor(callback: ResizeObserverCallback) {
        this.watch = { callback, targets: [] };
        watching.push(this.watch);
      }

      observe = (target: Element) => {
        this.watch.targets.push(target);
      };

      unobserve = () => undefined;
      disconnect = () => {
        this.watch.targets = [];
      };
    }

    vi.stubGlobal('ResizeObserver', FakeResizeObserver);
    layout(200, 60);
    const { container } = render(<ChipRow items={three} />);
    expect(screen.queryByRole('button')).toBeNull();
    vi.restoreAllMocks();
    layout(200, 70);
    const first = container.querySelector('[data-ov-item]');
    const watchOfItems = watching.findLast((watch) =>
      watch.targets.some((target) => target.hasAttribute('data-ov-item')),
    );
    if (first === null || watchOfItems === undefined) {
      throw new TypeError('the items are not watched');
    }

    // The row reads only the target of an entry: the test hands over what it reads.
    const entries = [{ target: first }];
    act(() => {
      Reflect.apply(watchOfItems.callback, undefined, [entries, undefined]);
    });
    expect(screen.getByRole('button').textContent).toBe('+1');
  });
});

describe('the run a table column measures for a row', () => {
  it('is the labels, and the room the chips and the gaps between them take beyond them', () => {
    expect(
      chipRowRun([{ label: 'ab', chrome: 30 }, { label: 'cde', chrome: 14 }, { label: 'f' }]),
    ).toEqual({ text: 'abcdef', extra: 30 + 14 + 2 * 4 });
  });

  it('is nothing for a row with no items', () => {
    expect(chipRowRun([])).toEqual({ text: '', extra: 0 });
  });
});

// The stylesheet, as the rules it holds: jsdom lays nothing out, so what the stylesheet must say is asserted here and what a browser paints from it is seen in WebKit and Chromium.
const css = await readFile(path.join(import.meta.dirname, 'ChipRow.module.css'), 'utf8');

describe('the stylesheet', () => {
  it("lets what an item holds give way to the line: a box with the width of its content never gave way, and a link in the last item was cut hard at the row's edge", () => {
    expect(declarationsOf(css, ".item[data-ov-shrink='true']")).toMatchObject({ flex: '0 1 auto' });
    expect(declarationsOf(css, '.item > *')).toMatchObject({
      'min-width': '0',
      'max-width': '100%',
    });
  });

  it('does not clip, so the ring of a focused chip is whole: it is drawn in the padding of the cell the row is in', () => {
    expect(declarationsOf(css, '.root').overflow).toBeUndefined();
    expect(declarationsOf(css, '.more:focus-visible')).toMatchObject({ 'outline-offset': '1px' });
  });
});

describe('the examples', () => {
  it.each(Object.entries(examples))('draws %s', (_name, Example) => {
    const { container, unmount } = render(<Example />);
    expect(container.querySelector('[data-ov-part="chip-row"]')).not.toBeNull();
    unmount();
  });
});
