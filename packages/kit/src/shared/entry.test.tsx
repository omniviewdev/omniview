import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { SearchField } from '../components/SearchField';
import { focusSearch, searchTarget } from './entry';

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
