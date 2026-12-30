import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { GraphViewToggle, type GraphStructureControls } from './GraphViewToggle';

function controls(layout: GraphStructureControls['layout']) {
  return {
    layout,
    onLayoutChange: vi.fn(),
    lens: {
      value: 'l1',
      options: [
        { value: 'l1', label: 'Overview' },
        { value: 'l2', label: 'Paths' },
      ],
      onValueChange: vi.fn(),
    },
    groupBy: {
      value: 'g1',
      options: [
        { value: 'g1', label: 'None' },
        { value: 'g2', label: 'Kind' },
      ],
      onValueChange: vi.fn(),
    },
  };
}

describe('GraphViewToggle', () => {
  it('keeps the view switch alone when the surface offers no layout choice', () => {
    const onViewChange = vi.fn();
    const attributes = { 'data-origin': 'left', title: 'Not a graph prop' };
    render(
      <GraphViewToggle {...attributes} label="View" view="graph" onViewChange={onViewChange} />,
    );
    const view = screen.getByRole('radiogroup');
    expect(view.getAttribute('data-origin')).toBe('left');
    expect(view.hasAttribute('title')).toBe(false);
    expect(screen.queryByRole('combobox')).toBeNull();
    fireEvent.click(within(view).getByRole('radio', { name: 'List' }));
    expect(onViewChange).toHaveBeenCalledWith('list');
    expect(within(view).getByRole('radio', { name: 'Graph', checked: true }).tabIndex).toBe(0);
  });

  it('keeps keyboard focus and names when compact, and waits for the owner to switch layouts', () => {
    const structure = controls('rings');
    const onViewChange = vi.fn();
    const { rerender } = render(
      <GraphViewToggle
        label="View"
        view="graph"
        onViewChange={onViewChange}
        structure={structure}
      />,
    );
    const layout = within(screen.getByRole('radiogroup', { name: 'Layout' }));
    const rings = layout.getByRole('radio', { name: 'Rings', checked: true });
    rings.focus();
    fireEvent.keyDown(rings, { key: 'ArrowRight' });
    expect(structure.onLayoutChange).toHaveBeenCalledWith('flow');
    expect(onViewChange).not.toHaveBeenCalled();
    expect(rings.tabIndex).toBe(0);
    expect(screen.queryByRole('combobox')).toBeNull();

    rerender(
      <GraphViewToggle
        label="View"
        view="graph"
        onViewChange={onViewChange}
        structure={{ ...structure, layout: 'flow' }}
        compact
      />,
    );
    const flow = layout.getByRole('radio', { name: 'Structure', checked: true });
    expect(document.activeElement).toBe(flow);
    expect(flow.tabIndex).toBe(0);
    expect(rings.tabIndex).toBe(-1);
    expect(flow.getAttribute('data-ov-tip')).toBe('Structure');
    expect(screen.getByRole('radio', { name: 'Graph' }).getAttribute('data-ov-tip')).toBe('Graph');
    expect(screen.getByRole('combobox', { name: 'Lens' }).tabIndex).toBe(0);
    expect(screen.getByRole('combobox', { name: 'Group by' }).tabIndex).toBe(0);
    fireEvent.keyDown(flow, { key: 'ArrowLeft' });
    expect(structure.onLayoutChange).toHaveBeenLastCalledWith('rings');
  });

  it('reports each choice by its value, independently of the view and the other choice', () => {
    const structure = controls('flow');
    const onViewChange = vi.fn();
    const { rerender } = render(
      <GraphViewToggle
        label="View"
        view="graph"
        onViewChange={onViewChange}
        structure={structure}
      />,
    );
    const lens = screen.getByRole<HTMLSelectElement>('combobox', { name: 'Lens' });
    const group = screen.getByRole<HTMLSelectElement>('combobox', { name: 'Group by' });
    fireEvent.change(lens, { target: { value: 'l2' } });
    expect(structure.lens.onValueChange).toHaveBeenCalledWith('l2');
    expect(structure.groupBy.onValueChange).not.toHaveBeenCalled();
    fireEvent.change(group, { target: { value: 'g2' } });
    expect(structure.groupBy.onValueChange).toHaveBeenCalledWith('g2');
    expect(structure.onLayoutChange).not.toHaveBeenCalled();
    expect(onViewChange).not.toHaveBeenCalled();
    expect(lens.value).toBe('l1');
    expect(group.value).toBe('g1');

    const { layout, onLayoutChange } = structure;
    rerender(
      <GraphViewToggle
        label="View"
        view="graph"
        onViewChange={onViewChange}
        structure={{ layout, onLayoutChange, lens: { ...structure.lens, value: 'l2' } }}
      />,
    );
    expect(screen.getByRole('option', { name: 'Paths', selected: true })).toBeTruthy();
    expect(screen.queryByRole('combobox', { name: 'Group by' })).toBeNull();
    rerender(
      <GraphViewToggle
        label="View"
        view="graph"
        onViewChange={onViewChange}
        structure={{ layout, onLayoutChange, groupBy: { ...structure.groupBy, value: 'g2' } }}
      />,
    );
    expect(screen.getByRole('option', { name: 'Kind', selected: true })).toBeTruthy();
    expect(screen.queryByRole('combobox', { name: 'Lens' })).toBeNull();
  });

  it('offers a lens and grouping only for the structured layout, and never a choice with no options', () => {
    const structure = controls('rings');
    const { rerender } = render(
      <GraphViewToggle label="View" view="graph" onViewChange={vi.fn()} structure={structure} />,
    );
    expect(screen.queryByRole('combobox')).toBeNull();
    rerender(
      <GraphViewToggle
        label="View"
        view="graph"
        onViewChange={vi.fn()}
        structure={{ ...structure, layout: 'flow', lens: { ...structure.lens, options: [] } }}
      />,
    );
    expect(screen.queryByRole('combobox', { name: 'Lens' })).toBeNull();
    expect(screen.getByRole('combobox', { name: 'Group by' })).toBeTruthy();
  });
});
