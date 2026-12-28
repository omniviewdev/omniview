import { describe, expect, it } from 'vitest';
import { problemOf } from './problem';

// What went wrong with a read, in the host's words, and which kind of failure the page tells apart.

describe('the kind of a failure', () => {
  it.each([
    [
      'a resource that is not found',
      {
        type: 'omniview:resource/not-found',
        title: 'Not found',
        status: 404,
        detail: 'No history was found for this request.',
      },
      'not-found',
    ],
    [
      'a refusal of the class FORBIDDEN, in the host’s envelope',
      {
        type: 'omniview:resource/forbidden',
        title: 'Access denied',
        status: 403,
        detail: 'The operation could not be completed.',
      },
      'forbidden',
    ],
    [
      'a refusal of the class FORBIDDEN, in the shape of a resource error',
      { code: 'FORBIDDEN', title: 'Forbidden', message: 'No.' },
      'forbidden',
    ],
    [
      'a call the host ended',
      {
        type: 'omniview:cancelled',
        title: 'Cancelled',
        status: 499,
        detail: 'The operation was cancelled.',
      },
      'cancelled',
    ],
    [
      'an internal fault',
      {
        type: 'omniview:internal',
        title: 'Internal error',
        status: 500,
        detail: 'The operation could not be completed.',
      },
      'other',
    ],
    [
      'a refusal that is not FORBIDDEN (the sign-in of a connection)',
      {
        type: 'omniview:resource/unauthorized',
        title: 'Authentication required',
        status: 401,
        detail: 'The operation could not be completed.',
      },
      'other',
    ],
    ['an error of no host class', new Error('Forbidden by the audit policy'), 'other'],
    ['something that is not an error at all', undefined, 'other'],
  ])('is told for %s', (_say, error, kind) => {
    expect(problemOf(error).kind).toBe(kind);
  });

  it('keeps the host’s title and sentence cleaned to one line, and the id of the request', () => {
    expect(
      problemOf({
        type: 'omniview:internal',
        title: 'Internal error',
        status: 500,
        detail: 'The operation\ncould not be completed.',
        requestId: 'req_41',
      }),
    ).toEqual({
      kind: 'other',
      title: 'Internal error',
      detail: 'The operation could not be completed.',
      requestId: 'req_41',
    });
  });
});
