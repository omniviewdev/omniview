import type { CredentialKind, CredentialStatus, Face, PanelTone } from './types';

// The words of the Credentials page, and few of them: a title and one short line where something needs a word. The host sends codes and fixed words, not sentences (`GetCredentialStoreStatus` answers a reason and a recovery, and a sentence only for what the keystore of a platform is missing), so the page owns
// a table of words keyed by them, and `words.test.ts` holds the codes to `backend/pkg/plugin/credential_service_errors.go`. Nothing here is a plugin's text: a plugin's names go through `text.ts`.

/** The entry of a table for a key that the host or a plugin sent: an entry the table has itself, never one an object inherits (`constructor`, `__proto__`). */
export function entryOf<T>(table: Readonly<Record<string, T>>, key: string): T | undefined {
  return Object.hasOwn(table, key) ? table[key] : undefined;
}

export type ReasonWords = {
  readonly tone: PanelTone;
  readonly title: string;
  readonly line: string;
};

/** Why the store cannot be used, by the host's reason code: its tone, a title and one line. */
export const REASONS: Readonly<Record<string, ReasonWords>> = {
  'custody-locked': {
    tone: 'warning',
    title: 'Keychain locked',
    line: 'Unlock it, then try again.',
  },
  'no-custody': { tone: 'warning', title: 'No keychain answered', line: 'Try again in a moment.' },
  unavailable: { tone: 'warning', title: 'Store unavailable', line: 'Try again in a moment.' },
  io: { tone: 'warning', title: 'Store not readable', line: 'Try again in a moment.' },
  'key-missing': {
    tone: 'error',
    title: 'Key missing',
    line: "The stored credentials can't be unlocked.",
  },
  'kind-mismatch': {
    tone: 'error',
    title: 'Keychain mismatch',
    line: 'The store was made with another keychain.',
  },
  damaged: { tone: 'error', title: 'Store damaged', line: "It can't be used until it is reset." },
  'unsupported-version': {
    tone: 'warning',
    title: 'Store from a newer version',
    line: 'Update Omniview to read it.',
  },
  'legacy-records': {
    tone: 'error',
    title: 'Store from an earlier version',
    line: 'Reset it to start again.',
  },
  'owed-list-unreadable': {
    tone: 'error',
    title: 'Erase list unreadable',
    line: 'Credentials stay unavailable until it is fixed.',
  },
  // The reasons a call names and the status never does.
  'erasure-owed': {
    tone: 'error',
    title: 'Erasure pending',
    line: 'Credentials stay unavailable until it ends.',
  },
  'record-unreadable': {
    tone: 'error',
    title: 'Credential unreadable',
    line: "Its record can't be read.",
  },
};

/** What a store that is not usable for a reason this page has no words for says: the line that fits any cause. */
export const UNKNOWN_REASON: ReasonWords = {
  tone: 'warning',
  title: 'Store unavailable',
  line: 'Try again in a moment.',
};

/** The title of a key that is missing where the host says what the keystore is missing: the keyring application that runs has no key, which an earlier one may have. */
export const KEY_NOT_HERE_TITLE = 'Key not in this keyring';

/** The one build whose store is unusable for good: it has no keychain, which only another build ends (`no-custody` with recovery `user`). It is information, not a fault: the list is empty. */
export const NO_KEYCHAIN_BUILD: ReasonWords = {
  tone: 'info',
  title: 'No keychain',
  line: "This build can't keep credentials.",
};

/** The codes of a refused call, by the reason they tell (`credentialStoreError` of the host: one code for each reason of an unusable store, `type` `omniview:credential/store-unavailable`). */
export const REASON_CODES: Readonly<Record<string, string>> = {
  CREDENTIAL_KEYCHAIN_LOCKED: 'custody-locked',
  CREDENTIAL_NO_KEYCHAIN: 'no-custody',
  CREDENTIAL_KEY_MISSING: 'key-missing',
  CREDENTIAL_KEYCHAIN_MISMATCH: 'kind-mismatch',
  CREDENTIAL_STORE_DAMAGED: 'damaged',
  CREDENTIAL_STORE_UNSUPPORTED_VERSION: 'unsupported-version',
  CREDENTIAL_STORE_LEGACY_RECORDS: 'legacy-records',
  CREDENTIAL_ERASURE_OWED: 'erasure-owed',
  CREDENTIAL_ERASURE_LIST_UNREADABLE: 'owed-list-unreadable',
  CREDENTIAL_RECORD_UNREADABLE: 'record-unreadable',
  CREDENTIAL_STORE_IO: 'io',
  CREDENTIAL_STORE_UNAVAILABLE: 'unavailable',
};

/** The one store failure that is no reason of the status: the list of removed connections whose bindings are still to be deleted cannot be used. */
export const REMOVAL_LIST_CODE = 'CREDENTIAL_REMOVAL_LIST_UNUSABLE';
export const REMOVAL_LIST_TEXT =
  "Omniview cannot use the list of removed connections whose credential bindings are still to be deleted, so no plugin's bindings can be read or changed until it can.";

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
  unreadable: "This version can't read the record.",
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
  label: "Couldn't read credentials",
  face: { role: 'error', word: 'Failed' } as const satisfies Face,
});

export const KIND_WORDS: Readonly<Record<CredentialKind, string>> = {
  stored: 'Entered',
  issued: 'Issued',
  none: 'Unreadable',
  unknown: 'Unknown',
};

/** The host's own types, by their id (the SDK's canonical set): the word a person calls each. The SDK carries no display name for a type (a gap recorded in the status file), so this is the page's single table of them until a catalog says them; any other id is read as words (`titles.ts`). */
export const TYPE_WORDS: Readonly<Record<string, string>> = {
  'core.bearer/v1': 'Bearer token',
  'core.basic/v1': 'Username and password',
  'core.x509/v1': 'X.509 certificate',
  'core.ssh-key/v1': 'SSH key',
  'core.ssh-cert/v1': 'SSH certificate',
  'core.oauth-token-set/v1': 'OAuth tokens',
  'core.opaque/v1': 'Opaque value',
  'core.aws-credentials/v1': 'AWS credentials',
};

// ---------------------------------------------------------------------------------------------------------------------------
// The page.

/** The fields of the filter bar and the words of their choices. */
export const FILTERS = Object.freeze({
  state: {
    label: 'State',
    healthy: 'Ready',
    progress: 'In progress',
    attention: 'Needs attention',
    error: 'Failed',
    stopped: 'Idle',
  },
  kind: { label: 'Kind', entered: 'Entered', issued: 'Issued' },
  plugin: { label: 'Plugin' },
  type: { label: 'Type' },
  use: { label: 'Use', used: 'In use', unused: 'Not used' },
});

/** What a row says of a connection that uses a credential when the window does not list it, and before the window has read its connections (which is not the same: no name is known yet). The connection's key is never drawn. */
export const CONNECTION_UNLISTED = 'Unlisted connection';
export const CONNECTION_UNREAD = 'Connection';
export const UNNAMED_CREDENTIAL = 'Unnamed credential';
/** What a connection that uses a credential the host cannot serve says, whatever the connection last said of itself (Connected, Needs sign-in): its state is not the truth until the connection is checked. */
export const CANNOT_AUTHENTICATE = {
  role: 'error',
  word: "Can't authenticate",
} as const satisfies Face;

/**
 * What a connection's line under an issued credential says of the credential's lease where it does not back the connection now, in the host's meaning of the state (`credential_issued.go`): `idle`, the host holds no lease (the issuer is asked when a connection bound to
 * the credential starts); `expired`, the lease reached its expiry and no other has been made yet (the issuer is asked again when the connection next needs one: the detail's banner says it). Short, because a line of a list is one line and the slot is on it. It is said beside the connection's own state (the window's), and no state is made of the two.
 */
export const USED_LEASE: Readonly<Record<string, string>> = {
  idle: 'No lease',
  expired: 'Lease ended',
};

/**
 * Why the host refused to start a connection on a credential, by the host's code (`apperror/resource.go`): a title and one line of what to do. The host's own sentences are longer than a line that is safe to show, so the window's connection store keeps the code
 * and the page words it. Codes of the store's state (`CREDENTIAL_STORE_UNREADABLE`, `CREDENTIAL_REMOVAL_LIST_UNUSABLE`) are the page's panel, not a connection's.
 */
/** The host's code for a connection that did not start because the server it reports is not the one that was approved: binding the credential it uses again is the person's answer (`credential_binding.go`). */
export const TARGET_MISMATCH = 'CREDENTIAL_TARGET_MISMATCH';

export const REFUSALS: Readonly<Record<string, { readonly label: string; readonly line: string }>> =
  {
    CREDENTIAL_AUDIENCE_MISMATCH: {
      label: 'Not valid for this server',
      line: 'Use another credential, or point the connection at the server it was issued for.',
    },
    CREDENTIAL_TARGET_MISMATCH: {
      label: 'Approved for another server',
      line: 'If the new server is right, bind the credential again to approve it.',
    },
    CREDENTIAL_ISSUER_UNAVAILABLE: {
      label: 'Its issuer is not running',
      line: 'Start the plugin that issues it, then connect again.',
    },
    CREDENTIAL_RECORD_DAMAGED: {
      label: 'A credential record is damaged',
      line: "Delete the damaged credential, or clear the connection's credential.",
    },
  };

/** The deletion of a credential: the dialog's title and verb, and what the window says once it is done. */
export const DELETE = Object.freeze({
  title: 'Delete credential',
  confirm: 'Delete',
  done: 'Deleted',
});

/** What the deletion of a credential does, in the dialog's words: what is removed, what becomes of what uses it (connections are refused their next start until bound to another credential or cleared, issued credentials that read it need attention), and what is not undone. */
export function deleteMessage(
  issued: boolean,
  uses: number,
  readers: number,
  revokes = false,
): string {
  const used =
    uses === 0
      ? ''
      : `${String(uses)} ${uses === 1 ? 'connection uses it and is' : 'connections use it and are'} refused its next start until ${uses === 1 ? 'it is' : 'they are'} bound to another credential or cleared.`;
  const read =
    readers === 0
      ? ''
      : `${String(readers)} issued ${readers === 1 ? 'credential reads it and needs' : 'credentials read it and need'} attention.`;
  const done = issued
    ? revokes
      ? 'The host drops the lease it holds of it.'
      : 'The host drops the lease it holds of it. A lease already given is not revoked at the service.'
    : 'It is removed from this installation and cannot be recovered. A copy at the service it came from is not touched.';
  return [used, read, done].filter((part) => part !== '').join(' ');
}

/** The form that enters a credential, replaces what one holds, or renames it: the title and verb of each, what the window says once it is done (a title; its line is the credential's name), and the words of its states. */
export const ENTRY = Object.freeze({
  create: { title: 'New credential', confirm: 'Create', done: 'Created' },
  replace: {
    title: 'Replace values',
    confirm: 'Replace',
    done: 'Values replaced',
    note: 'Replaces everything it holds. Enter the secrets again: the old ones are not kept or shown, and what is not secret starts from what it holds.',
    untyped: 'Its type is not one this plugin declares now, so its values cannot be replaced here.',
  },
  rename: { title: 'Rename credential', confirm: 'Rename', done: 'Renamed' },
  reading: 'Reading what this plugin lets you enter…',
  unread: "Couldn't read what this plugin lets you enter. Close this and try again.",
  nothing: 'This plugin declares no credential to enter, or it is not running.',
  noType: 'Choose a type.',
  /** Why the form's one command is off, the first thing to do, in the order the form is drawn: the type, the name, then each field. */
  reason: {
    name: 'Name it.',
    nameLong: 'The name is too long.',
    field: (name: string): string => `Enter ${name}.`,
    long: (name: string): string => `${name} is too long.`,
  },
  /** Whose a type is, beside its title where a person chooses it (`originOf`): the SDK's types are built in; a plugin's are said by the plugin. */
  origin: {
    core: 'Built in',
    plugin: (name: string): string => (name === '' ? 'From a plugin' : `From ${name}`),
  },
  noPlugin: 'No plugin that keeps credentials is running.',
  unusable: 'The credential store cannot be used now.',
});

/** What the form that enters a credential says besides the fields a plugin declares: the mark of a secret (a glyph, never a word under the label) and the names of the sections of a type that declares none: what must be entered, and what may be left empty. */
export const FORM = Object.freeze({
  secret: {
    icon: 'lock',
    label: 'Secret',
    detail: 'Hidden as you type it, and never shown again.',
  } as const,
  values: 'Values',
  optional: 'Optional',
  /** What a select of the values that a field offers says while none is chosen, and what its list calls the empty choice of a field that may be left empty. */
  choose: 'Choose a value',
  none: 'None',
});

/**
 * The change of a binding: the sheet's titles and verbs, its fields, how the change applies, and what the window says of how it ended (a title and one short line, as every state of this page is). The host says what became of the connection by a fixed word, `unchanged`,
 * `next-start` or `restarted`, and, when the restart it was asked for failed, by its own error: the page words each, and the line of a failed restart is the host's code in the page's words (`REFUSALS`).
 */
export const BIND = Object.freeze({
  open: 'Bind',
  bind: { title: 'Bind credential', confirm: 'Bind' },
  /** The pencil on the line of a connection that uses a credential, and Choose… of a slot: both open the sheet of Bind, whatever the slot holds; the sheet says what the bind replaces. This is only the pencil's own name. */
  change: 'Change',
  clear: { title: 'Clear credential', confirm: 'Clear' },
  /** The host counts a bind of the credential a slot holds already as an approval of the server its connection reports now (`credential_binding.go`): the one answer to a connection refused for a target that changed. The button keeps its name; the line says it. */
  approve: { line: 'Approves the server this connection reports now.' },
  same: {
    line: 'Already bound to this credential.',
    off: 'It is bound to this credential already.',
  },
  /** What a bind of the chosen slot replaces, said beside the button. */
  replaces: {
    credential: (name: string): string => `Replaces ${name}`,
    gone: 'Replaces a credential that is gone',
    unreadable: "Replaces a credential Omniview can't read",
  },
  /** A slot that is bound to another credential than the sheet showed: another window changed it. Nothing is changed over it. */
  moved: {
    line: 'Changed meanwhile.',
    now: (name: string): string => `Now: ${name}.`,
    none: 'Nothing is bound now.',
    off: 'The slot changed meanwhile.',
  },
  field: { connection: 'Connection', slot: 'Slot', credential: 'Credential' },
  pick: {
    connection: 'Choose a connection',
    slot: 'Choose a slot',
    credential: 'Choose a credential',
  },
  choose: {
    connection: 'Choose a connection.',
    slot: 'Choose a slot.',
    credential: 'Choose a credential.',
  },
  reading: 'Reading what this plugin declares…',
  unread: "Couldn't read what this plugin declares. Close this and try again.",
  apply: {
    label: 'Apply',
    next: 'At next start',
    now: 'Now',
    off: 'The connection is not running.',
  },
  warn: {
    bind: 'Stops the connection and starts it again on this credential.',
    clear: 'Stops the connection and starts it again with none.',
  },
  none: {
    slot: 'No slot of this plugin takes this type.',
    declared: 'This plugin no longer declares this slot.',
    connection: 'The window lists no connection of this plugin.',
    credential: 'No credential of this plugin fits this slot.',
    stopped: 'This plugin is not running.',
  },
  outcome: {
    unchanged: {
      bind: { title: 'Nothing changed', line: 'It was bound this way already.' },
      clear: { title: 'Nothing changed', line: 'Nothing was bound there.' },
    },
    next: {
      bind: { title: 'Bound', line: 'The connection uses it from its next start.' },
      clear: { title: 'Cleared', line: 'The connection has none from its next start.' },
    },
    /** A built-in has no process to start again: what was saved is what its connection uses. */
    used: {
      bind: { title: 'Bound', line: 'The connection uses it from now on.' },
      clear: { title: 'Cleared', line: 'The connection has none from now on.' },
    },
    stopped: {
      bind: { title: 'Saved', line: 'The connection stopped first. It uses it when started.' },
      clear: { title: 'Saved', line: 'The connection stopped first. It starts with none.' },
    },
    restarted: {
      bind: { title: 'Restarted', line: 'The connection restarted on this credential.' },
      clear: { title: 'Restarted', line: 'The connection restarted with none.' },
    },
    saved: { title: 'Saved', line: 'The host did not say when it applies.' },
    failed: { title: "Saved, but it didn't start", line: 'The connection did not start.' },
    refused: { bind: "Couldn't bind", clear: "Couldn't clear" },
    /** A bind that took a slot off another credential names both: the one it has now and the one it had. Each name is cut (`bindings.ts`), so a title and one line stay short. */
    replaced: {
      next: {
        title: 'Replaced',
        line: (to: string, from: string): string => `${to} replaces ${from} from its next start.`,
      },
      used: {
        title: 'Replaced',
        line: (to: string, from: string): string => `${to} replaces ${from} from now on.`,
      },
      stopped: {
        title: 'Saved',
        line: (to: string, from: string): string =>
          `${to} replaces ${from}. The connection stopped first.`,
      },
      restarted: {
        title: 'Restarted',
        line: (to: string, from: string): string =>
          `${to} replaced ${from}. The connection restarted.`,
      },
      failed: (why: string, to: string, from: string): string => `${why}. ${to} replaced ${from}.`,
    },
  },
});

/**
 * The connection-first view: the slots of each connection, and what each is bound to. A slot that nothing is bound to is not an error (a plugin may find its credential itself), so it is idle, in the words of a state, and the filter that finds it is "Needs
 * binding". The names of the two commands that go from one view to the other are the views' own.
 */
export const SLOTS = Object.freeze({
  title: 'Connections',
  nouns: { one: 'Slot', other: 'Slots' },
  open: 'Connections',
  leave: 'Credentials',
  none: {
    label: 'Not bound',
    face: { role: 'stopped', word: 'Not bound' } as const satisfies Face,
  },
  filter: { label: 'State', needs: 'Needs binding', problem: 'Problems', ready: 'Ready' },
  facts: {
    plugin: 'Plugin',
    connection: 'Connection',
    slot: 'Slot',
    takes: 'Takes',
    credential: 'Credential',
  },
  actions: { choose: 'Choose…', clear: 'Clear' },
  select: { title: 'Select a slot', hint: 'Its details appear here.' },
  reading: 'Reading the slots of each plugin…',
});

/** Why the host does not serve an issuer, in a few words after its name, by the host's word; a word of a newer host is `unknown`. */
const ISSUER_REASONS: Readonly<Record<string, string>> = {
  'asks-a-person': 'may ask you to sign in',
  revokes: "revokes what it makes, in a way Omniview can't use yet",
  unknown: 'not served',
};

/**
 * An issued credential: the recipe a person makes of an issuer's candidate, and what the window says when it is made or the issuer is asked again. The sheet names each section by what it asks (the plugin that will use it, the issuer, the candidate, the
 * issuer's own settings, the credentials it reads, the name and the longest lease), and an issuer the host does not serve is listed with why. Nothing is issued when the recipe is made: the issuer is asked when a connection that uses it starts, and says so.
 */
export const ISSUED = Object.freeze({
  open: 'New issued credential',
  title: 'New issued credential',
  confirm: 'Create',
  sections: {
    issuer: 'Issuer',
    candidate: 'Candidate',
    settings: 'Settings',
    reads: 'Reads',
    credential: 'Credential',
  },
  fields: {
    plugin: 'For plugin',
    issuer: 'Issuer',
    name: 'Name',
    lease: 'Longest lease',
    seconds: 'Seconds',
  },
  pick: { plugin: 'Choose a plugin', issuer: 'Choose an issuer', input: 'Choose a credential' },
  choose: {
    plugin: 'Choose a plugin.',
    issuer: 'Choose an issuer.',
    candidate: 'Choose a candidate.',
  },
  reading: 'Reading the issuers…',
  unread: "Couldn't read the issuers. Close this and try again.",
  nothing: 'No running plugin declares an issuer.',
  noSlot: 'No slot of this plugin takes what this issuer makes.',
  noPlugin: 'No plugin that keeps credentials is running.',
  unusable: 'The credential store cannot be used now.',
  noInput: 'No credential entered for this plugin fits it.',
  reasons: ISSUER_REASONS,
  candidates: {
    asking: 'Asking the issuer…',
    none: 'The issuer offers no candidate.',
    retry: 'Try again',
    failed: 'The issuer did not answer.',
  },
  /** The longest lease: the host's default (an hour) and a few that people choose, and one the person types. */
  leases: [
    { value: '0', label: 'Host default' },
    { value: '300', label: '5 minutes' },
    { value: '900', label: '15 minutes' },
    { value: '3600', label: '1 hour' },
    { value: '28800', label: '8 hours' },
    { value: '86400', label: '24 hours' },
  ] as ReadonlyArray<{ readonly value: string; readonly label: string }>,
  custom: { value: 'custom', label: 'Other…' },
  problems: {
    name: 'Required. Name it.',
    value: 'Required. Enter a value.',
    input: 'Required. Choose a credential.',
    line: 'Not valid. Use plain text and ordinary spaces.',
    seconds: 'Not valid. Use 0, or 2 to 86,400.',
  },
  outcome: {
    created: {
      title: 'Created',
      line: "Nothing is issued yet. The issuer is asked at a connection's start.",
    },
    asked: { title: 'Asking again', line: 'The issuer is asked for a lease again.' },
    notStopped: { title: 'Nothing changed', line: 'Omniview had not stopped asking.' },
    refused: { again: "Couldn't ask again" },
  },
  again: 'Ask again',
});

/** The reset of the credential store: its action, the phrase a person types, the dialog and what the main area says of how it ended. The message is the host's own wording of what the reset erases (`resetErases`, `credential_service_errors.go`). */
export const RESET = Object.freeze({
  action: 'Reset store',
  phrase: 'erase credentials',
  title: 'Reset credential store',
  confirm: 'Reset',
  message: 'Erases every stored credential and binding of every plugin on this installation.',
  done: { title: 'Store reset', hint: 'Every stored credential is erased.' },
  failed: { title: "Couldn't reset the store", hint: 'You can try again.' },
  again: 'Try again',
});

export const PAGE = Object.freeze({
  title: 'Credentials',
  retry: 'Try again',
  stop: 'Stop waiting',
  plugins: { title: 'No credential plugins', hint: 'Plugins that keep credentials appear here.' },
  empty: { title: 'No credentials yet', hint: 'Entered and issued credentials appear here.' },
  unlisted: { title: "Can't list plugins", hint: 'Omniview did not answer.' },
  unreachable: { title: "Can't reach the store", hint: 'Omniview did not answer.' },
  waiting: { title: 'Waiting for the keychain', hint: 'Approve the prompt to go on.' },
  stopped: { title: 'Stopped waiting', hint: 'No credentials were read.' },
  failed: { title: "Couldn't read credentials" },
  select: { title: 'Select a credential', hint: 'Its details appear here.' },
});

/** What the gallery of kinds says, the first step of a new credential: what is being chosen, why a card cannot be, and whose the cards are that a plugin declares. */
export const GALLERY = Object.freeze({
  label: 'Kind of credential',
  search: 'Search the kinds of credential',
  next: 'Next',
  change: 'Change kind',
  /** Why Next is off while no card is chosen. */
  choose: 'Choose a kind of credential.',
  none: { title: 'No kind of credential matches', hint: 'Try another word, or clear the search.' },
  issued: 'Issued',
  from: (name: string): string => `From ${name}`,
  issuedBy: (name: string): string => `Issued by ${name}`,
  /** Why a card cannot be chosen: nothing is read yet, no running plugin takes the type, or the host does not serve the issuer. */
  reading: 'Reading what the plugins accept…',
  nobody: 'No running plugin takes this.',
  /** Why a card cannot be chosen when a plugin could not say what it accepts: that plugin may take it, so it is not said that none does. */
  unread: "Couldn't read what every plugin accepts.",
  /** The line above the cards when a plugin could not say, and the command that asks again. */
  unreadNote: "Couldn't read what some plugins accept, so some kinds may be missing.",
  retry: 'Try again',
  unserved: (why: string): string =>
    why === ''
      ? 'The host does not serve this issuer yet.'
      : `The host does not serve this issuer yet: ${why}.`,
});
