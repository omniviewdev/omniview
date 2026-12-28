import { fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import { describe, expect, it, vi } from 'vitest';
import { CapacityMap, type CapacityMapProps, type CapacityMapUnit } from './CapacityMap';
import { HoverCardHost } from '../HoverCard';
import * as examples from './CapacityMap.examples';
import { LinkProvider } from '../Link';
import { squarify } from './squarify';

const unit = (id: string, over: Partial<CapacityMapUnit> = {}): CapacityMapUnit => ({
  id,
  label: id,
  size: 4,
  used: 1,
  valueText: '1 of 4 TB',
  ...over,
});
const map = (units: readonly CapacityMapUnit[], over: Partial<CapacityMapProps> = {}) => (
  <CapacityMap
    label="Disks"
    step={2}
    groups={over.groups ?? [{ id: 'a', label: 'Shelf A', units }]}
    form={over.form}
    onSelect={over.onSelect}
    selectedId={over.selectedId}
  />
);
const tiles = () => [...document.querySelectorAll<HTMLElement>('[data-ov-part="unit"]')];
const parts = () => [...document.querySelectorAll<HTMLElement>('[data-ov-part="part"]')];
const drawn = (name: string) => tiles().map((tile) => tile.style.getPropertyValue(name));

describe('CapacityMap', () => {
  it('draws a tile as wide as its size, so that two small ones and their gap are as wide as one of both', () => {
    render(
      map([
        unit('a', { size: 2 }),
        unit('b', { size: 4 }),
        unit('c', { size: 8 }),
        unit('d', { size: 0 }),
        unit('e', { size: Number.NaN }),
      ]),
    );
    const widths = drawn('--_width').map((width) => Number.parseInt(width, 10));
    expect(widths[1]).toBe(2 * widths[0]! + 4);
    expect(widths[2]).toBe(2 * widths[1]! + 4);
    expect(widths.slice(3)).toEqual([12, 12]);
  });

  it('fills a tile by its use, else by its parts, and draws a use that is not known as not known and not as empty', () => {
    render(
      map([
        unit('a'),
        unit('b', { used: 0 }),
        unit('c', { used: 9 }),
        unit('d', { used: undefined }),
        unit('e', { used: Number.NaN }),
        unit('f', {
          used: undefined,
          parts: [
            { id: '1', label: 'x', value: 2 },
            { id: '2', label: 'y', value: Number.NaN },
          ],
        }),
      ]),
    );
    expect(drawn('--_share')).toEqual(['0.25', '0', '1', '0', '0', '0.5']);
    expect(tiles().map((tile) => tile.dataset.ovUnknown !== undefined)).toEqual([
      false,
      false,
      false,
      true,
      true,
      false,
    ]);
  });

  it('draws each part, and of more than forty the largest and one that says how many the others are', () => {
    const { rerender } = render(
      map([
        unit('a', {
          parts: [
            { id: '1', label: 'x', value: 2 },
            { id: '2', label: 'y', value: 1 },
          ],
        }),
      ]),
    );
    expect(parts().map((part) => part.dataset.ovTip)).toEqual(['a · x', 'a · y']);
    rerender(
      map([
        unit('a', {
          size: 1000,
          used: undefined,
          parts: Array.from({ length: 100 }, (_, index) => ({
            id: String(index),
            label: `v${String(index)}`,
            value: index + 1,
          })),
        }),
      ]),
    );
    expect(parts()).toHaveLength(40);
    expect(parts()[0]?.dataset.ovTip).toBe('a · v99');
    expect(parts().at(-1)?.dataset.ovTip).toBe('a · 61 more');
  });

  it('says a unit in words: its name, its amounts and its state', () => {
    render(map([unit('a', { state: { label: 'Leaving', tone: 'muted', passing: true } })]));
    expect(tiles()[0]?.getAttribute('aria-label')).toBe('a, 1 of 4 TB, Leaving');
    expect(tiles()[0]?.dataset.ovTip).toBe('a, 1 of 4 TB, Leaving');
  });

  it('is one Tab stop, the selected unit, and the arrows go through all groups', () => {
    const onSelect = vi.fn();
    render(
      map([], {
        selectedId: 'b',
        onSelect,
        groups: [
          { id: '1', label: 'One', units: [unit('a'), unit('b')] },
          { id: '2', label: 'Two', units: [unit('c')] },
        ],
      }),
    );
    expect(tiles().map((tile) => tile.tabIndex)).toEqual([-1, 0, -1]);
    const [, b, c] = tiles();
    b!.focus();
    fireEvent.keyDown(b!, { key: 'ArrowRight' });
    expect(document.activeElement).toBe(c);
    fireEvent.click(c!);
    expect(onSelect).toHaveBeenCalledExactlyOnceWith('c');
  });

  it('calls the handler of the last render', () => {
    const first = vi.fn(),
      second = vi.fn(),
      units = [unit('a')];
    const { rerender } = render(map(units, { onSelect: first }));
    rerender(map(units, { onSelect: second }));
    fireEvent.click(tiles()[0]!);
    expect([first.mock.calls.length, second.mock.calls.length]).toEqual([0, 1]);
  });

  it('gives the parts their own share, and says so where more is taken than there is', () => {
    const parts = [
      { id: 'p', label: 'orders', value: 2 },
      { id: 'q', label: 'mail', value: 2 },
    ];
    render(map([unit('a', { size: 16, used: 8, parts }), unit('b', { size: 4, used: 9 })]));
    const [a, b] = [...document.querySelectorAll<HTMLElement>('[data-ov-part="unit"]')];
    expect(a!.style.getPropertyValue('--_share')).toBe('0.5');
    expect(
      a!.querySelector<HTMLElement>('[data-ov-part="rest"]')!.style.getPropertyValue('--_of'),
    ).toBe('50%');
    expect([a!.hasAttribute('data-ov-over'), b!.hasAttribute('data-ov-over')]).toEqual([
      false,
      true,
    ]);
  });

  it('cuts a unit that is wider than the map, and writes its amounts in it', () => {
    const room = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(280);
    render(
      map([
        unit('a', { size: 128, valueText: '3 of 128 TB' }),
        unit('b', { size: 4, valueText: '3 of 4 TB' }),
      ]),
    );
    room.mockRestore();
    expect([...document.querySelectorAll('[data-ov-cut]')].map((tile) => tile.textContent)).toEqual(
      ['3 of 128 TB'],
    );
  });

  it('goes with Up and Down to the nearest tile of the next row', () => {
    // Rows of three, 50 px apart.
    const rect = vi
      .spyOn(HTMLElement.prototype, 'getBoundingClientRect')
      .mockImplementation(function at(this: HTMLElement) {
        const index = [...document.querySelectorAll('[data-ov-part="unit"]')].indexOf(this);
        return new DOMRect((index % 3) * 40, Math.floor(index / 3) * 50, 36, 44);
      });
    render(
      map(
        ['a', 'b', 'c', 'd', 'e'].map((id) => unit(id)),
        { onSelect: () => undefined },
      ),
    );
    const go = (key: string) => {
      fireEvent.keyDown(document.activeElement!, { key });
      return tiles().indexOf(document.activeElement as HTMLElement);
    };

    tiles()[1]!.focus();
    expect([go('ArrowDown'), go('ArrowDown'), go('ArrowUp'), go('ArrowUp')]).toEqual([4, 4, 1, 1]);
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowDown', metaKey: true });
    expect(tiles().indexOf(document.activeElement as HTMLElement)).toBe(1);
    rect.mockRestore();
  });

  it('leaves its tips to the card, where a card can be shown', () => {
    const cardOf = vi.fn((id: string) => <p>{id} in full</p>);
    const units = [unit('a', { parts: [{ id: 'p', label: 'orders', value: 1 }] })];
    const one = (
      <CapacityMap
        label="Disks"
        step={2}
        groups={[{ id: 's', label: 'Shelf', units }]}
        cardOf={cardOf}
      />
    );
    const { rerender } = render(one);
    expect(document.querySelectorAll('[data-ov-tip]')).toHaveLength(2);
    // jsdom has no Popover API: no card opens here.
    Object.assign(HTMLElement.prototype, {
      showPopover: () => undefined,
      hidePopover: () => undefined,
    });
    rerender(<HoverCardHost>{one}</HoverCardHost>);
    expect(document.querySelectorAll('[data-ov-tip]')).toHaveLength(0);
    // It is drawn when it opens, not for each unit.
    expect(cardOf).not.toHaveBeenCalled();
  });

  it('is a list with no control where nothing can be chosen', () => {
    render(map([unit('a'), unit('b')]));
    expect(screen.queryAllByRole('button')).toEqual([]);
    expect(screen.getAllByRole('listitem')).toHaveLength(2);
  });

  it.each(Object.entries(examples))(
    'has no accessibility fault in the example %s',
    async (_name, Example) => {
      const { container } = render(<Example />);
      const { violations } = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false } },
      });
      expect(violations.map(({ id }) => id)).toEqual([]);
    },
  );
});

describe('squarify', () => {
  const box = { x: 0, y: 0, w: 6, h: 4 };

  it('gives each value its share of the box, inside it and over no other', () => {
    const values = [6, 6, 4, 3, 2, 2, 1];
    const boxes = squarify(values, box).map((placed) => placed!);
    boxes.forEach(({ x, y, w, h }, index) => {
      expect(w * h).toBeCloseTo(values[index]!, 6);
      expect(x >= -1e-9 && y >= -1e-9 && x + w <= 6 + 1e-9 && y + h <= 4 + 1e-9).toBe(true);
    });
    const overlap = boxes.some((a, i) =>
      boxes.some(
        (b, j) =>
          i < j &&
          Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x) > 1e-9 &&
          Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y) > 1e-9,
      ),
    );
    expect(overlap).toBe(false);
  });

  it('has no box for what is no amount, and none in a box with no room', () => {
    expect(
      squarify([0, 2, -1, Number.NaN, Number.POSITIVE_INFINITY], box).map(
        (placed) => placed !== undefined,
      ),
    ).toEqual([false, true, false, false, false]);
    expect(squarify([1, 2], { ...box, w: 0 })).toEqual([undefined, undefined]);
    expect(squarify([], box)).toEqual([]);
  });
});

describe('the name of a group', () => {
  const handler = {
    hrefOf: () => '#/shelf',
    onOpen: vi.fn(),
    linked: (handle: string) =>
      handle === 'row-1' ? { href: '#/row-1', open: () => undefined } : undefined,
  };
  const groups = [
    { id: '1', label: 'One', to: { page: 'shelf' }, units: [unit('a')] },
    { id: '2', label: 'Two', to: { linked: 'row-1' }, units: [unit('b')] },
    { id: '3', label: 'Three', to: { linked: 'gone' }, units: [unit('c')] },
  ];

  it('is a link to what the group is, and text where the host opens nothing for it', () => {
    render(<LinkProvider handler={handler}>{map([], { groups })}</LinkProvider>);
    expect(
      screen.getAllByRole('link').map((link) => [link.textContent, link.getAttribute('href')]),
    ).toEqual([
      ['One', '#/shelf'],
      ['Two', '#/row-1'],
    ]);
    expect(screen.getByRole('group', { name: 'Three' }).textContent).toContain('Three');
  });

  it('is one Tab stop with the other names in a map to look at, with Up and Down between them, and the map is named once', () => {
    render(<LinkProvider handler={handler}>{map([], { groups })}</LinkProvider>);
    const [one, two] = screen.getAllByRole('link');
    expect([one, two].map((link) => link?.getAttribute('tabindex'))).toEqual(['0', '-1']);
    one?.focus();
    fireEvent.keyDown(one!, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(two);
    expect(screen.getAllByRole('group', { name: 'Disks' })).toHaveLength(1);
  });

  it('is in the one Tab stop of a map that is chosen from, and Down leads to the tiles under it', () => {
    render(
      <LinkProvider handler={handler}>
        {map([], { groups, onSelect: () => undefined })}
      </LinkProvider>,
    );
    const link = screen.getByRole('link', { name: 'One' });
    expect(document.querySelectorAll('[tabindex="0"]')).toHaveLength(1);
    vi.spyOn(tiles()[0]!, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 24, 40, 44));
    link.focus();
    fireEvent.keyDown(link, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(tiles()[0]);
  });
});
