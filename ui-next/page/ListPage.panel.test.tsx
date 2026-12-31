import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState, type ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ListPageDefinition, ListSource } from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage, type ListPageProps } from './ListPage';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

// The panel beside a list, and the row it is of, against invented items.

type Item = { readonly key: string; readonly name: string };
const ITEMS: readonly Item[] = [
  { key: 'a', name: 'alpha' },
  { key: 'b', name: 'beta' },
];

const definition = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: [
    { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => row.name },
    {
      id: 'more',
      header: 'More',
      fit: 'id',
      text: (row) => row.key,
      cell: (row) => (
        <>
          <a href="#there">link {row.name}</a>
          <button type="button">button {row.name}</button>
        </>
      ),
    },
  ],
  lines: 1,
  getRowKey: (row) => row.key,
  searchText: (row) => row.name,
  rowMenu: () => [{ kind: 'action', id: 'x', label: 'Do', onSelect: () => undefined }],
} satisfies ListPageDefinition<Item>;

const source: ListSource<Item> = {
  state: { kind: 'ready' },
  rows: ITEMS,
  complete: true,
  refreshing: false,
  refresh: async () => undefined,
};

type Extra = Pick<ListPageProps<Item>, 'panel' | 'current' | 'onRowActivate' | 'rowKeys'>;
const page = (extra: Extra = {}) => <ListPage definition={definition} source={source} {...extra} />;

const form = (
  <button type="button" data-testid="save">
    Save
  </button>
);
const rowOf = (name: string) => screen.getByRole('link', { name: `link ${name}` }).closest('tr')!;

/** A list that opens the panel of the row that was activated. */
function Opening() {
  const [open, setOpen] = useState<string>();
  return page({
    rowKeys: true,
    current: open,
    onRowActivate: (row) => {
      setOpen(row.key);
    },
    panel:
      open === undefined
        ? undefined
        : {
            label: `Item ${open}`,
            content: form,
            onClose: () => {
              setOpen(undefined);
            },
          },
  });
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the panel beside a list', () => {
  it('opens from a row, takes the focus, closes on Escape and gives the focus back to the row', async () => {
    const user = userEvent.setup();
    render(<Opening />);
    await user.click(within(rowOf('beta')).getByRole('cell', { name: 'beta' }));
    const panel = screen.getByRole('complementary', { name: 'Item b' });
    expect(document.activeElement).toBe(panel);
    expect(rowOf('beta').getAttribute('aria-current')).toBe('true');
    expect(rowOf('alpha').getAttribute('aria-current')).toBeNull();
    screen.getByTestId('save').focus();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(document.activeElement).toBe(rowOf('beta'));
    expect(rowOf('beta').getAttribute('aria-current')).toBeNull();
  });

  it('keeps the list, its search, its selection of rows and its scroll when the panel opens, changes and closes', async () => {
    const { rerender } = render(page());
    const search = screen.getByRole('searchbox', { name: 'Search Items' });
    fireEvent.change(search, { target: { value: 'alp' } });
    const table = screen.getByRole('table');
    const region = table.closest<HTMLElement>('[role="region"]')!;
    region.scrollTop = 40;
    for (const panel of [
      { label: 'One', content: form },
      { label: 'Two', content: <p>two</p> },
      undefined,
    ]) {
      rerender(page({ panel }));
      expect(screen.getByRole('table')).toBe(table);
      expect(screen.getByRole<HTMLInputElement>('searchbox').value).toBe('alp');
      expect(region.scrollTop).toBe(40);
    }
  });

  it('lies over a narrow list as a dialog does', () => {
    vi.spyOn(window, 'getComputedStyle').mockReturnValue({
      position: 'absolute',
    } as CSSStyleDeclaration);
    const onClose = vi.fn();
    const { container } = render(page({ panel: { label: 'One', content: form, onClose } }));
    expect(container.querySelector('table')!.closest('[inert]')).not.toBeNull();
    fireEvent.click(container.querySelector('aside')!.previousElementSibling!);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('leaves the list when what the panel holds cannot be drawn', () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const Broken = (): ReactNode => {
      throw new Error('no drawing');
    };
    render(page({ panel: { label: 'One', content: <Broken /> } }));
    expect(screen.getByRole('table')).toBeDefined();
    expect(screen.getByText('The panel could not be drawn')).toBeDefined();
    expect(error).toHaveBeenCalledWith(
      '[placements] list panel failed to render',
      expect.objectContaining({ message: 'no drawing' }),
      expect.any(String),
    );
  });
});

describe('opening a row', () => {
  it('is a press on the row or Enter on it, and not a link, a button, the row menu or a text selection', async () => {
    const user = userEvent.setup();
    const open = vi.fn();
    render(page({ rowKeys: true, onRowActivate: open }));
    const cell = () => within(rowOf('alpha')).getByRole('cell', { name: 'alpha' });
    await user.click(screen.getByRole('link', { name: 'link alpha' }));
    await user.click(screen.getByRole('button', { name: 'button alpha' }));
    await user.click(within(rowOf('alpha')).getByRole('button', { name: /Actions/u }));
    await user.keyboard('{Escape}');
    fireEvent.contextMenu(rowOf('alpha'), { button: 2 });
    await user.keyboard('{Escape}');
    expect(open).not.toHaveBeenCalled();
    window.getSelection()!.selectAllChildren(cell());
    fireEvent.click(cell(), { detail: 1 });
    expect(open).not.toHaveBeenCalled();
    window.getSelection()!.removeAllRanges();
    await user.click(cell());
    expect(open).toHaveBeenCalledExactlyOnceWith(ITEMS[0]);
    rowOf('beta').focus();
    await user.keyboard('{Enter}');
    expect(open).toHaveBeenLastCalledWith(ITEMS[1]);
  });
});
