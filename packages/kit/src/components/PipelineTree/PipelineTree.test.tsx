import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { PipelineTree, type PipelineTreeRow } from './PipelineTree';

const rows: readonly PipelineTreeRow[] = [
  {
    id: 'build',
    label: 'Build',
    role: 'progress',
    status: 'Compiling',
    children: [
      { id: 'test', label: 'Test', role: 'error', status: 'Failed', issue: true },
      { id: 'bundle', label: 'Package', role: 'progress', status: 'Queued', queued: true },
    ],
  },
  { id: 'publish', label: 'Publish', role: 'stopped', status: 'Skipped' },
];

function Example({ initial = 'build' }: { readonly initial?: string }) {
  const [id, select] = useState(initial);
  const [closed, collapse] = useState<readonly string[]>(['build']);
  return (
    <PipelineTree
      label="Steps"
      rows={rows}
      selectedId={id}
      collapsedIds={closed}
      onSelect={select}
      onCollapsedIdsChange={collapse}
      live
    />
  );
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
    expect(screen.getAllByRole('treeitem').filter((item) => item.tabIndex === 0)).toEqual([child]);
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

  it('moves to a revealed parent before closing it and leaves modified arrows to the host', () => {
    render(<Example initial="test" />);
    const child = screen.getByRole('treeitem', { selected: true });
    const parent = screen.getByRole('treeitem', { name: /Build/ });
    child.focus();
    expect(fireEvent.keyDown(child, { key: 'ArrowLeft', altKey: true })).toBe(true);
    expect(document.activeElement).toBe(child);
    fireEvent.keyDown(child, { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(parent);
    expect(parent.getAttribute('aria-selected')).toBe('true');
    expect(parent.getAttribute('aria-expanded')).toBe('true');
    fireEvent.keyDown(parent, { key: 'ArrowLeft' });
    expect(parent.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(within(parent).getByText('Build'));
    expect(parent.getAttribute('aria-expanded')).toBe('true');
  });

  it('keeps the focused step as the only stop until focus leaves, and recovers it if that step disappears', () => {
    const show = (selectedId: string, steps = rows) => (
      <>
        <button type="button">Outside</button>
        <PipelineTree
          label="Steps"
          rows={steps}
          selectedId={selectedId}
          collapsedIds={[]}
          onSelect={() => undefined}
          onCollapsedIdsChange={() => undefined}
        />
      </>
    );
    const { rerender } = render(show('test'));
    const stops = () => screen.getAllByRole('treeitem').filter((item) => item.tabIndex === 0);
    const child = screen.getByRole('treeitem', { selected: true });
    child.focus();
    rerender(show('publish'));
    const selected = screen.getByRole('treeitem', { selected: true });
    const viewport = screen.getByRole('tree');
    Object.defineProperties(viewport, { clientHeight: { value: 44 }, scrollHeight: { value: 88 } });
    Object.defineProperties(selected, { offsetTop: { value: 66 }, offsetHeight: { value: 22 } });
    expect(viewport.scrollTop).toBe(0);
    expect(document.activeElement).toBe(child);
    expect(stops()).toEqual([child]);
    screen.getByRole('button').focus();
    expect(stops()).toEqual([selected]);
    expect(viewport.scrollTop).toBe(44);
    expect(document.activeElement).toBe(screen.getByRole('button'));
    selected.focus();
    rerender(show('publish', rows.slice(0, 1)));
    const first = screen.getByRole('treeitem', { name: /Build/ });
    expect(screen.queryByRole('treeitem', { selected: true })).toBeNull();
    expect(document.activeElement).toBe(first);
    expect(stops()).toEqual([first]);
    rerender(show('publish'));
    expect(document.activeElement).toBe(first);
    expect(stops()).toEqual([first]);
  });

  it('keeps a temporarily revealed branch open for keyboard focus until the user leaves', () => {
    const show = (selectedId: string) => (
      <>
        <button type="button">Outside</button>
        <PipelineTree
          label="Steps"
          rows={rows}
          selectedId={selectedId}
          collapsedIds={['build']}
          onSelect={() => undefined}
          onCollapsedIdsChange={() => undefined}
        />
      </>
    );
    const { rerender } = render(show('test'));
    const child = screen.getByRole('treeitem', { selected: true });
    act(() => {
      child.focus();
    });
    rerender(show('publish'));
    expect(document.activeElement).toBe(child);
    expect(screen.getAllByRole('treeitem').filter((item) => item.tabIndex === 0)).toEqual([child]);
    act(() => {
      screen.getByRole('button').focus();
    });
    expect(screen.getByRole('treeitem', { name: /Build/ }).getAttribute('aria-expanded')).toBe(
      'false',
    );
    expect(screen.getByRole('treeitem', { name: /Publish/ }).tabIndex).toBe(0);
  });

  it('keeps the revealed row through a blur to nothing, and lets it go a task later unless the focus is back', () => {
    vi.useFakeTimers();
    try {
      const show = (selectedId: string) => (
        <PipelineTree
          label="Steps"
          rows={rows}
          selectedId={selectedId}
          collapsedIds={['build']}
          onSelect={() => undefined}
          onCollapsedIdsChange={() => undefined}
        />
      );
      const { rerender } = render(show('test'));
      const child = screen.getByRole('treeitem', { selected: true });
      act(() => {
        child.focus();
      });
      rerender(show('publish'));
      act(() => {
        child.blur();
      });
      expect(child.isConnected, 'the row outlives the blur').toBe(true);
      act(() => {
        child.focus();
        vi.runAllTimers();
      });
      expect(document.activeElement).toBe(child);
      act(() => {
        child.blur();
      });
      act(() => {
        vi.runAllTimers();
      });
      expect(child.isConnected).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it('counts changed issues below nested folds and reveals only ancestors, not a selected parent', () => {
    const show = (selectedId: string, extraIssue: boolean) => {
      const group: PipelineTreeRow = {
        id: '',
        label: 'Checks',
        role: 'progress',
        status: 'Active',
        children: [
          ...rows,
          { id: 'last', label: 'Last', role: 'progress', status: 'Waiting', issue: extraIssue },
        ],
      };
      return (
        <PipelineTree
          label="Steps"
          rows={[group]}
          selectedId={selectedId}
          collapsedIds={['', 'build']}
          onSelect={() => undefined}
          onCollapsedIdsChange={() => undefined}
          live
        />
      );
    };

    const { rerender } = render(show('', true));
    expect(
      screen.getByRole('treeitem', { name: /Checks.*2 issues/ }).getAttribute('aria-expanded'),
    ).toBe('false');
    rerender(show('', false));
    expect(screen.getByRole('treeitem', { name: /Checks.*1 issue/ })).toBeTruthy();
    rerender(show('build', false));
    const parent = screen.getByRole('treeitem', { selected: true });
    expect(parent.getAttribute('aria-expanded')).toBe('false');
    fireEvent.keyDown(parent, { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(screen.getByRole('treeitem', { name: /Checks/ }));
    rerender(show('test', false));
    expect(screen.getByRole('treeitem', { selected: true }).textContent).toContain('Failed');
    expect(screen.getByRole('treeitem', { name: /Build/ }).getAttribute('aria-expanded')).toBe(
      'true',
    );
  });

  it('updates a live child in place and activates an unchanged sibling against the latest observation', () => {
    const sibling: PipelineTreeRow = {
      id: 'docs',
      label: 'Docs',
      role: 'healthy',
      status: 'Ready',
    };
    let picked: string | undefined;
    const show = (queued: boolean, elapsed: string) => {
      const child: PipelineTreeRow = {
        id: 'task',
        label: 'Task',
        role: 'progress',
        status: queued ? 'Waiting' : 'Running',
        queued,
        elapsed,
      };
      const group: PipelineTreeRow = {
        id: 'steps',
        label: 'Steps',
        role: 'progress',
        status: 'Working',
        children: [child, sibling],
      };
      return (
        <PipelineTree
          label="Steps"
          rows={[group]}
          selectedId="task"
          collapsedIds={[]}
          live
          onSelect={(id) => {
            picked = `${id} at ${elapsed}`;
          }}
          onCollapsedIdsChange={() => undefined}
        />
      );
    };

    const { rerender } = render(show(true, '0:00'));
    const task = screen.getByRole('treeitem', { name: /Task.*Waiting/ });
    task.focus();
    expect(task.querySelector('[data-ov-icon-motion]')).toBeNull();
    rerender(show(false, '0:03'));
    expect(document.activeElement).toBe(
      screen.getByRole('treeitem', { name: /Task.*Running.*0:03/ }),
    );
    expect(task.querySelector('[data-ov-icon-motion]')).not.toBeNull();
    fireEvent.click(screen.getByText('Docs'));
    expect(picked).toBe('docs at 0:03');
  });

  it('reveals a selected descendant on an external update without grabbing focus', () => {
    const select = (id: string) => (
      <>
        <button type="button">Keep focus</button>
        <PipelineTree
          label="Steps"
          rows={rows}
          selectedId={id}
          collapsedIds={['build']}
          onSelect={() => undefined}
          onCollapsedIdsChange={() => undefined}
        />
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

describe('the PipelineTree stylesheet', () => {
  it('indents on the one scale: a slot for the chevron, the gap, then the glyph, from the row inset', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'PipelineTree.module.css'), 'utf8');
    expect(declarationsOf(css, '.indent')['inline-size']).toBe(
      'calc(var(--_depth) * var(--ov-indent-step))',
    );
    expect(declarationsOf(css, '.arrow')).toMatchObject({
      'inline-size': 'var(--ov-disclosure-size)',
      'margin-inline-end': 'var(--ov-indent-gap)',
    });
    expect(declarationsOf(css, '.row')['padding-inline']).toBe(
      'var(--ov-row-inset) var(--ov-spacing-12)',
    );
    expect(css).not.toMatch(/\d+px\s*\*|\*\s*\d+px/u);
  });
});
