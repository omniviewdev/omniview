import { SearchField, TextInput } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, renderHook, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState, type ReactNode } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { usePageSearchKeys } from '../chords/useKeymap';
import { isPageSearchKey } from '../core/keymap/keymap';
import { boot } from '../core/tabs/testing';
import { Shell } from '../Shell';
import { focusPageSearch } from './pageFocus';

// The key `/` (host.page.search) through the shell: it moves the focus to the search field of the page on screen, from a part that takes no text, and does nothing where there is no field or the focus is in text.

afterEach(() => {
  cleanup();
});

function Page({ children, search }: { readonly children?: ReactNode; readonly search: boolean }) {
  const [query, setQuery] = useState('rows');
  const [note, setNote] = useState('');
  return (
    <div>
      <button type="button">Act</button>
      <TextInput label="Note" value={note} onValueChange={setNote} />
      {search ? <SearchField label="Search things" value={query} onValueChange={setQuery} /> : null}
      {children}
    </div>
  );
}

function mount(search: boolean, extra?: ReactNode) {
  const h = boot({ home: false });
  h.openAll(['one']);
  h.store.goto(1);
  render(
    <Shell
      registration={{ plugin: { name: 'Cloud' } }}
      tabs={h.store}
      renderPage={() => <Page search={search}>{extra}</Page>}
      empty={null}
    />,
  );
}

const slash = (target: Element) => fireEvent.keyDown(target, { code: 'Slash', key: '/' });

describe('the page search key', () => {
  it('focuses and selects the search field of the page from a button on it, and keeps the slash out of the field', () => {
    mount(true);
    screen.getByRole('button', { name: 'Act' }).focus();

    expect(slash(screen.getByRole('button', { name: 'Act' }))).toBe(false);

    const field = screen.getByRole<HTMLInputElement>('searchbox', { name: 'Search things' });
    expect(field).toHaveFocus();
    expect([field.selectionStart, field.selectionEnd]).toEqual([0, 4]);
  });

  it('works from nothing focused, on the page on screen', () => {
    mount(true);

    expect(slash(document.body)).toBe(false);
    expect(screen.getByRole('searchbox', { name: 'Search things' })).toHaveFocus();
  });

  it('takes a slash typed with Shift, as German, Spanish, Italian and Nordic layouts type it (Shift+7)', () => {
    mount(true);

    expect(fireEvent.keyDown(document.body, { code: 'Digit7', key: '/', shiftKey: true })).toBe(
      false,
    );
    expect(screen.getByRole('searchbox', { name: 'Search things' })).toHaveFocus();
  });

  it("leaves a slash of an input method's composition to the input method", () => {
    mount(true);
    const button = screen.getByRole('button', { name: 'Act' });
    button.focus();

    expect(fireEvent.keyDown(button, { code: 'Slash', key: '/', isComposing: true })).toBe(true);
    expect(button).toHaveFocus();
  });

  it('types the character into a text field instead of moving the focus', async () => {
    mount(true);
    const user = userEvent.setup();
    await user.click(screen.getByRole('textbox', { name: 'Note' }));
    await user.keyboard('a/b');

    expect(screen.getByRole('textbox', { name: 'Note' })).toHaveValue('a/b');
    expect(screen.getByRole('textbox', { name: 'Note' })).toHaveFocus();
  });

  it('types the character into the search field itself', async () => {
    mount(true);
    const user = userEvent.setup();
    await user.click(screen.getByRole('searchbox', { name: 'Search things' }));
    await user.keyboard('{End}/x');

    expect(screen.getByRole('searchbox', { name: 'Search things' })).toHaveValue('rows/x');
  });

  it("moves nothing on a page with no search field, not even to the page's frame, and leaves the key to the browser", () => {
    mount(false);
    const button = screen.getByRole('button', { name: 'Act' });
    button.focus();

    expect(slash(button)).toBe(true);
    expect(button).toHaveFocus();
  });

  it("focuses the search field of the empty window's page, which is no tab's layer", () => {
    const h = boot({ home: false });
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={() => null}
        empty={<SearchField label="Search connections" value="" onValueChange={() => undefined} />}
      />,
    );

    expect(slash(document.body)).toBe(false);
    expect(screen.getByRole('searchbox', { name: 'Search connections' })).toHaveFocus();
  });
});

describe('the page search key hint', () => {
  it('is on the field the key focuses, and on no other field of the page', () => {
    mount(true, <SearchField label="Search more" value="" onValueChange={() => undefined} />);
    const first = screen.getByRole('searchbox', { name: 'Search things' });

    expect(first).toHaveAttribute('aria-keyshortcuts', '/');
    expect(screen.getByRole('searchbox', { name: 'Search more' })).not.toHaveAttribute(
      'aria-keyshortcuts',
    );
    expect(focusPageSearch()).toBe(true);
    expect(first).toHaveFocus();
  });

  it("is on the field of the empty window's page", () => {
    const h = boot({ home: false });
    render(
      <Shell
        registration={{ plugin: { name: 'Cloud' } }}
        tabs={h.store}
        renderPage={() => null}
        empty={<SearchField label="Search connections" value="" onValueChange={() => undefined} />}
      />,
    );

    expect(screen.getByRole('searchbox', { name: 'Search connections' })).toHaveAttribute(
      'aria-keyshortcuts',
      '/',
    );
    expect(document.querySelectorAll('[data-ov-search-hint]')).toHaveLength(1);
  });

  it('draws the key the shell recognises', () => {
    const { result } = renderHook(() => usePageSearchKeys());

    expect(isPageSearchKey(new KeyboardEvent('keydown', { key: result.current }))).toBe(true);
  });
});
