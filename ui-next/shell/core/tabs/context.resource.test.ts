import { describe, expect, it } from 'vitest';
import { normaliseContext, sameContext } from './context';
import { SUBJECT_LIMITS } from './subject';

// The keys of the resource a tab is about (`resourceType`, `resourceKey`) are made by the host from what a page's view says, and arrive too from a saved session or another window: each is a line of at most `SUBJECT_LIMITS.key` bytes of UTF-8, trimmed,
// and a key that is not one costs the context that key and no more.

const TYPE = 'type:acme/widgets';
const KEY = 'widgets/alpha';
const LIMIT = SUBJECT_LIMITS.key;

describe('the keys of the resource a context is about', () => {
  it('are kept trimmed and frozen after the resource, and a context of nothing else is a context', () => {
    const context = normaliseContext({
      resourceKey: ` ${KEY} `,
      resourceType: ` ${TYPE} `,
      resource: { kind: 'Widget', name: 'alpha' },
      plugin: { id: 'acme' },
    });
    expect(context).toEqual({
      plugin: { id: 'acme', name: '' },
      resource: { kind: 'Widget', name: 'alpha' },
      resourceType: TYPE,
      resourceKey: KEY,
    });
    expect(Object.keys(context ?? {})).toEqual([
      'plugin',
      'resource',
      'resourceType',
      'resourceKey',
    ]);
    expect(Object.isFrozen(context)).toBe(true);

    expect(normaliseContext({ resourceType: TYPE })).toEqual({ resourceType: TYPE });
    expect(normaliseContext({ resourceKey: KEY })).toEqual({ resourceKey: KEY });
  });

  it.each([
    ['not text', 4],
    ['empty', ''],
    ['blank', '   '],
    ['more than one line', `${TYPE}\n${KEY}`],
    ['made of a control character', `${TYPE}\u0007`],
    ['made of a line separator', `${TYPE}\u2028${KEY}`],
  ])('are refused when %s, leaving the rest of the context as it was', (_, bad) => {
    expect(
      normaliseContext({ plugin: { id: 'acme' }, resourceType: bad, resourceKey: KEY }),
    ).toEqual({ plugin: { id: 'acme', name: '' }, resourceKey: KEY });
    expect(
      normaliseContext({ plugin: { id: 'acme' }, resourceType: TYPE, resourceKey: bad }),
    ).toEqual({ plugin: { id: 'acme', name: '' }, resourceType: TYPE });
    expect(normaliseContext({ resourceType: bad, resourceKey: bad })).toBeUndefined();
  });

  it('are bounded by their bytes of UTF-8, not by their characters', () => {
    const fits = 'a'.repeat(LIMIT);
    const over = 'a'.repeat(LIMIT + 1);
    expect(normaliseContext({ resourceType: fits, resourceKey: fits })).toEqual({
      resourceType: fits,
      resourceKey: fits,
    });
    expect(normaliseContext({ resourceType: over, resourceKey: KEY })).toEqual({
      resourceKey: KEY,
    });
    expect(normaliseContext({ resourceType: TYPE, resourceKey: over })).toEqual({
      resourceType: TYPE,
    });
    expect(normaliseContext({ resourceType: over, resourceKey: over })).toBeUndefined();

    // Two bytes a character: as many characters as half the bound fit, one more does not, though it is far fewer characters than the bound.
    const twoBytes = 'é'.repeat(LIMIT / 2);
    expect(normaliseContext({ resourceKey: twoBytes })).toEqual({ resourceKey: twoBytes });
    expect(normaliseContext({ resourceKey: `${twoBytes}é` })).toBeUndefined();
  });

  it('are what makes two contexts of one connection differ when the resource they are about does', () => {
    const alpha = normaliseContext({
      plugin: { id: 'acme' },
      resourceType: TYPE,
      resourceKey: KEY,
    });
    expect(
      sameContext(
        alpha,
        normaliseContext({ plugin: { id: 'acme' }, resourceType: TYPE, resourceKey: KEY }),
      ),
    ).toBe(true);
    expect(
      sameContext(
        alpha,
        normaliseContext({
          plugin: { id: 'acme' },
          resourceType: TYPE,
          resourceKey: 'widgets/beta',
        }),
      ),
    ).toBe(false);
    expect(
      sameContext(
        alpha,
        normaliseContext({
          plugin: { id: 'acme' },
          resourceType: 'type:acme/gadgets',
          resourceKey: KEY,
        }),
      ),
    ).toBe(false);
    expect(sameContext(alpha, normaliseContext({ plugin: { id: 'acme' } }))).toBe(false);
  });
});
