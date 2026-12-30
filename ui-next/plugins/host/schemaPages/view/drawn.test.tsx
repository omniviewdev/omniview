import { KeyValue } from '@omniviewdev/kit';
import { jsonToValue, type Value } from '@omniviewdev/runtime/ui/v2';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import { keyValueRows, tableColumns } from '../../../../page/sectionCells';
import { HIDDEN_CELL, ONE_LINE_ROWS, PENDING_CELL } from '../../../../page/sectionClip';
import { cover, COVERED } from '../conceal';
import { createLowering } from './lower';
import type { View } from './view';

const view: View = {
  sections: [
    {
      id: 'facts',
      kind: 'facts',
      title: 'Facts',
      rows: [
        { id: 'class', label: 'Class', value: '/class' },
        { id: 'weight', label: 'Weight', value: '/weight', cell: 'number' },
      ],
    },
  ],
};
const address = { provider: 'acme', authority: 'a1', type: 'pools', scope: [], id: 'general' };

function Facts({ body }: { readonly body: Value | undefined }) {
  const [section] = createLowering()(view, {
    address,
    displayName: undefined,
    body,
    missing: 'pending',
    presentation: undefined,
  });
  return <KeyValue rows={section?.kind === 'kv' ? keyValueRows(section.rows) : []} />;
}

describe('the rows of a view on the page', () => {
  it('stand as still bars while the body is on its way, under the same labels', () => {
    render(<Facts body={undefined} />);
    expect(screen.getAllByRole('img', { name: 'Loading' })).toHaveLength(2);
    expect(screen.getByText('Class')).toBeVisible();
    expect(screen.getByText('Weight')).toBeVisible();
  });

  it('say not known with its own glyph, and draw no part of a covered value', () => {
    const { container } = render(
      <Facts
        body={cover(jsonToValue({ class: 'canary', weight: 'heavy' }), [['class']], COVERED)}
      />,
    );
    expect(screen.getByRole('img', { name: 'Not known' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Hidden' })).toHaveTextContent('••••••••');
    expect(container.innerHTML).not.toContain('canary');
  });

  it.each([
    ['Hidden', HIDDEN_CELL],
    ['Loading', PENDING_CELL],
  ])('draws a cell of a table that is %s as a row of facts does', (name, cell) => {
    const [column] = tableColumns([{ id: 'key', header: 'Key', cell: () => cell }]);
    render(<>{column?.cell?.({})}</>);
    expect(screen.getByRole('img', { name })).toBeInTheDocument();
  });

  it('sizes each column of a table from the view alone, so that none moves when the values arrive', () => {
    const tabled: View = {
      sections: [
        {
          id: 'needs',
          kind: 'table',
          title: 'Needs',
          items: '/needs',
          columns: [
            { id: 'key', title: 'Key', value: '/key' },
            { id: 'values', title: 'Values', value: '/values', cell: 'tags' },
          ],
        },
      ],
    };
    const lower = createLowering();
    const sized = (body: Value | undefined) => {
      const [section] = lower(tabled, {
        address,
        displayName: undefined,
        body,
        missing: 'pending',
        presentation: undefined,
      });
      if (section?.kind !== 'table') {
        return [];
      }

      return tableColumns(section.columns).map((column) => [
        column.fit,
        section.rows.map((row) => column.text?.(row))[0],
      ]);
    };

    const waiting = sized(undefined);
    expect(waiting).toEqual([
      ['flex', 'n'.repeat(16)],
      ['flex', 'n'.repeat(32)],
    ]);
    expect(
      sized(
        jsonToValue({
          needs: [
            { key: 'a very long key of an object that would widen its column', values: ['one'] },
          ],
        }),
      ),
    ).toEqual(waiting);
  });

  it('draws a long value of a standing row on one line, whole in its tip', () => {
    const row = {
      label: 'Class',
      cell: { kind: 'text' as const, text: 'a value long enough to wrap' },
    };
    ONE_LINE_ROWS.add(row);
    render(<KeyValue rows={keyValueRows([row])} />);
    expect(
      screen.getByText('a value long enough to wrap', { exact: false }).closest('[data-ov-tip]'),
    ).toHaveAttribute('data-ov-tip', 'a value long enough to wrap');
  });

  it('draws no still bar for data that only reads like one', () => {
    render(<KeyValue rows={keyValueRows([{ label: 'Class', cell: { ...PENDING_CELL } }])} />);
    expect(screen.queryByRole('img', { name: 'Loading' })).toBeNull();
  });
});
