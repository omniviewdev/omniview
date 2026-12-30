import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { Pipeline, type PipelineStage } from './Pipeline';

it('draws sparse branches in source order without reading every source ID for every target', () => {
  let reads = 0;
  const sources = Array.from({ length: 32 }, (_, row): PipelineStage => ({
    get id() {
      reads++;
      return `s${row}`;
    },
    label: `Input ${row}`,
    status: 'Done',
    role: 'healthy',
  }));
  const targets = sources.map((_, row): PipelineStage => ({
    id: `t${row}`,
    label: `Output ${row}`,
    status: 'Ready',
    role: 'info',
    from: [`s${sources.length - row - 1}`],
  }));
  targets[0] = { ...targets.at(0)!, from: ['s31', 's12', 'missing', 's2', 's31', 's2'] };
  targets[1] = { ...targets.at(1)!, from: [] };
  targets[2] = { ...targets.at(2)!, from: ['missing'] };

  const { container } = render(
    <Pipeline label="Branches" columns={[sources, targets]} onSelect={vi.fn()} />,
  );
  // Allow several passes for rendering and selection, but not a Cartesian scan. No wall-clock budget.
  expect(reads).toBeLessThan(sources.length * 16);
  const output = screen.getByRole('button', { name: /^Output 0 / });
  expect(output.getAttribute('aria-description')).toBe('Depends on: Input 2, Input 12, Input 31');
  expect(
    screen.getByRole('button', { name: /^Output 1 / }).getAttribute('aria-description'),
  ).toBeNull();
  expect(
    screen.getByRole('button', { name: /^Output 2 / }).getAttribute('aria-description'),
  ).toBeNull();
  const paths = container.querySelectorAll('[data-ov-part="connections"] path');
  expect(paths).toHaveLength(32);
  expect(
    Array.from(paths, (path) => Number(path.getAttribute('d')!.split(' ')[1])).slice(0, 3),
  ).toEqual([7.8125, 39.0625, 98.4375]);

  const input = screen.getByRole('button', { name: /^Input 2 / });
  output.focus();
  fireEvent.keyDown(output, { key: 'ArrowLeft' });
  expect(document.activeElement).toBe(input);
  fireEvent.keyDown(input, { key: 'ArrowRight' });
  expect(document.activeElement).toBe(output);
});
