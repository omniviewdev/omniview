import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { failureOf } from './errors';
import { REASONS } from './words';

// What a refused read says, from the host's envelope as the runtime's one parser reads it, and what the page does about it.

const envelope = (type: string, code: string, status: number, detail: string): Error =>
  new Error(JSON.stringify({ type, code, title: 'Credential store unavailable', status, detail }));

describe('failureOf: the codes of the credential service', () => {
  it('says a cancelled read says nothing', () => {
    expect(
      failureOf(
        parseAppError(
          envelope('omniview:cancelled', 'CANCELLED', 499, 'The operation was cancelled.'),
        ),
      ),
    ).toEqual({ kind: 'cancelled' });
    expect(failureOf(parseAppError(new DOMException('aborted', 'AbortError')))).toEqual({
      kind: 'cancelled',
    });
  });

  it("shows the host's sentence for a store code, and names the reason, so that the page reads the status again", () => {
    const failure = failureOf(
      parseAppError(
        envelope(
          'omniview:credential/store-unavailable',
          'CREDENTIAL_KEYCHAIN_LOCKED',
          424,
          'The system keychain is locked, so credentials cannot be read or saved. Unlock it, then try again.',
        ),
      ),
    );
    expect(failure).toEqual({
      kind: 'store',
      reason: 'custody-locked',
      text: 'The system keychain is locked, so credentials cannot be read or saved. Unlock it, then try again.',
    });
  });

  it("shows the host's sentence for THIS installation (a build with no keychain words a reset differently) and the table's only when the envelope has none", () => {
    const noKeychain =
      'The credential store file is damaged, so the stored credentials cannot be used on this installation. Resetting the credential store erases every stored credential and binding of every plugin on this installation, but this build has no keychain, so it cannot store credentials.';
    expect(
      failureOf(
        parseAppError(
          envelope(
            'omniview:credential/store-unavailable',
            'CREDENTIAL_STORE_DAMAGED',
            424,
            noKeychain,
          ),
        ),
      ),
    ).toMatchObject({ kind: 'store', reason: 'damaged', text: noKeychain });
    expect(
      failureOf({
        type: 'omniview:credential/store-unavailable',
        code: 'CREDENTIAL_STORE_DAMAGED',
        detail: '',
      }),
    ).toEqual({ kind: 'store', reason: 'damaged', text: REASONS.damaged?.line });
  });

  it("treats a store failure of a code it does not know, and the list of removed connections, as the store's, with no reason of the status", () => {
    expect(
      failureOf(
        parseAppError(
          envelope(
            'omniview:credential/store-unavailable',
            'CREDENTIAL_FUTURE',
            424,
            'A newer sentence.',
          ),
        ),
      ),
    ).toEqual({ kind: 'store', reason: undefined, text: 'A newer sentence.' });
    expect(
      failureOf(
        parseAppError(
          envelope(
            'omniview:credential/store-unavailable',
            'CREDENTIAL_REMOVAL_LIST_UNUSABLE',
            424,
            'Omniview cannot use the list.',
          ),
        ),
      ),
    ).toEqual({ kind: 'store', reason: undefined, text: 'Omniview cannot use the list.' });
  });

  it("says a deadline can be tried again, and any other refusal in the host's sentence", () => {
    expect(
      failureOf(
        parseAppError(
          envelope(
            'omniview:resource/timeout',
            'CREDENTIAL_TIMEOUT',
            408,
            'The credential operation took too long. Try again.',
          ),
        ),
      ),
    ).toEqual({ kind: 'timeout', text: 'The credential operation took too long. Try again.' });
    expect(
      failureOf(
        parseAppError(
          envelope(
            'omniview:internal',
            'CREDENTIAL_OPERATION_FAILED',
            500,
            'The credential operation could not be completed. Try again.',
          ),
        ),
      ),
    ).toEqual({
      kind: 'other',
      text: 'The credential operation could not be completed. Try again.',
    });
  });

  it('says one generic sentence for anything that is not a host envelope, and never the raw text', () => {
    const failure = failureOf(
      parseAppError(new Error('open /Users/someone/.omniview/credentials.db: permission denied')),
    );
    expect(failure).toEqual({ kind: 'other', text: 'The operation could not be completed.' });
    expect(JSON.stringify(failure)).not.toContain('someone');
    expect(failureOf(parseAppError(undefined))).toEqual({
      kind: 'other',
      text: 'An unknown error occurred.',
    });
  });

  it('cleans the sentence it shows, so that a refusal that carried a control character or an escape shows plain text', () => {
    expect(
      failureOf({ type: 'omniview:internal', detail: 'Try \u001b[31magain\u001b[0m\u202E now' }),
    ).toEqual({ kind: 'other', text: 'Try again now' });
  });
});
