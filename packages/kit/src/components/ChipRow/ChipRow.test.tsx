import { render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { HoverCardHost } from '../HoverCard';
import { ChipRow, type ChipRowItem } from './ChipRow';
import * as examples from './ChipRow.examples';

// jsdom has no layout: the width of the box and of the items is given by stubs, and what is asserted is which items are drawn, what the +N chip says, and what the card and the tip carry.

const items = (...names: readonly string[]): readonly ChipRowItem[] => names.map((name) => ({ key: name, label: name, node: <span>{name}</span> }));

/** A box `room` px wide holding items of `width` px. */
function layout(room: number, width: number) {
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(room);
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(width);
}

afterEach(() => {
  Reflect.deleteProperty(HTMLElement.prototype, 'showPopover');
  Reflect.deleteProperty(HTMLElement.prototype, 'hidePopover');
  vi.restoreAllMocks();
});

describe('a row that fits', () => {
  it('draws every item, and no +N chip, where the box has no width to measure', () => {
    render(<ChipRow items={items('alpha', 'beta', 'gamma')} />);
    expect(['alpha', 'beta', 'gamma'].every((name) => screen.queryByText(name) !== null)).toBe(true);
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

  it('binds a card instead of a tip where the window has the hover card host', () => {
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
    expect(more.hasAttribute('data-ov-tip')).toBe(false);
  });

  it('lets only the last item that shows give way to the line', () => {
    layout(230, 90);
    const { container } = render(<ChipRow items={items('alpha', 'beta', 'gamma')} />);
    const shown = Array.from(container.querySelectorAll('[data-ov-item]'), (item) => item.getAttribute('data-ov-shrink'));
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

describe('the examples', () => {
  it.each(Object.entries(examples))('draws %s', (_name, Example) => {
    const { container, unmount } = render(<Example />);
    expect(container.querySelector('[data-ov-part="chip-row"]')).not.toBeNull();
    unmount();
  });
});
