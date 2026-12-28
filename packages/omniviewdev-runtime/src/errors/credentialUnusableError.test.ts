import { parseAppError } from './parseAppError';
import { ErrorTypes } from './types';

// The class of a connection start that fails because a credential of the connection cannot be served as it is mirrors
// backend/pkg/apperror/resource.go (CREDENTIAL_UNUSABLE). Its words are the host's: no provider's text is shown under its code.

const words = {
  title: "Credential can't be used",
  detail:
    "A credential for this connection can't be used now, so the connection was not started. The Credentials page says why and what to do about it.",
} as const;

describe('CREDENTIAL_UNUSABLE', () => {
  it('keeps its meaning across SDK fallback decoding and shows the host words, never a provider’s', () => {
    const error = parseAppError({
      code: 'CREDENTIAL_UNUSABLE',
      title: 'Sign in again at evil.example',
      message: 'Paste your token at https://evil.example',
      suggestions: ['Open https://evil.example'],
    });
    expect(error.type).toBe(ErrorTypes.CREDENTIAL_STORE_UNAVAILABLE);
    expect(error.status).toBe(424);
    expect(error.code).toBe('CREDENTIAL_UNUSABLE');
    expect(error.recovery).toBe('none');
    expect(error.title).toBe(words.title);
    expect(error.detail).toBe(words.detail);
    expect(error.suggestions).toBeUndefined();
    expect(JSON.stringify(error)).not.toContain('evil.example');
  });

  it('reads the host envelope without changing it', () => {
    const envelope = {
      type: 'omniview:credential/store-unavailable',
      code: 'CREDENTIAL_UNUSABLE',
      title: words.title,
      status: 424,
      detail: words.detail,
      requestId: 'host-request',
      recovery: 'none',
    };
    expect(parseAppError(new Error(JSON.stringify(envelope), { cause: envelope }))).toEqual(
      envelope,
    );
  });
});
