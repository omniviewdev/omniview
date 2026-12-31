import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cssRules } from '../../../scripts/cssRules.ts';
import { MenuHost } from '../Menu';
import * as examples from './ObjectTree.examples';
import { admit, CLIP_AT, CLIP_MARK, hiddenIn, OBJECT_TREE_BUDGETS, TABLE_SCAN } from './model';
import {
  concealedValue,
  ObjectTree,
  type ObjectCopy,
  type ObjectField,
  type ObjectPath,
  type ObjectTreeProps,
} from './ObjectTree';

const css = await readFile(path.join(import.meta.dirname, 'ObjectTree.module.css'), 'utf8');

type Value = Record<string, unknown>;

const VALUE: Value = {
  metadata: { name: 'widget', labels: { tier: 'one' } },
  spec: {
    size: 3,
    tags: ['a', 'b'],
    settings: { mode: 'fast', deep: { deeper: { needle: 'found it' } } },
  },
  note: 'plain',
};

const rows = () => screen.getAllByRole('treeitem');

/**
 * The JSON Pointer of each row, made from the rows above it as a reader would: a row's segment is its index (an element) or its name. The document holds no path.
 * A mark of what was not shown has none.
 */
const ids = (): Array<string | null> => {
  const above: string[] = [];
  return rows().map((candidate) => {
    const segment =
      candidate.getAttribute('data-ov-index') ??
      candidate.querySelector('[data-ov-part="key"]')?.textContent ??
      '';
    above.length = Number(candidate.getAttribute('aria-level')) - 1;
    above.push(`/${segment.replaceAll('~', '~0').replaceAll('/', '~1')}`);
    return candidate.getAttribute('data-ov-kind') === 'more' ? null : above.join('');
  });
};

/** The chevron of a row. */
const chevron = (id: string): Element => {
  const found = row(id).querySelector('[data-ov-part="disclosure"]');
  if (found === null) {
    throw new Error(`no chevron on ${id}`);
  }

  return found;
};

const row = (id: string): HTMLElement => {
  const found = rows()[ids().indexOf(id)];
  if (found === undefined) {
    throw new Error(`no row ${id}; rows are ${ids().join(', ')}`);
  }

  return found;
};

function Harness({ onCopy = () => undefined, ...rest }: Partial<ObjectTreeProps>): ReactElement {
  return (
    <MenuHost>
      <ObjectTree label="Widget" value={VALUE} onCopy={onCopy} {...rest} />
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

describe('ObjectTree structure', () => {
  // WebKit reads a tree as an outline only where nothing but rows, groups and "presentation" stands in it; it does not count "none", its synonym. Else VoiceOver says no level and not whether a row is open.
  it('holds nothing between itself and its rows that takes the outline from VoiceOver', () => {
    render(<ObjectTree onCopy={() => undefined} label="Object" value={VALUE} />);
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

  it('is one named tree whose rows say their level, place in the set and whether they are open', () => {
    render(<Harness expandDepth={1} />);
    expect(screen.getByRole('tree', { name: 'Widget' })).toBeTruthy();
    expect(ids()).toEqual([
      '/metadata',
      '/metadata/name',
      '/metadata/labels',
      '/spec',
      '/spec/size',
      '/spec/tags',
      '/spec/settings',
      '/note',
    ]);
    const metadata = row('/metadata');
    expect(metadata.getAttribute('aria-level')).toBe('1');
    expect(metadata.getAttribute('aria-expanded')).toBe('true');
    expect(metadata.getAttribute('aria-setsize')).toBe('3');
    expect(row('/spec').getAttribute('aria-posinset')).toBe('2');
    expect(row('/metadata/name').getAttribute('aria-level')).toBe('2');
    expect(row('/metadata/labels').getAttribute('aria-expanded')).toBe('false');
    expect(row('/note').hasAttribute('aria-expanded')).toBe(false);
  });

  it('names a row by its name, what it shows of its value, and what the model knows of its field', () => {
    const field = (at: ObjectPath): ObjectField | undefined =>
      at.join('.') === 'metadata.name'
        ? { type: 'string', required: true, readOnly: true, description: 'The name.' }
        : undefined;
    render(<Harness field={field} />);
    expect(row('/metadata/name').getAttribute('aria-label')).toBe(
      'name, widget, required, string, read-only, The name.',
    );
    expect(row('/metadata').getAttribute('aria-label')).toBe(
      'metadata, 2 fields, not in the schema',
    );
    expect(row('/spec/tags') === undefined).toBe(false);
  });

  it('starts as deep open as it is told', () => {
    render(<Harness expandDepth={0} />);
    expect(ids()).toEqual(['/metadata', '/spec', '/note']);
    expect(row('/metadata').getAttribute('aria-expanded')).toBe('false');
  });

  it('keeps the groups open at the same paths when the value changes', () => {
    const { rerender } = render(<Harness expandDepth={0} />);
    fireEvent.click(chevron('/spec'));
    rerender(<Harness expandDepth={0} value={{ ...VALUE, spec: { size: 4 }, added: 'new' }} />);
    expect(ids()).toEqual(['/metadata', '/spec', '/spec/size', '/note', '/added']);
    expect(within(row('/spec/size')).getByText('4')).toBeTruthy();
  });

  it('draws a value in one line and a group as how many it holds', () => {
    render(<Harness expandDepth={0} />);
    expect(within(row('/note')).getByText('plain')).toBeTruthy();
    expect(within(row('/spec')).getByText('3 fields')).toBeTruthy();
  });

  it('draws a value that is no group as one row, and says when there is nothing to show', () => {
    const { unmount } = render(<Harness value="only" />);
    expect(rows()).toHaveLength(1);
    unmount();
    render(<Harness value={{}} />);
    expect(within(rows()[0]!).getByText('0 fields')).toBeTruthy();
  });

  it('has no axe violations', async () => {
    const { container } = render(<Harness expandDepth={2} field={() => ({ type: 'string' })} />);
    const results = await axe.run(container, { rules: { 'color-contrast': { enabled: false } } });
    expect(results.violations).toEqual([]);
  });
});

describe('ObjectTree keyboard', () => {
  const focus = (id: string) => {
    act(() => {
      row(id).focus();
    });
  };

  it('holds one Tab stop: the first row until another has the focus', () => {
    render(<Harness />);
    expect(rows().filter((candidate) => candidate.tabIndex === 0)).toEqual([row('/metadata')]);
    focus('/spec');
    expect(rows().filter((candidate) => candidate.tabIndex === 0)).toEqual([row('/spec')]);
  });

  it('goes down and up the rows, to the first with Home and to the last with End, and changes nothing else', () => {
    render(<Harness />);
    focus('/metadata');
    fireEvent.keyDown(row('/metadata'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(row('/metadata/name'));
    fireEvent.keyDown(row('/metadata/name'), { key: 'ArrowUp' });
    expect(document.activeElement).toBe(row('/metadata'));
    fireEvent.keyDown(row('/metadata'), { key: 'End' });
    expect(document.activeElement).toBe(row('/note'));
    fireEvent.keyDown(row('/note'), { key: 'Home' });
    expect(document.activeElement).toBe(row('/metadata'));
    expect(ids()).toHaveLength(8);
  });

  it('opens a group with Right then enters it, and closes it with Left then goes to the parent, down a nested object', () => {
    render(<Harness expandDepth={0} />);
    focus('/spec');
    fireEvent.keyDown(row('/spec'), { key: 'ArrowRight' });
    expect(row('/spec').getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(row('/spec'));
    fireEvent.keyDown(row('/spec'), { key: 'ArrowRight' });
    expect(document.activeElement).toBe(row('/spec/size'));
    fireEvent.keyDown(row('/spec/size'), { key: 'ArrowDown' });
    fireEvent.keyDown(row('/spec/tags'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(row('/spec/settings'));
    fireEvent.keyDown(row('/spec/settings'), { key: 'ArrowRight' });
    fireEvent.keyDown(row('/spec/settings'), { key: 'ArrowRight' });
    fireEvent.keyDown(row('/spec/settings/mode'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(row('/spec/settings/deep'));
    fireEvent.keyDown(row('/spec/settings/deep'), { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(row('/spec/settings'));
    fireEvent.keyDown(row('/spec/settings'), { key: 'ArrowLeft' });
    expect(row('/spec/settings').getAttribute('aria-expanded')).toBe('false');
    fireEvent.keyDown(row('/spec/settings'), { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(row('/spec'));
  });

  it('opens or closes a group with Enter, and opens the siblings with *', () => {
    render(<Harness expandDepth={0} />);
    focus('/metadata');
    fireEvent.keyDown(row('/metadata'), { key: 'Enter' });
    expect(row('/metadata').getAttribute('aria-expanded')).toBe('true');
    fireEvent.keyDown(row('/metadata'), { key: 'Enter' });
    expect(row('/metadata').getAttribute('aria-expanded')).toBe('false');
    fireEvent.keyDown(row('/metadata'), { key: '*' });
    expect(row('/spec').getAttribute('aria-expanded')).toBe('true');
    expect(row('/metadata').getAttribute('aria-expanded')).toBe('true');
  });

  it('goes to the next name that starts with what is typed', () => {
    render(<Harness />);
    focus('/metadata');
    fireEvent.keyDown(row('/metadata'), { key: 'n' });
    expect(document.activeElement).toBe(row('/metadata/name'));
    fireEvent.keyDown(row('/metadata/name'), { key: 'n' });
    expect(document.activeElement).toBe(row('/note'));
  });

  it('opens and closes a group on its chevron', () => {
    render(<Harness expandDepth={0} />);
    fireEvent.click(chevron('/spec'));
    expect(row('/spec').getAttribute('aria-expanded')).toBe('true');
    fireEvent.click(chevron('/spec'));
    expect(row('/spec').getAttribute('aria-expanded')).toBe('false');
  });
});

describe('ObjectTree copy', () => {
  const LONG = `${'0123456789'.repeat(40)}END`;

  const copyFrom = (id: string, item: 'Copy path' | 'Copy value') => {
    act(() => {
      row(id).focus();
    });
    fireEvent.keyDown(row(id), { key: 'F10', shiftKey: true });
    fireEvent.click(screen.getByRole('menuitem', { name: item }));
  };

  it('copies the path of a row as a JSON Pointer and as segments, from its menu', () => {
    const onCopy = vi.fn<(copy: ObjectCopy) => void>();
    render(<Harness onCopy={onCopy} expandDepth={3} value={{ 'a/b': { list: [{ x: 1 }] } }} />);
    copyFrom('/a~1b/list/0/x', 'Copy path');
    expect(onCopy).toHaveBeenCalledWith({
      kind: 'path',
      text: '/a~1b/list/0/x',
      path: ['a/b', 'list', 0, 'x'],
    });
  });

  it('copies the whole value of a row that is cut: the row shows its start and the mark, the copy has all of it', () => {
    const onCopy = vi.fn<(copy: ObjectCopy) => void>();
    render(<Harness onCopy={onCopy} value={{ long: LONG }} />);
    const shown = within(row('/long')).getByText(/^0123/).textContent ?? '';
    expect(shown.endsWith(CLIP_MARK)).toBe(true);
    expect(shown.length).toBe(CLIP_AT + 1);
    copyFrom('/long', 'Copy value');
    expect(onCopy).toHaveBeenCalledWith({ kind: 'value', text: LONG, path: ['long'] });
  });

  it('copies a group as indented JSON', () => {
    const onCopy = vi.fn<(copy: ObjectCopy) => void>();
    render(<Harness onCopy={onCopy} value={{ g: { a: 1 } }} />);
    copyFrom('/g', 'Copy value');
    expect(onCopy).toHaveBeenCalledWith({ kind: 'value', text: '{\n  "a": 1\n}', path: ['g'] });
  });

  it('copies the value of the focused row with the copy key, and takes it from the browser', () => {
    const onCopy = vi.fn<(copy: ObjectCopy) => void>();
    render(<Harness onCopy={onCopy} value={{ long: LONG }} />);
    act(() => {
      row('/long').focus();
    });
    const allowed = fireEvent.copy(row('/long'));
    expect(allowed).toBe(false);
    expect(onCopy).toHaveBeenCalledWith({ kind: 'value', text: LONG, path: ['long'] });
  });

  it('leaves the copy key to the browser when words are selected', () => {
    const onCopy = vi.fn<(copy: ObjectCopy) => void>();
    render(<Harness onCopy={onCopy} />);
    const range = document.createRange();
    range.selectNodeContents(row('/note'));
    window.getSelection()?.removeAllRanges();
    window.getSelection()?.addRange(range);
    expect(fireEvent.copy(row('/note'))).toBe(true);
    expect(onCopy).not.toHaveBeenCalled();
    window.getSelection()?.removeAllRanges();
  });

  it('clips a long value at the limit and never changes the value it was given', () => {
    const value = { long: LONG };
    render(<Harness value={value} />);
    expect(value.long).toBe(LONG);
    expect(row('/long').textContent).not.toContain('END');
  });
});

describe('ObjectTree search', () => {
  const search = (query: string) => {
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search Widget' }), {
      target: { value: query },
    });
  };

  it('finds a deep key, opens the groups above it, and leaves out what did not hit', () => {
    render(<Harness expandDepth={0} />);
    expect(ids()).toEqual(['/metadata', '/spec', '/note']);
    search('needle');
    expect(ids()).toEqual([
      '/spec',
      '/spec/settings',
      '/spec/settings/deep',
      '/spec/settings/deep/deeper',
      '/spec/settings/deep/deeper/needle',
    ]);
    expect(row('/spec/settings/deep').getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByText('1 match')).toBeTruthy();
  });

  it('finds a value, marks the match, and counts the hits', () => {
    render(<Harness expandDepth={0} />);
    search('found');
    const mark = row('/spec/settings/deep/deeper/needle').querySelector('mark');
    expect(mark?.textContent).toBe('found');
    search('e');
    expect(
      Number(/^(\d+) matches$/.exec(screen.getByText(/matches$/).textContent ?? '')?.[1]),
    ).toBeGreaterThan(3);
  });

  it('puts every row back, as the person had them, when the search is cleared', () => {
    render(<Harness expandDepth={0} />);
    fireEvent.click(chevron('/metadata'));
    search('needle');
    search('');
    expect(ids()).toEqual(['/metadata', '/metadata/name', '/metadata/labels', '/spec', '/note']);
    expect(row('/spec').getAttribute('aria-expanded')).toBe('false');
  });

  it('lets a group a search opened be closed, and keeps it closed until the query changes', () => {
    render(<Harness expandDepth={0} />);
    search('needle');
    act(() => {
      row('/spec/settings').focus();
    });
    fireEvent.keyDown(row('/spec/settings'), { key: 'ArrowLeft' });
    expect(ids()).toEqual(['/spec', '/spec/settings']);
    search('needl');
    expect(ids()).toContain('/spec/settings/deep/deeper/needle');
  });

  it('says so when nothing matches, and draws no tree with no row in it', () => {
    render(<Harness />);
    search('zzz');
    expect(screen.getByText('Nothing matches')).toBeTruthy();
    expect(screen.queryByRole('tree')).toBeNull();
  });

  it('draws no search field when the caller has its own', () => {
    render(<Harness search={false} />);
    expect(screen.queryByRole('searchbox')).toBeNull();
  });
});

describe('ObjectTree field model', () => {
  const FIELDS: Readonly<Record<string, ObjectField>> = {
    metadata: { type: 'object' },
    'metadata.name': { type: 'string', required: true, description: 'The name of the widget.' },
    'metadata.labels': { type: 'object', readOnly: true },
    spec: { type: ['object', 'null'] },
    'spec.size': { type: 'integer', enum: [1, 2, 3] },
  };
  const field = (at: ObjectPath) =>
    FIELDS[at.filter((segment) => typeof segment === 'string').join('.')];

  it('marks a field the model does not describe, with a name a screen reader says, and no other', () => {
    render(<Harness field={field} expandDepth={2} />);
    const pointers = ids();
    const marked = rows().flatMap((candidate, index) =>
      candidate.querySelector('[data-ov-part="undescribed"]') === null ? [] : [pointers[index]],
    );
    expect(marked).toEqual([
      '/metadata/labels/tier',
      '/spec/tags',
      '/spec/tags/0',
      '/spec/tags/1',
      '/spec/settings',
      '/spec/settings/mode',
      '/spec/settings/deep',
      '/note',
    ]);
    expect(row('/note').getAttribute('aria-label')).toContain('not in the schema');
    expect(row('/metadata/name').getAttribute('aria-label')).not.toContain('not in the schema');
    expect(
      row('/note').querySelector('[data-ov-part="undescribed"]')?.getAttribute('aria-hidden'),
    ).toBe('true');
  });

  it('draws no mark at all when no model is given', () => {
    render(<Harness expandDepth={2} />);
    expect(document.querySelector('[data-ov-part="undescribed"]')).toBeNull();
    expect(document.querySelector('[data-ov-part="type"]')).toBeNull();
  });

  it('draws the type, the required star, the lock and the tip of a field it describes', () => {
    render(<Harness field={field} expandDepth={2} />);
    expect(row('/spec').querySelector('[data-ov-part="type"]')?.textContent).toBe('object | null');
    expect(row('/spec/size').querySelector('[data-ov-part="type"]')?.textContent).toBe(
      'integer enum',
    );
    expect(row('/metadata/name').querySelector('[data-ov-part="required"]')).not.toBeNull();
    expect(row('/metadata/labels').querySelector('[data-ov-part="read-only"]')).not.toBeNull();
    expect(
      row('/metadata/name').querySelector('[data-ov-part="key"]')?.getAttribute('data-ov-tip'),
    ).toBe('The name of the widget.');
    expect(
      row('/spec/size').querySelector('[data-ov-part="key"]')?.getAttribute('data-ov-tip'),
    ).toBe('One of: 1, 2, 3');
  });

  it('asks the model with array positions as numbers', () => {
    const asked: ObjectPath[] = [];
    render(
      <Harness
        value={{ list: [{ x: 1 }] }}
        expandDepth={3}
        field={(at) => {
          asked.push(at);
          return undefined;
        }}
      />,
    );
    expect(asked).toContainEqual(['list', 0, 'x']);
  });
});

describe('ObjectTree tables', () => {
  const ORDER: Value = {
    lines: [
      { sku: 'bolt', quantity: 120, notes: { packing: 'loose' } },
      { sku: 'nut', quantity: 80 },
    ],
  };
  const keyed = (at: ObjectPath): ObjectField | undefined =>
    at.length === 1 && at[0] === 'lines' ? { listKeys: ['sku'] } : undefined;

  it('draws an array whose field has list keys as a table: the column names on its row, one row for each element', () => {
    render(<Harness value={ORDER} field={keyed} />);
    expect(ids()).toEqual(['/lines', '/lines/0', '/lines/1']);
    const head = row('/lines').querySelector('[data-ov-part="columns"]');
    expect(
      [...(head?.querySelectorAll('[data-ov-part="column"]') ?? [])].map(
        (cell) => cell.textContent,
      ),
    ).toEqual(['sku', 'quantity']);
    const bolt = row('/lines/0');
    expect(
      [...bolt.querySelectorAll('[data-ov-part="cell"]')].map((cell) => cell.textContent),
    ).toEqual(['bolt', '120']);
    expect(bolt.getAttribute('aria-label')).toContain('sku: bolt, quantity: 120');
    expect(row('/lines').getAttribute('aria-label')).toContain('columns sku, quantity');
  });

  it('opens the members of an element that are not columns under its row, and only on a row that has some', () => {
    render(<Harness value={ORDER} field={keyed} />);
    expect(row('/lines/0').getAttribute('aria-expanded')).toBe('false');
    expect(row('/lines/1').hasAttribute('aria-expanded')).toBe(false);
    fireEvent.click(chevron('/lines/0'));
    expect(ids()).toEqual(['/lines', '/lines/0', '/lines/0/notes', '/lines/1']);
    expect(row('/lines/0/notes').getAttribute('aria-level')).toBe('3');
  });

  it('draws the same array as plain elements when its field has no list keys', () => {
    render(<Harness value={ORDER} />);
    expect(row('/lines').querySelector('[data-ov-part="columns"]')).toBeNull();
    expect(row('/lines/0').querySelector('[data-ov-part="cells"]')).toBeNull();
    expect(within(row('/lines/0')).getByText('3 fields')).toBeTruthy();
  });

  it('draws the column names only while the table is open', () => {
    render(<Harness value={ORDER} field={keyed} expandDepth={0} />);
    expect(row('/lines').querySelector('[data-ov-part="columns"]')).toBeNull();
    expect(within(row('/lines')).getByText('2 items')).toBeTruthy();
  });

  it('finds a cell of a table row and marks it', () => {
    render(<Harness value={ORDER} field={keyed} />);
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'nut' } });
    expect(ids()).toEqual(['/lines', '/lines/1']);
    expect(row('/lines/1').querySelector('mark')?.textContent).toBe('nut');
  });

  it("asks the field model of every cell, by the cell's own path", () => {
    const asked: ObjectPath[] = [];
    render(
      <Harness
        value={ORDER}
        field={(at) => {
          asked.push(at);
          return keyed(at);
        }}
      />,
    );
    expect(asked).toContainEqual(['lines', 0, 'sku']);
    expect(asked).toContainEqual(['lines', 1, 'quantity']);
  });

  it('opens a member that holds a group under its row when its column was taken for a scalar, so that every search hit is reached', () => {
    const lines = Array.from({ length: TABLE_SCAN + 1 }, (_, index) => ({
      id: index,
      tag: index === TABLE_SCAN ? { deep: 'needle' } : 'plain',
    }));
    render(
      <Harness
        value={{ lines }}
        field={(at) => (at.length === 1 ? { listKeys: ['id'] } : undefined)}
      />,
    );
    expect(row('/lines/0').querySelectorAll('[data-ov-part="cell"]')).toHaveLength(2);
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'needle' } });
    const last = `/lines/${String(TABLE_SCAN)}`;
    expect(ids()).toEqual(['/lines', last, `${last}/tag`, `${last}/tag/deep`]);
  });

  it("finds a column by its name, marks it on the array's row, and shows every row that has it", () => {
    render(<Harness value={ORDER} field={keyed} />);
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'quantity' } });
    expect(ids()).toEqual(['/lines', '/lines/0', '/lines/1']);
    expect(row('/lines').querySelector('[data-ov-part="column"] mark')?.textContent).toBe(
      'quantity',
    );
  });

  it('draws a cell the element does not have as absent, apart from a cell whose value is undefined', () => {
    render(
      <Harness
        value={{
          lines: [
            { sku: 'bolt', quantity: undefined, price: 2 },
            { sku: 'nut', quantity: 3 },
          ],
        }}
        field={keyed}
      />,
    );
    const cells = (id: string) => [...row(id).querySelectorAll('[data-ov-part="cell"]')];
    expect(cells('/lines/0').map((cell) => cell.textContent)).toEqual(['bolt', 'undefined', '2']);
    expect(cells('/lines/1').map((cell) => cell.textContent)).toEqual(['nut', '3', '']);
    expect(cells('/lines/1')[2]?.hasAttribute('data-ov-absent')).toBe(true);
    expect(row('/lines/1').getAttribute('aria-label')).not.toContain('undefined');
    expect(row('/lines/0').getAttribute('aria-label')).toContain('quantity: undefined');
  });
});

describe('ObjectTree untrusted values', () => {
  const search = (query: string) => {
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search Widget' }), {
      target: { value: query },
    });
  };

  const valueOf = (id: string) => row(id).querySelector('[data-ov-part="value"]')?.textContent;

  const copyValue = (id: string) => {
    act(() => {
      row(id).focus();
    });
    fireEvent.keyDown(row(id), { key: 'F10', shiftKey: true });
    fireEvent.click(screen.getByRole('menuitem', { name: 'Copy value' }));
  };

  it('draws a member that points back at a group above it as a circular leaf, and searches it to the end', () => {
    const loop: Value = { name: 'loop' };
    loop.self = loop;
    loop.inner = { back: loop };
    render(<Harness value={loop} expandDepth={3} />);
    expect(valueOf('/self')).toBe('[circular]');
    expect(valueOf('/inner/back')).toBe('[circular]');
    search('loop');
    expect(screen.getByText('1 match')).toBeTruthy();
  });

  it('admits a value nested deeper than the budget without running out of stack, and says what it did not show', () => {
    let deep: Value = { level: 'bottom' };
    for (let level = 0; level < 100_000; level += 1) {
      deep = { level: deep };
    }

    render(<Harness value={deep} expandDepth={OBJECT_TREE_BUDGETS.depth} />);
    expect(rows()).toHaveLength(OBJECT_TREE_BUDGETS.depth + 1);
    expect(screen.getAllByText('[not shown]')).toHaveLength(1);
    search('level');
    expect(screen.getByText(`${String(OBJECT_TREE_BUDGETS.depth)} matches`)).toBeTruthy();
  });

  it('reads the value once, within the budget, and a search reads none of it again', () => {
    let reads = 0;
    const handler: ProxyHandler<Value> = {
      get: (target, key, receiver) => {
        reads += 1;
        return Reflect.get(target, key, receiver) as unknown;
      },
      ownKeys: (target) => {
        reads += 1;
        return Reflect.ownKeys(target);
      },
      getOwnPropertyDescriptor: (target, key) => {
        reads += 1;
        return Reflect.getOwnPropertyDescriptor(target, key);
      },
      getPrototypeOf: (target) => {
        reads += 1;
        return Reflect.getPrototypeOf(target);
      },
    };
    // Every level holds the level under it twice: 2^17 paths through 17 objects.
    let shared: Value = new Proxy({ leaf: 'needle' }, handler);
    for (let level = 0; level < 16; level += 1) {
      shared = new Proxy({ a: shared, b: shared }, handler);
    }

    render(<Harness value={shared} expandDepth={0} />);
    const admitted = reads;
    reads = 0;
    search('needle');
    search('a');
    expect(reads).toBe(0);
    expect(admitted).toBeLessThanOrEqual(4 * OBJECT_TREE_BUDGETS.nodes);
  });

  it('never runs a getter: an accessor is a marked leaf, and copying the group around it does not run it either', () => {
    const getter = vi.fn(() => {
      throw new Error('the getter ran');
    });
    const onCopy = vi.fn<(copy: ObjectCopy) => void>();
    const group = Object.defineProperty({ ok: 1 }, 'boom', { get: getter, enumerable: true });
    render(<Harness value={{ group }} onCopy={onCopy} />);
    expect(valueOf('/group/boom')).toBe('[accessor]');
    copyValue('/group');
    expect(onCopy).toHaveBeenCalledWith({
      kind: 'value',
      text: '{\n  "ok": 1,\n  "boom": "[accessor]"\n}',
      path: ['group'],
    });
    expect(getter).not.toHaveBeenCalled();
  });

  it('draws and copies a value JSON cannot hold as one stated text, and never calls its toJSON', () => {
    const toJSON = vi.fn(() => 'replaced');
    const onCopy = vi.fn<(copy: ObjectCopy) => void>();
    const value = {
      group: {
        big: 12_345_678_901_234_567_890n,
        zero: -0,
        nan: Number.NaN,
        low: Number.NEGATIVE_INFINITY,
        when: new Date(0),
        bytes: new Uint8Array([1, 2]),
        named: function named() {
          return undefined;
        },
        symbol: Symbol('tag'),
        nothing: undefined,
        toJSON,
      },
    };
    render(<Harness value={value} onCopy={onCopy} />);
    expect(
      ['big', 'zero', 'nan', 'low', 'when', 'bytes', 'named', 'symbol', 'nothing'].map((name) =>
        valueOf(`/group/${name}`),
      ),
    ).toEqual([
      '12345678901234567890n',
      '-0',
      'NaN',
      '-Infinity',
      '1970-01-01T00:00:00.000Z',
      'Uint8Array(2) [1, 2]',
      'ƒ named()',
      'Symbol(tag)',
      'undefined',
    ]);
    copyValue('/group/big');
    expect(onCopy).toHaveBeenLastCalledWith({
      kind: 'value',
      text: '12345678901234567890n',
      path: ['group', 'big'],
    });
    copyValue('/group');
    expect(onCopy).toHaveBeenLastCalledWith({
      kind: 'value',
      text: [
        '{',
        '  "big": "12345678901234567890n",',
        '  "zero": -0,',
        '  "nan": "NaN",',
        '  "low": "-Infinity",',
        '  "when": "1970-01-01T00:00:00.000Z",',
        '  "bytes": "Uint8Array(2) [1, 2]",',
        '  "named": "ƒ named()",',
        '  "symbol": "Symbol(tag)",',
        '  "nothing": "undefined",',
        `  "toJSON": "ƒ ${toJSON.name}()"`,
        '}',
      ].join('\n'),
      path: ['group'],
    });
    expect(toJSON).not.toHaveBeenCalled();
  });

  it('draws a member whose proxy throws as an unreadable leaf, and the rest of the object as it is', () => {
    const hostile = new Proxy(
      {},
      {
        ownKeys: () => {
          throw new Error('trap');
        },
      },
    );
    render(<Harness value={{ hostile, fine: 'yes' }} />);
    expect(valueOf('/hostile')).toBe('[unreadable]');
    expect(valueOf('/fine')).toBe('yes');
  });

  it('draws the names __proto__ and constructor as plain members', () => {
    const onCopy = vi.fn<(copy: ObjectCopy) => void>();
    render(
      <Harness
        value={JSON.parse('{"__proto__":{"x":1},"constructor":"c"}') as unknown}
        onCopy={onCopy}
      />,
    );
    expect(ids()).toEqual(['/__proto__', '/__proto__/x', '/constructor']);
    expect(valueOf('/constructor')).toBe('c');
  });

  it('draws the elements an array has, not its holes, and says its length', () => {
    render(<Harness value={{ list: [1, , 3] }} />);
    expect(ids()).toEqual(['/list', '/list/0', '/list/2']);
    expect(within(row('/list')).getByText('3 items')).toBeTruthy();
  });

  it('shows a control or bidi formatting character as a visible escape, so that it cannot reorder what is shown', () => {
    render(<Harness value={{ name: 'abc\u202Edef', nul: 'a\u0000b', tab: 'a\tb' }} />);
    expect(valueOf('/name')).toBe(String.raw`abc\u202Edef`);
    expect(valueOf('/nul')).toBe(String.raw`a\u0000b`);
    expect(valueOf('/tab')).toBe(String.raw`a\tb`);
  });

  it('cuts a long name, and marks only so many matches in a row', () => {
    const long = 'e'.repeat(5000);
    render(<Harness value={{ [long]: 'e'.repeat(5000) }} />);
    const key = rows()[0]?.querySelector('[data-ov-part="key"]')?.textContent ?? '';
    expect(key.length).toBeLessThan(200);
    expect(key.endsWith(CLIP_MARK)).toBe(true);
    search('e');
    expect(rows()[0]?.querySelectorAll('mark').length).toBeLessThanOrEqual(32);
  });

  it('writes no path into the document: a long name is cut on its own row and is on no row under it', () => {
    const long = 'n'.repeat(100_000);
    render(
      <Harness
        value={{ [long]: { a: { b: 1 }, list: [{ x: 1, y: 2 }] } }}
        expandDepth={3}
        field={(at) => (at.length === 2 ? { listKeys: ['x'] } : undefined)}
      />,
    );
    expect(rows().length).toBeGreaterThan(4);
    const longest = Math.max(
      ...[...document.body.querySelectorAll('*')].flatMap((element) =>
        [...element.attributes].map((attribute) => attribute.value.length),
      ),
    );
    expect(longest).toBeLessThan(1000);
  });
});

/** An object whose every key and every value is its own text. */
function unique(): Value {
  return {
    alpha: { alpha1: 'one-a', alpha2: 'two-a' },
    beta: { beta1: 'one-b', beta2: 'two-b' },
    gamma: { gamma1: 'one-g', gamma2: 'two-g' },
  };
}

describe('ObjectTree at scale', () => {
  it('changes nothing in the rows beside a group when it opens: the rows that appear are the only change', () => {
    render(<Harness value={unique()} expandDepth={0} />);
    const before = Object.fromEntries(['/alpha', '/beta', '/gamma'].map((id) => [id, row(id)]));
    const tree = screen.getByRole('tree');
    const observer = new MutationObserver(() => undefined);
    observer.observe(tree, {
      subtree: true,
      childList: true,
      attributes: true,
      characterData: true,
    });
    fireEvent.click(chevron('/alpha'));
    const changed = new Set(
      observer.takeRecords().map((record) => {
        const target =
          record.target instanceof Element ? record.target : record.target.parentElement;
        const changedRow = target?.closest('[role="treeitem"]');
        return changedRow === null || changedRow === undefined
          ? 'window'
          : (changedRow.querySelector('[data-ov-part="key"]')?.textContent ?? '');
      }),
    );
    observer.disconnect();
    expect(ids()).toEqual(['/alpha', '/alpha/alpha1', '/alpha/alpha2', '/beta', '/gamma']);
    expect(row('/beta')).toBe(before['/beta']);
    expect(row('/gamma')).toBe(before['/gamma']);
    expect([...changed].sort()).toEqual(['alpha', 'window']);
  });

  it('draws a window of the 10,000 fields, not all of them, and a row knows its place in the whole', () => {
    const big: Value = {};
    for (let group = 0; group < 100; group += 1) {
      const members: Value = {};
      for (let member = 0; member < 99; member += 1) {
        members[`m${String(member)}`] = member;
      }

      big[`g${String(group)}`] = members;
    }

    render(<Harness value={big} expandDepth={1} />);
    expect(rows().length).toBeLessThanOrEqual(60);
    expect(row('/g0').getAttribute('aria-setsize')).toBe('100');
    expect(row('/g0/m0').getAttribute('aria-setsize')).toBe('99');
    const canvas = screen.getByRole('tree').querySelector<HTMLElement>('[data-ov-part="canvas"]');
    expect(canvas?.style.getPropertyValue('--_total')).toBe('10000');
  });

  it('keeps the focused row in the document when the person scrolls it away, so that the next key still moves from it', () => {
    const big: Value = {};
    for (let index = 0; index < 1000; index += 1) {
      big[`k${String(index)}`] = index;
    }

    render(<Harness value={big} />);
    act(() => {
      row('/k0').focus();
    });
    const tree = screen.getByRole('tree');
    Object.defineProperty(tree, 'scrollTop', { configurable: true, writable: true, value: 12_000 });
    fireEvent.scroll(tree);
    expect(document.activeElement).toBe(row('/k0'));
    expect(ids()).toContain('/k500');
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(row('/k1'));
  });

  it('keeps a row that is scrolled away reachable: End scrolls to the last row and focuses it', () => {
    const big: Value = {};
    for (let index = 0; index < 1000; index += 1) {
      big[`k${String(index)}`] = index;
    }

    render(<Harness value={big} />);
    act(() => {
      row('/k0').focus();
    });
    fireEvent.keyDown(row('/k0'), { key: 'End' });
    expect(document.activeElement).toBe(row('/k999'));
  });

  it('draws every row of a tree that is as tall as its rows', () => {
    const big: Value = {};
    for (let index = 0; index < 500; index += 1) {
      big[`k${String(index)}`] = index;
    }

    render(<Harness value={big} height="content" />);
    expect(rows()).toHaveLength(500);
  });
});

describe('ObjectTree names', () => {
  it('says a member by the words the caller gives, and copies it by its name', () => {
    const copied: ObjectCopy[] = [];
    render(
      <Harness
        value={{ dnsNames: 'a.example' }}
        labelOf={(at) => (at.join() === 'dnsNames' ? 'Dns names' : undefined)}
        onCopy={(copy) => copied.push(copy)}
      />,
    );
    fireEvent.copy(screen.getByRole('treeitem', { name: /^Dns names/ }));
    expect(copied[0]?.path).toEqual(['dnsNames']);
  });

  it('counts no match for the name of the tree itself, which is no row', () => {
    render(<Harness value={{ size: 1 }} labelOf={() => undefined} />);
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'Widget' } });
    expect(screen.queryByText(/^1 match/)).toBeNull();
  });

  it('finds a member by the words on screen and by its own name', () => {
    render(
      <Harness
        value={{ dnsNames: 'a.example', other: 'b' }}
        labelOf={(at) => (at.join() === 'dnsNames' ? 'DNS names' : undefined)}
      />,
    );
    for (const query of ['dns names', 'dnsNames']) {
      fireEvent.change(screen.getByRole('searchbox'), { target: { value: query } });
      expect(screen.getByRole('treeitem', { name: /^DNS names/ })).toBeDefined();
      expect(screen.queryByRole('treeitem', { name: /^other/ })).toBeNull();
    }
  });
});

describe('ObjectTree concealed values', () => {
  const secret = (value: string) => concealedValue({ reveal: async () => value, resetKey: value });
  const held = () => document.documentElement.outerHTML;

  it('draws a mask that finds, names and copies nothing of the value, until Reveal is pressed', async () => {
    const copied: ObjectCopy[] = [];
    render(
      <Harness
        value={{ login: { user: 'app', password: secret('hunter2') } }}
        onCopy={(copy) => copied.push(copy)}
      />,
    );
    expect(screen.getByRole('treeitem', { name: 'password, hidden' })).toBeDefined();
    expect(held()).not.toContain('hunter2');

    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'hunter' } });
    await act(async () => Promise.resolve());
    expect(screen.queryAllByRole('treeitem')).toHaveLength(0);
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: '' } });
    await act(async () => Promise.resolve());

    fireEvent.copy(screen.getByRole('treeitem', { name: 'password, hidden' }));
    fireEvent.copy(screen.getByRole('treeitem', { name: /^login/ }));
    expect(copied.map(({ hidden }) => hidden)).toEqual(['all', 'some']);
    expect(copied.map(({ text }) => text).join()).not.toContain('hunter2');

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Reveal password' }));
    });
    expect(screen.getByRole('textbox', { name: 'password' }).textContent).toBe('hunter2');
    expect(screen.getByRole('treeitem', { name: 'password, shown' })).toBeDefined();
  });

  it('keeps a covered value covered where the text budget is spent', () => {
    const snapshot = admit(
      { a: 'x'.repeat(10), s: secret('hunter2') },
      { ...OBJECT_TREE_BUDGETS, text: 12 },
    );
    const covered = snapshot.entries.find((entry) => entry.segment === 's')!;
    expect([covered.kind, hiddenIn(covered), hiddenIn(snapshot.top)]).toEqual([
      'concealed',
      'all',
      'some',
    ]);
  });

  it('offers Reveal in a cell of a table too', async () => {
    const field = (path: ObjectPath) =>
      path.join('/') === 'users' ? { listKeys: ['name'] } : undefined;
    render(
      <Harness value={{ users: [{ name: 'app', password: secret('hunter2') }] }} field={field} />,
    );
    expect(held()).not.toContain('hunter2');
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Reveal password' }));
    });
    expect(screen.getByRole('textbox', { name: 'password' }).textContent).toBe('hunter2');
  });

  it('gives a shown value a line of its own only in a tree that draws all its rows', () => {
    const wrapped = cssRules(css).filter((entry) => entry.declarations['flex-wrap'] === 'wrap');
    expect(
      wrapped.map((entry) => entry.selector.startsWith(".root[data-ov-height='content']")),
    ).toEqual([true]);
  });

  it('covers a value that was shown when another one is at its place', async () => {
    const shown = render(<Harness value={{ password: secret('first') }} />);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Reveal password' }));
    });
    shown.rerender(<Harness value={{ password: secret('second') }} />);
    expect(held()).not.toContain('first');
    expect(held()).not.toContain('second');
  });
});

describe('ObjectTree examples', () => {
  // The guard over all examples runs axe without a menu host; here each example stands under one, as in the app.
  it.each(Object.entries(examples))('draws a tree in the %s example', (_name, Example) => {
    render(
      <MenuHost>
        <Example />
      </MenuHost>,
    );
    expect(screen.getAllByRole('tree').length).toBeGreaterThan(0);
  });
});
