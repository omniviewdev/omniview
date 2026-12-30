import { describe, expect, it } from 'vitest';

import { missingPaths } from './viewPaths';
import type { View } from './view/view';

const schema = {
  definitions: { need: { type: 'object', properties: { key: { type: 'string' } } } },
  type: 'object',
  properties: {
    spec: {
      type: 'object',
      properties: {
        limits: { type: 'object', additionalProperties: { type: 'string' } },
        needs: { type: 'array', items: { $ref: '#/definitions/need' } },
        free: { type: 'object' },
        more: { type: 'object', properties: { a: { type: 'string' } }, additionalProperties: true },
      },
    },
  },
};

const view = (...rows: readonly string[]): View => ({
  file: true,
  sections: [
    {
      id: 'f',
      kind: 'facts',
      title: 'F',
      rows: rows.map((value) => ({ id: value, label: 'L', value })),
    },
  ],
});

describe('the paths of a view that a type does not have', () => {
  it('are those that a place which names its members and takes no other lacks', () => {
    expect(
      missingPaths(
        view('/spec/limits/cpu', '/spec/free/anything', '/spec/more/b', '/spec/needs', '/spec'),
        schema,
      ),
    ).toEqual([]);
    expect(missingPaths(view('/spec/limit/cpu', '/spec/limits/cpu', '/sepc'), schema)).toEqual([
      '/spec/limit/cpu',
      '/sepc',
    ]);
  });

  it('are asked of each item for a column, and of both amounts of a meter', () => {
    const whole: View = {
      file: true,
      sections: [
        {
          id: 't',
          kind: 'table',
          title: 'T',
          items: '/spec/needs',
          columns: [
            { id: 'key', title: 'Key', value: '/key' },
            { id: 'op', title: 'Op', value: '/op' },
          ],
        },
        {
          id: 'm',
          kind: 'meters',
          title: 'M',
          meters: [{ id: 'cpu', label: 'CPU', value: '/spec/limits/cpu', of: '/spec/capacity' }],
        },
        { id: 'g', kind: 'tags', title: 'G', items: '/spec/labels' },
      ],
    };
    expect(missingPaths(whole, schema)).toEqual([
      '/spec/needs \u203a /op',
      '/spec/capacity',
      '/spec/labels',
    ]);
  });

  it('say nothing of a type with no schema', () => {
    expect(missingPaths(view('/anything'), {})).toEqual([]);
  });
});
