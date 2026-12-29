import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { RailItem } from './RailItem';
import * as examples from './RailItem.examples';

describe('RailItem', () => {
  it('is a native button named by its label, with the glyph 24 px square and hidden from assistive technology', () => {
    const { container } = render(<RailItem icon="box" label="Boxes" />);
    const button = screen.getByRole('button', { name: 'Boxes' });
    expect(button.tagName).toBe('BUTTON');
    expect(button.getAttribute('type')).toBe('button');
    const svg = container.querySelector('svg');
    expect(svg?.getAttribute('data-ov-size')).toBe('24');
    expect(svg?.getAttribute('aria-hidden')).toBe('true');
    expect(button.hasAttribute('aria-current')).toBe(false);
  });

  it('names itself in a tip that opens at once, and says what is wrong under the name', () => {
    const { rerender } = render(<RailItem icon="box" label="Boxes" />);
    const button = screen.getByRole('button');
    expect(button.getAttribute('data-ov-tip')).toBe('Boxes');
    expect(button.getAttribute('data-ov-tip-delay')).toBe('0');
    expect(button.hasAttribute('title')).toBe(false);
    rerender(
      <RailItem
        icon="status-error"
        label="Boxes, did not load"
        problem="The interface could not be read."
      />,
    );
    expect(screen.getByRole('button').getAttribute('data-ov-tip')).toBe(
      'Boxes, did not load\nThe interface could not be read.',
    );
  });

  it('says that it is the current one with aria-current, and nothing otherwise', () => {
    const { rerender } = render(<RailItem icon="box" label="Boxes" current />);
    expect(screen.getByRole('button').getAttribute('aria-current')).toBe('true');
    rerender(<RailItem icon="box" label="Boxes" current={false} />);
    expect(screen.getByRole('button').hasAttribute('aria-current')).toBe(false);
  });

  it('says that it opens a menu, and passes data attributes through and nothing else', () => {
    const bypassed: Record<string, unknown> = { className: 'x', style: { color: 'red' } };
    render(
      <RailItem
        icon="ellipsis"
        label="More"
        aria-haspopup="menu"
        data-testid="probe"
        {...bypassed}
      />,
    );
    const button = screen.getByRole('button');
    expect(button.getAttribute('aria-haspopup')).toBe('menu');
    expect(button.getAttribute('data-testid')).toBe('probe');
    expect(button.hasAttribute('style')).toBe(false);
    expect(button.className).not.toContain('x');
  });

  it('calls onClick with the click', () => {
    const onClick = vi.fn();
    render(<RailItem icon="box" label="Boxes" onClick={onClick} />);
    fireEvent.click(screen.getByRole('button'));
    expect(onClick).toHaveBeenCalledTimes(1);
  });
});

// The paint is a stylesheet's: what it says is read from the stylesheet, as the other parts' tests do.
const css = await readFile(path.join(import.meta.dirname, 'RailItem.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('RailItem paint', () => {
  it('fills the whole cell: as wide as its rail, 40 px high, the glyph centred, so that the room on both sides is the same', () => {
    const root = rule('.root');
    expect(root['inline-size']).toBe('100%');
    expect(root['block-size']).toBe('40px');
    expect(root['place-items']).toBe('center');
  });

  it('paints the item whose place is shown in the accent, with no condition on the focus', () => {
    const open = cssRules(css).filter((entry) => entry.selector.includes("[aria-current='true']"));
    expect(open.length).toBeGreaterThan(0);
    for (const entry of open) {
      expect(
        entry.selector,
        'the open place is the same whether the rail has the focus or not',
      ).not.toMatch(/:focus(?!-visible)|focus-within/);
    }

    expect(rule(".root[aria-current='true']")['background-color']).toBe('transparent');
    expect(rule(".root[aria-current='true']::before")).toMatchObject({
      'background-color': 'var(--ov-accent)',
      'inset-inline-start': '0',
      'inset-block': '0',
      width: '2px',
    });
  });

  it('keeps the open place transparent under the pointer', () => {
    const rules = cssRules(css);
    const hover = rules.findIndex((entry) => entry.selector === '.root:hover');
    const open = rules.findIndex((entry) => entry.selector === ".root[aria-current='true']");
    expect(rule('.root:hover')['background-color']).toBe('var(--ov-hover-toolbar)');
    expect(open, 'the open place comes after the hover, so that it wins').toBeGreaterThan(hover);
  });

  it('draws the ring inside the cell so the rail never cuts it off', () => {
    expect(rule('.root:focus-visible')).toMatchObject({
      outline: '2px solid var(--ov-focus-ring)',
      'outline-offset': '-2px',
    });
  });
});

// The a11y matrix of the examples: what a person who does not see the rail meets in each one.
type Row = {
  readonly group: string;
  readonly items: ReadonlyArray<{ readonly name: string; readonly tip: string }>;
  readonly current?: string;
};
const MATRIX: Readonly<Record<string, Row>> = {
  Rail: {
    group: 'Tools',
    items: [
      { name: 'Layers', tip: 'Layers' },
      { name: 'Boxes', tip: 'Boxes' },
      { name: 'Servers', tip: 'Servers' },
    ],
    current: 'Layers',
  },
  WithCount: {
    group: 'Pages',
    items: [
      { name: 'Credentials, 3 need your action', tip: 'Credentials, 3 need your action' },
      { name: 'Credentials, 12 need your action', tip: 'Credentials, 12 need your action' },
    ],
    current: 'Credentials, 12 need your action',
  },
  WithProblem: {
    group: 'Tools',
    items: [
      {
        name: 'Servers, did not load',
        tip: 'Servers, did not load\nThe interface could not be read.',
      },
    ],
  },
  CollapsedNavigation: {
    group: 'Navigation',
    items: [
      { name: 'Overview', tip: 'Overview' },
      { name: 'Workloads', tip: 'Workloads' },
    ],
    current: 'Workloads',
  },
};

describe('RailItem examples: the a11y matrix', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [exampleName, row] of Object.entries(MATRIX)) {
    const Example = (examples as Record<string, () => ReactElement>)[exampleName];
    it(`${exampleName}: a group named ${row.group} of ${String(row.items.length)} native buttons named by their labels, one Tab stop, a tip that opens at once${row.current === undefined ? '' : `, and ${row.current} as the place that is shown`}`, async () => {
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      const buttons = within(screen.getByRole('group', { name: row.group })).getAllByRole('button');
      const nameOf = (one: HTMLElement) => one.getAttribute('aria-label');
      expect(buttons.map(nameOf)).toEqual(row.items.map((one) => one.name));
      for (const [index, one] of buttons.entries()) {
        expect(one.tagName).toBe('BUTTON');
        expect(one.getAttribute('type')).toBe('button');
        expect(one.getAttribute('data-ov-tip')).toBe(row.items[index]?.tip);
        expect(one.getAttribute('data-ov-tip-delay')).toBe('0');
        // The mark is decoration: the name is the label, and a tip is not a `title`.
        expect(one.hasAttribute('title')).toBe(false);
        expect(one.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
      }

      // The place that is shown says so, and is the one Tab stop; with none shown, the first is.
      expect(buttons.filter((one) => one.hasAttribute('aria-current')).map(nameOf)).toEqual(
        row.current === undefined ? [] : [row.current],
      );
      expect(buttons.filter((one) => one.tabIndex === 0).map(nameOf)).toEqual([
        row.current ?? row.items[0]?.name,
      ]);

      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map(
          (violation) =>
            `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
        ),
      ).toEqual([]);
    });
  }

  it('Rail: choosing another place moves aria-current and the Tab stop to it', () => {
    render(<examples.Rail />);
    fireEvent.click(screen.getByRole('button', { name: 'Boxes' }));
    const boxes = screen.getByRole('button', { name: 'Boxes' });
    const layers = screen.getByRole('button', { name: 'Layers' });
    expect(boxes.getAttribute('aria-current')).toBe('true');
    expect(layers.hasAttribute('aria-current')).toBe(false);
    expect(boxes.tabIndex).toBe(0);
    expect(layers.tabIndex).toBe(-1);
  });
});

describe('RailItem mark', () => {
  it('keeps the image and badge across selection and falls back to the glyph if the selected image fails', () => {
    const props = {
      icon: 'layers',
      label: 'Alpha',
      image: '/_/plugins/alpha/icon?v=1',
      status: 'error',
    } as const;
    const { container, rerender } = render(<RailItem {...props} />);
    const picture = container.querySelector('img')!;
    expect(picture.getAttribute('src')).toBe(props.image);
    rerender(<RailItem {...props} current />);
    expect(container.querySelector('img')).toBe(picture);

    fireEvent.error(picture);
    expect(container.querySelector('img')).toBeNull();
    expect(
      container.querySelector('svg[data-ov-glyph="layers"]')?.getAttribute('data-ov-size'),
    ).toBe('24');
    expect(container.querySelector('[data-ov-status]')?.getAttribute('data-ov-status')).toBe(
      'error',
    );
  });
});

describe('RailItem brand', () => {
  it('draws the brand in the 28 px plugin box while there is no image, and the image once there is one', () => {
    const { container, rerender } = render(
      <RailItem icon="package" label="Alpha" brand="postgresql" />,
    );
    expect(container.querySelector('[data-ov-brand="postgresql"]')).not.toBeNull();
    for (const current of [false, true]) {
      rerender(<RailItem icon="package" label="Alpha" brand="postgresql" current={current} />);
      const mark = container.querySelector('[data-ov-brand="postgresql"]');
      expect(mark?.hasAttribute('data-ov-plate')).toBe(false);
      expect(mark?.closest('[data-ov-tone]')?.getAttribute('data-ov-size')).toBe('28');
      expect(mark?.querySelectorAll('img')).toHaveLength(2);
    }

    rerender(<RailItem icon="package" label="Alpha" brand="postgresql" />);
    expect(container.querySelector('svg')).toBeNull();
    rerender(
      <RailItem
        icon="package"
        label="Alpha"
        brand="postgresql"
        image="/_/plugins/alpha/icon?v=1"
      />,
    );
    expect(container.querySelector('[data-ov-brand]')).toBeNull();
    expect(container.querySelector('img')?.getAttribute('src')).toBe('/_/plugins/alpha/icon?v=1');
  });
});

describe('RailItem badge', () => {
  const countOf = (container: HTMLElement) =>
    container.querySelector('[data-ov-part="rail-count"]');

  it('draws how many need a person as a number in the corner, hidden from assistive technology, and says it in the name and the tip', () => {
    const { container } = render(
      <RailItem
        icon="key-round"
        label="Credentials"
        badge={{ count: 3, label: '3 need your action' }}
      />,
    );
    expect(countOf(container)?.textContent).toBe('3');
    expect(countOf(container)?.getAttribute('aria-hidden')).toBe('true');
    const button = screen.getByRole('button', { name: 'Credentials, 3 need your action' });
    expect(button.getAttribute('data-ov-tip')).toBe('Credentials, 3 need your action');
  });

  it('caps the number it draws at 9+ and keeps the whole count in the name', () => {
    const { container, rerender } = render(
      <RailItem
        icon="key-round"
        label="Credentials"
        badge={{ count: 9, label: '9 need your action' }}
      />,
    );
    expect(countOf(container)?.textContent).toBe('9');
    rerender(
      <RailItem
        icon="key-round"
        label="Credentials"
        badge={{ count: 10, label: '10 need your action' }}
      />,
    );
    expect(countOf(container)?.textContent).toBe('9+');
    expect(screen.getByRole('button').getAttribute('aria-label')).toBe(
      'Credentials, 10 need your action',
    );
    rerender(
      <RailItem
        icon="key-round"
        label="Credentials"
        badge={{ count: 4200, label: '4200 need your action' }}
      />,
    );
    expect(countOf(container)?.textContent).toBe('9+');
  });

  it('draws nothing and keeps its own name for no badge and for a count of none', () => {
    const { container, rerender } = render(<RailItem icon="key-round" label="Credentials" />);
    expect(countOf(container)).toBeNull();
    rerender(
      <RailItem
        icon="key-round"
        label="Credentials"
        badge={{ count: 0, label: '0 need your action' }}
      />,
    );
    expect(countOf(container)).toBeNull();
    expect(screen.getByRole('button').getAttribute('aria-label')).toBe('Credentials');
  });

  it('puts the problem under the name that carries the count', () => {
    render(
      <RailItem
        icon="key-round"
        label="Credentials"
        problem="The store is locked."
        badge={{ count: 1, label: '1 needs your action' }}
      />,
    );
    expect(screen.getByRole('button').getAttribute('data-ov-tip')).toBe(
      'Credentials, 1 needs your action\nThe store is locked.',
    );
  });

  it('draws the state badge over a visual too, and keeps the visual', () => {
    const { container, rerender } = render(
      <RailItem
        icon="layers"
        visual={{ fallback: 'box' }}
        label="Orders"
        status="attention"
        problem="2 late"
      />,
    );
    expect(container.querySelector('[data-ov-glyph="box"]')).not.toBeNull();
    expect(container.querySelector('[data-ov-role="attention"]')).not.toBeNull();
    expect(screen.getByRole('button', { name: 'Orders' }).getAttribute('data-ov-tip')).toBe(
      'Orders\n2 late',
    );
    rerender(<RailItem icon="layers" visual={{ fallback: 'box' }} label="Orders" />);
    expect(container.querySelector('[data-ov-role]')).toBeNull();
  });
});
