import { render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { FacetLabel } from './FacetLabel';

it('keeps the option name when switching from a queued state to an identity glyph or plain text', () => {
  const word = 'Needs review';
  const view = render(<button><FacetLabel visual={{ role: 'progress', queued: true }}>{word}</FacetLabel></button>);
  const button = screen.getByRole('button', { name: word });
  expect(button.querySelector('svg[data-ov-glyph="clock"][aria-hidden="true"]')).not.toBeNull();
  view.rerender(<button><FacetLabel visual={{ icon: 'layers', tone: 'blue' }}>{word}</FacetLabel></button>);
  expect(screen.getByRole('button', { name: word })).toBe(button);
  expect(button.querySelector('[data-ov-tone="blue"] [data-ov-glyph="layers"]')).not.toBeNull();
  view.rerender(<button><FacetLabel>{word}</FacetLabel></button>);
  expect(button.textContent).toBe(word);
  expect(button.querySelector('svg')).toBeNull();
});

it('does not give an affirmative boolean a success glyph', () => {
  const { container } = render(<FacetLabel visual={{ role: 'healthy' }}>Yes</FacetLabel>);
  expect(container.textContent).toBe('Yes');
  expect(container.querySelector('svg')).toBeNull();
});
