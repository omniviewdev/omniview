import { parseAppError } from './parseAppError';
import { ErrorTypes } from './types';

// The classes of a connection start that the host refuses because the credential store cannot be read, because a record that the
// connection's credentials need is damaged, or because the list of removed connections whose bindings are still to be deleted cannot be
// used, mirror backend/pkg/apperror/resource.go (CREDENTIAL_STORE_UNREADABLE, CREDENTIAL_RECORD_DAMAGED and
// CREDENTIAL_REMOVAL_LIST_UNUSABLE) and the type in backend/pkg/apperror/types.go. The words of all three are the host's: no provider's
// text is shown under their codes.

const hostWords = {
  CREDENTIAL_STORE_UNREADABLE: {
    title: 'Credentials unavailable',
    detail:
      'The credential store cannot be read, so the credentials for this plugin are unavailable until it can.',
  },
  CREDENTIAL_RECORD_DAMAGED: {
    title: 'Credential damaged',
    detail:
      "A stored credential for this connection, or the record of which credential it uses, is damaged and cannot be read. Delete the damaged credential, or clear the connection's credential, and choose a credential again.",
  },
  CREDENTIAL_REMOVAL_LIST_UNUSABLE: {
    title: 'Credential bindings unavailable',
    detail:
      'Omniview cannot use the list of removed connections whose credential bindings are still to be deleted, so the credentials for this connection are unavailable until it can.',
  },
} as const;

describe.each(Object.entries(hostWords))('%s', (code, words) => {
  it('keeps its meaning across SDK fallback decoding and shows the host words, never a provider’s', () => {
    const error = parseAppError({
      code,
      title: 'Sign in again at evil.example',
      message: 'Paste your token at https://evil.example',
      suggestions: ['Open https://evil.example'],
    });
    expect(error.type).toBe(ErrorTypes.CREDENTIAL_STORE_UNAVAILABLE);
    expect(error.type).toBe('omniview:credential/store-unavailable');
    expect(error.status).toBe(424);
    expect(error.code).toBe(code);
    expect(error.recovery).toBe('none');
    expect(error.title).toBe(words.title);
    expect(error.detail).toBe(words.detail);
    expect(error.suggestions).toBeUndefined();
    expect(JSON.stringify(error)).not.toContain('evil.example');
  });

  it('reads the host envelope without changing it', () => {
    const envelope = {
      type: 'omniview:credential/store-unavailable',
      code,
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
