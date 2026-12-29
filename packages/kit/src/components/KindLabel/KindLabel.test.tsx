import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { KindLabel } from './KindLabel';
import * as examples from './KindLabel.examples';

// The kind of a thing, as a glyph and one word. jsdom has no layout: what is asserted is the structure, the words and the signals the tooltip host reads.

describe('KindLabel', () => {
  it('draws the glyph, which is decorative, and the word, which says the kind', () => {
    const { container } = render(<KindLabel icon="folder">Dir</KindLabel>);
    const label = container.querySelector('[data-ov-part="kind-label"]');
    expect(label?.textContent).toBe('Dir');
    expect(label?.querySelector('svg')).not.toBeNull();
  });

  it('says the whole name as the tip, and leaves the word out of the clip signal, so the hover on the word shows the name', () => {
    const { container } = render(
      <KindLabel icon="folder" name="Directory">
        Dir
      </KindLabel>,
    );
    expect(
      container.querySelector('[data-ov-part="kind-label"]')?.getAttribute('data-ov-tip'),
    ).toBe('Directory');
    expect(container.querySelector('[data-ov-clip]')).toBeNull();
  });

  it('lets a word that a narrow cell cuts be shown whole while it is cut, when it has no name of its own', () => {
    const { container } = render(<KindLabel icon="layers">Shared memory segment</KindLabel>);
    expect(
      container.querySelector('[data-ov-part="kind-label"]')?.hasAttribute('data-ov-tip'),
    ).toBe(false);
    expect(container.querySelector('[data-ov-clip]')?.textContent).toBe('Shared memory segment');
  });

  it('passes data attributes through', () => {
    const { getByTestId } = render(
      <KindLabel icon="folder" data-testid="kind">
        Dir
      </KindLabel>,
    );
    expect(getByTestId('kind').getAttribute('data-ov-part')).toBe('kind-label');
  });
});

describe('the examples', () => {
  it.each(Object.entries(examples))('draws %s', (_name, Example) => {
    const { container, unmount } = render(<Example />);
    expect(container.querySelectorAll('[data-ov-part="kind-label"]').length).toBeGreaterThan(0);
    unmount();
  });
});
