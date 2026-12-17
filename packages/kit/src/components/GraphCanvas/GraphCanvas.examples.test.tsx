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

  it('the host engine draws rounded branches, a curve and straight lines from the same connections', () => {
    const { container } = render(<examples.HostEngine />);
    fireEvent.click(screen.getByRole('button', { name: 'Draw the host engine' }));
    const surface = container.querySelector('[data-ov-engine="host-svg"]')!;
    expect(surface.querySelector('[data-ov-path="elbow"][d*="Q"]')).not.toBeNull();
    expect(surface.querySelector('[data-ov-path="curve"]')?.getAttribute('d')).toMatch(/^M.*C/);
    expect(surface.querySelector('[data-ov-id="runs"] polygon')).toBeNull();
    expect(surface.querySelector('[data-ov-id="sends"] polygon')?.getAttribute('points')?.split(' ')).toHaveLength(3);
    expect(surface.querySelector('[data-ov-id="checks"][data-ov-strength="weak"] polygon')).not.toBeNull();
    expect(surface.querySelector('text[data-ov-id="checks"]')?.textContent).toBe('checks');
    expect(surface.textContent).not.toContain('sends');
    expect(surface.textContent).toContain('checkout');

    fireEvent.click(screen.getByRole('radio', { name: 'Rings' }));
    expect(container.querySelector('[data-ov-engine="host-svg"] ellipse')).not.toBeNull();
    const lines = container.querySelectorAll('[data-ov-engine="host-svg"] [data-ov-path]');
    expect(lines).toHaveLength(4);
    for (const line of lines) {
      expect(line.getAttribute('data-ov-path')).toBe('straight');
      expect(line.getAttribute('d')).toMatch(/^M[^CQ]+L[^CQ]+$/);
    }
  });

  it('the host drawing follows the camera, keyboard focus and selection across a round trip through the list', () => {
    const { container, unmount } = render(<examples.HostEngine />);
    fireEvent.click(screen.getByRole('button', { name: 'Draw the host engine' }));
    const graph = screen.getByRole('group', { name: 'Checkout connections' });
    const svg = graph.querySelector('[data-ov-engine="host-svg"] svg')!;
    const camera = svg.querySelector('g')!;
    const before = camera.getAttribute('transform');
    fireEvent.keyDown(graph, { key: '+', ctrlKey: true });
    expect(camera.getAttribute('transform')).not.toBe(before);

    fireEvent.keyDown(graph, { key: 'Home' });
    expect(graph.querySelector('[data-ov-id="app"][data-ov-focused]')).not.toBeNull();
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(graph.querySelector('[data-ov-id="app"][data-ov-selected]')).not.toBeNull();
    fireEvent.keyDown(graph, { key: 'c' });
    const focused = graph.querySelector('[data-ov-focused] [data-ov-path]')?.parentElement;
    expect(focused).toBeDefined();
    expect(svg.querySelector('path:not([data-ov-path])')?.getAttribute('d')).toBe(focused?.querySelector('[data-ov-path]')?.getAttribute('d'));
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(focused?.getAttribute('data-ov-picked')).toBe('true');

    fireEvent.keyDown(graph, { key: 'l' });
    const table = screen.getByRole('table');
    expect(table.textContent).toContain('checks');
    expect(table.querySelectorAll('li button[aria-pressed="true"]')).toHaveLength(2);
    expect(container.querySelector('[data-ov-engine]')).toBeNull();
    expect(svg.parentNode).toBeNull();
    fireEvent.click(screen.getByRole('radio', { name: 'Graph' }));
    expect(container.querySelector('[data-ov-engine] g[data-ov-picked]')?.getAttribute('data-ov-id')).toBe(focused?.getAttribute('data-ov-id'));
    const restored = container.querySelector('[data-ov-engine="host-svg"] svg')!;
    unmount();
    expect(restored.parentNode).toBeNull();
  });

  it('Activity keeps the key still and shows the recorded state when looking back after an update', () => {
    const { container } = render(<examples.Activity />);
    fireEvent.click(screen.getByRole('button', { name: 'Draw node activity' }));
    fireEvent.click(screen.getByRole('button', { name: 'Key' }));
    expect(container.querySelector('[data-ov-part="activity-arc"][data-ov-spin]')).not.toBeNull();
    const key = screen.getByRole('group', { name: 'Key' });
    expect(key.querySelector('[data-ov-part="activity-arc"]')?.hasAttribute('data-ov-spin')).toBe(false);
    expect(key.querySelectorAll('[data-ov-part="activity-badge"]')).toHaveLength(3);
    fireEvent.click(screen.getByRole('button', { name: 'Finish update' }));
    expect(screen.getByText('Up to date')).toBeDefined();
    fireEvent.click(screen.getByRole('button', { name: 'Show snapshot' }));
    expect(screen.getByText('Updating')).toBeDefined();
    expect(container.querySelector('[data-ov-part="activity-arc"][data-ov-spin]')).toBeNull();
    expect(container.querySelector('[data-ov-part="activity-change"]')).toBeNull();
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
