import { useState } from 'react';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen, within, waitFor } from '@testing-library/react';
import type { ComponentType, ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { rootWrites } from '../../../scripts/rootWrites.ts';
import { SectionCard, SectionPart, type SectionCardProps } from './SectionCard';
import * as examples from './SectionCard.examples';

const count = (element: ReactElement) => {
  const { container, unmount } = render(element);
  const total = container.querySelectorAll('*').length;
  unmount();
  return total;
};

describe('SectionCard', () => {
  it('is a plain div: a lane with the heading in it, and no landmark role', () => {
    const { container } = render(<SectionCard title="Details" />);
    const root = container.firstElementChild as HTMLElement;
    expect(root.tagName).toBe('DIV');
    expect(root).toHaveProperty('dataset.ovPart', 'section-card');
    for (const attribute of [
      'role',
      'aria-label',
      'aria-labelledby',
      'tabindex',
      'title',
      'style',
    ]) {
      expect(root.hasAttribute(attribute), attribute).toBe(false);
    }

    expect(root.children).toHaveLength(1);
    const lane = root.firstElementChild as HTMLElement;
    expect(lane).toHaveProperty('dataset.ovPart', 'lane');
    expect(
      within(lane).getByRole('heading', { name: 'Details' }).getAttribute('data-ov-part'),
    ).toBe('heading');
  });

  it('draws the title as an h2 unless it is told another level, and the level is the outline, not the look', () => {
    const { rerender } = render(<SectionCard title="Details" />);
    expect(screen.getByRole('heading', { name: 'Details' }).tagName).toBe('H2');
    const look = screen.getByRole('heading').className;
    for (const level of [2, 3, 4] as const) {
      rerender(<SectionCard title="Details" level={level} />);
      const heading = screen.getByRole('heading', { name: 'Details' });
      expect(heading.tagName).toBe(`H${String(level)}`);
      expect(heading.getAttribute('aria-level')).toBeNull();
      expect(heading.hasAttribute('data-ov-level')).toBe(false);
      expect(heading.className).toBe(look);
    }
  });

  it('marks the heading as text that clips, for the shared tip host', () => {
    render(<SectionCard title="Details" />);
    expect(screen.getByRole('heading', { name: 'Details' }).hasAttribute('data-ov-clip')).toBe(
      true,
    );
  });

  it('puts the meta after the title, in the same group, and draws none when there is none', () => {
    const { container, rerender } = render(<SectionCard title="Replicas" meta="3" />);
    const meta = container.querySelector('[data-ov-part="meta"]')!;
    expect(meta.textContent).toBe('3');
    expect(meta.previousElementSibling).toBe(screen.getByRole('heading'));
    expect(meta.parentElement).toBe(screen.getByRole('heading').parentElement);
    rerender(<SectionCard title="Replicas" />);
    expect(container.querySelector('[data-ov-part="meta"]')).toBeNull();
    rerender(<SectionCard title="Replicas" meta="" />);
    expect(container.querySelector('[data-ov-part="meta"]')).toBeNull();
  });

  it('puts a count after the title in the count box of the kit, in the same group and before the meta, and prints zero', () => {
    const { container, rerender } = render(
      <SectionCard title="Environment" count={9} meta="default" />,
    );
    const box = container.querySelector('[data-ov-part="count-box"]')!;
    expect(box.textContent).toBe('9');
    expect(box.previousElementSibling).toBe(screen.getByRole('heading'));
    expect(box.nextElementSibling).toBe(container.querySelector('[data-ov-part="meta"]'));
    expect(box.parentElement).toBe(screen.getByRole('heading').parentElement);
    rerender(<SectionCard title="Environment" count={0} />);
    expect(container.querySelector('[data-ov-part="count-box"]')?.textContent).toBe('0');
    rerender(<SectionCard title="Environment" />);
    expect(container.querySelector('[data-ov-part="count-box"]')).toBeNull();
  });

  it('puts the actions at the end of the lane, after the group of title and meta, and draws none when there are none', () => {
    const { container, rerender } = render(
      <SectionCard title="Replicas" actions={<button type="button">View all</button>} />,
    );
    const lane = container.querySelector('[data-ov-part="lane"]')!;
    const actions = container.querySelector('[data-ov-part="actions"]')!;
    expect(lane.lastElementChild).toBe(actions);
    expect(actions.parentElement).toBe(lane);
    expect(actions.querySelectorAll('button')).toHaveLength(1);
    expect(lane.children).toHaveLength(2);
    for (const none of [undefined, null, false, ''] as const) {
      rerender(<SectionCard title="Replicas" actions={none} />);
      expect(container.querySelector('[data-ov-part="actions"]'), String(none)).toBeNull();
    }
  });

  it('draws the body after the lane: padded with `pad`, flush without', () => {
    const { container, rerender } = render(<SectionCard title="Details">text</SectionCard>);
    const body = container.querySelector('[data-ov-part="body"]')!;
    expect(body.textContent).toBe('text');
    expect(body.previousElementSibling).toBe(container.querySelector('[data-ov-part="lane"]'));
    expect(body.hasAttribute('data-ov-pad')).toBe(false);
    rerender(
      <SectionCard title="Details" pad>
        text
      </SectionCard>,
    );
    expect(body).toHaveProperty('dataset.ovPad', 'true');
    rerender(
      <SectionCard title="Details" pad={false}>
        text
      </SectionCard>,
    );
    expect(body.hasAttribute('data-ov-pad')).toBe(false);
  });

  it('draws no body for no children: absent, null, false or an empty string', () => {
    const { container, rerender } = render(<SectionCard title="Details" pad />);
    expect(container.querySelector('[data-ov-part="body"]')).toBeNull();
    for (const none of [null, false, ''] as const) {
      rerender(
        <SectionCard title="Details" pad>
          {none}
        </SectionCard>,
      );
      expect(container.querySelector('[data-ov-part="body"]'), String(none)).toBeNull();
    }

    rerender(
      <SectionCard title="Details" pad>
        {0}
      </SectionCard>,
    );
    expect(container.querySelector('[data-ov-part="body"]')?.textContent).toBe('0');
  });

  it('has the elements it says: root, lane, group, heading; a meta, a count, an actions group and a body each add one', () => {
    expect(count(<SectionCard title="Details" />)).toBe(4);
    expect(count(<SectionCard title="Details" meta="3" />)).toBe(5);
    expect(count(<SectionCard title="Details" count={3} />)).toBe(5);
    expect(count(<SectionCard title="Details" actions="x" />)).toBe(5);
    expect(count(<SectionCard title="Details">x</SectionCard>)).toBe(5);
    expect(
      count(
        <SectionCard title="Details" meta="3" actions="x">
          x
        </SectionCard>,
      ),
    ).toBe(7);
    expect(
      count(
        <SectionCard title="Details" count={3} meta="3" actions="x">
          x
        </SectionCard>,
      ),
    ).toBe(8);
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = SectionCard as unknown as ComponentType<Record<string, unknown>>;
    const loose: Record<string, unknown> = {
      title: 'Details',
      'data-testid': 'probe',
      className: 'restyled',
      style: { color: 'red' },
      id: 'x',
      role: 'region',
      'aria-label': 'x',
    };
    render(<Loose {...loose} />);
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'role', 'aria-label']) {
      expect(root.hasAttribute(attribute), attribute).toBe(false);
    }
  });

  it('has closed props: no className, no style, a level of the closed set, a title that is text', () => {
    // Types only: these are never rendered.
    const accepted: SectionCardProps[] = [
      { title: 'Details' },
      {
        title: 'Details',
        level: 3,
        meta: '3',
        count: 3,
        actions: <button type="button">x</button>,
        pad: true,
        children: 'x',
      },
      { title: 'Details', level: undefined, meta: undefined, pad: undefined },
    ];
    // @ts-expect-error className is not a prop of a kit part
    const withClass: SectionCardProps = { title: 'Details', className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: SectionCardProps = { title: 'Details', style: { color: 'red' } };
    // @ts-expect-error there is no h1 here: the page's one h1 is its header's
    const levelOne: SectionCardProps = { title: 'Details', level: 1 };
    // @ts-expect-error nor an h5
    const levelFive: SectionCardProps = { title: 'Details', level: 5 };
    // @ts-expect-error a title is text, not an element
    const elementTitle: SectionCardProps = { title: <b>Details</b> };
    // @ts-expect-error a meta is text
    const numberMeta: SectionCardProps = { title: 'Details', meta: 3 };
    // @ts-expect-error a count is a number: words are the meta
    const wordsCount: SectionCardProps = { title: 'Details', count: '3' };
    // @ts-expect-error a section has a title
    const untitled: SectionCardProps = {};
    expect([
      accepted,
      withClass,
      withStyle,
      levelOne,
      levelFive,
      elementTitle,
      numberMeta,
      wordsCount,
      untitled,
    ]).toHaveLength(9);
  });

  it('collapses on its own: the toggle is a button with aria-expanded and aria-controls, the body unmounts while closed, the lane stays', () => {
    const { container } = render(
      <SectionCard
        title="Members"
        meta="3"
        actions={<button type="button">View all</button>}
        collapse={{ defaultOpen: true }}
      >
        text
      </SectionCard>,
    );
    const toggle = screen.getByRole('button', { name: 'Collapse Members' });
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    const body = container.querySelector('[data-ov-part="body"]')!;
    expect(toggle.getAttribute('aria-controls')).toBe(body.id);
    expect(container.querySelector('[data-ov-part="lane"]')!.querySelectorAll('button')[1]).toBe(
      toggle,
    );

    fireEvent.click(toggle);
    expect(
      screen.getByRole('button', { name: 'Expand Members' }).getAttribute('aria-expanded'),
    ).toBe('false');
    expect(toggle.hasAttribute('aria-controls')).toBe(false);
    expect(container.querySelector('[data-ov-part="body"]')).toBeNull();
    expect(container.querySelector('[data-ov-part="meta"]')?.textContent).toBe('3');
    expect(screen.getByRole('button', { name: 'View all' })).toBeDefined();
  });

  it('is driven by the caller when `open` is given: it reports the change and shows only what it is told', () => {
    const onOpenChange = vi.fn();
    const { container, rerender } = render(
      <SectionCard title="Members" collapse={{ open: false, onOpenChange }}>
        text
      </SectionCard>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Expand Members' }));
    expect(onOpenChange).toHaveBeenCalledExactlyOnceWith(true);
    expect(container.querySelector('[data-ov-part="body"]')).toBeNull();
    rerender(
      <SectionCard title="Members" collapse={{ open: true, onOpenChange }}>
        text
      </SectionCard>,
    );
    expect(container.querySelector('[data-ov-part="body"]')?.textContent).toBe('text');
  });

  it('draws no toggle without `collapse`', () => {
    render(<SectionCard title="Members">text</SectionCard>);
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('writes nothing to the document root: no attribute, no style, no custom property', () => {
    const root = document.documentElement;
    const before = root.getAttribute('style');
    const writes = rootWrites(() => {
      const { rerender } = render(
        <SectionCard title="Details" pad>
          x
        </SectionCard>,
      );
      rerender(<SectionCard title="Details" level={3} meta="2" actions="y" />);
    });
    expect(writes).toEqual([]);
    expect(root.getAttribute('style')).toBe(before);
    expect([...root.style].filter((property) => property.startsWith('--'))).toEqual([]);
  });
});

// The a11y matrix of the examples: what a user of assistive technology meets for each state a SectionCard is shown in.
type Row = {
  /** The headings the example holds, in order, as "level name": the outline. */
  readonly headings: readonly string[];
  /** The names of the buttons in the lane: each one is a Tab stop. */
  readonly buttons?: readonly string[];
  readonly meta?: string;
  /** The count in the box after the title, as it reads. */
  readonly count?: string;
  readonly padded?: boolean;
  /** Whether a body is drawn at all, and the tables in it. */
  readonly body: boolean;
  readonly tables?: number;
};

const MATRIX: Readonly<Record<string, Row>> = {
  TitleOnly: { headings: ['H2 Details'], body: false },
  WithCount: { headings: ['H2 Replicas'], count: '3', body: false },
  WithMarkAndCount: { headings: ['H2 Connections'], count: '5', body: false },
  WithMeta: { headings: ['H2 Usage'], meta: 'last 24 hours', body: false },
  WithStatus: { headings: ['H2 Life'], body: false },
  StatusInLittleRoom: {
    headings: ['H2 Node pools of the group', 'H2 Life'],
    count: '12',
    meta: 'Acme Pools',
    body: false,
  },
  WithAction: { headings: ['H2 Usage'], buttons: ['Metrics'], body: false },
  WithCountAndAction: {
    headings: ['H2 Replicas'],
    count: '3',
    buttons: ['Search replicas', 'View all'],
    body: false,
  },
  WithSearchAndFilter: { headings: ['H2 Settings'], count: '9', body: true, tables: 1 },
  WithSearchAndFilterNarrow: { headings: ['H2 Settings'], count: '9', body: true, tables: 1 },
  PaddedBody: { headings: ['H2 Details'], padded: true, body: true },
  PaddedText: { headings: ['H2 Description'], padded: true, body: true },
  FlushTable: { headings: ['H2 Conditions'], count: '2', body: true, tables: 1 },
  LevelThree: { headings: ['H3 Containers'], count: '2', padded: true, body: true },
  LevelFour: { headings: ['H4 Init containers'], padded: true, body: true },
  LongTitle: {
    headings: ['H2 Recent warnings from the orders-api rollout in the north-yard group'],
    count: '12',
    buttons: ['Events'],
    body: false,
  },
  CollapsibleOpen: {
    headings: ['H2 Members'],
    buttons: ['Collapse Members'],
    padded: true,
    body: true,
  },
  CollapsibleClosed: { headings: ['H2 Members'], buttons: ['Expand Members'], body: false },
  CollapsibleClosedWithCount: {
    headings: ['H2 Group A'],
    count: '3',
    buttons: ['Expand Group A'],
    body: false,
  },
  CollapsibleWithMenu: {
    headings: ['H2 Group A'],
    count: '3',
    buttons: ['Actions for Group A', 'Collapse Group A'],
    padded: true,
    body: true,
  },
  CollapsibleControlled: {
    headings: ['H2 Members'],
    count: '3',
    buttons: ['Collapse Members'],
    padded: true,
    body: true,
  },
  LabelsSection: { headings: ['H2 Labels'], count: '3', padded: true, body: true },
  WithPart: { headings: ['H2 Node pool', 'H3 Would a node be taken?'], body: true },
};

describe('SectionCard examples: the a11y matrix', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [exampleName, row] of Object.entries(MATRIX)) {
    const Example = (examples as Record<string, () => ReactElement>)[exampleName];
    it(`${exampleName}: ${row.headings.join(', ')}${row.buttons === undefined ? '' : `, buttons ${row.buttons.join(' and ')}`}`, () => {
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      const card = container.querySelector('[data-ov-part="section-card"]')!;
      expect(card).not.toBeNull();

      // the outline: the headings the section is made of, and nothing is an h1
      const headings = screen
        .getAllByRole('heading')
        .map((heading) => `${heading.tagName} ${heading.textContent ?? ''}`);
      expect(headings).toEqual(row.headings);

      // the commands of the lane are native buttons with names, in the tab order
      const lane = card.querySelector('[data-ov-part="lane"]')!;
      const buttons = [...lane.querySelectorAll('button')];
      expect(
        buttons.map((button) => button.getAttribute('aria-label') ?? button.textContent),
      ).toEqual([...(row.buttons ?? [])]);
      for (const button of buttons) {
        expect(button.getAttribute('type')).toBe('button');
        expect(button.tabIndex).toBe(0);
      }

      expect(card.querySelector('[data-ov-part="meta"]')?.textContent).toBe(row.meta);
      expect(
        card.querySelector('[data-ov-part="lane"] [data-ov-part="count-box"]')?.textContent,
      ).toBe(row.count);
      const body = card.querySelector('[data-ov-part="body"]');
      expect(body !== null).toBe(row.body);
      if (body !== null) {
        expect(body.hasAttribute('data-ov-pad')).toBe(row.padded === true);
      }

      // a table keeps its own semantics: column headers with a scope, and a section never wraps it in a role
      expect(card.querySelectorAll('table')).toHaveLength(row.tables ?? 0);
      for (const header of card.querySelectorAll('th')) {
        expect(header.getAttribute('scope')).toBe('col');
      }

      // the section adds no role of its own: its root, lane and body are plain boxes
      for (const piece of [card, lane, ...(body === null ? [] : [body])]) {
        expect(piece.hasAttribute('role'), String(piece.getAttribute('data-ov-part'))).toBe(false);
      }

      expect(container.querySelector('[title]')).toBeNull();
      for (const svg of container.querySelectorAll('svg')) {
        expect(svg.getAttribute('aria-hidden')).toBe('true');
      }
    });
  }
});

// The stylesheet, as the rules it holds: jsdom lays nothing out, so what the stylesheet must say is asserted here and what a browser
// paints from it is probed in WebKit and Chromium against the mock (packages/kit/probes).
const css = await readFile(path.join(import.meta.dirname, 'SectionCard.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the SectionCard stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it('is a bounded panel: the content cover, a 1 px popup edge and the popup radius, with no padding of its own, no shadow and no clip that would cut a ring in the lane', () => {
    const root = rule('.root');
    expect(root.background).toBe('var(--ov-surface-content-cover)');
    expect(root.border).toBe('1px solid var(--ov-border-popup)');
    expect(root['border-radius']).toBe('var(--ov-radius-popup)');
    expect(root['min-width']).toBe('0');
    for (const property of ['padding', 'box-shadow', 'overflow']) {
      expect(root[property], property).toBeUndefined();
    }

    expect(root['font-family']).toBe('var(--ov-font-ui)');
    expect(root['font-feature-settings']).toBe('var(--ov-font-features)');
  });

  it('makes the lane 28 px at the least, 6 px above and below and 12 px in, on the inline fill, with a 1 px subtle rule under it, and lets it wrap: the commands go under the title when the lane has no room for both', () => {
    expect(rule('.lane')).toMatchObject({
      display: 'flex',
      'flex-wrap': 'wrap',
      'box-sizing': 'border-box',
      'align-items': 'center',
      gap: 'var(--ov-spacing-8)',
      'min-width': '0',
      'min-height': '28px',
      padding: 'var(--ov-spacing-6) var(--ov-spacing-12)',
      'background-color': 'var(--ov-bg-inline)',
      'border-bottom': '1px solid var(--ov-border-subtle)',
    });
    expect(rule('.lane')).not.toHaveProperty('justify-content');
  });

  it('draws no rule under the lane of a section that is closed or empty: the lane is the whole panel', () => {
    expect(rule('.lane:last-child')).toEqual({
      'border-bottom': '0',
      'border-radius': 'calc(var(--ov-radius-popup) - 1px)',
    });
  });

  it('gives the title and what follows it the room that is left, and the commands wrap under them only when less than 12 rem is left for them', () => {
    expect(rule(".lane > [data-ov-part='group']")).toMatchObject({
      flex: '1 1 12rem',
      'min-width': '0',
    });
  });

  it('draws the heading 13/16 at weight 600 with no margin, one line, clipped with an ellipsis', () => {
    expect(rule('.heading')).toMatchObject({
      margin: '0',
      'font-size': 'var(--ov-fs-13)',
      'line-height': 'var(--ov-lh-16)',
      'font-weight': '600',
      color: 'var(--ov-fg)',
      'white-space': 'nowrap',
      overflow: 'hidden',
      'text-overflow': 'ellipsis',
      'min-width': '0',
    });
  });

  it('draws the meta 12/16 in the muted role at the regular weight, one line, clipped with an ellipsis', () => {
    expect(rule('.meta')).toMatchObject({
      color: 'var(--ov-fg-muted)',
      'font-size': 'var(--ov-fs-12)',
      'line-height': 'var(--ov-lh-16)',
      'font-weight': '400',
      'white-space': 'nowrap',
      overflow: 'hidden',
      'text-overflow': 'ellipsis',
    });
  });

  it('lays the commands out 8 px apart at the end of the lane, on further lines where one does not hold them, and takes the row padding of its buttons back', () => {
    expect(rule('.actions')).toMatchObject({
      display: 'flex',
      flex: '0 1 auto',
      'flex-wrap': 'wrap',
      'align-items': 'center',
      gap: 'var(--ov-spacing-8)',
      'min-width': '0',
      'justify-content': 'flex-end',
      'margin-inline-start': 'auto',
      'margin-block': 'calc(-1 * var(--ov-row-pad))',
    });
  });

  it('gives a padded body 12 px on every side and a flush body nothing, and clips the body to the corners of the panel', () => {
    expect(rule('.body')).toEqual({
      'min-width': '0',
      overflow: 'clip',
      'border-radius': '0 0 calc(var(--ov-radius-popup) - 1px) calc(var(--ov-radius-popup) - 1px)',
    });
    expect(rule(".body[data-ov-pad='true']")).toEqual({ padding: 'var(--ov-spacing-12)' });
  });
});

describe('the frame of a panel', () => {
  const body = () => document.querySelector<HTMLElement>('[data-ov-part="body"]');
  const mark = { icon: 'box', tone: 'blue', image: '/plugins/acme/icon.svg' } as const;

  it('keeps a body of its rows whatever is in it, and none while it is closed', () => {
    const { rerender } = render(
      <SectionCard
        title="Limits"
        rows={5}
        collapse={{ open: true, onOpenChange: () => undefined }}
      />,
    );
    expect(body()!.style.getPropertyValue('--_rows')).toBe('5');
    for (const children of [<p key="bars">bars</p>, <p key="there">12 of 100</p>]) {
      rerender(
        <SectionCard
          title="Limits"
          rows={5}
          collapse={{ open: true, onOpenChange: () => undefined }}
        >
          {children}
        </SectionCard>,
      );
      expect(body()!.style.getPropertyValue('--_rows')).toBe('5');
    }

    rerender(
      <SectionCard
        title="Limits"
        rows={5}
        collapse={{ open: false, onOpenChange: () => undefined }}
      >
        <p>12 of 100</p>
      </SectionCard>,
    );
    expect(body()).toBeNull();
    rerender(
      <SectionCard
        title="Limits"
        rows={5}
        collapse={{ open: true, onOpenChange: () => undefined }}
      />,
    );
    expect(body()!.style.getPropertyValue('--_rows')).toBe('5');
  });

  it('gives a body of rows its height and its scroll in the styles', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'SectionCard.module.css'), 'utf8');
    expect(declarationsOf(css, '.body[data-ov-rows]')).toMatchObject({
      height: 'calc(var(--_rows, 0) * var(--ov-row-height))',
      overflow: 'auto',
    });
  });

  it('has room for a state and its command however few rows it is asked for, and keeps its heading on one line', async () => {
    render(<SectionCard title="Limits" rows={1} />);
    expect(body()!.style.getPropertyValue('--_rows')).toBe('3');
    const css = await readFile(path.join(import.meta.dirname, 'SectionCard.module.css'), 'utf8');
    expect(declarationsOf(css, '.root[data-ov-framed] > .lane')).toMatchObject({
      'flex-wrap': 'nowrap',
    });
  });

  it("gives the room that is left to the owner's name, never to the count, whether or not there is a name", async () => {
    const css = await readFile(path.join(import.meta.dirname, 'SectionCard.module.css'), 'utf8');
    const group = ".lane > [data-ov-part='group']";
    expect(() => declarationsOf(css, `${group}:has(> .mark)`)).toThrow('no rule');
    expect(declarationsOf(css, `${group}:has(> .mark):has(> .meta)`)).toMatchObject({
      'grid-template-columns': 'max-content minmax(0, max-content) minmax(min(7ch, 100%), 1fr)',
    });
    expect(
      declarationsOf(css, `${group}:has(> .mark):has(> .meta):has(> [data-ov-part='count-box'])`),
    ).toMatchObject({
      'grid-template-columns':
        'max-content minmax(0, max-content) max-content minmax(min(7ch, 100%), 1fr)',
    });
    render(<SectionCard title="Limits" count={3} mark={mark} />);
    expect(
      document.querySelector(`[data-ov-part='group'] > [data-ov-part='count-box']`)!.textContent,
    ).toBe('3');
  });

  it('is a region and a tab stop named by the title only while its body scrolls', () => {
    const height = vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(400);
    const shown = vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(120);
    const { rerender } = render(
      <SectionCard title="Limits" rows={5}>
        <p>many</p>
      </SectionCard>,
    );
    const region = screen.getByRole('region', { name: 'Limits' });
    expect(region).toBe(body());
    expect(region.tabIndex).toBe(0);
    expect(region.hasAttribute('data-ov-scroll-region')).toBe(true);
    height.mockReturnValue(120);
    rerender(
      <SectionCard title="Limits" rows={5}>
        <p>few</p>
      </SectionCard>,
    );
    expect(screen.queryByRole('region')).toBeNull();
    expect(body()!.hasAttribute('tabindex')).toBe(false);
    height.mockRestore();
    shown.mockRestore();
  });

  it('is a tab stop where its body scrolls sideways only, also when what is wide comes later', async () => {
    const width = vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockReturnValue(120);
    const shown = vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(120);
    function Late() {
      const [wide, setWide] = useState(false);
      return (
        <button
          onClick={() => {
            width.mockReturnValue(400);
            setWide(true);
          }}
        >
          {wide ? <span>wide</span> : 'come'}
        </button>
      );
    }

    render(
      <SectionCard title="Limits" rows={5}>
        <Late />
      </SectionCard>,
    );
    expect(screen.queryByRole('region')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'come' }));
    await waitFor(() => {
      expect(screen.getByRole('region', { name: 'Limits' }).tabIndex).toBe(0);
    });
    width.mockRestore();
    shown.mockRestore();
  });

  it('has a part with its own heading under what it holds, closed until its toggle is pressed', () => {
    render(
      <SectionCard title="Limits">
        <p>facts</p>
        <SectionPart title="More" by="Cogs" rows={3} collapse={{}}>
          <p>the part</p>
        </SectionPart>
      </SectionCard>,
    );
    expect(screen.getByRole('heading', { level: 3, name: 'More' })).toBeTruthy();
    expect(screen.queryByText('the part')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Expand More, from Cogs' }));
    expect(screen.getByText('the part')).toBeTruthy();
    expect(screen.getByText('facts')).toBeTruthy();
  });

  it('draws the owner mark in a box before the title, and says whose it is on the toggle', () => {
    const { container, rerender } = render(
      <SectionCard
        title="Limits"
        meta="Karpenter"
        mark={mark}
        collapse={{ open: false, onOpenChange: () => undefined }}
      />,
    );
    const box = container.querySelector<HTMLElement>('[data-ov-part="mark"]')!;
    expect(box.getAttribute('aria-hidden')).toBe('true');
    expect(box.nextElementSibling).toBe(screen.getByRole('heading', { name: 'Limits' }));
    expect(screen.getByRole('button', { name: 'Expand Limits, from Karpenter' })).toBeTruthy();
    fireEvent.error(box.querySelector('img')!);
    expect(box.querySelector('img')).toBeNull();
    expect(box.firstElementChild).not.toBeNull();
    rerender(
      <SectionCard
        title="Limits"
        meta="24 hours"
        collapse={{ open: false, onOpenChange: () => undefined }}
      />,
    );
    expect(screen.getByRole('button', { name: 'Expand Limits' })).toBeTruthy();
  });
});

describe('SectionCard status', () => {
  it('says the state after the title, with the glyph of its role', () => {
    const { container } = render(
      <SectionCard title="Life" status={{ role: 'healthy', label: 'All ready' }} />,
    );
    const status = screen.getByText('All ready');
    expect(status.querySelector('[data-ov-glyph="status-success"]')).not.toBeNull();
    const group = container.querySelector('[data-ov-part="group"]')!;
    expect(group.textContent).toBe('LifeAll ready');
  });
});

describe('SectionCard status in a narrow lane', () => {
  it('keeps its width while the title and the meta give way, and is cut with a tip only when too long alone', () => {
    const lane = ".lane > [data-ov-part='group']:has(> [data-ov-part='status'])";
    expect(rule(lane).display).toBe('flex');
    expect(rule(`${lane} > *`).flex).toBe('none');
    expect(rule(`${lane} > .heading`)).toMatchObject({
      flex: '1000 1 0%',
      'max-width': 'max-content',
    });
    expect(rule(`${lane} > .meta`)).toMatchObject({ flex: '1 1 0%', 'max-width': 'max-content' });
    expect(rule(`${lane} > [data-ov-part='status']`)).toMatchObject({
      flex: '0 1000 auto',
      'min-width': 'min(7ch, 100%)',
      overflow: 'hidden',
      'text-overflow': 'ellipsis',
    });
    const { container } = render(
      <SectionCard title="Life" status={{ role: 'attention', label: '2 not ready' }} />,
    );
    const status = container.querySelector('[data-ov-part="status"]')!;
    expect(status.getAttribute('data-ov-clip')).toBe('');
  });
});

describe('SectionCard beside a long status', () => {
  const lane = ".lane > [data-ov-part='group']:has(> [data-ov-part='status'])";

  it('keeps room for the title, and for the owner’s name beside a mark: the state is cut first beyond that', () => {
    expect(rule(`${lane} > [data-ov-part='status']`)['max-width']).toBe(
      'max(12ch, calc(100% - 7ch - var(--ov-spacing-8) - var(--_mark, 0px) - var(--_count, 0px) - var(--_meta, 0px)))',
    );
    // In the least room neither goes: a few characters of each stay.
    expect(rule(`${lane} > [data-ov-part='status']`)['min-width']).toBe('min(7ch, 100%)');
    expect(rule(`${lane} > .heading`)['min-width']).toBe('3ch');
    expect(rule(`${lane}:has(> .mark)`)['--_mark']).toBe('calc(16px + var(--ov-spacing-8))');
    expect(rule(`${lane}:has(> [data-ov-part='count-box'])`)['--_count']).toBeDefined();
    expect(rule(`${lane}:has(> .mark):has(> .meta)`)['--_meta']).toBe(
      'calc(7ch + var(--ov-spacing-8))',
    );
    // As a basis, not a minimum: in less than the least room it still yields, and nothing leaves the card.
    expect(rule(`${lane}:has(> .mark) > .meta`)['flex-basis']).toBe('7ch');
  });
});
