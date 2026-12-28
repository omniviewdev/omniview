import { fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules } from '../../../scripts/cssRules.ts';
import { VisualSourceProvider, type VisualSource } from '../ResourceGlyph';
import { FilterList, type FilterListGroup, type FilterListProps } from './FilterList';
import * as examples from './FilterList.examples';

const css = await readFile(path.join(import.meta.dirname, 'FilterList.module.css'), 'utf8');

const GROUPS: readonly FilterListGroup[] = [
  {
    id: 'kinds',
    label: 'Kinds',
    items: [
      {
        id: 'widgets',
        label: 'Widgets',
        checked: true,
        count: 12,
        visual: { type: 'type:workshop/widgets', fallback: 'layers' },
      },
      { id: 'gadgets', label: 'Gadgets', checked: false, count: 0 },
    ],
  },
  {
    id: 'relationships',
    label: 'Relationships',
    items: [
      {
        id: 'selects',
        label: 'Selects',
        checked: false,
        note: 'Not recorded yet',
        disabledReason: 'No relationship of this kind is recorded yet.',
      },
    ],
  },
];

describe('FilterList', () => {
  it('is a group named by its label, with a fieldset named by its heading for each group of choices, each choice a native checkbox', () => {
    render(<FilterList label="Filters" groups={GROUPS} onChange={() => undefined} />);

    const list = screen.getByRole('group', { name: 'Filters' });
    const kinds = within(list).getByRole('group', { name: 'Kinds' });
    expect(kinds.tagName).toBe('FIELDSET');
    expect(within(kinds).getAllByRole('checkbox')).toHaveLength(2);
    expect(
      within(within(list).getByRole('group', { name: 'Relationships' })).getAllByRole('checkbox'),
    ).toHaveLength(1);
    for (const box of screen.getAllByRole('checkbox')) {
      expect(box.tagName).toBe('INPUT');
      expect(box.tabIndex).toBe(0);
    }
  });

  it('names each box by its whole row, so the text takes the click, and prints a count of zero as 0 and no count when it is not known', () => {
    render(<FilterList label="Filters" groups={GROUPS} onChange={() => undefined} />);

    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'Widgets 12' }).checked).toBe(
      true,
    );
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'Gadgets 0' }).checked).toBe(
      false,
    );
    expect(screen.getByRole('checkbox', { name: 'Selects Not recorded yet' })).toBeDefined();
  });

  it('draws the count of a choice in the count box of the kit, at the end of its row, and no box when the count is not known', () => {
    render(<FilterList label="Filters" groups={GROUPS} onChange={() => undefined} />);

    const widgets = screen
      .getByRole('checkbox', { name: 'Widgets 12' })
      .closest('label') as HTMLElement;
    const boxes = widgets.querySelectorAll('[data-ov-part="count-box"]');
    expect(boxes).toHaveLength(1);
    expect(boxes[0]?.textContent).toBe('12');
    expect(widgets.lastElementChild?.contains(boxes[0] ?? null)).toBe(true);
    expect(
      screen
        .getByRole('checkbox', { name: 'Gadgets 0' })
        .closest('label')
        ?.querySelector('[data-ov-part="count-box"]')?.textContent,
    ).toBe('0');
    expect(
      screen
        .getByRole('checkbox', { name: 'Selects Not recorded yet' })
        .closest('label')
        ?.querySelector('[data-ov-part="count-box"]'),
    ).toBeNull();
    expect(widgets.querySelector('[data-ov-part="count"]')).toBeNull();
  });

  it('reports the group, the choice and the state asked for when a box or its text is pressed, and changes nothing itself', () => {
    const onChange = vi.fn();
    render(<FilterList label="Filters" groups={GROUPS} onChange={onChange} />);

    fireEvent.click(screen.getByRole('checkbox', { name: 'Gadgets 0' }));
    expect(onChange).toHaveBeenLastCalledWith('kinds', 'gadgets', true);
    fireEvent.click(screen.getByText('Widgets'));
    expect(onChange).toHaveBeenLastCalledWith('kinds', 'widgets', false);
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'Gadgets 0' }).checked).toBe(
      false,
    );
  });

  it('keeps a choice that cannot be changed focusable, says why, and does nothing when it is pressed', () => {
    const onChange = vi.fn();
    render(<FilterList label="Filters" groups={GROUPS} onChange={onChange} />);

    const box = screen.getByRole('checkbox', { name: 'Selects Not recorded yet' });
    expect(box.getAttribute('aria-disabled')).toBe('true');
    expect(box.hasAttribute('disabled')).toBe(false);
    expect(document.getElementById(box.getAttribute('aria-describedby') ?? '')?.textContent).toBe(
      'No relationship of this kind is recorded yet.',
    );
    fireEvent.click(box);
    expect(onChange).not.toHaveBeenCalled();
  });

  it('draws the glyph the window’s visual store has for a choice, and the reference’s fallback until it has one', () => {
    const glyphs = (container: HTMLElement) =>
      [...container.querySelectorAll('svg')].map((svg) => svg.getAttribute('data-ov-glyph'));
    const plain = render(<FilterList label="Filters" groups={GROUPS} onChange={() => undefined} />);
    expect(glyphs(plain.container)).toEqual(['layers']);
    plain.unmount();

    const look = { icon: 'server' };
    const store: VisualSource = {
      get: (key) => (key === 'type:workshop/widgets' ? look : undefined),
      subscribe: () => () => undefined,
    };
    const resolved = render(
      <VisualSourceProvider source={store}>
        <FilterList label="Filters" groups={GROUPS} onChange={() => undefined} />
      </VisualSourceProvider>,
    );
    expect(glyphs(resolved.container)).toEqual(['server']);
  });

  it('leaves a group with no choice out, and draws nothing for a list with none', () => {
    const { container, rerender } = render(
      <FilterList
        label="Filters"
        groups={[{ id: 'empty', label: 'Empty', items: [] }, ...GROUPS]}
        onChange={() => undefined}
      />,
    );
    expect(screen.queryByRole('group', { name: 'Empty' })).toBeNull();
    expect(screen.getByRole('group', { name: 'Kinds' })).toBeDefined();

    rerender(
      <FilterList
        label="Filters"
        groups={[{ id: 'empty', label: 'Empty', items: [] }]}
        onChange={() => undefined}
      />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('is closed: no className, no style, and a row is not given as a node', () => {
    // Types only: these are never rendered.
    const withClass: FilterListProps = {
      label: 'x',
      groups: [],
      onChange: () => undefined,
      // @ts-expect-error className is not a prop of a kit part
      className: 'x',
    };
    const element: FilterListProps = {
      label: 'x',
      // @ts-expect-error a label is text, never an element
      groups: [{ id: 'g', label: 'g', items: [{ id: 'a', label: <b>a</b>, checked: true }] }],
      onChange: () => undefined,
    };
    expect([withClass, element]).toHaveLength(2);
  });

  it('renders every example, and axe finds no violation in it', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('checkbox').length, name).toBeGreaterThan(0);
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
});

describe('a FilterList choice with a mark', () => {
  it('names the mark in the name of the choice, and draws no word of it', () => {
    render(
      <FilterList
        label="Filters"
        groups={[
          {
            id: 'relationships',
            label: 'Relationships',
            items: [
              {
                id: 'selects',
                label: 'Selects',
                checked: false,
                mark: { icon: 'eye-off', label: 'Not recorded' },
                disabledReason: 'No line of it can be drawn.',
              },
            ],
          },
        ]}
        onChange={() => undefined}
      />,
    );

    const box = screen.getByRole('checkbox', { name: /Selects/u });
    expect(box.closest('label')?.querySelector('[data-ov-part="name"]')?.textContent).toBe(
      'Selects',
    );
    expect(box.closest('label')?.querySelector('[data-ov-part="note"]')).toBeNull();
    expect(
      within(box.closest('label') as HTMLElement)
        .getByRole('img', { name: 'Not recorded' })
        .hasAttribute('tabindex'),
    ).toBe(false);
    expect(box.getAttribute('aria-disabled')).toBe('true');
  });
});

describe('the FilterList stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });
});
