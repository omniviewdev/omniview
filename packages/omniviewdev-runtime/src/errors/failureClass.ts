/**
 * What a failure of the data plane asks of whoever meets it, as the host names it (`apperror.Class`). `denied`: the person may not read this. `offline`: the source cannot be reached now. `retrying`: what the answer stood
 * on changed, and asking again answers. `busy`: the host has no place for the request now, which says nothing of the request. `invalid`: the request can never be answered as it is. `internal`: the host or the plugin failed.
 */
export type FailureClass = 'denied' | 'offline' | 'retrying' | 'busy' | 'invalid' | 'internal';

const CLASSES: readonly FailureClass[] = [
  'denied',
  'offline',
  'retrying',
  'busy',
  'invalid',
  'internal',
];

const CODES: ReadonlyMap<string, FailureClass> = new Map(
  Object.entries({
    denied: [
      'FORBIDDEN',
      'PERMISSION_DENIED',
      'UNAUTHORIZED',
      'GRANT_DENIED',
      'DELEGATION_NOT_ACTIVE',
      'DECLINED',
    ],
    offline: [
      'UNAVAILABLE',
      'CONNECTION_ERROR',
      'CONNECTION_NOT_STARTED',
      'OWNER_UNAVAILABLE',
      'TIMEOUT',
      'CERTIFICATE_ERROR',
      'CREDENTIAL_STORE_UNREADABLE',
      'CREDENTIAL_RECORD_DAMAGED',
      'CREDENTIAL_REMOVAL_LIST_UNUSABLE',
      'CREDENTIAL_ISSUER_UNAVAILABLE',
      'CREDENTIAL_TARGET_MISMATCH',
      'CREDENTIAL_AUDIENCE_MISMATCH',
      'CREDENTIAL_UNUSABLE',
      'CONFIRMATION_UNAVAILABLE',
      'ENDING',
    ],
    retrying: ['RESET_REQUIRED', 'CONTINUATION_EXPIRED', 'CONFLICT', 'CANCELLED'],
    invalid: [
      'INVALID_REQUEST',
      'INVALID_INPUT',
      'FILTER_UNKNOWN_FIELD',
      'FILTER_INVALID_OPERATOR',
      'UNSUPPORTED',
      'NOT_FOUND',
      'ALREADY_EXISTS',
      'RESOURCE_LIMIT',
    ],
  } satisfies Partial<Record<FailureClass, readonly string[]>>).flatMap(([name, codes]) =>
    codes.map((code) => [code, name as FailureClass] as const),
  ),
);

/** The class of a code that no host envelope came with. The table is the host's (`backend/pkg/apperror/class.go`): a host error that is `busy` says so itself, since its code does not. */
export const classOf = (code: string): FailureClass => CODES.get(code) ?? 'internal';

/** The class that a host envelope names, if it is one. */
export const classIn = (value: unknown): FailureClass | undefined =>
  CLASSES.find((name) => name === value);
