import { describe, expect, it } from 'vitest';

import { errorMessage, isRecord } from './values';

describe('the values leaf', () => {
  it('takes an object with no prototype and a class instance for a record, and no array or null', () => {
    class Held {
      get id() {
        return 'one';
      }
    }

    expect([Object.create(null), new Held(), {}, [], null, 'text'].map(isRecord)).toEqual([
      true,
      true,
      true,
      false,
      false,
      false,
    ]);
  });

  it('says what was thrown as its own text where it is not an Error', () => {
    expect([new Error('broke'), 'plain', undefined, { code: 1 }].map(errorMessage)).toEqual([
      'broke',
      'plain',
      'undefined',
      '[object Object]',
    ]);
  });
});
