import type { CredentialKind, CredentialStatus, Face, PanelTone } from './types';

// The words of the Credentials page, and few of them: a title and one short line where something needs a word. The host sends codes and fixed words, not sentences (`GetCredentialStoreStatus` answers a reason and a recovery), so the page owns
// a table of words keyed by them, and `words.test.ts` holds the codes to `backend/pkg/plugin/credential_service_errors.go`. Nothing here is a plugin's text: a plugin's names go through `text.ts`.

/** The entry of a table for a key that the host or a plugin sent: an entry the table has itself, never one an object inherits (`constructor`, `__proto__`). */
export function entryOf<T>(table: Readonly<Record<string, T>>, key: string): T | undefined {
  return Object.hasOwn(table, key) ? table[key] : undefined;
}

export type ReasonWords = { readonly tone: PanelTone; readonly title: string; readonly line: string };

/** Why the store cannot be used, by the host's reason code: its tone, a title and one line. */
export const REASONS: Readonly<Record<string, ReasonWords>> = {
  'custody-locked': { tone: 'warning', title: 'Keychain locked', line: 'Unlock it, then try again.' },
  'no-custody': { tone: 'warning', title: 'No keychain answered', line: 'Try again in a moment.' },
  unavailable: { tone: 'warning', title: 'Store unavailable', line: 'Try again in a moment.' },
  io: { tone: 'warning', title: 'Store not readable', line: 'Try again in a moment.' },
  'key-missing': { tone: 'error', title: 'Key missing', line: 'The stored credentials can\'t be unlocked.' },
  'kind-mismatch': { tone: 'error', title: 'Keychain mismatch', line: 'The store was made with another keychain.' },
  damaged: { tone: 'error', title: 'Store damaged', line: 'It can\'t be used until it is reset.' },
  'unsupported-version': { tone: 'warning', title: 'Store from a newer version', line: 'Update Omniview to read it.' },
  'owed-list-unreadable': { tone: 'error', title: 'Erase list unreadable', line: 'Credentials stay unavailable until it is fixed.' },
  // The reasons a call names and the status never does.
  'erasure-owed': { tone: 'error', title: 'Erasure pending', line: 'Credentials stay unavailable until it ends.' },
  'record-unreadable': { tone: 'error', title: 'Credential unreadable', line: 'Its record can\'t be read.' },
};

/** What a store that is not usable for a reason this page has no words for says: the line that fits any cause. */
export const UNKNOWN_REASON: ReasonWords = { tone: 'warning', title: 'Store unavailable', line: 'Try again in a moment.' };

/** The one build whose store is unusable for good: it has no keychain, which only another build ends (`no-custody` with recovery `user`). It is information, not a fault: the list is empty. */
export const NO_KEYCHAIN_BUILD: ReasonWords = { tone: 'info', title: 'No keychain', line: 'This build can\'t keep credentials.' };

/** The codes of a refused call, by the reason they tell (`credentialStoreError` of the host: one code for each reason of an unusable store, `type` `omniview:credential/store-unavailable`). */
export const REASON_CODES: Readonly<Record<string, string>> = {
  CREDENTIAL_KEYCHAIN_LOCKED: 'custody-locked',
  CREDENTIAL_NO_KEYCHAIN: 'no-custody',
  CREDENTIAL_KEY_MISSING: 'key-missing',
  CREDENTIAL_KEYCHAIN_MISMATCH: 'kind-mismatch',
  CREDENTIAL_STORE_DAMAGED: 'damaged',
  CREDENTIAL_STORE_UNSUPPORTED_VERSION: 'unsupported-version',
  CREDENTIAL_ERASURE_OWED: 'erasure-owed',
  CREDENTIAL_ERASURE_LIST_UNREADABLE: 'owed-list-unreadable',
  CREDENTIAL_RECORD_UNREADABLE: 'record-unreadable',
  CREDENTIAL_STORE_IO: 'io',
  CREDENTIAL_STORE_UNAVAILABLE: 'unavailable',
};

/** The one store failure that is no reason of the status: the list of removed connections whose bindings are still to be deleted cannot be used. */
export const REMOVAL_LIST_CODE = 'CREDENTIAL_REMOVAL_LIST_UNUSABLE';
export const REMOVAL_LIST_TEXT = 'Omniview cannot use the list of removed connections whose credential bindings are still to be deleted, so no plugin\'s bindings can be read or changed until it can.';

/** The code of a call that outran its deadline. */
export const TIMEOUT_CODE = 'CREDENTIAL_TIMEOUT';

/** What a failure the host classified no further says. The host's envelope carries the sentence for a code it knows; a thrown value that is no envelope is this. */
export const GENERIC_FAILURE = 'The operation could not be completed.';

// ---------------------------------------------------------------------------------------------------------------------------
// A credential.

export const STATUS_FACES: Readonly<Record<CredentialStatus, Face>> = {
  ready: { role: 'healthy', word: 'Ready' },
  'needs-attention': { role: 'attention', word: 'Needs attention' },
  unreadable: { role: 'error', word: 'Unreadable' },
  damaged: { role: 'error', word: 'Damaged' },
  unknown: { role: 'info', word: 'Unknown' },
};

/** One short line for a status that has something to explain. */
export const STATUS_NOTES: Readonly<Partial<Record<CredentialStatus, string>>> = {
  'needs-attention': 'Its target rejected it. Replace it.',
  unreadable: 'This version can\'t read the record.',
  damaged: 'The record failed authentication.',
};

export const UNREADABLE_LABEL = 'Unreadable credential';
export const DAMAGED_LABEL = 'Damaged credential';

/** A binding that names a credential the plugin no longer has (`exists: false`). */
export const MISSING = Object.freeze({
  label: 'Missing credential',
  face: { role: 'attention', word: 'Missing' } as const satisfies Face,
  note: 'The credential was deleted.',
});

/** A connection's record of bindings that fails authentication. */
export const RECORD = Object.freeze({
  label: 'Damaged binding record',
  face: { role: 'error', word: 'Damaged' } as const satisfies Face,
  note: 'The record failed authentication.',
  /** When the page could not tell which connection's record it is. */
  unnamed: 'Its connection is not known.',
});

/** A plugin whose credentials could not be read: one row, with the host's line for why. */
export const PROBLEM = Object.freeze({
  label: 'Couldn\'t read credentials',
  face: { role: 'error', word: 'Failed' } as const satisfies Face,
});

export const KIND_WORDS: Readonly<Record<CredentialKind, string>> = { stored: 'Entered', issued: 'Issued', none: 'Unreadable', unknown: 'Unknown' };

/** The host's own types, by their id (the SDK's canonical set): a plugin may declare others, which are shown by their id. The SDK carries no display name for a type (it is a gap recorded in the status file), so these are this page's. */
export const TYPE_WORDS: Readonly<Record<string, string>> = {
  'core.bearer/v1': 'Bearer token',
  'core.basic/v1': 'Username and password',
  'core.x509/v1': 'X.509 certificate',
  'core.ssh-key/v1': 'SSH key',
  'core.ssh-cert/v1': 'SSH certificate',
  'core.oauth-token-set/v1': 'OAuth tokens',
  'core.opaque/v1': 'Opaque value',
};

// ---------------------------------------------------------------------------------------------------------------------------
// The page.

/** The fields of the filter bar and the words of their choices. */
export const FILTERS = Object.freeze({
  state: { label: 'State', healthy: 'Ready', progress: 'In progress', attention: 'Needs attention', error: 'Failed', stopped: 'Idle' },
  kind: { label: 'Kind', entered: 'Entered', issued: 'Issued' },
  plugin: { label: 'Plugin' },
  type: { label: 'Type' },
  use: { label: 'Use', used: 'In use', unused: 'Not used' },
});

/** What a row says of a connection that uses a credential when the window does not list it, and before the window has read its connections (which is not the same: no name is known yet). The connection's key is never drawn. */
export const CONNECTION_UNLISTED = 'Unlisted connection';
export const CONNECTION_UNREAD = 'Connection';
export const UNNAMED_CREDENTIAL = 'Unnamed credential';

/**
 * Why the host refused to start a connection on a credential, by the host's code (`apperror/resource.go`): a title and one line of what to do. The host's own sentences are longer than a line that is safe to show, so the window's connection store keeps the code
 * and the page words it. Codes of the store's state (`CREDENTIAL_STORE_UNREADABLE`, `CREDENTIAL_REMOVAL_LIST_UNUSABLE`) are the page's panel, not a connection's.
 */
export const REFUSALS: Readonly<Record<string, { readonly label: string; readonly line: string }>> = {
  CREDENTIAL_AUDIENCE_MISMATCH: { label: 'Not valid for this server', line: 'Use another credential, or point the connection at the server it was issued for.' },
  CREDENTIAL_TARGET_MISMATCH: { label: 'Approved for another server', line: 'If the new server is right, bind the credential again to approve it.' },
  CREDENTIAL_ISSUER_UNAVAILABLE: { label: 'Its issuer is not running', line: 'Start the plugin that issues it, then connect again.' },
  CREDENTIAL_RECORD_DAMAGED: { label: 'A credential record is damaged', line: 'Delete the damaged credential, or clear the connection\'s credential.' },
};

/** The deletion of a credential: the dialog's title and verb. */
export const DELETE = Object.freeze({ title: 'Delete credential', confirm: 'Delete' });

/** What the deletion of a credential does, in the dialog's words: what is removed, what becomes of what uses it (connections are refused their next start until bound to another credential or cleared, issued credentials that read it need attention), and what is not undone. */
export function deleteMessage(issued: boolean, uses: number, readers: number): string {
  const used = uses === 0 ? '' : `${String(uses)} ${uses === 1 ? 'connection uses it and is' : 'connections use it and are'} refused its next start until ${uses === 1 ? 'it is' : 'they are'} bound to another credential or cleared.`;
  const read = readers === 0 ? '' : `${String(readers)} issued ${readers === 1 ? 'credential reads it and needs' : 'credentials read it and need'} attention.`;
  const done = issued ? 'The host drops the lease it holds of it. A lease already given is not revoked at the service.' : 'It is removed from this installation and cannot be recovered. A copy at the service it came from is not touched.';
  return [used, read, done].filter((part) => part !== '').join(' ');
}

/** The form that enters a credential, replaces what one holds, or renames it: the title and verb of each, and the words of its states. A type the form cannot draw yet is listed with a note. */
export const ENTRY = Object.freeze({
  create: { title: 'New credential', confirm: 'Create' },
  replace: { title: 'Replace values', confirm: 'Replace', note: 'Replaces everything it holds. Enter every required field again: the old values are not kept or shown.', untyped: 'Its type is not one this plugin declares now, so its values cannot be replaced here.' },
  rename: { title: 'Rename credential', confirm: 'Rename' },
  reading: 'Reading what this plugin lets you enter…',
  unread: 'Couldn\'t read what this plugin lets you enter. Close this and try again.',
  nothing: 'This plugin declares no credential to enter, or it is not running.',
  unfinished: 'several lines: not yet',
  noType: 'Choose a type.',
  noPlugin: 'No plugin that keeps credentials is running.',
  unusable: 'The credential store cannot be used now.',
});

/** The reset of the credential store: its action, the phrase a person types, the dialog and what the main area says of how it ended. The message is the host's own wording of what the reset erases (`resetErases`, `credential_service_errors.go`). */
export const RESET = Object.freeze({
  action: 'Reset store',
  phrase: 'erase credentials',
  title: 'Reset credential store',
  confirm: 'Reset',
  message: 'Erases every stored credential and binding of every plugin on this installation.',
  done: { title: 'Store reset', hint: 'Every stored credential is erased.' },
  failed: { title: 'Couldn\'t reset the store', hint: 'You can try again.' },
  again: 'Try again',
});

export const PAGE = Object.freeze({
  title: 'Credentials',
  retry: 'Try again',
  stop: 'Stop waiting',
  plugins: { title: 'No credential plugins', hint: 'Plugins that keep credentials appear here.' },
  empty: { title: 'No credentials yet', hint: 'Entered and issued credentials appear here.' },
  unlisted: { title: 'Can\'t list plugins', hint: 'Omniview did not answer.' },
  unreachable: { title: 'Can\'t reach the store', hint: 'Omniview did not answer.' },
  waiting: { title: 'Waiting for the keychain', hint: 'Approve the prompt to go on.' },
  stopped: { title: 'Stopped waiting', hint: 'No credentials were read.' },
  failed: { title: 'Couldn\'t read credentials' },
  select: { title: 'Select a credential', hint: 'Its details appear here.' },
});
