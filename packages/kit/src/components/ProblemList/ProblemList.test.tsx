import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ComponentType, ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { rootWrites } from '../../../scripts/rootWrites.ts';
import { ProblemList, type ProblemListItem, type ProblemListProps } from './ProblemList';
import * as examples from './ProblemList.examples';

const problem = (id: string, extra: Partial<ProblemListItem> = {}): ProblemListItem => ({
  id,
  severity: 'error',
  message: `message ${id}`,
  ...extra,
});
const run = (count: number): ProblemListItem[] =>
  Array.from({ length: count }, (_, index) => problem(`p${String(index)}`));

const text = (item: Element, part: string) =>
  item.querySelector(`[data-ov-part="${part}"]`)?.textContent ?? undefined;

describe('ProblemList', () => {
  it('is a native ul named by its label, with one li per problem in the order given', () => {
    const { container } = render(
      <ProblemList label="Problems of orders-api" problems={[problem('b'), problem('a')]} />,
    );
    const list = screen.getByRole('list', { name: 'Problems of orders-api' });
    expect(list).toBe(container.firstElementChild);
    expect(list.tagName).toBe('UL');
    expect(list).toHaveProperty('dataset.ovPart', 'problem-list');
    expect([...list.children].map((row) => row.tagName)).toEqual(['LI', 'LI']);
    expect(screen.getAllByRole('listitem').map((row) => text(row, 'message'))).toEqual([
      'message b',
      'message a',
    ]);
  });

  it("renders nothing for no problems: what to say about none is the caller's", () => {
    const { container } = render(<ProblemList label="Problems" problems={[]} />);
    expect(container.firstChild).toBeNull();
  });

  it('says the severity in words to assistive technology and draws its glyph, which assistive technology skips', () => {
    const { container } = render(
      <ProblemList
        label="Problems"
        problems={[
          problem('e', { severity: 'error' }),
          problem('w', { severity: 'warning' }),
          problem('i', { severity: 'info' }),
        ]}
      />,
    );
    const rows = [...container.querySelectorAll('li')];
    expect(rows.map((row) => row.getAttribute('data-ov-severity'))).toEqual([
      'error',
      'warning',
      'info',
    ]);
    expect(rows.map((row) => text(row, 'severity'))).toEqual(['Error: ', 'Warning: ', 'Info: ']);
    expect(rows.map((row) => row.querySelector('svg')?.getAttribute('data-ov-glyph'))).toEqual([
      'status-error',
      'status-warning',
      'status-info',
    ]);
    for (const svg of container.querySelectorAll('svg')) {
      expect(svg.getAttribute('aria-hidden')).toBe('true');
    }
  });

  it('draws the cells in the order glyph, message, then where and who under it', () => {
    const { container } = render(
      <ProblemList
        label="Problems"
        problems={[problem('a', { location: 'src/main.go:12:3', source: 'compiler' })]}
      />,
    );
    const row = container.querySelector('li') as HTMLElement;
    expect([...row.children].map((child) => child.getAttribute('data-ov-part'))).toEqual([
      'severity',
      'text',
    ]);
    const body = row.querySelector('[data-ov-part="text"]')!;
    expect([...body.children].map((child) => child.getAttribute('data-ov-part'))).toEqual([
      'message',
      'where',
    ]);
    const where = body.querySelector('[data-ov-part="where"]')!;
    expect(
      [...where.children].map(
        (child) => `${child.getAttribute('data-ov-part') ?? ''}:${child.textContent ?? ''}`,
      ),
    ).toEqual(['location:src/main.go:12:3', 'source:compiler']);
  });

  it('draws no line for where and who when the problem names neither, and treats empty text as absent', () => {
    const { container } = render(
      <ProblemList
        label="Problems"
        problems={[
          problem('a'),
          problem('b', { location: '', source: '' }),
          problem('c', { location: undefined, source: undefined }),
          problem('d', { source: 'compiler' }),
          problem('e', { location: 'a.go:1:1' }),
        ]}
      />,
    );
    const rows = [...container.querySelectorAll('li')];
    expect(rows.map((row) => row.querySelector('[data-ov-part="where"]') !== null)).toEqual([
      false,
      false,
      false,
      true,
      true,
    ]);
    expect(rows.map((row) => row.querySelector('[data-ov-part="location"]') !== null)).toEqual([
      false,
      false,
      false,
      false,
      true,
    ]);
    expect(rows.map((row) => row.querySelector('[data-ov-part="source"]') !== null)).toEqual([
      false,
      false,
      false,
      true,
      false,
    ]);
  });

  it('cuts a path that does not fit at its start, so the end that tells files apart stays, and reads it once and whole', () => {
    const long = 'internal/services/orders/handlers/checkout_handler.go:204:17';
    const { container } = render(
      <ProblemList
        label="Problems"
        problems={[problem('a', { location: long }), problem('b', { location: 'a.go:1:1' })]}
      />,
    );
    const [first, second] = [...container.querySelectorAll('[data-ov-part="location"]')];
    expect(first?.querySelector('[data-ov-clip]')?.getAttribute('data-ov-shape')).toBe('split');
    expect(first?.querySelector('[data-ov-clip]')?.getAttribute('data-ov-full')).toBe(long);
    expect(first?.textContent).toBe(long);
    expect(second?.querySelector('[data-ov-clip]')?.getAttribute('data-ov-shape')).toBe('plain');
  });

  it('marks the message and the location as text that can be selected, and the tool as what it is not', () => {
    const { container } = render(
      <ProblemList
        label="Problems"
        problems={[problem('a', { location: 'src/main.go:1:1', source: 'compiler' })]}
      />,
    );
    expect(
      container.querySelector('[data-ov-part="message"]')?.hasAttribute('data-ov-selectable'),
    ).toBe(true);
    expect(
      container.querySelector('[data-ov-part="location"]')?.hasAttribute('data-ov-selectable'),
    ).toBe(true);
    expect(
      container.querySelector('[data-ov-part="source"]')?.hasAttribute('data-ov-selectable'),
    ).toBe(false);
  });

  it('keeps a row by its id: a list read again moves the rows that are still there and does not make them again', () => {
    const { container, rerender } = render(
      <ProblemList label="Problems" problems={[problem('a'), problem('b')]} />,
    );
    const [first, second] = [...container.querySelectorAll('li')];
    rerender(
      <ProblemList label="Problems" problems={[problem('c'), problem('b'), problem('a')]} />,
    );
    const rows = [...container.querySelectorAll('li')];
    expect(rows[1]).toBe(second);
    expect(rows[2]).toBe(first);
    expect(rows[0]).not.toBe(first);
  });

  it('keeps a text selection through a read that makes the same problems again as new objects', () => {
    const { container, rerender } = render(
      <ProblemList label="Problems" problems={[problem('a', { location: 'src/main.go:1:1' })]} />,
    );
    const message = container.querySelector('[data-ov-part="message"]')!;
    const range = document.createRange();
    range.selectNodeContents(message);
    window.getSelection()?.removeAllRanges();
    window.getSelection()?.addRange(range);
    rerender(
      <ProblemList
        label="Problems"
        problems={[problem('z'), problem('a', { location: 'src/main.go:1:1' })]}
      />,
    );
    expect(window.getSelection()?.toString()).toBe('message a');
    expect(container.querySelector('li:last-child [data-ov-part="message"]')).toBe(message);
  });

  it('says a list is long only past 50 problems, for the browser to skip the rows far off screen', () => {
    const { container, rerender } = render(<ProblemList label="Problems" problems={run(50)} />);
    expect(container.querySelector('ul')?.hasAttribute('data-ov-long')).toBe(false);
    rerender(<ProblemList label="Problems" problems={run(51)} />);
    expect(container.querySelector('ul')).toHaveProperty('dataset.ovLong', 'true');
    expect(container.querySelectorAll('li')).toHaveLength(51);
  });

  it('has no tab stop, no button and no title of its own: a row is text', () => {
    const { container } = render(
      <ProblemList
        label="Problems"
        problems={[problem('a', { location: 'src/main.go:1:1', source: 'compiler' })]}
      />,
    );
    for (const element of container.querySelectorAll('*')) {
      for (const attribute of ['tabindex', 'title', 'style', 'href', 'role']) {
        if (element.tagName === 'UL' && attribute === 'role') {
          continue;
        }

        expect(element.hasAttribute(attribute), `${element.tagName} ${attribute}`).toBe(false);
      }
    }

    expect(container.querySelector('button, a, input, [tabindex]')).toBeNull();
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = ProblemList as unknown as ComponentType<Record<string, unknown>>;
    const loose: Record<string, unknown> = {
      label: 'Problems',
      problems: [problem('a')],
      'data-testid': 'probe',
      className: 'restyled',
      style: { color: 'red' },
      id: 'x',
      title: 'hint',
    };
    render(<Loose {...loose} />);
    const list = screen.getByTestId('probe');
    expect(list.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title']) {
      expect(list.hasAttribute(attribute), attribute).toBe(false);
    }
  });

  it('has closed props: no className, no style, a named list of problems that each have an id, a severity and a message', () => {
    // Types only: these are never rendered.
    const accepted: ProblemListProps[] = [
      { label: 'Problems', problems: [] },
      {
        label: 'Problems',
        problems: [
          { id: 'a', severity: 'warning', message: 'm', location: undefined, source: undefined },
        ],
      },
      {
        label: 'Problems',
        problems: [
          { id: 'a', severity: 'info', message: 'm', location: 'a.go:1:1', source: 'compiler' },
        ],
        'data-probe': 'x',
      },
    ];
    // @ts-expect-error className is not a prop of a kit part
    const withClass: ProblemListProps = { label: 'Problems', problems: [], className: 'x' };
    const withStyle: ProblemListProps = {
      label: 'Problems',
      problems: [],
      // @ts-expect-error style is not a prop of a kit part
      style: { color: 'red' },
    };
    // @ts-expect-error a list is named
    const unnamed: ProblemListProps = { problems: [] };
    const noId: ProblemListProps = {
      label: 'Problems',
      // @ts-expect-error a problem has an id, which is its key
      problems: [{ severity: 'error', message: 'm' }],
    };
    const badSeverity: ProblemListProps = {
      label: 'Problems',
      // @ts-expect-error a severity is one of three
      problems: [{ id: 'a', severity: 'fatal', message: 'm' }],
    };
    const markup: ProblemListProps = {
      label: 'Problems',
      // @ts-expect-error a message is text, not markup
      problems: [{ id: 'a', severity: 'error', message: <b>m</b> }],
    };
    const withCommand: ProblemListProps = {
      label: 'Problems',
      // @ts-expect-error a problem is not a control: it takes no command
      problems: [{ id: 'a', severity: 'error', message: 'm', onOpen: () => undefined }],
    };
    expect([
      accepted,
      withClass,
      withStyle,
      unnamed,
      noId,
      badSeverity,
      markup,
      withCommand,
    ]).toHaveLength(8);
  });

  it('writes nothing to the document root: no attribute, no style, no custom property', () => {
    const root = document.documentElement;
    const before = root.getAttribute('style');
    const writes = rootWrites(() => {
      const { rerender } = render(<ProblemList label="Problems" problems={[problem('a')]} />);
      rerender(
        <ProblemList
          label="Problems"
          problems={[
            problem('a', { location: 'a.go:1:1', source: 'compiler' }),
            problem('b', { severity: 'warning' }),
          ]}
        />,
      );
    });
    expect(writes).toEqual([]);
    expect(root.getAttribute('style')).toBe(before);
    expect([...root.style].filter((property) => property.startsWith('--'))).toEqual([]);
  });
});

// The a11y matrix of the examples: what a user of assistive technology meets for each state a ProblemList is shown in.
type Cells = {
  readonly message: string;
  readonly severity: string;
  readonly location?: string;
  readonly source?: string;
};
type Row = {
  /** The list's name. */
  readonly label: string;
  /** How many problems the list says it has, and the first of them. */
  readonly count: number;
  readonly first: Cells;
  readonly long: boolean;
};

const MATRIX: Readonly<Record<string, Row>> = {
  Default: {
    label: 'Problems of orders-api',
    count: 4,
    first: {
      severity: 'Error: ',
      message: 'undefined: renderPage',
      location: 'src/main.go:42:9',
      source: 'compiler',
    },
    long: false,
  },
  Severities: {
    label: 'Problems of orders-api',
    count: 3,
    first: {
      severity: 'Error: ',
      message: 'The build did not finish: 2 packages failed.',
      source: 'compiler',
    },
    long: false,
  },
  MessageOnly: {
    label: 'Problems of orders-api',
    count: 2,
    first: {
      severity: 'Error: ',
      message: 'The toolchain was not found. Install it, or say where it is.',
    },
    long: false,
  },
  LongMessage: {
    label: 'Problems of orders-api',
    count: 1,
    first: {
      severity: 'Error: ',
      message:
        'cannot use handlers (variable of type map[string]func(context.Context, *Request) (*Response, error)) as map[string]Handler value in struct literal: map[string]func(context.Context, *Request) (*Response, error) does not implement map[string]Handler',
      location: 'src/server/routes.go:204:17',
      source: 'compiler',
    },
    long: false,
  },
  Narrow: {
    label: 'Problems of orders-api',
    count: 3,
    first: {
      severity: 'Error: ',
      message: 'undefined: renderPage',
      location: 'src/main.go:42:9',
      source: 'compiler',
    },
    long: false,
  },
  Many: {
    label: 'Problems of orders-api',
    count: 400,
    first: {
      severity: 'Warning: ',
      message: 'undefined: symbol0',
      location: 'src/generated/part0.go:1:3',
      source: 'compiler',
    },
    long: true,
  },
};

describe('ProblemList examples: the a11y matrix', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [exampleName, row] of Object.entries(MATRIX)) {
    const Example = (examples as Record<string, () => ReactElement>)[exampleName];
    it(`${exampleName}: a list "${row.label}" of ${String(row.count)} problem${row.count === 1 ? '' : 's'}`, async () => {
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      const list = screen.getByRole('list', { name: row.label });
      expect(list.hasAttribute('data-ov-long')).toBe(row.long);
      const items = screen.getAllByRole('listitem');
      expect(items).toHaveLength(row.count);
      const first = items.at(0);
      if (first === undefined) {
        throw new Error('The list has no row.');
      }

      expect({
        severity: text(first, 'severity'),
        message: text(first, 'message'),
        location: text(first, 'location'),
        source: text(first, 'source'),
      }).toEqual({
        severity: row.first.severity,
        message: row.first.message,
        location: row.first.location,
        source: row.first.source,
      });

      // a row is text: no Tab stop at all, and the glyphs are decorative
      expect(list.querySelector('a[href], button, input, [tabindex]')).toBeNull();
      for (const svg of container.querySelectorAll('svg')) {
        expect(svg.getAttribute('aria-hidden')).toBe('true');
      }

      expect(container.querySelector('[title]')).toBeNull();
      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(result.violations.map((violation) => `${exampleName}: ${violation.id}`)).toEqual([]);
    });
  }
});

// The stylesheet, as the rules it holds: jsdom lays nothing out, so what the stylesheet must say is asserted here and what a browser paints from it is probed in WebKit and
// Chromium (packages/kit/probes).
const css = await readFile(path.join(import.meta.dirname, 'ProblemList.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the ProblemList stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it("is one column with no bullets, in the kit's type", () => {
    expect(rule('.root')).toMatchObject({
      display: 'grid',
      'grid-template-columns': 'minmax(0, 1fr)',
      'min-width': '0',
      margin: '0',
      padding: '0',
      'list-style': 'none',
      'font-family': 'var(--ov-font-ui)',
      'font-feature-settings': 'var(--ov-font-features)',
      'font-size': 'var(--ov-fs-13)',
      'line-height': 'var(--ov-lh-16)',
    });
  });

  it('makes a row the glyph and the words, 24 px at the least with the density padding, and a hairline between two rows', () => {
    expect(rule('.row')).toMatchObject({
      display: 'grid',
      'grid-template-columns': 'auto minmax(0, 1fr)',
      'column-gap': 'var(--ov-spacing-8)',
      'align-items': 'start',
      'min-height': 'var(--ov-row-height)',
      padding: 'var(--ov-row-pad) 0',
    });
    expect(rule('.row + .row')['border-top']).toBe('1px solid var(--ov-border-subtle)');
  });

  it('never cuts a message: it wraps wherever it must, in a box that has no nowrap and no clip', () => {
    expect(rule('.message')).toMatchObject({ 'min-width': '0', 'overflow-wrap': 'anywhere' });
    for (const selector of ['.message', '.text', '.row']) {
      const declarations = rule(selector);
      expect(declarations['white-space'], selector).toBeUndefined();
      expect(declarations['text-overflow'], selector).toBeUndefined();
      expect(declarations.overflow, selector).toBeUndefined();
    }
  });

  it('puts the place in the code face and a size smaller, muted, and gives the room to the path: only the path gives way', () => {
    expect(rule('.where')).toMatchObject({
      display: 'flex',
      gap: 'var(--ov-spacing-8)',
      'min-width': '0',
      color: 'var(--ov-fg-muted)',
      'font-size': 'var(--ov-fs-12)',
    });
    expect(rule('.location')).toMatchObject({
      flex: '0 1 auto',
      'min-width': '0',
      'font-family': 'var(--ov-font-code)',
    });
    expect(rule('.source')).toMatchObject({ flex: 'none' });
  });

  it('lets the browser skip the rows far off screen in a long list only', () => {
    expect(rule(".root[data-ov-long='true'] .row")).toMatchObject({
      'content-visibility': 'auto',
      'contain-intrinsic-size': 'auto 40px',
    });
    for (const selector of ['.root', '.row']) {
      expect(rule(selector)['content-visibility'], selector).toBeUndefined();
    }
  });
});
