import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SearchField } from '../SearchField';
import type { ListFilterBarField } from './ListFilterBar';
import { ListFilterInspector } from './ListFilterInspector';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const running = () => ({ rules: [{ op: 'anyOf' as const, values: [{ label: 'Running' }] }] });

function Harness({
  fields,
  pending,
  renderEditor = () => <div>editor</div>,
  onRemoveField = () => undefined,
  startOpen = false,
  onClose,
}: {
  readonly fields: readonly ListFilterBarField[];
  readonly pending?: boolean;
  readonly renderEditor?: (id: string) => React.ReactNode;
  readonly onRemoveField?: (id: string) => void;
  readonly startOpen?: boolean;
  readonly onClose?: () => void;
}) {
  const [container, setContainer] = useState<HTMLElement | null>(null);
  const [open, setOpen] = useState(startOpen);
  const [pinned, setPinned] = useState<readonly string[]>(['state']);
  return (
    <>
      <ListFilterInspector
        label="Filters bar"
        search={<SearchField label="Search items" value="" onValueChange={() => undefined} />}
        fields={fields}
        pinned={pinned}
        onPinnedChange={setPinned}
        renderEditor={renderEditor}
        onRemoveField={onRemoveField}
        onClear={() => undefined}
        pending={pending}
        container={container}
        open={open}
        onOpen={() => {
          setOpen(true);
        }}
        onClose={() => {
          onClose?.();
          setOpen(false);
        }}
        summary="3 items"
      />
      <aside ref={setContainer} data-testid="dock" />
    </>
  );
}

const SMALL: readonly ListFilterBarField[] = [
  { id: 'state', label: 'State' },
  { id: 'node', label: 'Node', readSelection: running },
];
const MANY: readonly ListFilterBarField[] = Array.from({ length: 60 }, (_, index) => ({
  id: `f${index}`,
  label: `Field ${index}`,
}));
const applied = (count: number): readonly ListFilterBarField[] =>
  MANY.slice(0, count).map((field) => ({ ...field, readSelection: running }));

/** The lane (after the Filter command) is `width()` wide; its two measures are the least chip and the widest "+n". */
function mockLane(width: () => number) {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function box(
    this: HTMLElement,
  ) {
    if (this.previousElementSibling?.getAttribute('data-ov-part') === 'add-filter') {
      return new DOMRect(0, 0, width(), 28);
    }

    if (
      this.parentElement?.previousElementSibling?.getAttribute('data-ov-part') !== 'add-filter' ||
      this.tagName !== 'SPAN'
    ) {
      return new DOMRect();
    }

    return new DOMRect(0, 0, this.dataset.count === undefined ? 143 : 34, 0);
  });
}

const chips = () =>
  screen.getByRole('group', { name: 'Filters bar' }).querySelectorAll('[data-ov-chip]');
const overflow = () =>
  screen.getByRole('group', { name: 'Filters bar' }).querySelector('[data-ov-overflow]')
    ?.textContent ?? null;

describe('ListFilterInspector', () => {
  it('heads its groups one level under the heading of the page it is docked beside', () => {
    render(<Harness fields={SMALL} startOpen />);
    const titles = within(screen.getByTestId('dock'))
      .getAllByRole('heading', { level: 2 })
      .map((heading) => heading.textContent);
    expect(titles).toEqual(['Quick filtersCustomize', 'Conditions · 1']);
  });

  it('draws nothing in the container until opened, then creates editors only for expanded fields', () => {
    const renderEditor = vi.fn((id: string) => <div>{`editor ${id}`}</div>);
    render(<Harness fields={SMALL} renderEditor={renderEditor} />);
    const dock = screen.getByTestId('dock');
    expect(dock.childElementCount).toBe(0);
    fireEvent.click(screen.getByRole('button', { name: 'Add filter' }));
    expect(within(dock).getByRole('dialog', { name: 'Filter fields' })).toBeTruthy();
    expect(renderEditor).not.toHaveBeenCalled();
    fireEvent.click(within(dock).getByRole('button', { name: /^State/ }));
    fireEvent.click(within(dock).getByRole('button', { name: /^Node/ }));
    expect(screen.getByText('editor state')).toBeTruthy();
    expect(screen.getByText('editor node')).toBeTruthy();
  });

  it('shows chips for applied fields only and opens the field from a chip without closing', () => {
    render(<Harness fields={SMALL} />);
    const lane = screen.getByRole('group', { name: 'Filters bar' });
    const chips = lane.querySelectorAll('button[data-ov-filter-field]');
    expect(Array.from(chips, (chip) => (chip as HTMLElement).dataset.ovFilterField)).toEqual([
      'node',
    ]);
    fireEvent.click(chips[0]!);
    expect(screen.getByText('editor')).toBeTruthy();
    fireEvent.click(lane.querySelector('button[data-ov-filter-field="node"]')!);
    expect(screen.getByRole('dialog', { name: 'Filter fields' })).toBeTruthy();
  });

  it('removes from a chip and moves focus off the removed chip', () => {
    const onRemoveField = vi.fn();
    render(<Harness fields={SMALL} onRemoveField={onRemoveField} />);
    fireEvent.click(screen.getByRole('button', { name: 'Remove Node filter' }));
    expect(onRemoveField).toHaveBeenCalledWith('node');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Add filter' }));
  });

  it('closes on Escape and returns focus to the Filter toggle', () => {
    const onClose = vi.fn();
    render(<Harness fields={SMALL} startOpen onClose={onClose} />);
    fireEvent.keyDown(screen.getByRole('dialog', { name: 'Filter fields' }), { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Add filter' }));
  });

  it('does not open while pending and closes an open inspector when pending starts', () => {
    const onClose = vi.fn();
    render(<Harness fields={SMALL} pending />);
    const toggle = screen.getByRole('button', { name: 'Add filter' });
    expect(toggle.getAttribute('aria-disabled')).toBe('true');
    fireEvent.click(toggle);
    expect(screen.queryByRole('dialog')).toBeNull();
    cleanup();
    render(<Harness fields={SMALL} startOpen pending onClose={onClose} />);
    expect(onClose).toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('folds a long catalog behind Add condition until opened or searched', () => {
    render(<Harness fields={MANY} startOpen />);
    expect(screen.queryByRole('button', { name: 'Field 59' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /^Add condition/ }));
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Field 0' }));
    expect(screen.getByRole('button', { name: 'Field 59' })).toBeTruthy();
  });

  it('keeps keyboard focus when an unpinned field moves into the folded catalog', () => {
    render(<Harness fields={[...SMALL, ...MANY]} startOpen />);
    fireEvent.click(screen.getByRole('button', { name: 'Unpin State from quick filters' }));
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'State' }));
  });

  it('searches pin choices and lets an applied chip leave customization for its own editor', () => {
    const fields = [...SMALL, ...MANY];
    render(<Harness fields={fields} startOpen />);
    fireEvent.click(screen.getByRole('button', { name: 'Customize' }));
    const find = screen.getByRole('searchbox', { name: 'Search filter fields' });
    fireEvent.change(find, { target: { value: 'Node' } });
    expect(screen.getAllByRole('checkbox')).toHaveLength(1);
    fireEvent.click(screen.getByRole('checkbox', { name: 'Node' }));
    fireEvent.click(
      within(screen.getByRole('group', { name: 'Filters bar' })).getByRole('button', {
        name: 'Node Running',
      }),
    );
    expect(screen.getByText('editor')).toBeTruthy();
    expect(document.activeElement).toBe(
      screen.getByRole('button', { name: 'Node Running', expanded: true }),
    );
  });

  it('keeps ten applied conditions discoverable when the remaining fields are folded', () => {
    const fields = MANY.map((field, index) =>
      index < 10 ? { ...field, readSelection: running } : field,
    );
    render(<Harness fields={fields} startOpen />);
    const panel = within(screen.getByRole('dialog'));
    expect(panel.getAllByRole('button', { name: /Running$/ })).toHaveLength(10);
    fireEvent.click(panel.getByRole('button', { name: 'Field 9 Running' }));
    expect(panel.getByText('editor')).toBeTruthy();
    expect(panel.queryByRole('button', { name: 'Field 10' })).toBeNull();
  });

  it.each([
    // A chip takes 143 px at the least and "+n" 34 px (the gap is 0 in jsdom).
    { lane: 320, filters: 2, named: 2, more: null },
    { lane: 250, filters: 2, named: 1, more: '+1' },
    { lane: 340, filters: 4, named: 2, more: '+2' },
    { lane: 100, filters: 2, named: 1, more: '+1' },
    { lane: 100, filters: 1, named: 1, more: null },
    { lane: 600, filters: 4, named: 4, more: null },
  ])(
    'names $named of $filters filters in a lane $lane px wide',
    ({ lane, filters, named, more }) => {
      mockLane(() => lane);
      render(<Harness fields={applied(filters)} />);
      expect(chips()).toHaveLength(named);
      expect(overflow()).toBe(more);
    },
  );

  it('names more filters when the lane grows, and keeps one when it shrinks to nothing', () => {
    let lane = 250;
    let resize = () => undefined as void;
    mockLane(() => lane);
    vi.stubGlobal(
      'ResizeObserver',
      class {
        readonly observe = vi.fn();
        readonly disconnect = vi.fn();

        constructor(callback: () => void) {
          resize = callback;
        }
      },
    );
    render(<Harness fields={applied(3)} />);
    expect([chips().length, overflow()]).toEqual([1, '+2']);
    lane = 500;
    act(resize);
    expect([chips().length, overflow()]).toEqual([3, null]);
    lane = 0;
    act(resize);
    expect([chips().length, overflow()]).toEqual([1, '+2']);
  });

  it('fits the chips again when a filter is added to a full lane', () => {
    mockLane(() => 310);
    const view = render(<Harness fields={applied(2)} />);
    view.rerender(<Harness fields={applied(3)} />);
    expect([chips().length, overflow()]).toEqual([1, '+2']);
  });

  it.each([
    { lane: 600, filters: 3, named: 3, more: null },
    { lane: 340, filters: 4, named: 2, more: '+2' },
    // Nothing fits: the count on Filter says it, and the open inspector shows each. No "+n" on its own.
    { lane: 100, filters: 2, named: 0, more: null },
    { lane: 100, filters: 1, named: 0, more: null },
  ])(
    'with the inspector open names $named of $filters filters in a lane $lane px wide',
    ({ lane, filters, named, more }) => {
      mockLane(() => lane);
      render(<Harness fields={applied(filters)} startOpen />);
      expect([chips().length, overflow()]).toEqual([named, more]);
    },
  );

  it('keeps its one line while the inspector is open, however many filters are ticked, and lays out again when it closes', () => {
    mockLane(() => 100);
    const some = (count: number) =>
      MANY.slice(0, 3).map((field, index) =>
        index < count ? { ...field, readSelection: running } : field,
      );
    const view = render(<Harness fields={some(0)} startOpen />);
    const toggle = screen.getByRole('button', { name: 'Add filter' });
    const lane = () => screen.getByRole('group', { name: 'Filters bar' });
    // What decides where the toolbar wraps and how wide its search is: the lane's floor and the parts of the Filter command.
    const room = () => [
      lane().hasAttribute('data-ov-open'),
      lane().querySelector('[data-ov-floor]')?.getAttribute('data-ov-floor') ?? null,
      toggle.childElementCount,
    ];
    const open = room();
    expect(open.slice(0, 2)).toEqual([true, null]);
    for (const count of [1, 2, 3, 0, 2]) {
      view.rerender(<Harness fields={some(count)} startOpen />);
      expect(room(), `${count} ticked`).toEqual(open);
    }

    fireEvent.click(screen.getByRole('button', { name: 'Close filter fields' }));
    expect(room().slice(0, 2)).toEqual([false, 'more']);
    expect([chips().length, overflow()]).toEqual([1, '+1']);
  });

  it('gives Filter the focus of a chip or "+n" that folds away, and takes no focus from elsewhere', () => {
    let lane = 600;
    let resize = () => undefined as void;
    mockLane(() => lane);
    vi.stubGlobal(
      'ResizeObserver',
      class {
        readonly observe = vi.fn();
        readonly disconnect = vi.fn();

        constructor(callback: () => void) {
          resize = callback;
        }
      },
    );
    render(<Harness fields={applied(3)} />);
    const toggle = screen.getByRole('button', { name: 'Add filter' });
    const last = () =>
      chips()[chips().length - 1]!.querySelector<HTMLButtonElement>(
        'button[data-ov-filter-field]',
      )!;
    const fit = (width: number) => {
      lane = width;
      act(resize);
    };

    act(() => {
      last().focus();
    });
    fit(250);
    expect(document.activeElement).toBe(toggle);
    act(() => {
      screen
        .getByRole('group', { name: 'Filters bar' })
        .querySelector<HTMLButtonElement>('[data-ov-overflow]')!
        .focus();
    });
    fit(600);
    expect(document.activeElement).toBe(toggle);
    act(() => {
      last().focus();
      last().blur();
    });
    fit(250);
    expect(document.activeElement).toBe(document.body);
  });

  it('redraws the lane within the resize observation, before the frame is painted', () => {
    let lane = 250;
    let resize = () => undefined as void;
    mockLane(() => lane);
    vi.stubGlobal(
      'ResizeObserver',
      class {
        readonly observe = vi.fn();
        readonly disconnect = vi.fn();

        constructor(callback: () => void) {
          resize = callback;
        }
      },
    );
    render(<Harness fields={applied(3)} />);
    lane = 500;
    resize();
    expect(chips()).toHaveLength(3);
  });

  it('searches the whole catalog, including quick filters, and reports an empty result', () => {
    render(<Harness fields={[...SMALL, ...MANY]} startOpen />);
    const find = screen.getByRole('searchbox', { name: 'Search filter fields' });
    fireEvent.change(find, { target: { value: 'state' } });
    expect(screen.getByRole('button', { name: /^State/ })).toBeTruthy();
    fireEvent.change(find, { target: { value: 'zzz' } });
    expect(screen.getByText('No matching filter fields')).toBeTruthy();
  });
});
