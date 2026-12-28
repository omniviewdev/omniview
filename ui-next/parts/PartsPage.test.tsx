import { cleanup, render, within } from '@testing-library/react';
import { MenuHost, ThemeProvider } from '@omniviewdev/kit';
import { examples } from '@omniviewdev/kit/examples';
import { afterEach, describe, expect, it } from 'vitest';
import { PartsPage } from './PartsPage';

/** The name of an example in words, as the page captions it: `WithIconDisabled` is "With icon disabled". */
const inWords = (name: string) =>
  name
    .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
    .replace(/^(.)(.*)$/, (_match, first: string, rest: string) => first + rest.toLowerCase());

const parts = Object.entries(examples);
const address = window.location.href;

afterEach(() => {
  cleanup();
  window.history.replaceState(null, '', address);
});

// The page of every part is some 60,000 nodes: one render of it passed the 10 s of a hook on a loaded machine. So each test draws the page of one part, as its `?part=` draws it.
function draw(part: string): HTMLElement {
  window.history.replaceState(null, '', `?part=${part}`);
  return render(
    <ThemeProvider>
      <MenuHost>
        <PartsPage />
      </MenuHost>
    </ThemeProvider>,
  ).container;
}

describe('the parts page', () => {
  it('has parts to show', () => {
    expect(parts.length).toBeGreaterThanOrEqual(3);
  });

  it.each(parts)(
    'shows %s under a heading of its own name, its examples once each, captioned with their names in words',
    (part, set) => {
      const rootStyle = document.documentElement.getAttribute('style');
      const page = draw(part);
      // The page's own headings, not the ones an example draws for itself.
      expect(page.querySelector('h2')?.textContent).toBe('Parts');
      const headings = [...page.querySelectorAll('h3')].filter(
        (heading) => heading.closest('[data-example]') === null,
      );
      expect(headings.map((heading) => heading.textContent)).toEqual([part]);
      const figures = [...page.querySelectorAll('[data-example]')];
      // Every example of the part once, and none that the examples entry does not have.
      expect(figures.map((figure) => figure.getAttribute('data-example'))).toEqual(
        Object.keys(set).map((name) => `${part}/${name}`),
      );
      expect(figures.map((figure) => figure.querySelector('figcaption')?.textContent)).toEqual(
        Object.keys(set).map(inWords),
      );

      // The elements the page gives the role of a button, by their markup: a role query works out the accessibility of every node. A button that is hidden from it is as much a button without a name.
      for (const button of page.querySelectorAll(
        'button:not([role]), [role="button"], input[type="button"], input[type="submit"], input[type="reset"], input[type="image"]',
      )) {
        expect(button.getAttribute('aria-label') ?? button.textContent, button.outerHTML).not.toBe(
          '',
        );
      }

      expect(page.querySelector('[title]')).toBeNull();
      // Nothing of a part is written on the document root.
      expect(document.documentElement.getAttribute('style')).toBe(rootStyle);
    },
  );

  it('shows the Button examples as buttons, each with a name from its own markup', () => {
    const page = draw('Button');
    const primary = within(
      page.querySelector<HTMLElement>('[data-example="Button/Primary"]')!,
    ).getByRole('button', { name: 'Create' });
    expect(primary).toHaveProperty('dataset.ovVariant', 'primary');
  });

  it('keeps a reasoned-disabled example focusable and described', () => {
    const example = draw('IconButton').querySelector<HTMLElement>(
      '[data-example="IconButton/DisabledWithVisibleReason"]',
    )!;
    const button = within(example).getByRole('button', {
      name: 'Refresh items',
      description: 'Refreshing',
    });
    expect(button.getAttribute('aria-disabled')).toBe('true');
    button.focus();
    expect(document.activeElement).toBe(button);
    expect(within(example).getAllByText('Refreshing').length).toBeGreaterThanOrEqual(1);
  });
});
