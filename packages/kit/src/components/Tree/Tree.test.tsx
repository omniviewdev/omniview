import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { createRef, useLayoutEffect, useState, type ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cssRules } from '../../../scripts/cssRules.ts';
import { createMatcher, type Matcher } from '../Highlight';
import { MenuHost, type MenuItem } from '../Menu';
import { Tree, type TreeHandle, type TreeNode, type TreeProps } from './Tree';

const SETTINGS: readonly TreeNode[] = [
  {
    id: 'core',
    label: 'Appearance & Behavior',
    emphasis: 'strong',
    children: [
      { id: 'appearance', label: 'Appearance' },
      { id: 'menus', label: 'Menus and Toolbars' },
      {
        id: 'system',
        label: 'System Settings',
        children: [
          { id: 'proxy', label: 'HTTP Proxy' },
          { id: 'updates', label: 'Updates', modified: true },
        ],
      },
      { id: 'notifications', label: 'Notifications', count: 3 },
    ],
  },
  { id: 'keymap', label: 'Keymap', emphasis: 'strong' },
  {
    id: 'editor',
    label: 'Editor',
    emphasis: 'strong',
    children: [
      { id: 'fonts', label: 'Font' },
      { id: 'general', label: 'General' },
    ],
  },
];

const flat = (...names: readonly string[]): readonly TreeNode[] =>
  names.map((id) => ({ id, label: id }));

describe('the focus when its row leaves the tree', () => {
  const draw = (nodes: readonly TreeNode[]) => (
    <>
      <button type="button">Elsewhere</button>
      <Tree label="Rows" nodes={nodes} open={new Set()} onOpenChange={() => undefined} />
    </>
  );
  const row = (name: string) => screen.getByRole('treeitem', { name });

  it('goes to the row that has its place, else the last, else the tree itself', () => {
    const { rerender } = render(draw(flat('a', 'b', 'c')));
    act(() => {
      row('b').focus();
    });
    rerender(draw(flat('a', 'c')));
    expect(document.activeElement).toBe(row('c'));
    rerender(draw(flat('a')));
    expect(document.activeElement).toBe(row('a'));
    rerender(draw([]));
    expect(document.activeElement).toBe(screen.getByRole('tree'));
    rerender(draw(flat('d')));
    expect(document.activeElement).toBe(row('d'));
  });

  it('goes to the row next to the place it had last, whatever came in above it since', () => {
    const { rerender } = render(draw(flat('a', 'b', 'c')));
    act(() => {
      row('b').focus();
    });
    rerender(draw(flat('x1', 'x2', 'x3', 'a', 'b', 'c')));
    rerender(draw(flat('x1', 'x2', 'x3', 'a', 'c')));
    expect(document.activeElement).toBe(row('c'));
  });

  it('is not asked back, nor the scroll, by a row that was scrolled out of the document before it left', () => {
    const names = Array.from({ length: 900 }, (_, at) => `r${String(at)}`);
    const { rerender } = render(draw(flat(...names)));
    act(() => {
      row('r3').focus();
    });
    const tree = screen.getByRole('tree');
    tree.scrollTop = 6000;
    fireEvent.scroll(tree);
    expect(screen.queryByRole('treeitem', { name: 'r3' })).toBeNull();
    rerender(draw(flat(...names.filter((name) => name !== 'r3'))));
    expect(tree.scrollTop).toBe(6000);
    expect(document.activeElement).toBe(document.body);
  });

  it('goes to its next row also when another row is revealed in the same update', () => {
    const handle = createRef<TreeHandle>();
    const Followed = ({
      nodes,
      current,
    }: {
      readonly nodes: readonly TreeNode[];
      readonly current: string;
    }) => {
      useLayoutEffect(() => {
        handle.current?.reveal(current);
      }, [current]);
      return (
        <Tree
          label="Rows"
          nodes={nodes}
          open={new Set()}
          onOpenChange={() => undefined}
          handle={handle}
        />
      );
    };

    const { rerender } = render(<Followed nodes={flat('a', 'b', 'c')} current="a" />);
    act(() => {
      row('b').focus();
    });
    rerender(<Followed nodes={flat('a', 'c', 'page')} current="page" />);
    expect(document.activeElement).toBe(row('c'));
  });

  it('is left where it is when it is not on that row', () => {
    const { rerender } = render(draw(flat('a', 'b')));
    act(() => {
      row('b').focus();
    });
    act(() => {
      screen.getByRole('button').focus();
    });
    rerender(draw(flat('a')));
    expect(document.activeElement).toBe(screen.getByRole('button'));
    act(() => {
      row('a').focus();
    });
    act(() => {
      row('a').blur();
    });
    rerender(draw(flat('b')));
    expect(document.activeElement).toBe(document.body);
  });
});

const ids = () => screen.getAllByRole('treeitem').map((item) => item.getAttribute('data-ov-id'));
const item = (id: string) => {
  const found = screen
    .getAllByRole('treeitem')
    .find((candidate) => candidate.getAttribute('data-ov-id') === id);
  if (found === undefined) {
    throw new Error(`no row ${id}`);
  }

  return found;
};

type HarnessProps = Partial<Omit<TreeProps, 'open' | 'onOpenChange'>> & {
  readonly start?: readonly string[];
  readonly onOpen?: (open: ReadonlySet<string>) => void;
};

function Harness({
  nodes = SETTINGS,
  start = ['core'],
  onOpen,
  selected: initial,
  onSelect,
  ...rest
}: HarnessProps): ReactElement {
  const [open, setOpen] = useState<ReadonlySet<string>>(() => new Set(start));
  const [selected, setSelected] = useState(initial);
  return (
    <MenuHost>
      <Tree
        label="Settings"
        nodes={nodes}
        open={open}
        onOpenChange={(next) => {
          onOpen?.(next);
          setOpen(next);
        }}
        selected={selected}
        onSelect={(id, node, click) => {
          setSelected(id);
          if (click === undefined) {
            onSelect?.(id, node);
          } else {
            onSelect?.(id, node, click);
          }
        }}
        {...rest}
      />
    </MenuHost>
  );
}

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(900);
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe = vi.fn();
      unobserve = vi.fn();
      disconnect = vi.fn();
    },
  );
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('Tree structure', () => {
  // WebKit reads a tree as an outline only where nothing but rows, groups and "presentation" stands in it; it does not count "none", its synonym. Else VoiceOver says no level and not whether a row is open.
  it('holds nothing between itself and its rows that takes the outline from VoiceOver', () => {
    render(<Harness selected="appearance" />);
    const between = [...screen.getByRole('tree').querySelectorAll('*')].filter(
      (element) =>
        element.querySelector('[role="treeitem"]') !== null &&
        element.closest('[role="treeitem"]') === null,
    );
    expect(between.length).toBeGreaterThan(0);
    for (const element of between) {
      expect(element.getAttribute('role')).toMatch(/^(presentation|group)$/);
    }
  });

  it('is one named tree whose rows say their level, place in the set and state', () => {
    render(<Harness selected="appearance" />);
    const tree = screen.getByRole('tree', { name: 'Settings' });
    expect(within(tree).getAllByRole('treeitem')).toHaveLength(7);
    expect(ids()).toEqual([
      'core',
      'appearance',
      'menus',
      'system',
      'notifications',
      'keymap',
      'editor',
    ]);
    const core = item('core');
    expect(core.getAttribute('aria-level')).toBe('1');
    expect(core.getAttribute('aria-expanded')).toBe('true');
    expect(core.getAttribute('aria-setsize')).toBe('3');
    expect(core.getAttribute('aria-posinset')).toBe('1');
    expect(item('system').getAttribute('aria-level')).toBe('2');
    expect(item('system').getAttribute('aria-expanded')).toBe('false');
    expect(item('system').getAttribute('aria-posinset')).toBe('3');
    expect(item('keymap').hasAttribute('aria-expanded')).toBe(false);
    expect(item('appearance').getAttribute('aria-selected')).toBe('true');
    expect(item('menus').getAttribute('aria-selected')).toBe('false');
  });

  it('names a row by its label and the facts it carries', () => {
    render(<Harness start={['core', 'system']} />);
    expect(screen.getByRole('treeitem', { name: 'Notifications, 3' })).toBeTruthy();
    expect(screen.getByRole('treeitem', { name: 'Updates, Modified' })).toBeTruthy();
  });

  it('adds the spoken words of a row after its facts', () => {
    render(
      <Tree
        label="Keys"
        nodes={[{ id: 'a', label: 'Toggle panel', modified: true, spoken: 'Control J' }]}
        open={new Set()}
        onOpenChange={vi.fn()}
      />,
    );
    expect(
      screen.getByRole('treeitem', { name: 'Toggle panel, Modified, Control J' }),
    ).toBeTruthy();
  });

  it('reserves the disclosure slot on every row and draws the chevron only on groups', () => {
    render(<Harness />);
    for (const row of screen.getAllByRole('treeitem')) {
      expect(row.querySelectorAll('[data-ov-part="disclosure"]')).toHaveLength(1);
      expect(row.querySelectorAll('[data-ov-part="disclosure"] svg')).toHaveLength(
        row.hasAttribute('aria-expanded') ? 1 : 0,
      );
    }
  });

  it('writes the depth of a row from its level, for the indentation tokens', () => {
    render(<Harness start={['core', 'system']} />);
    expect(item('core').getAttribute('data-ov-depth')).toBe('0');
    expect(item('system').getAttribute('data-ov-depth')).toBe('1');
    expect(item('proxy').getAttribute('data-ov-depth')).toBe('2');
  });

  it('has no axe violations', async () => {
    const { container } = render(<Harness selected="appearance" />);
    const results = await axe.run(container, { rules: { 'color-contrast': { enabled: false } } });
    expect(results.violations).toEqual([]);
  });
});

describe('Tree keyboard', () => {
  it('holds one Tab stop: the selected row, else the first', () => {
    const { unmount } = render(<Harness selected="menus" />);
    expect(
      screen
        .getAllByRole('treeitem')
        .filter((row) => row.tabIndex === 0)
        .map((row) => row.getAttribute('data-ov-id')),
    ).toEqual(['menus']);
    unmount();
    render(<Harness />);
    expect(
      screen
        .getAllByRole('treeitem')
        .filter((row) => row.tabIndex === 0)
        .map((row) => row.getAttribute('data-ov-id')),
    ).toEqual(['core']);
  });

  it('moves focus and the Tab stop with the arrows, Home and End, and selects nothing', () => {
    const onSelect = vi.fn();
    render(<Harness onSelect={onSelect} />);
    act(() => {
      item('core').focus();
    });
    fireEvent.keyDown(item('core'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(item('appearance'));
    expect(item('appearance').tabIndex).toBe(0);
    expect(item('core').tabIndex).toBe(-1);
    fireEvent.keyDown(item('appearance'), { key: 'End' });
    expect(document.activeElement).toBe(item('editor'));
    fireEvent.keyDown(item('editor'), { key: 'ArrowUp' });
    expect(document.activeElement).toBe(item('keymap'));
    fireEvent.keyDown(item('keymap'), { key: 'Home' });
    expect(document.activeElement).toBe(item('core'));
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('opens a group with Right then enters it, and closes it with Left then goes to the parent', () => {
    const onOpen = vi.fn();
    render(<Harness onOpen={onOpen} />);
    act(() => {
      item('system').focus();
    });
    fireEvent.keyDown(item('system'), { key: 'ArrowRight' });
    expect(onOpen).toHaveBeenLastCalledWith(new Set(['core', 'system']));
    expect(item('system').getAttribute('aria-expanded')).toBe('true');
    fireEvent.keyDown(item('system'), { key: 'ArrowRight' });
    expect(document.activeElement).toBe(item('proxy'));
    fireEvent.keyDown(item('proxy'), { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(item('system'));
    fireEvent.keyDown(item('system'), { key: 'ArrowLeft' });
    expect(item('system').getAttribute('aria-expanded')).toBe('false');
  });

  it('opens every group among the siblings of the row with *', () => {
    render(<Harness />);
    act(() => {
      item('core').focus();
    });
    fireEvent.keyDown(item('core'), { key: '*' });
    expect(item('editor').getAttribute('aria-expanded')).toBe('true');
    expect(ids()).toContain('fonts');
    expect(item('system').getAttribute('aria-expanded')).toBe('false');
  });

  it('goes to the next row whose label starts with what is typed, and repeats cycle', () => {
    render(<Harness />);
    act(() => {
      item('core').focus();
    });
    fireEvent.keyDown(item('core'), { key: 'n' });
    expect(document.activeElement).toBe(item('notifications'));
    fireEvent.keyDown(item('notifications'), { key: 'e' });
    expect(document.activeElement).toBe(item('notifications'));
    fireEvent.keyDown(item('notifications'), { key: 'k', ctrlKey: true });
    expect(document.activeElement).toBe(item('notifications'));
  });

  it('selects the focused row with Enter and Space, and activates a leaf', () => {
    const onSelect = vi.fn();
    const onActivate = vi.fn();
    render(<Harness onSelect={onSelect} onActivate={onActivate} />);
    act(() => {
      item('menus').focus();
    });
    fireEvent.keyDown(item('menus'), { key: ' ' });
    expect(onSelect).toHaveBeenLastCalledWith('menus', expect.objectContaining({ id: 'menus' }));
    fireEvent.keyDown(item('menus'), { key: 'Enter' });
    expect(onActivate).toHaveBeenLastCalledWith('menus', expect.objectContaining({ id: 'menus' }));
  });

  it('toggles a group with Enter and selects it', () => {
    const onSelect = vi.fn();
    render(<Harness onSelect={onSelect} />);
    act(() => {
      item('editor').focus();
    });
    fireEvent.keyDown(item('editor'), { key: 'Enter' });
    expect(item('editor').getAttribute('aria-expanded')).toBe('true');
    expect(onSelect).toHaveBeenLastCalledWith('editor', expect.objectContaining({ id: 'editor' }));
  });
});

describe('Tree pointer', () => {
  it('selects on click, activates on double click, and toggles on the chevron alone', () => {
    const onSelect = vi.fn();
    const onActivate = vi.fn();
    render(<Harness onSelect={onSelect} onActivate={onActivate} />);
    fireEvent.click(item('menus'));
    expect(onSelect).toHaveBeenCalledTimes(1);
    fireEvent.click(item('menus'));
    expect(onSelect).toHaveBeenCalledTimes(1);
    fireEvent.doubleClick(item('menus'));
    expect(onActivate).toHaveBeenCalledWith('menus', expect.objectContaining({ id: 'menus' }));
    onSelect.mockClear();
    fireEvent.click(item('editor').querySelector('[data-ov-part="disclosure"]')!);
    expect(item('editor').getAttribute('aria-expanded')).toBe('true');
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('chooses the selected row again when it is told to, and hands the click to the caller', () => {
    const onSelect = vi.fn();
    render(<Harness onSelect={onSelect} selectAgain />);
    fireEvent.click(item('menus'), { shiftKey: true });
    fireEvent.click(item('menus'));
    expect(onSelect).toHaveBeenCalledTimes(2);
    expect(onSelect.mock.calls[0]?.[2]).toEqual(expect.objectContaining({ shiftKey: true }));
  });

  it('opens and closes a group on a click anywhere on it, without selecting it, when told to', () => {
    const onSelect = vi.fn();
    render(<Harness onSelect={onSelect} expandOnClick />);
    fireEvent.click(item('editor'));
    expect(item('editor').getAttribute('aria-expanded')).toBe('true');
    fireEvent.click(item('editor'));
    expect(item('editor').getAttribute('aria-expanded')).toBe('false');
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('tells the middle button, and lets the caller keep the focus where it is on a press', () => {
    const onAuxSelect = vi.fn();
    render(<Harness onAuxSelect={onAuxSelect} holdFocus={(node) => node.id === 'menus'} />);
    fireEvent(item('menus'), new MouseEvent('auxclick', { bubbles: true, button: 1 }));
    expect(onAuxSelect).toHaveBeenCalledWith(
      'menus',
      expect.objectContaining({ id: 'menus' }),
      expect.anything(),
    );
    expect(fireEvent.mouseDown(item('menus'))).toBe(false);
    expect(fireEvent.mouseDown(item('keymap'))).toBe(true);
  });

  it('tells the intent of a row once per row, not per part of it: a pointer of a mouse or a pen, never a touch, and the focus', () => {
    const onIntent = vi.fn();
    render(<Harness onIntent={onIntent} />);
    const part = item('menus').querySelector('[data-ov-part="label"]')!;
    fireEvent.pointerOver(item('menus'), { pointerType: 'mouse' });
    fireEvent.pointerOut(part, { pointerType: 'mouse', relatedTarget: item('menus') });
    fireEvent.pointerOut(item('menus'), { pointerType: 'mouse' });
    fireEvent.pointerOver(item('keymap'), { pointerType: 'touch' });
    act(() => {
      item('keymap').focus();
      item('keymap').blur();
    });
    expect(onIntent.mock.calls.map(([id, , phase, how]) => [id, phase, how])).toEqual([
      ['menus', 'on', 'pointer'],
      ['menus', 'off', 'pointer'],
      ['keymap', 'on', 'focus'],
      ['keymap', 'off', 'focus'],
    ]);
  });

  it('holds the count column empty for a count that is not known yet, and draws an estimate with a tilde and names it "about"', () => {
    render(
      <Harness
        nodes={[
          { id: 'a', label: 'Alpha', count: null },
          { id: 'b', label: 'Beta', count: 1234, countApproximate: true },
        ]}
      />,
    );
    expect(item('a').querySelector('[data-ov-part="count"]')?.textContent).toBe('');
    expect(item('a').getAttribute('aria-label')).toBe('Alpha');
    expect(item('b').querySelector('[data-ov-part="count"]')?.textContent).toBe(' ~1,234');
    expect(item('b').getAttribute('aria-label')).toBe('Beta, 1,234 approximately');
  });

  it('does not select or activate a disabled row', () => {
    const onSelect = vi.fn();
    render(
      <Harness
        onSelect={onSelect}
        nodes={[
          { id: 'a', label: 'Alpha' },
          { id: 'b', label: 'Beta', disabled: true },
        ]}
      />,
    );
    fireEvent.click(item('b'));
    expect(onSelect).not.toHaveBeenCalled();
    expect(item('b').getAttribute('aria-disabled')).toBe('true');
  });
});

describe('Tree slots', () => {
  it('draws the trailing slot of a row, and the count, the modified dot and the status', () => {
    render(
      <Harness
        start={['core', 'system']}
        trailing={(node) => (node.id === 'keymap' ? <kbd>⌘K</kbd> : null)}
        nodes={[
          ...SETTINGS.slice(0, 1),
          { id: 'keymap', label: 'Keymap', status: { role: 'error', label: 'Conflict' } },
        ]}
      />,
    );
    expect(within(item('keymap')).getByText('⌘K')).toBeTruthy();
    expect(item('keymap').querySelector('[data-ov-part="status"]')).not.toBeNull();
    expect(item('notifications').querySelector('[data-ov-part="count"]')?.textContent).toBe(' 3');
    expect(item('updates').querySelector('[data-ov-part="modified"]')).not.toBeNull();
    expect(item('appearance').querySelector('[data-ov-part="modified"]')).toBeNull();
  });

  it('marks the matches of a search in the labels and nowhere else', () => {
    const matcher = createMatcher('app') as Matcher;
    render(<Harness matcher={matcher} />);
    expect(item('appearance').querySelector('mark')?.textContent).toBe('App');
    expect(item('menus').querySelector('mark')).toBeNull();
    expect(item('notifications').querySelector('mark')).toBeNull();
  });

  it('draws the muted detail after the label', () => {
    render(<Harness nodes={[{ id: 'a', label: 'Copy', detail: 'inherited from Default' }]} />);
    expect(item('a').querySelector('[data-ov-part="detail"]')?.textContent).toBe(
      'inherited from Default',
    );
    expect(item('a').getAttribute('aria-label')).toBe('Copy, inherited from Default');
  });
});

describe('a tree that is inset', () => {
  it('draws its rows one step in and says their levels as they are', () => {
    render(
      <Tree
        label="Rows"
        nodes={[{ id: 'one', label: 'One', children: [{ id: 'two', label: 'Two' }] }]}
        open={new Set(['one'])}
        onOpenChange={() => undefined}
        inset
      />,
    );
    const rows = screen.getAllByRole('treeitem');
    expect(rows.map((row) => row.style.getPropertyValue('--_depth'))).toEqual(['1', '2']);
    expect(rows.map((row) => row.getAttribute('aria-level'))).toEqual(['1', '2']);
  });
});

describe('Tree context menu', () => {
  it('opens the menu of the focused row with Shift+F10 and of the row clicked on with the pointer', () => {
    const menu = vi.fn((node: TreeNode): readonly MenuItem[] => [
      { kind: 'action', id: 'copy', label: `Copy ${node.id}`, onSelect: () => undefined },
    ]);
    render(<Harness contextMenu={menu} />);
    act(() => {
      item('menus').focus();
    });
    fireEvent.keyDown(item('menus'), { key: 'F10', shiftKey: true });
    expect(screen.getByRole('menuitem', { name: 'Copy menus' })).toBeTruthy();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    fireEvent.contextMenu(item('keymap'), { clientX: 10, clientY: 10, button: 2 });
    expect(screen.getByRole('menuitem', { name: 'Copy keymap' })).toBeTruthy();
  });

  it('asks nothing until a menu is opened', () => {
    const menu = vi.fn((): readonly MenuItem[] => []);
    render(<Harness contextMenu={menu} />);
    expect(menu).not.toHaveBeenCalled();
  });
});

/** The ids of the nodes whose label was read since `touched.clear()`: a row reads its node's label whenever it draws, and nothing else in the tree does without a typed key. */
const touched = new Set<string>();

function counted(id: string, label: string, children?: TreeNode[]): TreeNode {
  return {
    id,
    get label() {
      touched.add(id);
      return label;
    },
    ...(children === undefined ? {} : { children }),
  };
}

function wide(): TreeNode[] {
  // 100 groups of 100 leaves: 10,100 nodes, all of them on screen when every group is open.
  return Array.from({ length: 100 }, (_, group) =>
    counted(
      `g${String(group)}`,
      `Group ${String(group)}`,
      Array.from({ length: 100 }, (__, leaf) =>
        counted(`g${String(group)}.${String(leaf)}`, `Item ${String(group)}.${String(leaf)}`),
      ),
    ),
  );
}

describe('Tree at scale', () => {
  const nodes = wide();
  const every = new Set(nodes.map((node) => node.id));

  it('draws a window of the 10,100 rows, not all of them', () => {
    render(<Harness nodes={nodes} start={[...every]} />);
    expect(screen.getAllByRole('treeitem').length).toBeLessThanOrEqual(60);
    expect(item('g0').getAttribute('aria-posinset')).toBe('1');
    expect(screen.getByRole('tree').querySelector('[data-ov-part="canvas"]')).not.toBeNull();
  });

  it('draws every row of a small tree whatever the height asks, and of a tall one when it is told not to window', () => {
    // A tree windows above 200 rows. The rows either side of that are enough, and thousands of unwindowed rows cost jsdom seconds under load.
    const flat = (count: number) =>
      Array.from({ length: count }, (_, index) => ({
        id: `r${String(index)}`,
        label: `Row ${String(index)}`,
      }));
    const drawn = () => screen.getByRole('tree').querySelectorAll('[role="treeitem"]').length;
    for (const height of ['fill', 'content'] as const) {
      const small = render(<Harness nodes={flat(200)} height={height} />);
      expect(drawn()).toBe(200);
      small.unmount();
    }

    const windowed = render(<Harness nodes={flat(201)} />);
    expect(drawn()).toBeLessThanOrEqual(60);
    windowed.unmount();
    render(<Harness nodes={flat(201)} virtual={false} />);
    // By role: a row that is drawn but hidden from a reader does not count.
    expect(screen.getAllByRole('treeitem')).toHaveLength(201);
  });

  it('draws again only the two rows that gain and lose the Tab stop on an arrow key', () => {
    render(<Harness nodes={nodes} start={[...every]} />);
    act(() => {
      item('g0').focus();
    });
    touched.clear();
    fireEvent.keyDown(item('g0'), { key: 'ArrowDown' });
    expect([...touched].sort()).toEqual(['g0', 'g0.0']);
    touched.clear();
    fireEvent.keyDown(item('g0.0'), { key: 'ArrowDown' });
    expect([...touched].sort()).toEqual(['g0.0', 'g0.1']);
    expect(document.activeElement).toBe(item('g0.1'));
  });

  it('re-renders none of the rows that stay when the window moves', () => {
    render(<Harness nodes={nodes} start={[...every]} />);
    const tree = screen.getByRole('tree');
    const before = new Set(ids());
    touched.clear();
    Object.defineProperty(tree, 'scrollTop', {
      configurable: true,
      writable: true,
      value: 24 * 30,
    });
    fireEvent.scroll(tree);
    expect(item('g0.29')).toBeTruthy();
    for (const id of touched) {
      expect(before.has(id)).toBe(false);
    }

    expect(screen.getAllByRole('treeitem').length).toBeLessThanOrEqual(60);
  });

  it('keeps a row that is focused and scrolled away reachable: End scrolls to the last row and focuses it', () => {
    render(<Harness nodes={nodes} start={[...every]} />);
    act(() => {
      item('g0').focus();
    });
    fireEvent.keyDown(item('g0'), { key: 'End' });
    expect(document.activeElement).toBe(item('g99.99'));
  });
});

describe('Tree handle', () => {
  function Handled({ onHandle }: { readonly onHandle: (handle: TreeHandle) => void }) {
    const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
    return (
      <Tree
        label="Settings"
        nodes={SETTINGS}
        open={open}
        onOpenChange={setOpen}
        handle={(handle) => {
          if (handle !== null) {
            onHandle(handle);
          }
        }}
      />
    );
  }

  it('expands all, collapses all, reveals a row under closed groups and focuses it', () => {
    let handle: TreeHandle | undefined;
    render(<Handled onHandle={(next) => (handle = next)} />);
    expect(ids()).toEqual(['core', 'keymap', 'editor']);
    act(() => handle?.expandAll());
    expect(ids()).toContain('proxy');
    act(() => handle?.collapseAll());
    expect(ids()).toEqual(['core', 'keymap', 'editor']);
    act(() => handle?.reveal('proxy'));
    expect(ids()).toContain('proxy');
    act(() => handle?.focus('updates'));
    expect(document.activeElement).toBe(item('updates'));
  });
});

describe('Tree geometry', () => {
  const css = async () =>
    cssRules(await readFile(path.join(import.meta.dirname, 'Tree.module.css'), 'utf8'));

  it('starts a row at the row inset plus its depth times the indent step, from the tokens', async () => {
    const rules = await css();
    const row = rules.find((rule) => rule.selector === '.row');
    expect(row?.declarations['padding-inline-start']).toBe(
      'calc(var(--ov-row-inset) + var(--_depth) * var(--ov-indent-step))',
    );
  });

  it('gives the disclosure slot the token width and the gap the token gap, on leaves too', async () => {
    const rules = await css();
    expect(rules.find((rule) => rule.selector === '.disclosure')?.declarations['inline-size']).toBe(
      'var(--ov-disclosure-size)',
    );
    expect(rules.find((rule) => rule.selector === '.row')?.declarations.gap).toBe(
      'var(--ov-indent-gap)',
    );
  });

  it('fills a chosen row with what the theme says, 6 px off both edges, and draws no ring on top of it', async () => {
    const rules = await css();
    const said = (selector: string) =>
      rules.find((rule) => rule.selector === selector)?.declarations;
    expect(said('.row')?.['inset-inline']).toBe('var(--ov-spacing-6)');
    expect(said('.row[data-ov-chosen]')?.['background-color']).toBe('var(--ov-chosen-fill)');
    expect(said('.row[data-ov-chosen]:focus')?.outline).toBe('0');
  });
});
