import type { GraphGroup } from '@omniviewdev/kit';
import { act, renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { useStructure, useStructureCanvas } from './useStructure';

const frames: readonly GraphGroup[] = [
  { id: 'east', label: 'east' },
  { id: 'west', label: 'west' },
];
const drawing = {
  groups: frames,
  boundaries: [],
  lanes: [],
  direction: 'right',
  spine: [],
} as const;

describe('the canvas a structure binding gives', () => {
  it('gives the same frames for the same drawing while a frame is closed, and a new list only when the drawing or the closed frames change', () => {
    const { result, rerender } = renderHook(
      ({ of }) => {
        const binding = useStructure('query');
        return { binding, canvas: useStructureCanvas(binding, of) };
      },
      { initialProps: { of: drawing } },
    );
    act(() => {
      result.current.binding.structure.onLayoutChange('flow');
    });
    expect(result.current.canvas.groups).toBe(frames);

    act(() => {
      result.current.canvas.onCollapse?.('east', true);
    });
    const closed = result.current.canvas.groups;
    expect(closed).toEqual([
      { id: 'east', label: 'east', collapsed: true },
      { id: 'west', label: 'west' },
    ]);
    // Every render of the canvas asks again. Asking again with the same frames must not make the canvas derive its frames, rows and layout again.
    rerender({ of: drawing });
    expect(result.current.canvas.groups).toBe(closed);

    rerender({ of: { ...drawing, groups: [...frames] } });
    expect(result.current.canvas.groups).not.toBe(closed);
    expect(result.current.canvas.groups).toEqual(closed);
  });

  it('starts in Structure, and gives the layout alone for a flow that has no drawing yet and in rings', () => {
    const { result } = renderHook(() => {
      const binding = useStructure('query');
      return {
        binding,
        undrawn: useStructureCanvas(binding, undefined),
        drawn: useStructureCanvas(binding, drawing),
      };
    });
    expect(result.current.undrawn).toEqual({ layout: 'flow', viewToggle: 'external' });
    expect(result.current.drawn.groups).toBe(frames);
    act(() => {
      result.current.binding.structure.onLayoutChange('rings');
    });
    expect(result.current.drawn).toEqual({ layout: 'rings', viewToggle: 'external' });
  });
});
