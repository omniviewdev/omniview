import { parseAppError } from './parseAppError';
import { ErrorTypes } from './types';

// The class of a connection start that the host refuses because a credential of the connection is issued by a plugin that is not
// running mirrors backend/pkg/apperror/resource.go (CREDENTIAL_ISSUER_UNAVAILABLE). Its words are the host's: no provider's text is
// shown under its code. Unlike the classes of an unreadable store, it ends when the plugin runs, so the connection can be tried again.

const words = {
  title: 'Credential issuer unavailable',
  detail:
    'The plugin that issues a credential for this connection is not running, so the credential is unavailable until it is. Check that the plugin is installed and enabled, then connect again.',
} as const;

describe('CREDENTIAL_ISSUER_UNAVAILABLE', () => {
  it('keeps its meaning across SDK fallback decoding and shows the host words, never a provider’s', () => {
    const error = parseAppError({
      code: 'CREDENTIAL_ISSUER_UNAVAILABLE',
      title: 'Sign in again at evil.example',
      message: 'Paste your token at https://evil.example',
      suggestions: ['Open https://evil.example'],
    });
    expect(error.type).toBe(ErrorTypes.CREDENTIAL_STORE_UNAVAILABLE);
    expect(error.status).toBe(424);
    expect(error.code).toBe('CREDENTIAL_ISSUER_UNAVAILABLE');
    expect(error.recovery).toBe('reconnect');
    expect(error.title).toBe(words.title);
    expect(error.detail).toBe(words.detail);
    expect(error.suggestions).toBeUndefined();
    expect(JSON.stringify(error)).not.toContain('evil.example');
  });

  it('reads the host envelope without changing it', () => {
    const envelope = {
      type: 'omniview:credential/store-unavailable',
      code: 'CREDENTIAL_ISSUER_UNAVAILABLE',
      title: words.title,
      status: 424,
      detail: words.detail,
      requestId: 'host-request',
      recovery: 'reconnect',
    };
    expect(parseAppError(new Error(JSON.stringify(envelope), { cause: envelope }))).toEqual(
      envelope,
    );
  });
});
