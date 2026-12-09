import { fireEvent, render, screen } from '@testing-library/react';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import * as examples from './GraphCanvas.examples';

// The page of parts in the host draws every example of every part at once, and its tests look things up in all of it, so what one example costs is paid by the whole page. These tests hold the examples of this part to that:
// the large graphs are drawn when asked for, and the rest stay small.

const LARGE = [
  ['Fifty', 50],
  ['ThreeHundred', 300],
  ['Thousand', 1000],
] as const;

describe('the examples of the graph canvas', () => {
  it.each(LARGE)('%s draws nothing until its button is pressed, and then draws every node', (name, count) => {
    const Example = examples[name];
    const { container } = render(<Example />);
    expect(container.querySelector('svg')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: `Draw ${count.toLocaleString('en-US')} nodes` }));
    expect(container.querySelectorAll('svg g[data-ov-hue]')).toHaveLength(count);
  });

  it('holds every example that is drawn at once to a few hundred elements, and all of them together to a few thousand', () => {
    const sizes: Record<string, number> = {};
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      sizes[name] = container.querySelectorAll('*').length;
      unmount();
    }

    expect(Math.max(...Object.values(sizes))).toBeLessThan(400);
    expect(Object.values(sizes).reduce((sum, size) => sum + size, 0)).toBeLessThan(2500);
  });

  it('GrowsInPlace adds and removes instances, and the ones that stay do not move', () => {
    const { container } = render(<examples.GrowsInPlace />);
    const places = (): Record<string, string | null> => Object.fromEntries([...container.querySelectorAll('svg g[data-ov-hue]')].map((shape) => [shape.getAttribute('data-ov-id') ?? '', shape.getAttribute('transform')]));
    const before = places();
    expect(before).not.toHaveProperty('i6');

    fireEvent.click(screen.getByRole('button', { name: 'Add an instance' }));
    const added = places();
    expect(added).toHaveProperty('i6');
    for (const [id, place] of Object.entries(before)) {
      expect(added[id], id).toBe(place);
    }

    fireEvent.click(screen.getByRole('button', { name: 'Remove an instance' }));
    const removed = places();
    expect(removed).not.toHaveProperty('i0');
    for (const [id, place] of Object.entries(removed)) {
      expect(added[id], id).toBe(place);
    }
  });
});
