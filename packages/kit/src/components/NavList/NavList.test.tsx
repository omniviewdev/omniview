import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import { useState, type ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { TabPanel } from '../Tabs';
import { NavList, type NavListGroup, type NavListProps } from './NavList';
import * as examples from './NavList.examples';

const GROUPS: readonly NavListGroup[] = [
  { id: 'lead', items: [{ id: 'all', label: 'Whole set' }] },
  {
    id: 'steps',
    label: 'Setup steps',
    order: 'sequence',
    items: [
      { id: 'fetch', label: 'fetch', status: { role: 'healthy', label: 'Done' } },
      {
        id: 'build',
        label: 'build',
        status: { role: 'error', label: 'Failed' },
        detail: '→ fetch',
      },
    ],
  },
  {
    id: 'units',
    label: 'Units',
    items: [
      {
        id: 'web',
        label: 'web',
        marks: [
          { icon: 'pin', label: 'Pinned' },
          { icon: 'lock', label: 'Read only' },
          { icon: 'repeat', label: 'Dropped third' },
        ],
      },
      { id: 'worker', label: 'worker', visual: { fallback: 'server' } },
      { id: 'wasm', label: 'wasm' },
    ],
  },
];

const noop = () => undefined;
const list = (props: Partial<NavListProps> = {}) => (
  <NavList label="Parts" groups={GROUPS} selected="all" onSelect={noop} id="parts" {...props} />
);
const tabs = () => screen.getAllByRole('tab');
const tab = (name: RegExp | string) => screen.getByRole('tab', { name });

describe('an entry with a count and a switch', () => {
  const GIVEN: readonly NavListGroup[] = [
    { id: 'lead', items: [{ id: 'all', label: 'All', count: 1200 }] },
    {
      id: 'sets',
      label: 'Sets',
      items: [
        {
          id: 'one',
          label: 'One',
          count: 0,
          toggle: { checked: false, label: 'Use One', onCheckedChange: noop },
        },
      ],
    },
  ];

  it('says the count with the name, and the tablist owns the tabs and not the switch', async () => {
    const { container } = render(list({ groups: GIVEN }));
    expect(tabs().map((item) => item.getAttribute('aria-label'))).toEqual([
      'All, 1,200',
      'Sets: One, 0',
    ]);
    const tablist = screen.getByRole('tablist', { name: 'Parts' });
    expect(tablist.getAttribute('aria-owns')).toBe('parts-tab-all parts-tab-one');
    expect(tablist.contains(screen.getByRole('switch', { name: 'Use One' }))).toBe(false);
    const { violations } = await axe.run(container, {
      rules: { 'color-contrast': { enabled: false } },
    });
    expect(
      violations.filter((found) => found.id.startsWith('aria-required')).map((found) => found.id),
    ).toEqual([]);
  });

  it('turns the switch without choosing the entry, and the arrows still go from tab to tab', () => {
    const onSelect = vi.fn();
    const onCheckedChange = vi.fn();
    const [lead, sets] = GIVEN;
    const item = sets!.items[0]!;
    render(
      list({
        groups: [
          lead!,
          { ...sets!, items: [{ ...item, toggle: { ...item.toggle!, onCheckedChange } }] },
        ],
        onSelect,
      }),
    );
    fireEvent.click(screen.getByRole('switch', { name: 'Use One' }));
    expect(onCheckedChange).toHaveBeenCalledWith(true);
    expect(onSelect).not.toHaveBeenCalled();
    tab('All, 1,200').focus();
    fireEvent.keyDown(tab('All, 1,200'), { key: 'ArrowDown' });
    expect(onSelect).toHaveBeenCalledWith('one');
  });
});

describe('NavList structure', () => {
  it('is one vertical tablist that names the panel each tab switches', () => {
    render(list());
    const tablist = screen.getByRole('tablist', { name: 'Parts' });
    expect(tablist.getAttribute('aria-orientation')).toBe('vertical');
    expect(tabs()).toHaveLength(6);
    for (const item of tabs()) {
      expect(item.getAttribute('aria-controls')).toBe('parts-panel');
    }

    expect(tab('Whole set').getAttribute('id')).toBe('parts-tab-all');
    expect(tab('Whole set').getAttribute('aria-selected')).toBe('true');
    expect(tabs().filter((item) => item.getAttribute('aria-selected') === 'true')).toHaveLength(1);
  });

  it('puts a group name and a step number in the name of a tab, and every fact of the row after the label', () => {
    render(list());
    expect(tab('Setup steps: Step 1: fetch, Done')).toBeTruthy();
    expect(tab('Setup steps: Step 2: build, → fetch, Failed')).toBeTruthy();
    expect(tab('Units: web, Pinned, Read only')).toBeTruthy();
    expect(tab('Whole set')).toBeTruthy();
  });

  it('draws a heading for a group that has a label and none for a lead item', () => {
    const { container } = render(list());
    const headings = [...container.querySelectorAll('[data-ov-part="heading"]')].map(
      (node) => node.textContent,
    );
    expect(headings).toEqual(['Setup steps', 'Units']);
  });

  it('numbers the steps of a sequence from 1 and joins them with a line, which neither end of it has', () => {
    const { container } = render(list());
    const steps = [...container.querySelectorAll('[data-ov-order="sequence"] [role="tab"]')];
    expect(steps.map((item) => item.querySelector('[data-ov-part="step"]')?.textContent)).toEqual([
      '1',
      '2',
    ]);
    expect(steps.map((item) => item.getAttribute('data-ov-join'))).toEqual(['after', 'before']);
    expect(container.querySelectorAll('[data-ov-part="step"]')).toHaveLength(2);
  });

  it('shows at most two marks and names each by its label', () => {
    const { container } = render(list());
    const marks = container.querySelectorAll(
      '[role="tab"][aria-label^="Units: web"] [data-ov-part="mark"]',
    );
    expect(marks).toHaveLength(2);
    expect([...marks].map((mark) => mark.getAttribute('data-ov-tip'))).toEqual([
      'Pinned',
      'Read only',
    ]);
  });

  it('draws the glyph of the role of a state, with the word as its tip, and none for a bare yes or no', () => {
    const { container } = render(
      list({
        groups: [
          {
            id: 'g',
            items: [
              { id: 'a', label: 'a', status: { role: 'running', label: 'Running' } },
              { id: 'b', label: 'b', status: { role: 'healthy', label: 'Yes' } },
            ],
          },
        ],
        selected: 'a',
      }),
    );
    const glyphs = [...container.querySelectorAll('[data-ov-part="status"]')];
    expect(glyphs).toHaveLength(1);
    expect(glyphs[0]?.getAttribute('data-ov-tip')).toBe('Running');
    expect(glyphs[0]?.getAttribute('data-ov-role')).toBe('running');
    expect(glyphs[0]?.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('play');
    expect(tab('b, Yes')).toBeTruthy();
  });

  it('draws the clock, not the loader, for a state that waits to start, with the same word', () => {
    const { container } = render(
      list({
        groups: [
          {
            id: 'g',
            items: [
              { id: 'a', label: 'a', status: { role: 'progress', label: 'Pending', queued: true } },
              { id: 'b', label: 'b', status: { role: 'progress', label: 'Starting' } },
            ],
          },
        ],
        selected: 'a',
      }),
    );
    const glyphs = [...container.querySelectorAll('[data-ov-part="status"] svg')].map((svg) =>
      svg.getAttribute('data-ov-glyph'),
    );
    expect(glyphs).toEqual(['clock', 'loader-circle']);
    expect(tab('a, Pending')).toBeTruthy();
  });

  it('lets the TabPanel of the kit be the panel it switches, with no wiring of the caller', () => {
    render(
      <>
        {list({ selected: 'worker' })}
        <TabPanel id="parts" selected="worker">
          Worker
        </TabPanel>
      </>,
    );
    const panel = screen.getByRole('tabpanel');
    expect(panel.getAttribute('id')).toBe('parts-panel');
    expect(panel.getAttribute('aria-labelledby')).toBe(tab('Units: worker').id);
    expect(tab('Units: worker').getAttribute('aria-controls')).toBe(panel.id);
  });

  it('draws the fallback glyph of a visual, and a second line for a detail', () => {
    const { container } = render(list());
    expect(tab('Units: worker').querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('server');
    expect(container.querySelector('[data-ov-part="detail"]')?.textContent).toBe('→ fetch');
  });

  it('draws nothing for no group and no item', () => {
    const { container, rerender } = render(list({ groups: [] }));
    expect(container.firstChild).toBeNull();
    rerender(list({ groups: [{ id: 'empty', label: 'Empty', items: [] }] }));
    expect(container.firstChild).toBeNull();
  });
});

describe('NavList keyboard', () => {
  it('has one Tab stop, the selected tab, and the first when the selection names no tab', () => {
    const { rerender } = render(list({ selected: 'worker' }));
    expect(tabs().map((item) => item.tabIndex)).toEqual([-1, -1, -1, -1, 0, -1]);
    rerender(list({ selected: 'missing' }));
    expect(tabs().map((item) => item.tabIndex)).toEqual([0, -1, -1, -1, -1, -1]);
  });

  it('moves the focus with the arrows across groups, wraps at the ends, and selects what it focuses', () => {
    const onSelect = vi.fn();
    render(list({ selected: 'web', onSelect }));
    const web = tab(/^Units: web/u);
    web.focus();
    fireEvent.keyDown(web, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(tab('Units: worker'));
    expect(onSelect).toHaveBeenLastCalledWith('worker');
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'ArrowUp' });
    expect(document.activeElement).toBe(web);
    // The caller never moved `selected`, so coming back to it reports nothing.
    expect(onSelect).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(web, { key: 'End' });
    expect(document.activeElement).toBe(tab('Units: wasm'));
    expect(onSelect).toHaveBeenLastCalledWith('wasm');
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(tab('Whole set'));
    expect(onSelect).toHaveBeenLastCalledWith('all');
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'ArrowUp' });
    expect(document.activeElement).toBe(tab('Units: wasm'));
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'Home' });
    expect(document.activeElement).toBe(tab('Whole set'));
  });

  it('does not report a selection that is already made', () => {
    const onSelect = vi.fn();
    render(list({ selected: 'all', onSelect }));
    fireEvent.click(tab('Whole set'));
    expect(onSelect).not.toHaveBeenCalled();
    fireEvent.click(tab('Units: worker'));
    expect(onSelect).toHaveBeenCalledExactlyOnceWith('worker');
  });

  it('leaves a key that something else took, a chord and the horizontal arrows alone', () => {
    const onSelect = vi.fn();
    render(list({ onSelect }));
    const first = tab('Whole set');
    first.focus();
    fireEvent.keyDown(first, { key: 'ArrowDown', ctrlKey: true });
    fireEvent.keyDown(first, { key: 'ArrowDown', metaKey: true });
    fireEvent.keyDown(first, { key: 'ArrowDown', altKey: true });
    fireEvent.keyDown(first, { key: 'ArrowDown', shiftKey: true });
    fireEvent.keyDown(first, { key: 'ArrowRight' });
    fireEvent.keyDown(first, { key: 'ArrowLeft' });
    fireEvent.keyDown(first, { key: 'Enter' });
    expect(onSelect).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(first);
  });

  it('moves to the next label that starts with what is typed, and cycles on a repeated letter', () => {
    const onSelect = vi.fn();
    render(list({ selected: 'all', onSelect }));
    const first = tab('Whole set');
    first.focus();
    fireEvent.keyDown(first, { key: 'w' });
    expect(document.activeElement).toBe(tab(/^Units: web/u));
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'w' });
    expect(document.activeElement).toBe(tab('Units: worker'));
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'w' });
    expect(document.activeElement).toBe(tab('Units: wasm'));
    expect(onSelect).toHaveBeenLastCalledWith('wasm');
  });

  it('extends a typed prefix inside one second and starts over after it', () => {
    vi.useFakeTimers();
    try {
      render(list({ selected: 'all' }));
      const first = tab('Whole set');
      first.focus();
      fireEvent.keyDown(first, { key: 'w' });
      act(() => {
        vi.advanceTimersByTime(200);
      });
      fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'a' });
      expect(document.activeElement).toBe(tab('Units: wasm'));
      act(() => {
        vi.advanceTimersByTime(5000);
      });
      fireEvent.keyDown(document.activeElement as HTMLElement, { key: 'f' });
      expect(document.activeElement).toBe(tab(/^Setup steps: Step 1: fetch/u));
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('NavList as a controlled part', () => {
  it("follows the caller: the selection is the caller's, and a tab lets go of the stop when another is selected", () => {
    function Host(): ReactElement {
      const [selected, setSelected] = useState('all');
      return list({ selected, onSelect: setSelected });
    }

    render(<Host />);
    fireEvent.click(tab('Units: worker'));
    expect(tab('Units: worker').getAttribute('aria-selected')).toBe('true');
    expect(tab('Whole set').getAttribute('aria-selected')).toBe('false');
    expect(tab('Units: worker').tabIndex).toBe(0);
    expect(tab('Whole set').tabIndex).toBe(-1);
  });

  it('passes data attributes through but owns the role, the name and the styling', () => {
    const Loose = NavList as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Parts"
        groups={GROUPS}
        selected="all"
        onSelect={noop}
        id="parts"
        data-testid="probe"
        className="restyled"
        style={{ width: 1 }}
        role="list"
        aria-label="Other"
      />,
    );
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('role')).toBe('tablist');
    expect(root.getAttribute('aria-label')).toBe('Parts');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
  });

  it('requires a name, the groups, the selection, a handler and the panel, and nothing that restyles it', () => {
    // @ts-expect-error the list needs its accessible name
    const noLabel: NavListProps = { groups: [], selected: '', onSelect: noop, id: 'p' };
    // @ts-expect-error the list needs the base id of the ids it derives
    const noControls: NavListProps = { label: 'a', groups: [], selected: '', onSelect: noop };
    const badRole: NavListGroup = {
      id: 'g',
      // @ts-expect-error a state is one of the closed roles
      items: [{ id: 'a', label: 'a', status: { role: 'broken', label: 'Broken' } }],
    };
    const styled: NavListProps = {
      label: 'a',
      groups: [],
      selected: '',
      onSelect: noop,
      id: 'p',
      // @ts-expect-error a consumer cannot restyle a kit part
      style: { width: 1 },
    };
    expect([noLabel, noControls, badRole, styled]).toHaveLength(4);
  });
});

describe('the NavList examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      const group = screen.getAllByRole('tablist');
      expect(group.length, name).toBeGreaterThan(0);
      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map(
          (violation) =>
            `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
        ),
        name,
      ).toEqual([]);
      unmount();
    }
  });

  it('switch the panel an example shows when a tab is selected', () => {
    render(<examples.Sequence />);
    const second = screen.getByRole('tab', { name: /Step 3: test/u });
    expect(second.getAttribute('aria-selected')).toBe('false');
    fireEvent.click(second);
    expect(second.getAttribute('aria-selected')).toBe('true');
    expect(screen.getByRole('tabpanel').getAttribute('aria-labelledby')).toBe(second.id);
  });
});

const css = await readFile(path.join(import.meta.dirname, 'NavList.module.css'), 'utf8');

describe('the NavList stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('gives a row the density row height, and paints a selected row with the selection roles and no edge', () => {
    expect(declarationsOf(css, '.item')).toMatchObject({
      'min-block-size': 'var(--ov-row-height)',
    });
    expect(declarationsOf(css, ".item[data-ov-selected='true']")).toEqual({
      'background-color': 'var(--ov-selection-inactive)',
    });
    expect(declarationsOf(css, ".root:focus-within .item[data-ov-selected='true']")).toEqual({
      'background-color': 'var(--ov-selection-active)',
    });
    expect(declarationsOf(css, '.item:focus-visible')).toMatchObject({ 'outline-offset': '-2px' });
  });

  it('draws the step marker as a circle and the join as a line of the control edge', () => {
    expect(declarationsOf(css, '.step')).toMatchObject({ 'border-radius': '50%' });
    expect(declarationsOf(css, ".item[data-ov-join='after']::after")).toMatchObject({
      'background-color': 'var(--ov-border-control)',
    });
    expect(declarationsOf(css, ".item[data-ov-join='before']::before")).toMatchObject({
      'background-color': 'var(--ov-border-control)',
    });
  });
});
