import { render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { SearchField } from '../components/SearchField';
import { focusSearch, requestEntry, searchTarget } from './entry';

const field = (label: string, value = '') => (
  <SearchField label={label} value={value} onValueChange={() => undefined} />
);

describe('focusSearch', () => {
  it('focuses the search field of the surface and selects what it holds', () => {
    const { container } = render(<section>{field('Search items', 'rows')}</section>);
    const input = screen.getByRole<HTMLInputElement>('searchbox', { name: 'Search items' });

    expect(focusSearch(container)).toBe(true);
    expect(document.activeElement).toBe(input);
    expect([input.selectionStart, input.selectionEnd]).toEqual([0, 4]);
  });

  it("moves nothing when the surface has no search field, and ignores a plain search input that is not the kit's", () => {
    const { container } = render(
      <section>
        <button type="button">Act</button>
        <input type="search" aria-label="Elsewhere" />
      </section>,
    );
    screen.getByRole('button', { name: 'Act' }).focus();

    expect(focusSearch(container)).toBe(false);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Act' }));
  });

  it('leaves the fields of a menu or dialog inside the surface to that overlay', () => {
    const { container } = render(
      <section>
        <dialog open>{field('Inside the dialog')}</dialog>
        {field('On the page')}
      </section>,
    );

    expect(focusSearch(container)).toBe(true);
    expect(document.activeElement).toBe(screen.getByRole('searchbox', { name: 'On the page' }));
  });
});

describe('searchTarget', () => {
  it('names the field focusSearch would focus without moving the focus, passing over hidden and overlay fields', () => {
    const { container } = render(
      <section>
        <div hidden>{field('Hidden')}</div>
        <dialog open>{field('Inside the dialog')}</dialog>
        {field('On the page')}
      </section>,
    );

    expect(searchTarget(container)).toBe(screen.getByRole('searchbox', { name: 'On the page' }));
    expect(document.activeElement).toBe(document.body);
  });
});

describe('a ring waits for a key', () => {
  const quiet = (element: Element | null) => element?.hasAttribute('data-ov-entered');
  const enter = () => {
    const root = document.createElement('div');
    root.innerHTML = '<input data-page-entry="" /><button>Beside</button>';
    document.body.append(root);
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }));
    requestEntry(root);
    const [field, beside] = [root.querySelector('input')!, root.querySelector('button')!];
    expect(document.activeElement).toBe(field);
    expect(quiet(field)).toBe(true);
    return { root, field, beside };
  };
  const key = (name: string) => {
    document.activeElement?.dispatchEvent(
      new KeyboardEvent('keydown', { key: name, bubbles: true }),
    );
  };
  afterEach(() => {
    key('Tab');
    document.body.replaceChildren();
  });

  it('while the window loses the focus and has it again', () => {
    const { field } = enter();
    // The document keeps its active element, and tells of a blur and a focus.
    field.dispatchEvent(new FocusEvent('blur'));
    field.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    expect(quiet(field)).toBe(true);
    key('Tab');
    expect(quiet(field)).toBe(false);
  });

  it('where the field is drawn again and code hands the focus on', () => {
    const { root, field } = enter();
    const next = document.createElement('input');
    field.remove();
    root.append(next);
    next.focus();
    expect(quiet(next)).toBe(true);
    key('ArrowDown');
    expect(quiet(next)).toBe(false);
  });

  it('and not where a key took away what had the focus', () => {
    enter().root.remove();
    key('Meta');
    const root = document.createElement('div');
    root.innerHTML = '<input data-page-entry="" />';
    document.body.append(root);
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Delete', bubbles: true }));
    requestEntry(root);
    expect(quiet(document.activeElement)).toBe(false);
  });

  it('and not for a press, which has the engine’s own rule, nor for a modifier alone', () => {
    const { field, beside } = enter();
    key('Meta');
    expect(quiet(field)).toBe(true);
    beside.dispatchEvent(new Event('pointerdown', { bubbles: true }));
    beside.focus();
    expect(quiet(field)).toBe(false);
    expect(quiet(beside)).toBe(false);
  });
});
