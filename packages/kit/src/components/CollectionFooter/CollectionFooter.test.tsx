import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { MenuHost } from '../Menu';
import type { ComponentType, MouseEvent, ReactElement } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { CollectionCount, countText, type CollectionCountProps } from './CollectionCount';
import { CollectionFooter, type CollectionFooterProps } from './CollectionFooter';
import * as examples from './CollectionFooter.examples';

// jsdom lays nothing out: a lane that holds a selection has the width a test gives it, and any other element has none.
// What a lane's content needs is the width of what is drawn in it: the count and Clear selection, and 120 px for each command button (a menu button takes 90).
const laneWidth = { current: 0 };
const lanes = (element: HTMLElement) => element.hasAttribute('data-ov-selecting');
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return lanes(this) ? laneWidth.current : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'scrollWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    if (!lanes(this)) {
      return 0;
    }

    const buttons = this.querySelectorAll('[data-ov-part="selection-actions"] > button');
    const menu =
      this.querySelector('[data-ov-part="selection-actions"] > button[aria-haspopup]') !== null;
    const lead =
      this.querySelector('[data-ov-cluster="lead"]')?.textContent.includes('item') === true
        ? 250
        : 150;
    return Math.max(laneWidth.current, lead + (menu ? 90 : buttons.length * 120));
  },
});

const count = (props: Partial<CollectionCountProps> = {}) => (
  <CollectionCount
    shown={89}
    total={{ kind: 'exact', value: 89 }}
    noun="item"
    plural="items"
    {...props}
  />
);

const text = (props: Partial<CollectionCountProps>) => {
  const { container, unmount } = render(count(props));
  const read = container.textContent;
  unmount();
  return read;
};

describe('CollectionCount', () => {
  describe('an exact total (design 13 N1)', () => {
    it('is the count and its noun when everything is shown', () => {
      expect(text({ shown: 89, total: { kind: 'exact', value: 89 } })).toBe('89 items');
    });

    it('is "N of M" and the plural of the total when the list is filtered', () => {
      expect(text({ shown: 12, total: { kind: 'exact', value: 89 } })).toBe('12 of 89 items');
      expect(text({ shown: 0, total: { kind: 'exact', value: 24 } })).toBe('0 of 24 items');
    });

    it('uses the singular for one, and for a total of one', () => {
      expect(text({ shown: 1, total: { kind: 'exact', value: 1 } })).toBe('1 item');
      expect(text({ shown: 0, total: { kind: 'exact', value: 1 } })).toBe('0 of 1 item');
      expect(text({ shown: 1, total: { kind: 'exact', value: 24 } })).toBe('1 of 24 items');
    });

    it('counts nothing as a plural, and groups thousands', () => {
      expect(text({ shown: 0, total: { kind: 'exact', value: 0 } })).toBe('0 items');
      expect(text({ shown: 5025, total: { kind: 'exact', value: 5025 } })).toBe('5,025 items');
      expect(text({ shown: 1000, total: { kind: 'exact', value: 5025 } })).toBe(
        '1,000 of 5,025 items',
      );
    });

    it('takes counts as decimal strings too, exactly, however large', () => {
      expect(text({ shown: '89', total: { kind: 'exact', value: '89' } })).toBe('89 items');
      expect(text({ shown: '12', total: { kind: 'exact', value: '9007199254740993' } })).toBe(
        '12 of 9,007,199,254,740,993 items',
      );
      // leading zeros are not part of the number
      expect(text({ shown: '007', total: { kind: 'exact', value: '007' } })).toBe('7 items');
    });
  });

  describe('a total that is not known yet (decision A10)', () => {
    it("says how many are loaded, in the mock's words, while the rest is on its way", () => {
      expect(text({ shown: 89, total: { kind: 'unknown' } })).toBe('89 items loaded');
      expect(text({ shown: 1, total: { kind: 'unknown' } })).toBe('1 item loaded');
      expect(text({ shown: 0, total: { kind: 'unknown' } })).toBe('0 items loaded');
      expect(text({ shown: 256, total: { kind: 'unknown', loaded: 256 } })).toBe(
        '256 items loaded',
      );
    });

    it('says how many are shown of how many are loaded when a search or a filter hides some', () => {
      expect(text({ shown: 50, total: { kind: 'unknown', loaded: 89 } })).toBe(
        '50 shown · 89 loaded',
      );
      expect(text({ shown: 0, total: { kind: 'unknown', loaded: 256 } })).toBe(
        '0 shown · 256 loaded',
      );
    });
  });

  describe('an estimated total', () => {
    it('says "About" and never a count as if it were exact', () => {
      expect(text({ shown: 120, total: { kind: 'estimate', value: 120 } })).toBe('About 120 items');
      expect(text({ shown: 50, total: { kind: 'estimate', value: 120 } })).toBe(
        '50 shown · About 120 items',
      );
      expect(text({ shown: 1, total: { kind: 'estimate', value: 1 } })).toBe('About 1 item');
    });
  });

  it('refuses a count that is not a non-negative whole number: a wrong count is worse than none', () => {
    for (const bad of [
      -1,
      1.5,
      Number.NaN,
      Number.POSITIVE_INFINITY,
      '',
      '1.5',
      '-3',
      '1e3',
      ' 4',
    ]) {
      expect(() => render(count({ shown: bad })), String(bad)).toThrow(TypeError);
    }

    expect(() => render(count({ total: { kind: 'exact', value: -2 } }))).toThrow(TypeError);
  });

  it('is one span, tabular and on one line, with nothing but the text in it', () => {
    const { container } = render(count());
    const span = container.firstElementChild as HTMLElement;
    expect(span.tagName).toBe('SPAN');
    expect(span.children).toHaveLength(0);
    expect(span.hasAttribute('role')).toBe(false);
    expect(countText(89, { kind: 'exact', value: 89 }, 'item', 'items')).toBe('89 items');
  });
});

const footer = (props: Partial<CollectionFooterProps> = {}) => (
  <CollectionFooter
    shown={89}
    total={{ kind: 'exact', value: 89 }}
    noun="item"
    plural="items"
    {...props}
  />
);

describe('CollectionFooter', () => {
  describe('the lane (design 13 G1 to G5)', () => {
    it('holds the count in its leading cluster, which is a live region', () => {
      render(footer());
      const status = screen.getByRole('status');
      expect(status.textContent).toBe('89 items');
      expect(status).toHaveProperty('dataset.ovCluster', 'lead');
    });

    it('is one lane in the order the design gives: count, then selection with its Clear; there is nothing else to say about a healthy collection', () => {
      const { container } = render(footer());
      const lane = container.firstElementChild as HTMLElement;
      expect(lane.children).toHaveLength(1);
      cleanup();
      const selected = render(footer({ selection: { count: 3, onClear: () => undefined } }));
      const chosen = (selected.container.firstElementChild as HTMLElement)
        .firstElementChild as HTMLElement;
      expect(within(chosen).getByRole('status').textContent).toBe('89 items3 selected');
      expect(
        [...(chosen.firstElementChild?.children ?? [])].map((child) => child.textContent),
      ).toEqual(['89 items', '3 selected']);
      expect([...chosen.children].map((child) => child.textContent)).toEqual([
        '89 items3 selected',
        'Clear selection',
      ]);
    });

    it('writes "N selected" and offers Clear only while something is selected, grouped like the count', () => {
      const onClear = () => undefined;
      const { rerender } = render(footer({ selection: { count: 0, onClear } }));
      expect(screen.queryByText(/selected/)).toBeNull();
      expect(screen.queryByRole('button')).toBeNull();
      rerender(footer({ selection: { count: 1200, onClear } }));
      expect(screen.getByText('1,200 selected')).toBeTruthy();
      expect(screen.getByRole('button', { name: 'Clear selection' })).toBeTruthy();
      rerender(footer());
      expect(screen.queryByText(/selected/)).toBeNull();
      expect(screen.queryByRole('button')).toBeNull();
    });

    it('hands the press of Clear selection to the caller with its event, so the caller can move the focus', () => {
      const pressed: Array<EventTarget | null> = [];
      const onClear = vi.fn((event: MouseEvent<HTMLButtonElement>) => {
        pressed.push(event.currentTarget);
      });
      render(footer({ selection: { count: 2, onClear } }));
      fireEvent.click(screen.getByRole('button', { name: 'Clear selection' }));
      expect(onClear).toHaveBeenCalledOnce();
      expect(pressed).toEqual([screen.getByRole('button', { name: 'Clear selection' })]);
    });

    it('draws a trailing cluster only when there is something ambient to say', () => {
      const { container, rerender } = render(footer());
      expect(container.querySelector('[data-ov-cluster="end"]')).toBeNull();
      rerender(footer({ hiddenColumns: { names: ['Node'] } }));
      expect(container.querySelector('[data-ov-cluster="end"]')).not.toBeNull();
    });

    it('is not a landmark, has no heading and carries no title', () => {
      const { container } = render(
        footer({
          selection: { count: 2, onClear: () => undefined },
          hiddenColumns: { names: ['Node'] },
        }),
      );
      for (const role of ['contentinfo', 'banner', 'navigation', 'heading', 'region']) {
        expect(screen.queryByRole(role), role).toBeNull();
      }

      expect(container.querySelector('[title], [style]')).toBeNull();
    });

    it('passes data attributes through, and nothing else', () => {
      const { container } = render(footer({ 'data-testid': 'lane' }));
      expect(container.firstElementChild?.getAttribute('data-testid')).toBe('lane');
    });
  });

  describe('the commands of the selection', () => {
    const actions = [
      { id: 'copy', label: 'Copy names', icon: 'copy', onSelect: () => undefined },
      {
        id: 'delete',
        label: 'Delete selected',
        icon: 'trash',
        tone: 'danger',
        onSelect: () => undefined,
      },
    ] as const;

    it('draws them in a named group at the end of the lane while something is selected, after the notes, outside the live region', () => {
      const { container } = render(
        footer({
          hiddenColumns: { names: ['Node'] },
          status: { text: 'Refreshing…' },
          selection: { count: 4, onClear: () => undefined, actions },
        }),
      );
      const group = screen.getByRole('group', { name: 'Selection actions' });
      expect([...group.children].map((child) => child.textContent)).toEqual([
        'Copy names',
        'Delete selected',
      ]);
      const end = group.closest('[data-ov-cluster="end"]');
      expect([...(end?.children ?? [])].map((child) => child.textContent)).toEqual([
        'Refreshing…',
        'Copy namesDelete selected',
      ]);
      expect(group.closest('[role="status"]')).toBeNull();
      expect(container.querySelectorAll('[data-ov-cluster="end"]')).toHaveLength(1);
    });

    it('draws none of them, and no trailing cluster, when nothing is selected', () => {
      const { container, rerender } = render(
        footer({ selection: { count: 0, onClear: () => undefined, actions } }),
      );
      expect(screen.queryByRole('group')).toBeNull();
      expect(screen.queryByRole('button')).toBeNull();
      expect(container.querySelector('[data-ov-cluster="end"]')).toBeNull();
      rerender(footer({ selection: { count: 1, onClear: () => undefined } }));
      expect(container.querySelector('[data-ov-cluster="end"]')).toBeNull();
    });

    it('stays a lane of the same height: the commands are the row-size buttons the lane has room for', () => {
      render(footer({ selection: { count: 2, onClear: () => undefined, actions } }));
      for (const name of ['Clear selection', 'Copy names', 'Delete selected']) {
        expect(screen.getByRole('button', { name }).getAttribute('data-ov-size'), name).toBe('row');
      }
    });

    it('runs a command on a press, and keeps an unavailable one focusable, with its reason as its description and its tip', () => {
      const onSelect = vi.fn();
      const blocked = vi.fn();
      render(
        footer({
          selection: {
            count: 2,
            onClear: () => undefined,
            actions: [
              { id: 'copy', label: 'Copy names', onSelect },
              {
                id: 'delete',
                label: 'Delete selected',
                disabledReason: 'Select rows again.',
                onSelect: blocked,
              },
            ],
          },
        }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'Copy names' }));
      expect(onSelect).toHaveBeenCalledOnce();
      const unavailable = screen.getByRole('button', { name: 'Delete selected' });
      expect(
        document.getElementById(unavailable.getAttribute('aria-describedby') ?? '')?.textContent,
      ).toBe('Select rows again.');
      expect(unavailable.getAttribute('data-ov-tip')).toBe('Select rows again.');
      fireEvent.click(unavailable);
      expect(blocked).not.toHaveBeenCalled();
    });

    describe('in a lane that cannot hold them', () => {
      const many = (n: number) =>
        Array.from({ length: n }, (_, index) => ({
          id: `a${String(index)}`,
          label: `Command ${String(index)}`,
          onSelect: () => undefined,
        }));
      const lane = (n: number) => (
        <MenuHost menus={{}}>
          {footer({ selection: { count: 1, onClear: () => undefined, actions: many(n) } })}
        </MenuHost>
      );

      afterEach(() => {
        laneWidth.current = 0;
      });

      it('are one Actions menu: the lane keeps its one line, and each command is an item with its reason', () => {
        laneWidth.current = 400;
        const onSelect = vi.fn();
        render(
          <MenuHost menus={{}}>
            {footer({
              selection: {
                count: 3,
                onClear: () => undefined,
                actions: [
                  { id: 'copy', label: 'Copy names', icon: 'copy', onSelect },
                  {
                    id: 'delete',
                    label: 'Delete selected',
                    tone: 'danger',
                    disabledReason: 'Select rows again.',
                    onSelect: () => undefined,
                  },
                ],
              },
            })}
          </MenuHost>,
        );
        expect(screen.queryByRole('button', { name: 'Copy names' })).toBeNull();
        const trigger = within(screen.getByRole('group', { name: 'Selection actions' })).getByRole(
          'button',
          { name: 'Actions' },
        );
        expect(trigger.getAttribute('data-ov-size')).toBe('row');
        fireEvent.keyDown(trigger, { key: 'ArrowDown' });
        const items = screen.getAllByRole('menuitem');
        expect(items.map((item) => item.textContent)).toEqual(
          expect.arrayContaining([
            expect.stringContaining('Copy names'),
            expect.stringContaining('Delete selected'),
          ]),
        );
        expect(items[1]?.getAttribute('aria-disabled')).toBe('true');
        fireEvent.click(screen.getByRole('menuitem', { name: /Copy names/ }));
        expect(onSelect).toHaveBeenCalledOnce();
      });

      it('go by what fits, not by a width: two commands are buttons at 700 px, four are a menu', () => {
        laneWidth.current = 700;
        const { unmount } = render(lane(2));
        expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual([
          'Clear selection',
          'Command 0',
          'Command 1',
        ]);
        unmount();
        render(lane(4));
        expect(screen.queryByRole('button', { name: 'Command 0' })).toBeNull();
        expect(screen.getByRole('button', { name: 'Actions' })).toBeTruthy();
      });

      it('are buttons again once the lane is a little wider than they needed, and at that width only: a lane at the edge does not flip', () => {
        const watchers = new Set<() => void>();
        vi.stubGlobal(
          'ResizeObserver',
          vi.fn(function observer(callback: () => void) {
            return {
              observe: () => {
                watchers.add(callback);
              },
              unobserve: () => undefined,
              disconnect: () => {
                watchers.delete(callback);
              },
            };
          }),
        );
        const resize = (width: number) => {
          act(() => {
            laneWidth.current = width;
            for (const watcher of watchers) {
              watcher();
            }
          });
        };

        try {
          laneWidth.current = 600;
          render(lane(4));
          expect(screen.getByRole('button', { name: 'Actions' })).toBeTruthy();
          // They needed 730 px (250 and four times 120), and 8 px more are asked before they come back.
          resize(735);
          expect(screen.getByRole('button', { name: 'Actions' })).toBeTruthy();
          resize(738);
          expect(screen.getByRole('button', { name: 'Command 0' })).toBeTruthy();
          expect(screen.queryByRole('button', { name: 'Actions' })).toBeNull();
          // One threshold both ways, so the lane does not flip at the edge: the same 738 px that brought the buttons back takes them away.
          resize(731);
          expect(screen.getByRole('button', { name: 'Actions' })).toBeTruthy();
          resize(740);
          expect(screen.getByRole('button', { name: 'Command 0' })).toBeTruthy();
        } finally {
          vi.unstubAllGlobals();
        }
      });

      it('are measured again when what shares the lane changes: a count that is gone leaves room for the buttons', () => {
        laneWidth.current = 450;
        const selection = { count: 1, onClear: () => undefined, actions: many(2) };
        const { rerender } = render(footer({ selection }));
        // 250 for the count and Clear selection, and two commands: 490 px, so the lane holds a menu.
        expect(screen.getByRole('button', { name: 'Actions' })).toBeTruthy();
        rerender(footer({ selection, withoutCount: true }));
        expect(screen.getByRole('button', { name: 'Command 0' })).toBeTruthy();
        expect(screen.queryByRole('button', { name: 'Actions' })).toBeNull();
      });

      it('keep the focus in the group when they change representation, and leave focus elsewhere where it is', () => {
        laneWidth.current = 700;
        const { rerender } = render(
          <>
            <input aria-label="Search" />
            {lane(2)}
          </>,
        );
        screen.getByRole('button', { name: 'Command 0' }).focus();
        rerender(
          <>
            <input aria-label="Search" />
            {lane(5)}
          </>,
        );
        expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Actions' }));
        rerender(
          <>
            <input aria-label="Search" />
            {lane(2)}
          </>,
        );
        expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Command 0' }));

        screen.getByRole('textbox', { name: 'Search' }).focus();
        rerender(
          <>
            <input aria-label="Search" />
            {lane(5)}
          </>,
        );
        expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Search' }));
      });

      it('keeps an open menu open while its commands dim, wake and change words, and runs only what is available then', () => {
        laneWidth.current = 400;
        const stale = vi.fn();
        const onSelect = vi.fn();
        const actions = (label: string, disabledReason?: string, run = stale) => [
          { id: 'copy', label, disabledReason, onSelect: run },
          { id: 'delete', label: 'Delete selected', onSelect: () => undefined },
        ];
        const view = (next: ReturnType<typeof actions>) => (
          <MenuHost menus={{}}>
            {footer({ selection: { count: 2, onClear: () => undefined, actions: next } })}
          </MenuHost>
        );
        const { rerender } = render(view(actions('Copy names')));
        const trigger = screen.getByRole('button', { name: 'Actions' });
        fireEvent.keyDown(trigger, { key: 'ArrowDown' });
        const menu = screen.getByRole('menu');

        rerender(view(actions('Copy names', 'Select rows again.')));
        expect(screen.getByRole('menu')).toBe(menu);
        const dimmed = screen.getByRole('menuitem', { name: 'Copy names' });
        expect(dimmed.getAttribute('aria-disabled')).toBe('true');
        fireEvent.click(dimmed);
        expect(stale).not.toHaveBeenCalled();

        rerender(view(actions('Copy 2 names', undefined, onSelect)));
        expect(screen.getByRole('menu')).toBe(menu);
        expect(screen.getByRole('button', { name: 'Actions' })).toBe(trigger);
        fireEvent.click(screen.getByRole('menuitem', { name: 'Copy 2 names' }));
        expect(onSelect).toHaveBeenCalledOnce();
        expect(stale).not.toHaveBeenCalled();
        expect(screen.queryByRole('menu')).toBeNull();
      });

      it.each([
        ['the selection ends', { count: 0 }, 1],
        ['only the commands end', { count: 2 }, 0],
      ])('gives the focus of an open menu on when %s', (_, next, lost) => {
        laneWidth.current = 400;
        const onFocusLost = vi.fn();
        const base = { count: 2, onClear: () => undefined, onFocusLost, actions: many(2) };
        const view = (selection: CollectionFooterProps['selection']) => (
          <MenuHost menus={{}}>{footer({ selection })}</MenuHost>
        );
        const { rerender } = render(view(base));
        screen.getByRole('button', { name: 'Actions' }).focus();
        fireEvent.keyDown(document.activeElement!, { key: 'ArrowDown' });
        expect(document.activeElement).toBe(screen.getAllByRole('menuitem')[0]);
        rerender(view({ ...base, ...next, actions: lost === 1 ? base.actions : [] }));
        expect(screen.queryByRole('menu')).toBeNull();
        expect(onFocusLost).toHaveBeenCalledTimes(lost);
        if (lost === 0) {
          expect(document.activeElement).toBe(
            screen.getByRole('button', { name: 'Clear selection' }),
          );
        }
      });

      it('closes an open menu when the lane takes another width, which would leave it standing away from its button', () => {
        const watchers = new Set<() => void>();
        vi.stubGlobal(
          'ResizeObserver',
          vi.fn(function observer(callback: () => void) {
            return {
              observe: () => watchers.add(callback),
              unobserve: () => undefined,
              disconnect: () => watchers.delete(callback),
            };
          }),
        );
        try {
          laneWidth.current = 400;
          render(lane(3));
          fireEvent.keyDown(screen.getByRole('button', { name: 'Actions' }), { key: 'ArrowDown' });
          act(() => {
            laneWidth.current = 1000;
            for (const watcher of watchers) {
              watcher();
            }
          });
          expect(screen.queryByRole('menu')).toBeNull();
          expect(screen.getByRole('button', { name: 'Command 0' })).toBeTruthy();
        } finally {
          vi.unstubAllGlobals();
        }
      });

      it('are measured again when the commands change: three more need more room', () => {
        laneWidth.current = 700;
        const { rerender } = render(lane(2));
        expect(screen.getByRole('button', { name: 'Command 0' })).toBeTruthy();
        rerender(lane(5));
        expect(screen.getByRole('button', { name: 'Actions' })).toBeTruthy();
        rerender(lane(2));
        expect(screen.getByRole('button', { name: 'Command 0' })).toBeTruthy();
      });
    });
  });

  describe('the focus when the selection ends', () => {
    const base = {
      count: 2,
      onClear: () => undefined,
      actions: [{ id: 'copy', label: 'Copy names', onSelect: () => undefined }],
    } as const;

    it('is handed to the caller when the focus was on a command that left with the selection, and nothing took it', () => {
      const onFocusLost = vi.fn();
      const { container, rerender } = render(footer({ selection: { ...base, onFocusLost } }));
      screen.getByRole('button', { name: 'Copy names' }).focus();
      rerender(footer({ selection: { ...base, count: 0, onFocusLost } }));
      expect(onFocusLost).toHaveBeenCalledExactlyOnceWith(container.firstElementChild);
    });

    it('is handed over for Clear selection as well when it is not answered by moving the focus, and not twice for one end', () => {
      const onFocusLost = vi.fn();
      const { rerender } = render(footer({ selection: { ...base, onFocusLost } }));
      screen.getByRole('button', { name: 'Clear selection' }).focus();
      rerender(footer({ selection: { ...base, count: 0, onFocusLost } }));
      rerender(footer({ selection: { ...base, count: 0, onFocusLost } }));
      expect(onFocusLost).toHaveBeenCalledOnce();
    });

    it('is not handed over when the focus was elsewhere, or when something took it', () => {
      const onFocusLost = vi.fn();
      const { rerender } = render(
        <>
          <input aria-label="Search" />
          {footer({ selection: { ...base, onFocusLost } })}
        </>,
      );
      rerender(
        <>
          <input aria-label="Search" />
          {footer({ selection: { ...base, count: 0, onFocusLost } })}
        </>,
      );
      expect(onFocusLost).not.toHaveBeenCalled();

      rerender(
        <>
          <input aria-label="Search" />
          {footer({ selection: { ...base, onFocusLost } })}
        </>,
      );
      screen.getByRole('button', { name: 'Copy names' }).focus();
      screen.getByRole('textbox', { name: 'Search' }).focus();
      rerender(
        <>
          <input aria-label="Search" />
          {footer({ selection: { ...base, count: 0, onFocusLost } })}
        </>,
      );
      expect(onFocusLost).not.toHaveBeenCalled();
    });
  });

  describe('a collection with no count', () => {
    it('draws the selection and no count', () => {
      render(
        footer({
          withoutCount: true,
          shown: 0,
          total: { kind: 'unknown' },
          selection: { count: 2, onClear: () => undefined },
        }),
      );
      expect(screen.getByRole('status').textContent).toBe('2 selected');
    });
  });

  describe("hidden columns (the mock's width note)", () => {
    it('says how many columns the width dropped, in the trailing cluster, and names them in its tip', () => {
      render(footer({ hiddenColumns: { names: ['Node', 'IP'] } }));
      const note = screen.getByText('2 columns hidden at this width');
      expect(note.getAttribute('data-ov-tip')).toBe(
        'Node, IP fit a wider list. Choose them in Columns.',
      );
      expect(note.closest('[data-ov-cluster="end"]')).not.toBeNull();
    });

    it('uses the singular for one column and says nothing for none', () => {
      const { rerender } = render(footer({ hiddenColumns: { names: ['Node'] } }));
      expect(screen.getByText('1 column hidden at this width').getAttribute('data-ov-tip')).toBe(
        'Node fits a wider list. Choose it in Columns.',
      );
      rerender(footer({ hiddenColumns: { names: [] } }));
      expect(screen.queryByText(/hidden at this width/)).toBeNull();
    });
  });

  it('leaves out the width note while rows are selected, so that the state of the data keeps the room', () => {
    const { rerender } = render(
      footer({
        hiddenColumns: { names: ['Node'] },
        status: { text: 'Some selected rows are hidden.' },
        selection: { count: 2, onClear: () => undefined },
      }),
    );
    expect(screen.queryByText(/hidden at this width/)).toBeNull();
    expect(screen.getByText('Some selected rows are hidden.')).toBeTruthy();
    rerender(
      footer({
        hiddenColumns: { names: ['Node'] },
        status: { text: 'Some selected rows are hidden.' },
        selection: { count: 0, onClear: () => undefined },
      }),
    );
    expect(screen.getByText('1 column hidden at this width')).toBeTruthy();
  });

  describe("the status of the data (the mock's `status`)", () => {
    it('says "Refreshing…" or "Updated just now" at the end of the lane, after the width note, and is not a live region', () => {
      render(
        footer({ hiddenColumns: { names: ['Node'] }, status: { text: 'Refreshing…', busy: true } }),
      );
      const status = screen.getByText('Refreshing…');
      const end = status.closest('[data-ov-cluster="end"]');
      expect(end).not.toBeNull();
      expect([...(end?.children ?? [])].map((child) => child.textContent)).toEqual([
        '1 column hidden at this width',
        'Refreshing…',
      ]);
      // The count is the lane's one live region: the page's operation slot announces the refresh, so it is not said twice.
      expect(status.closest('[role="status"], [aria-live]')).toBeNull();
      expect(screen.getAllByRole('status')).toHaveLength(1);
    });

    it('says its words in its tip too, for the lane that cuts them short', () => {
      render(footer({ status: { text: 'Some selected rows are hidden.' } }));
      expect(screen.getByText('Some selected rows are hidden.').getAttribute('data-ov-tip')).toBe(
        'Some selected rows are hidden.',
      );
    });

    it('marks work under way as busy, and says nothing for words that are empty', () => {
      const { container, rerender } = render(
        footer({ status: { text: 'Refreshing…', busy: true } }),
      );
      expect(screen.getByText('Refreshing…').getAttribute('aria-busy')).toBe('true');
      rerender(footer({ status: { text: 'Updated just now' } }));
      expect(screen.getByText('Updated just now').hasAttribute('aria-busy')).toBe(false);
      rerender(footer({ status: { text: ' ' } }));
      expect(container.querySelector('[data-ov-cluster="end"]')).toBeNull();
    });
  });

  describe('the count it shows', () => {
    it('is the count of the collection, in every wording', () => {
      const { rerender } = render(footer({ shown: 12, total: { kind: 'exact', value: 89 } }));
      expect(screen.getByRole('status').textContent).toBe('12 of 89 items');
      rerender(footer({ shown: 89, total: { kind: 'unknown' } }));
      expect(screen.getByRole('status').textContent).toBe('89 items loaded');
      rerender(footer({ shown: 50, total: { kind: 'unknown', loaded: 89 } }));
      expect(screen.getByRole('status').textContent).toBe('50 shown · 89 loaded');
    });
  });

  it('is the same few elements however much it says', () => {
    const elements = (element: ReactElement) => {
      const { container, unmount } = render(element);
      const total = container.querySelectorAll('*').length;
      unmount();
      return total;
    };

    // lane, start, cluster, count
    expect(elements(footer())).toBe(4);
    // + selected, + Clear selection (button and its label)
    expect(elements(footer({ selection: { count: 3, onClear: () => undefined } }))).toBeGreaterThan(
      4,
    );
  });
});

describe('the examples of CollectionFooter', () => {
  const entries = Object.entries(examples) as Array<[string, ComponentType]>;

  it('has an example for every wording of the count and for each ambient item', () => {
    expect(entries.map(([name]) => name).sort()).toEqual(
      [
        'Default',
        'Estimated',
        'Filtered',
        'HiddenColumns',
        'Loaded',
        'LoadedAndFiltered',
        'Refreshing',
        'Selected',
        'SelectedWithActions',
        'SelectedWithActionsAndStatus',
        'SelectedWithManyActions',
        'SelectedWithoutCount',
        'StatusWithHiddenColumns',
        'Updated',
      ].sort(),
    );
  });

  for (const [name, Example] of entries) {
    it(`renders ${name} with no title and no inline style`, () => {
      const { container } = render(<Example />);
      expect(container.textContent).not.toBe('');
      expect(container.querySelector('[title], [style]')).toBeNull();
    });
  }
});

const css = await readFile(path.join(import.meta.dirname, 'CollectionFooter.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the CollectionFooter stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it("is the mock's lane: one flex line, 12/16 muted tabular type, an 8 px block and a 12 px inline inset, a 1 px subtle separator on top, 33 px with it", () => {
    const root = rule('.root');
    expect(root.display).toBe('flex');
    expect(root['flex-wrap']).toBe('wrap');
    expect(root['align-items']).toBe('center');
    expect(root['justify-content']).toBe('space-between');
    expect(root.gap).toBe('var(--ov-spacing-12)');
    expect(root['min-height']).toBe('33px');
    expect(root.padding).toBe('var(--ov-spacing-4) var(--ov-spacing-12)');
    expect(root['border-top']).toBe('1px solid var(--ov-border-subtle)');
    expect(root.color).toBe('var(--ov-fg-muted)');
    expect(root['font-size']).toBe('var(--ov-fs-12)');
    expect(root['line-height']).toBe('var(--ov-lh-16)');
    expect(root['font-variant-numeric']).toBe('tabular-nums');
    expect(root['white-space']).toBe('nowrap');
    expect(root['box-sizing']).toBe('border-box');
  });

  it('keeps one line while it holds a selection, the count and Clear selection whole and the notes the ones to give way', () => {
    expect(rule('.root[data-ov-selecting]')['flex-wrap']).toBe('nowrap');
    expect(rule('.root[data-ov-selecting] > .start').flex).toBe('none');
    expect(rule('.note')).toMatchObject({
      'min-width': '0',
      overflow: 'hidden',
      'text-overflow': 'ellipsis',
    });
    expect(rule('.actions').flex).toBe('none');
  });

  it("draws the selection count in the text colour and Clear selection quiet, in the lane's size, 4 px from the count so that its text is 12 px away", () => {
    expect(rule('.selected').color).toBe('var(--ov-fg)');
    expect(rule('.clear > button')).toMatchObject({
      '--_fg': 'var(--ov-fg-muted)',
      'font-size': 'var(--ov-fs-12)',
    });
    expect(rule('.start')).toMatchObject({ display: 'inline-flex', gap: 'var(--ov-spacing-4)' });
    expect(rule('.actions > button')['font-size']).toBe('var(--ov-fs-12)');
  });

  it('keeps the clusters 12 px apart inside, and pushes the trailing one to the end', () => {
    expect(rule('.cluster')).toMatchObject({
      display: 'inline-flex',
      'align-items': 'center',
      gap: 'var(--ov-spacing-12)',
      'min-width': '0',
    });
    expect(rule(".cluster[data-ov-cluster='end']")['margin-inline-start']).toBe('auto');
  });

  it('draws a plain number in the plain weight: the footer has no emphasis of its own (G1)', () => {
    const declared = new Set(cssRules(css).flatMap((entry) => Object.values(entry.declarations)));
    expect(declared.has('600')).toBe(false);
    expect(declared.has('bold')).toBe(false);
  });

  it('uses only tokens for colour and type, and no hex colour', () => {
    expect(css).not.toMatch(/#[0-9a-fA-F]{3,8}\b/);
    expect(css).not.toMatch(/!important/);
  });
});
