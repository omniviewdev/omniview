import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cssRules } from '../../../scripts/cssRules.ts';
import type { Matcher } from '../Highlight';
import { MenuHost } from '../Menu';
import { CLIP_AT, CLIP_MARK } from './model';
import * as examples from './ObjectTree.examples';
import { ObjectTree, type ObjectCopy, type ObjectField, type ObjectPath, type ObjectTreeProps, type ObjectValue } from './ObjectTree';

/** The text of every key a row drew since `drawn.length = 0`: a row draws its key through `Highlight`, once for each time it renders. */
const drawn = vi.hoisted((): string[] => []);

vi.mock('../Highlight', async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown> & { readonly Highlight: (props: { readonly text: string; readonly matcher: Matcher | undefined }) => ReactElement | string }>();
  return {
    ...actual,
    Highlight: (props: { readonly text: string; readonly matcher: Matcher | undefined }) => {
      drawn.push(props.text);
      return actual.Highlight(props);
    },
  };
});

const VALUE: ObjectValue = {
  metadata: { name: 'widget', labels: { tier: 'one' } },
  spec: { size: 3, tags: ['a', 'b'], settings: { mode: 'fast', deep: { deeper: { needle: 'found it' } } } },
  note: 'plain',
};

const rows = () => screen.getAllByRole('treeitem');
const ids = () => rows().map((row) => row.getAttribute('data-ov-id'));
/** The chevron of a row. */
const chevron = (id: string): Element => {
  const found = row(id).querySelector('[data-ov-part="disclosure"]');
  if (found === null) {
    throw new Error(`no chevron on ${id}`);
  }

  return found;
};

const row = (id: string): HTMLElement => {
  const found = rows().find((candidate) => candidate.getAttribute('data-ov-id') === id);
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
  drawn.length = 0;
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(900);
  vi.stubGlobal('ResizeObserver', class {
    observe = vi.fn(); unobserve = vi.fn(); disconnect = vi.fn();
  });
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('ObjectTree structure', () => {
  it('is one named tree whose rows say their level, place in the set and whether they are open', () => {
    render(<Harness expandDepth={1} />);
    expect(screen.getByRole('tree', { name: 'Widget' })).toBeTruthy();
    expect(ids()).toEqual(['/metadata', '/metadata/name', '/metadata/labels', '/spec', '/spec/size', '/spec/tags', '/spec/settings', '/note']);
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
    const field = (at: ObjectPath): ObjectField | undefined => (at.join('.') === 'metadata.name' ? { type: 'string', required: true, readOnly: true, description: 'The name.' } : undefined);
    render(<Harness field={field} />);
    expect(row('/metadata/name').getAttribute('aria-label')).toBe('name, widget, required, string, read-only, The name.');
    expect(row('/metadata').getAttribute('aria-label')).toBe('metadata, 2 fields, not in the schema');
    expect(row('/spec/tags') === undefined).toBe(false);
  });

  it('starts as deep open as it is told', () => {
    render(<Harness expandDepth={0} />);
    expect(ids()).toEqual(['/metadata', '/spec', '/note']);
    expect(row('/metadata').getAttribute('aria-expanded')).toBe('false');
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
    expect(onCopy).toHaveBeenCalledWith({ kind: 'path', text: '/a~1b/list/0/x', path: ['a/b', 'list', 0, 'x'] });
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
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search Widget' }), { target: { value: query } });
  };

  it('finds a deep key, opens the groups above it, and leaves out what did not hit', () => {
    render(<Harness expandDepth={0} />);
    expect(ids()).toEqual(['/metadata', '/spec', '/note']);
    search('needle');
    expect(ids()).toEqual(['/spec', '/spec/settings', '/spec/settings/deep', '/spec/settings/deep/deeper', '/spec/settings/deep/deeper/needle']);
    expect(row('/spec/settings/deep').getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByText('1 match')).toBeTruthy();
  });

  it('finds a value, marks the match, and counts the hits', () => {
    render(<Harness expandDepth={0} />);
    search('found');
    const mark = row('/spec/settings/deep/deeper/needle').querySelector('mark');
    expect(mark?.textContent).toBe('found');
    search('e');
    expect(Number(/^(\d+) matches$/.exec(screen.getByText(/matches$/).textContent ?? '')?.[1])).toBeGreaterThan(3);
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
  const field = (at: ObjectPath) => FIELDS[at.filter((segment) => typeof segment === 'string').join('.')];

  it('marks a field the model does not describe, with a name a screen reader says, and no other', () => {
    render(<Harness field={field} expandDepth={2} />);
    const marked = rows().filter((candidate) => candidate.querySelector('[data-ov-part="undescribed"]') !== null).map((candidate) => candidate.getAttribute('data-ov-id'));
    expect(marked).toEqual(['/metadata/labels/tier', '/spec/tags', '/spec/tags/0', '/spec/tags/1', '/spec/settings', '/spec/settings/mode', '/spec/settings/deep', '/note']);
    expect(row('/note').getAttribute('aria-label')).toContain('not in the schema');
    expect(row('/metadata/name').getAttribute('aria-label')).not.toContain('not in the schema');
    expect(row('/note').querySelector('[data-ov-part="undescribed"]')?.getAttribute('aria-hidden')).toBe('true');
  });

  it('draws no mark at all when no model is given', () => {
    render(<Harness expandDepth={2} />);
    expect(document.querySelector('[data-ov-part="undescribed"]')).toBeNull();
    expect(document.querySelector('[data-ov-part="type"]')).toBeNull();
  });

  it('draws the type, the required star, the lock and the tip of a field it describes', () => {
    render(<Harness field={field} expandDepth={2} />);
    expect(row('/spec').querySelector('[data-ov-part="type"]')?.textContent).toBe('object | null');
    expect(row('/spec/size').querySelector('[data-ov-part="type"]')?.textContent).toBe('integer enum');
    expect(row('/metadata/name').querySelector('[data-ov-part="required"]')).not.toBeNull();
    expect(row('/metadata/labels').querySelector('[data-ov-part="read-only"]')).not.toBeNull();
    expect(row('/metadata/name').querySelector('[data-ov-part="key"]')?.getAttribute('data-ov-tip')).toBe('The name of the widget.');
    expect(row('/spec/size').querySelector('[data-ov-part="key"]')?.getAttribute('data-ov-tip')).toBe('One of: 1, 2, 3');
  });

  it('asks the model with array positions as numbers', () => {
    const asked: ObjectPath[] = [];
    render(<Harness value={{ list: [{ x: 1 }] }} expandDepth={3} field={(at) => {
      asked.push(at);
      return undefined;
    }} />);
    expect(asked).toContainEqual(['list', 0, 'x']);
  });
});

describe('ObjectTree tables', () => {
  const ORDER: ObjectValue = {
    lines: [
      { sku: 'bolt', quantity: 120, notes: { packing: 'loose' } },
      { sku: 'nut', quantity: 80 },
    ],
  };
  const keyed = (at: ObjectPath): ObjectField | undefined => (at.length === 1 && at[0] === 'lines' ? { listKeys: ['sku'] } : undefined);

  it('draws an array whose field has list keys as a table: the column names on its row, one row for each element', () => {
    render(<Harness value={ORDER} field={keyed} />);
    expect(ids()).toEqual(['/lines', '/lines/0', '/lines/1']);
    const head = row('/lines').querySelector('[data-ov-part="columns"]');
    expect([...(head?.querySelectorAll('[data-ov-part="column"]') ?? [])].map((cell) => cell.textContent)).toEqual(['sku', 'quantity']);
    const bolt = row('/lines/0');
    expect([...bolt.querySelectorAll('[data-ov-part="cell"]')].map((cell) => cell.textContent)).toEqual(['bolt', '120']);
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
});

/** An object whose every key and every value is its own text, so that the row a draw belongs to is told by it. */
function unique(): ObjectValue {
  return {
    alpha: { alpha1: 'one-a', alpha2: 'two-a' },
    beta: { beta1: 'one-b', beta2: 'two-b' },
    gamma: { gamma1: 'one-g', gamma2: 'two-g' },
  };
}

describe('ObjectTree at scale', () => {
  it('draws only the rows that appear when a group opens: the rows beside it and after it are not drawn again', () => {
    render(<Harness value={unique()} expandDepth={0} />);
    expect(drawn).toEqual(expect.arrayContaining(['alpha', 'beta', 'gamma']));
    drawn.length = 0;
    fireEvent.click(chevron('/alpha'));
    expect(ids()).toEqual(['/alpha', '/alpha/alpha1', '/alpha/alpha2', '/beta', '/gamma']);
    expect([...drawn].sort()).toEqual(['alpha1', 'alpha2', 'one-a', 'two-a']);
  });

  it('draws none of the rows before or beside a group again when it opens', () => {
    render(<Harness value={unique()} expandDepth={0} />);
    drawn.length = 0;
    fireEvent.click(chevron('/gamma'));
    expect(drawn.some((text) => text.includes('-a') || text.includes('-b') || text === 'alpha' || text === 'beta')).toBe(false);
  });

  it('draws a window of the 10,000 fields, not all of them, and a row knows its place in the whole', () => {
    const big: Record<string, ObjectValue> = {};
    for (let group = 0; group < 100; group += 1) {
      const members: Record<string, ObjectValue> = {};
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

  it('keeps a row that is scrolled away reachable: End scrolls to the last row and focuses it', () => {
    const big: Record<string, ObjectValue> = {};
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
    const big: Record<string, ObjectValue> = {};
    for (let index = 0; index < 500; index += 1) {
      big[`k${String(index)}`] = index;
    }

    render(<Harness value={big} height="content" />);
    expect(rows()).toHaveLength(500);
  });
});

describe('ObjectTree examples', () => {
  it.each(Object.entries(examples))('renders the %s example', async (_name, Example) => {
    const { container } = render(
      <MenuHost>
        <Example />
      </MenuHost>,
    );
    expect(screen.getAllByRole('tree').length).toBeGreaterThan(0);
    const results = await axe.run(container, { rules: { 'color-contrast': { enabled: false } } });
    expect(results.violations).toEqual([]);
  });
});

describe('ObjectTree geometry', () => {
  const css = async () => cssRules(await readFile(path.join(import.meta.dirname, 'ObjectTree.module.css'), 'utf8'));

  it('starts a row at the row inset plus its depth times the indent step, from the tokens', async () => {
    const rule = (await css()).find((candidate) => candidate.selector === '.row');
    expect(rule?.declarations['padding-inline-start']).toBe('calc(var(--ov-row-inset) + var(--_depth) * var(--ov-indent-step))');
  });

  it('makes the name as wide as the value column less its own indent, so that values line up at every depth', async () => {
    const rule = (await css()).find((candidate) => candidate.selector === '.key');
    expect(rule?.declarations['inline-size']).toBe('max(8ch, calc(var(--_key-col) - var(--_depth) * var(--ov-indent-step)))');
  });

  it('puts the drawn rows together after those scrolled away and in the flow, so that a row has no place of its own', async () => {
    const rules = await css();
    expect(rules.find((candidate) => candidate.selector === '.window')?.declarations['inset-block-start']).toBe('calc(var(--_start) * var(--_row-height))');
    expect(rules.find((candidate) => candidate.selector === '.row')?.declarations.position).toBeUndefined();
  });
});
