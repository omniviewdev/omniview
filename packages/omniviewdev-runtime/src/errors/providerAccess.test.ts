vi.mock('../bindings/github.com/omniviewdev/omniview/backend/pkg/opener/service', () => ({
  OpenExternalURL: vi.fn(),
}));

import { parseAppError } from './parseAppError';

const forbidden = {
  type: 'omniview:resource/forbidden',
  title: 'Access denied',
  status: 403,
  detail: 'The operation is not permitted.',
  code: 'FORBIDDEN',
  requestId: 'request-1',
};

describe('providerAccess on an AppError', () => {
  it('carries the plugin’s sentence and the host’s counts beside the host’s own words', () => {
    const error = parseAppError(
      JSON.stringify({
        ...forbidden,
        providerAccess: { reason: 'Your role cannot restart widgets.', denied: 2, targets: 5 },
      }),
    );
    expect(error.detail).toBe('The operation is not permitted.');
    expect(error.providerAccess).toEqual({
      reason: 'Your role cannot restart widgets.',
      denied: 2,
      targets: 5,
    });
  });

  it('keeps a denial with no sentence', () => {
    expect(
      parseAppError(JSON.stringify({ ...forbidden, providerAccess: { denied: 1, targets: 1 } }))
        .providerAccess,
    ).toEqual({ denied: 1, targets: 1 });
  });

  it.each([
    ['not an object', 'x'],
    ['a reason that is not text', { reason: 3, denied: 1, targets: 1 }],
    ['a reason over 200 characters', { reason: 'x'.repeat(201), denied: 1, targets: 1 }],
    ['counts that are not whole numbers', { denied: 1.5, targets: 2 }],
    ['more denied than targets', { denied: 3, targets: 2 }],
    ['negative counts', { denied: -1, targets: 2 }],
    ['an unreasonable number of targets', { denied: 1, targets: 100000 }],
    ['missing counts', { reason: 'x' }],
  ])('drops the whole field for %s, and the error is still read', (_name, providerAccess) => {
    const error = parseAppError(JSON.stringify({ ...forbidden, providerAccess }));
    expect(error.code).toBe('FORBIDDEN');
    expect(error.providerAccess).toBeUndefined();
  });
});
