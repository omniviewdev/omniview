import { describe, expect, it } from 'vitest';
import { parseAppError } from './parseAppError';

const problem = (fields: unknown) =>
  new Error(
    JSON.stringify({
      type: 'omniview:validation',
      title: 'Invalid request',
      status: 400,
      code: 'INVALID_REQUEST',
      detail: 'The request is invalid.',
      fields,
    }),
  );

describe('the field map of a problem', () => {
  it('is the host map of places to sentences, as a frozen copy of its own', () => {
    const fields = { '/name': 'Use lower case.', '/a~1b/0': '<b>Too long</b>' };

    const parsed = parseAppError(problem(fields)).fields;

    expect(parsed).toEqual(fields);
    expect(Object.isFrozen(parsed)).toBe(true);
  });

  it.each([
    ['33 entries', Object.fromEntries(Array.from({ length: 33 }, (_, n) => [`/f${n}`, 'No.']))],
    ['a key over 256 characters', { [`/${'k'.repeat(256)}`]: 'No.', '/ok': 'No.' }],
    ['a key that is no pointer', { name: 'No.', '/ok': 'No.' }],
    ['a sentence that is not text', { '/a': 4, '/ok': 'No.' }],
    ['a sentence over the bound', { '/a': 'x'.repeat(401), '/ok': 'No.' }],
    ['a list', ['No.']],
    ['a string', 'No.'],
    ['nothing in it', {}],
  ])('is left out whole with %s', (_name, fields) => {
    expect(parseAppError(problem(fields))).not.toHaveProperty('fields');
  });

  it('never runs a getter of a thrown object', () => {
    let ran = 0;
    const fields = Object.defineProperty({}, '/name', {
      enumerable: true,
      get: () => {
        ran += 1;
        return 'No.';
      },
    });

    const parsed = parseAppError({
      type: 'omniview:validation',
      title: 'Invalid request',
      status: 400,
      detail: 'x',
      fields,
    });

    expect(parsed).not.toHaveProperty('fields');
    expect(ran).toBe(0);
  });
});
