import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SearchField } from '../SearchField';
import type { ListFilterBarField } from './ListFilterBar';
import { ListFilterInspector } from './ListFilterInspector';

afterEach(cleanup);

const running = () => ({ rules: [{ op: 'anyOf' as const, values: [{ label: 'Running' }] }] });

function Harness({ fields, pending, renderEditor = () => <div>editor</div>, onRemoveField = () => undefined, startOpen = false, onClose }: {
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
const MANY: readonly ListFilterBarField[] = Array.from({ length: 60 }, (_, index) => ({ id: `f${index}`, label: `Field ${index}` }));

describe('ListFilterInspector', () => {
  it('heads its groups one level under the heading of the page it is docked beside', () => {
    render(<Harness fields={SMALL} startOpen />);
    const titles = within(screen.getByTestId('dock')).getAllByRole('heading', { level: 2 }).map((heading) => heading.textContent);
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
    expect(Array.from(chips, (chip) => (chip as HTMLElement).dataset.ovFilterField)).toEqual(['node']);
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
    fireEvent.click(within(screen.getByRole('group', { name: 'Filters bar' })).getByRole('button', { name: 'Node Running' }));
    expect(screen.getByText('editor')).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Node Running', expanded: true }));
  });

  it('keeps ten applied conditions discoverable when the remaining fields are folded', () => {
    const fields = MANY.map((field, index) => index < 10 ? { ...field, readSelection: running } : field);
    render(<Harness fields={fields} startOpen />);
    const panel = within(screen.getByRole('dialog'));
    expect(panel.getAllByRole('button', { name: /Running$/ })).toHaveLength(10);
    fireEvent.click(panel.getByRole('button', { name: 'Field 9 Running' }));
    expect(panel.getByText('editor')).toBeTruthy();
    expect(panel.queryByRole('button', { name: 'Field 10' })).toBeNull();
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
