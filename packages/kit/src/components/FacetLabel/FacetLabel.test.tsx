import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { FacetLabel } from './FacetLabel';

it('keeps the option name when switching from a queued state to an identity glyph or plain text', () => {
  const word = 'Needs review';
  const view = render(
    <button>
      <FacetLabel visual={{ role: 'progress', queued: true }}>{word}</FacetLabel>
    </button>,
  );
  const button = screen.getByRole('button', { name: word });
  expect(button.querySelector('svg[data-ov-glyph="clock"][aria-hidden="true"]')).not.toBeNull();
  view.rerender(
    <button>
      <FacetLabel visual={{ role: 'progress' }}>{word}</FacetLabel>
    </button>,
  );
  expect(button.querySelector('[data-ov-glyph="loader-circle"]')).not.toBeNull();
  expect(button.querySelector('[data-ov-icon-motion]')).toBeNull();
  view.rerender(
    <button>
      <FacetLabel visual={{ icon: 'layers', tone: 'blue' }}>{word}</FacetLabel>
    </button>,
  );
  expect(screen.getByRole('button', { name: word })).toBe(button);
  expect(button.querySelector('[data-ov-tone="blue"] [data-ov-glyph="layers"]')).not.toBeNull();
  view.rerender(
    <button>
      <FacetLabel>{word}</FacetLabel>
    </button>,
  );
  expect(button.textContent).toBe(word);
  expect(button.querySelector('svg')).toBeNull();
});

it('does not give an affirmative boolean a success glyph', () => {
  const { container } = render(<FacetLabel visual={{ role: 'healthy' }}>Yes</FacetLabel>);
  expect(container.textContent).toBe('Yes');
  expect(container.querySelector('svg')).toBeNull();
});

it('draws the image an identity has in place of its glyph, and the glyph again where the image cannot be drawn', () => {
  const { container } = render(
    <FacetLabel visual={{ icon: 'puzzle', tone: 'teal', image: '/_/plugins/atlas/icon?v=1' }}>
      Atlas
    </FacetLabel>,
  );
  const image = container.querySelector('img');
  expect(image?.getAttribute('src')).toBe('/_/plugins/atlas/icon?v=1');
  expect(container.querySelector('svg')).toBeNull();
  expect(container.textContent).toBe('Atlas');
  if (image !== null) {
    fireEvent.error(image);
  }

  expect(container.querySelector('img')).toBeNull();
  expect(container.querySelector('svg[data-ov-glyph="puzzle"]')).not.toBeNull();
});

it.each([
  'https://example.com/icon.png',
  '//example.com/icon.png',
  'data:image/png;base64,AAAA',
  'icon.png',
  '',
])(
  'never draws %j: an image is a path on the window’s own origin, and the glyph stands in',
  (image) => {
    const { container } = render(<FacetLabel visual={{ icon: 'puzzle', image }}>Atlas</FacetLabel>);
    expect(container.querySelector('img')).toBeNull();
    expect(container.querySelector('svg[data-ov-glyph="puzzle"]')).not.toBeNull();
  },
);

it('draws the mark of the brand an identity is the product of in place of its glyph, and its image before the mark', () => {
  const { container, rerender } = render(
    <FacetLabel visual={{ icon: 'package', brand: 'postgresql' }}>PostgreSQL</FacetLabel>,
  );
  expect(container.querySelector('[data-ov-brand="postgresql"]')).not.toBeNull();
  expect(container.querySelector('svg')).toBeNull();
  rerender(
    <FacetLabel
      visual={{ icon: 'package', brand: 'postgresql', image: '/_/plugins/postgresql/icon?v=1' }}
    >
      PostgreSQL
    </FacetLabel>,
  );
  expect(container.querySelector('[data-ov-brand]')).toBeNull();
  expect(container.querySelector('img')?.getAttribute('src')).toBe(
    '/_/plugins/postgresql/icon?v=1',
  );
  rerender(<FacetLabel visual={{ icon: 'package', brand: 'unlisted-brand' }}>Unlisted</FacetLabel>);
  expect(container.querySelector('svg[data-ov-glyph="package"]')).not.toBeNull();
});
