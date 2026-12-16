import { fireEvent, render, screen, within } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { PipelineTree, type PipelineTreeRow } from './PipelineTree';

const rows: readonly PipelineTreeRow[] = [
  { id: 'build', label: 'Build', role: 'progress', status: 'Compiling', children: [
    { id: 'test', label: 'Test', role: 'error', status: 'Failed', issue: true },
    { id: 'bundle', label: 'Package', role: 'progress', status: 'Queued', queued: true },
  ] },
  { id: 'publish', label: 'Publish', role: 'stopped', status: 'Skipped' },
];

function Example() {
  const [id, select] = useState('build');
  const [closed, collapse] = useState<readonly string[]>(['build']);
  return <PipelineTree label="Steps" rows={rows} selectedId={id} collapsedIds={closed} onSelect={select} onCollapsedIdsChange={collapse} live />;
}

describe('PipelineTree', () => {
  it('keeps a hidden issue discoverable, with one tab stop and no spin for queued work', () => {
    render(<Example />);
    const parent = screen.getByRole('treeitem', { name: /Build.*1 issue/ });
    expect(parent.getAttribute('aria-expanded')).toBe('false');
    fireEvent.keyDown(parent, { key: 'ArrowRight' });
    expect(parent.getAttribute('aria-expanded')).toBe('true');
    fireEvent.keyDown(parent, { key: 'ArrowRight' });
    const child = screen.getByRole('treeitem', { name: /Test.*Failed/ });
    expect(document.activeElement).toBe(child);
    expect(child.getAttribute('aria-selected')).toBe('true');
    expect(screen.getAllByRole('treeitem').filter(item => item.tabIndex === 0)).toEqual([child]);
    fireEvent.keyDown(child, { key: 'ArrowDown' });
    const queued = screen.getByRole('treeitem', { name: /Package.*Queued/ });
    expect(document.activeElement).toBe(queued);
    expect(queued.querySelector('[data-ov-icon-motion]')).toBeNull();
    fireEvent.keyDown(queued, { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(parent);
    fireEvent.keyDown(parent, { key: 'ArrowLeft' });
    expect(screen.queryByRole('treeitem', { name: /Test/ })).toBeNull();
    fireEvent.keyDown(parent, { key: 'End' });
    expect(document.activeElement).toBe(screen.getByRole('treeitem', { name: /Publish/ }));
  });

  it('reveals a selected descendant on an external update without grabbing focus', () => {
    const select = (id: string) => (
      <>
        <button type="button">Keep focus</button>
        <PipelineTree label="Steps" rows={rows} selectedId={id} collapsedIds={['build']} onSelect={() => undefined} onCollapsedIdsChange={() => undefined} />
      </>
    );
    const { rerender } = render(select('publish'));
    const outside = screen.getByRole('button');
    outside.focus();
    rerender(select('test'));
    const tree = screen.getByRole('tree');
    expect(within(tree).getByRole('treeitem', { selected: true }).textContent).toContain('Test');
    expect(document.activeElement).toBe(outside);
    expect(tree.querySelector('[data-ov-icon-motion]')).toBeNull();
  });
});
