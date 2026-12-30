import { describe, expect, it } from 'vitest';
import { graphHints } from './graph';
import type { GraphHints } from './types';

const target = { provider: 'alpha', type: 'item/*' };
const relation = { type: 'alpha.sends', role: 'flow', first: 'target' } as const;
const lens = {
  id: 'alpha.stream',
  label: 'Stream',
  spine: ['flow'],
  groupBy: [
    { by: 'scope', dimension: '' },
    { by: 'fact', name: 'alpha.role' },
  ],
  boundaries: [{ by: 'relation', type: 'alpha.sends' }],
  keepTogether: false,
  lanes: true,
  direction: 'down',
  fold: { dock: false, stackAt: 2 },
  relations: ['alpha.sends'],
} as const;

function expectFrozen(value: unknown): void {
  if (value !== null && typeof value === 'object') {
    expect(Object.isFrozen(value)).toBe(true);
    for (const child of Object.values(value)) {
      expectFrozen(child);
    }
  }
}

describe('graph hints on type visuals', () => {
  it('keeps the full selector, lens and chip data as immutable values independent of the wire', () => {
    const values = [false, 0, ''];
    const graph = {
      relations: [relation],
      types: [
        {
          target,
          when: [
            { field: 'alpha.managed', op: 'present' },
            { field: 'labels', key: 'category', op: 'eq', value: false },
            { field: 'alpha.mode', op: 'in', values },
          ],
          tier: 0,
          fold: { atLeast: 50 },
          form: 'card',
          groupBy: { fact: 'alpha.role' },
          chips: [{ fact: 'alpha.waitMs', format: 'duration', attentionAbove: 0 }],
        },
      ],
      lenses: [lens, { ...lens, id: 'alpha.all', spine: [], groupBy: [], relations: 'all' }],
    } satisfies GraphHints;
    const read = graphHints(graph);
    expect(read).toStrictEqual(graph);
    expectFrozen(read);
    values[0] = true;
    expect(read?.types?.[0]?.when?.[2]?.values).toEqual([false, 0, '']);
  });

  it('reads generated model instances and topic JSON identically, including empty optional model fields', () => {
    class Target {
      provider = 'alpha';
      type = '*';
      connection = undefined;
      folder = undefined;
    }
    const snapshot = graphHints({ types: [{ target: new Target(), tier: 0, chips: undefined }] });
    const delta = { types: [{ tier: 0, target: { type: '*', provider: 'alpha' } }] };
    expect(snapshot).toStrictEqual(delta);
    expect(graphHints(delta, snapshot)).toBe(snapshot);
  });

  it('keeps namespaced relation spellings and core relations in lens filters', () => {
    const graph = {
      relations: [{ ...relation, type: 'alpha-x.sends_to' }],
      lenses: [{ ...lens, relations: ['owns', 'alpha-x.sends_to'] }],
    };
    expect(graphHints(graph)).toStrictEqual(graph);
  });

  it('treats absent and empty sections as no hints', () => {
    for (const wire of [undefined, null, {}, { relations: [], types: [], lenses: [] }]) {
      expect(graphHints(wire)).toBeUndefined();
    }
  });

  it.each([
    { relations: [{ ...relation, type: 'owns' }] },
    { relations: [{ ...relation, role: 'unknown' }] },
    { relations: [{ ...relation, first: 'left' }] },
    { relations: [relation, { ...relation, first: 'source' }] },
    {
      relations: Array.from({ length: 257 }, (_, index) => ({
        ...relation,
        type: `alpha.r${String(index)}`,
      })),
    },
    { types: [null] },
    { types: [{ target, tier: -1 }] },
    { types: [{ target, tier: 16 }] },
    { types: [{ target, tier: 1.5 }] },
    { types: [{ target, fold: { atLeast: 1 } }] },
    { types: [{ target, groupBy: { fact: 'unknown expression' } }] },
    { types: [{ target, form: 'dot', render: () => 'draw' }] },
    { types: [{ target, chips: Array(5).fill({ fact: 'alpha.role' }) }] },
    { types: [{ target, chips: [{ fact: 'alpha.role', format: 'css' }] }] },
    { types: [{ target, chips: [{ fact: 'alpha.role', attentionAbove: Infinity }] }] },
    { types: [{ target, form: 'dot', when: [{ field: 'alpha.x', op: 'eq' }] }] },
    { types: [{ target, form: 'dot', when: [{ field: 'alpha.x', op: 'in', values: [] }] }] },
    {
      types: [
        {
          target,
          form: 'dot',
          when: [{ field: 'alpha.x', op: 'in', values: Array(33).fill('a') }],
        },
      ],
    },
    { types: [{ target, form: 'dot', when: [{ field: 'alpha.x', op: 'present', value: false }] }] },
    {
      types: [
        { target, form: 'dot', when: [{ field: 'alpha.x', op: 'eq', value: 'é'.repeat(129) }] },
      ],
    },
    { types: [{ target, form: 'dot', when: Array(9).fill({ field: 'alpha.x', op: 'present' }) }] },
    { types: Array(65_537).fill({ target, tier: 1 }) },
    { lenses: [lens, { ...lens, label: 'Duplicate' }] },
    { lenses: Array.from({ length: 9 }, (_, index) => ({ ...lens, id: `lens-${String(index)}` })) },
    { lenses: [{ ...lens, id: 'ownership' }] },
    { lenses: [{ ...lens, label: '   ' }] },
    { lenses: [{ ...lens, label: 'a'.repeat(129) }] },
    { lenses: [{ ...lens, relations: ['unknown'] }] },
    { lenses: [{ ...lens, spine: ['flow', 'flow'] }] },
    { lenses: [{ ...lens, direction: 'left' }] },
    { lenses: [{ ...lens, groupBy: [{ by: 'scope' }] }] },
    { lenses: [{ ...lens, groupBy: [{ by: 'scope', dimension: '*' }] }] },
    { lenses: [{ ...lens, boundaries: [{ by: 'fact', type: 'owns' }] }] },
    { lenses: [{ ...lens, relations: ['owns', 'owns'] }] },
    { lenses: [{ ...lens, fold: { dock: false, stackAt: 51 } }] },
  ])(
    'rejects malformed or oversized data without widening a conditional rule (case %#)',
    (wire) => {
      expect(graphHints(wire)).toBeUndefined();
    },
  );
});
