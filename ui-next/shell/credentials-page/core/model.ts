import { failureNeedsPerson, failureWords, leaseNeedsAttention, leaseWords } from './leases';
import { NO_WORDS, type Presentation } from './presentation';
import { offersReset } from './reset';
import { BOUNDS, keyOf, plain } from './text';
import type {
  BindingFacts,
  ConnectionNames,
  CredentialFacts,
  Face,
  InputUse,
  IssuedFacts,
  PluginFacts,
  ReadBy,
  Row,
  StorePanel,
  StoreStatus,
  UsedBy,
} from './types';
import {
  CANNOT_AUTHENTICATE,
  CONNECTION_UNLISTED,
  CONNECTION_UNREAD,
  DAMAGED_LABEL,
  entryOf,
  KIND_WORDS,
  KEY_NOT_HERE_TITLE,
  MISSING,
  NO_KEYCHAIN_BUILD,
  PROBLEM,
  RECORD,
  REASONS,
  REFUSALS,
  STATUS_FACES,
  STATUS_NOTES,
  TARGET_MISMATCH,
  UNKNOWN_REASON,
  UNNAMED_CREDENTIAL,
  UNREADABLE_LABEL,
  USED_LEASE,
} from './words';
import { compareText } from '../../core/values';

// What the page draws, from what it holds: the store's state as a panel, and every credential of every credential-capable plugin as a row, with the connections that use it. Pure: the rows are a function of the facts and the window's connection
// names, so a test builds each of them as plain data. Filtering and sorting are the list's (the host's list page), not this file's.

/** The panel of a store that cannot be used, or none while it can. The words are the page's (`words.ts`); `no-custody` is two states, told apart by whether it clears by itself. */
export function panelOf(status: StoreStatus): StorePanel | undefined {
  if (status.usable) {
    return undefined;
  }

  const noKeychain = status.reason === 'no-custody' && status.recovery === 'user';
  const words = noKeychain
    ? NO_KEYCHAIN_BUILD
    : (entryOf(REASONS, status.reason) ?? UNKNOWN_REASON);
  const recovery: StorePanel['recovery'] = noKeychain
    ? 'build'
    : status.recovery === 'retry'
      ? 'clears'
      : status.recovery === 'user'
        ? 'person'
        : 'unknown';
  // The host's sentence says more than the page's line. A key that it has one for may be held by another keyring application, and is not only missing.
  const advice = status.advice ?? '';
  const title = advice !== '' && status.reason === 'key-missing' ? KEY_NOT_HERE_TITLE : words.title;
  return {
    tone: words.tone,
    title,
    line: advice === '' ? words.line : advice,
    recovery,
    reason: status.reason,
    resettable: offersReset(status),
  };
}

/** A connection that uses a credential by a slot: the window's name and state for it, or a word that says the window does not list it (never the key). */
function bindingUse(
  plugin: string,
  binding: BindingFacts,
  names: ConnectionNames,
  words: Presentation,
): UsedBy {
  const slotTitle = binding.slot === '' ? '' : words.slotTitle(plugin, binding.slot);
  const found = names.find(plugin, binding.connection);
  if (found !== undefined) {
    return {
      connection: binding.connection,
      slot: binding.slot,
      slotTitle,
      known: 'listed',
      name: found.name,
      face: found.face,
      connected: found.connected,
      refusal: found.code === undefined ? undefined : entryOf(REFUSALS, found.code),
      approvable: found.code === TARGET_MISMATCH,
    };
  }

  return {
    connection: binding.connection,
    slot: binding.slot,
    slotTitle,
    known: names.loaded ? 'unlisted' : 'unread',
    name: names.loaded ? CONNECTION_UNLISTED : CONNECTION_UNREAD,
    face: undefined,
    connected: false,
    refusal: undefined,
    approvable: false,
  };
}

/** By name as plain text (a machine's locale moves no row), then slot, then key. */
const byUse = (a: UsedBy, b: UsedBy): number =>
  compareText(a.name.toLowerCase(), b.name.toLowerCase()) ||
  compareText(a.name, b.name) ||
  compareText(a.slot, b.slot) ||
  compareText(a.connection, b.connection);

function usesOf(
  plugin: PluginFacts,
  names: ConnectionNames,
  words: Presentation,
): ReadonlyMap<string, readonly UsedBy[]> {
  const uses = new Map<string, UsedBy[]>();
  for (const binding of plugin.bindings ?? []) {
    if (binding.damaged || binding.credential === '') {
      continue;
    }

    const list = uses.get(binding.credential) ?? [];
    list.push(bindingUse(plugin.id, binding, names, words));
    uses.set(binding.credential, list);
  }

  for (const list of uses.values()) {
    list.sort(byUse);
  }

  return uses;
}

/** What a person calls a credential: its label, or the words of a record that has none. */
function labelOf(credential: CredentialFacts): string {
  return credential.status === 'damaged'
    ? DAMAGED_LABEL
    : credential.status === 'unreadable'
      ? UNREADABLE_LABEL
      : credential.label === ''
        ? UNNAMED_CREDENTIAL
        : credential.label;
}

/** A credential's glyph and word: an issued one says where its lease stands, an entered one its status, and a lease whose state this page does not know falls back to the credential's own status. */
function faceOf(credential: CredentialFacts): Face {
  if (credential.status === 'unreadable' || credential.status === 'damaged') {
    return STATUS_FACES[credential.status];
  }

  const lease = credential.kind === 'issued' ? credential.issued?.lease : undefined;
  return (
    (lease === undefined || lease.state === 'unknown' ? undefined : leaseWords(lease.state).face) ??
    STATUS_FACES[credential.status]
  );
}

const NONE: readonly never[] = [];

/** What the page knows of how credentials read each other: an issued credential reads credentials of its issuer's plugin, through the inputs its issuer declares. */
export type Chain = {
  /** A plugin's credential by id, or why there is none: `unread` while that plugin's list was not read (or the plugin is not one the page lists), `missing` when it was read and the plugin does not hold it. */
  readonly find: (plugin: string, id: string) => CredentialFacts | 'unread' | 'missing';
  /** The issued credentials, of any plugin, that read a credential. */
  readonly readers: (plugin: string, id: string) => readonly ReadBy[];
};

const NO_CHAIN: Chain = { find: () => 'unread', readers: () => NONE };

/** By label as plain text, then the input it reads through, then key. */
const byReader = (a: ReadBy, b: ReadBy): number =>
  compareText(a.label.toLowerCase(), b.label.toLowerCase()) ||
  compareText(a.label, b.label) ||
  compareText(a.input, b.input) ||
  compareText(a.key, b.key);

/** The chain of every plugin's credentials: who reads whom. */
export function chainOf(plugins: readonly PluginFacts[], words: Presentation = NO_WORDS): Chain {
  const lists = new Map(
    plugins.map((plugin) => [
      plugin.id,
      plugin.credentials === undefined
        ? undefined
        : new Map(plugin.credentials.map((credential) => [credential.id, credential])),
    ]),
  );
  const readers = new Map<string, ReadBy[]>();
  for (const plugin of plugins) {
    for (const credential of plugin.credentials ?? []) {
      const issued = credential.kind === 'issued' ? credential.issued : undefined;
      if (issued === undefined) {
        continue;
      }

      for (const input of issued.inputs) {
        const at = keyOf(issued.issuerPlugin, input.credential);
        const list = readers.get(at) ?? [];
        list.push({
          key: keyOf(plugin.id, credential.id),
          credential: credential.id,
          label: labelOf(credential),
          input: input.name,
          inputTitle: words.inputTitle(issued.issuerPlugin, issued.issuer, input.name),
          face: faceOf(credential),
        });
        readers.set(at, list);
      }
    }
  }

  for (const list of readers.values()) {
    list.sort(byReader);
  }

  return {
    find: (plugin, id) => {
      const list = lists.get(plugin);
      return list === undefined ? 'unread' : (list.get(id) ?? 'missing');
    },
    readers: (plugin, id) => readers.get(keyOf(plugin, id)) ?? NONE,
  };
}

/** The credentials an issued credential reads, each as the page can say it. */
function inputsOf(issued: IssuedFacts, chain: Chain, words: Presentation): readonly InputUse[] {
  return issued.inputs.map((input): InputUse => {
    const title = words.inputTitle(issued.issuerPlugin, issued.issuer, input.name);
    const found = chain.find(issued.issuerPlugin, input.credential);
    if (found === 'unread') {
      return {
        name: input.name,
        title,
        known: 'unread',
        key: '',
        label: input.name,
        face: undefined,
        rejected: false,
      };
    }

    if (found === 'missing') {
      return {
        name: input.name,
        title,
        known: 'missing',
        key: '',
        label: input.name,
        face: MISSING.face,
        rejected: false,
      };
    }

    return {
      name: input.name,
      title,
      known: 'listed',
      key: keyOf(issued.issuerPlugin, found.id),
      label: labelOf(found),
      face: faceOf(found),
      rejected: found.status === 'needs-attention',
    };
  });
}

/** What an input failure is about, as a noun phrase: the credential that fills the input when the page lists it, else the input by its name; nothing when the host named none. */
function aboutOf(input: string, inputs: readonly InputUse[]): string | undefined {
  const use = inputs.find((candidate) => candidate.name === input);
  if (use?.known === 'listed') {
    return `\u201c${plain(use.label, 40)}\u201d`;
  }

  return input === '' ? undefined : `Input \u201c${use?.title ?? input}\u201d`;
}

/**
 * The uses of a credential the host cannot serve now: a connection that says it is connected, or that it needs a sign-in, says that it cannot authenticate, as it will once it is checked. A connection that is starting, stopped or failed already says it is not working,
 * and one the window does not list says nothing of its state.
 */
function unserved(uses: readonly UsedBy[]): readonly UsedBy[] {
  return uses.map((use) =>
    use.face?.role === 'healthy' || use.face?.role === 'attention'
      ? { ...use, face: CANNOT_AUTHENTICATE }
      : use,
  );
}

/**
 * Whether the host cannot serve a credential at all: a record it cannot read, one the service rejected, or an issued credential it stopped asking the issuer for with no lease left to serve (a parked one is served until its lease ends). A lease that ended is not that: the
 * issuer is asked again when the connection next needs one, so what the page knows is that, said beside the connection's own state (`leased`), and not a state it would make up.
 */
function cannotServe(credential: CredentialFacts): boolean {
  if (credential.status === 'unreadable' || credential.status === 'damaged') {
    return true;
  }

  const lease = credential.kind === 'issued' ? credential.issued?.lease : undefined;
  return lease === undefined
    ? credential.status === 'needs-attention'
    : lease.state === 'needs-attention' && lease.expires === undefined;
}

/** The uses of an issued credential whose lease does not back them now (none is held, or it ended): each says so beside the connection's own state, in the host's meaning, and keeps that state. */
function leased(uses: readonly UsedBy[], credential: CredentialFacts): readonly UsedBy[] {
  const note =
    credential.kind === 'issued'
      ? entryOf(USED_LEASE, credential.issued?.lease.state ?? '')
      : undefined;
  return note === undefined ? uses : uses.map((use) => ({ ...use, lease: note }));
}

function credentialRow(
  plugin: PluginFacts,
  credential: CredentialFacts,
  usedBy: readonly UsedBy[],
  issuers: ReadonlyMap<string, string>,
  chain: Chain,
  presented: Presentation,
): Row {
  const issuer = credential.issued?.issuerPlugin;
  const base = {
    key: keyOf(plugin.id, credential.id),
    plugin: plugin.id,
    pluginName: plugin.name,
    pluginRunning: plugin.running,
    id: credential.id,
    usedBy: cannotServe(credential) ? unserved(usedBy) : leased(usedBy, credential),
    readBy: chain.readers(plugin.id, credential.id),
    created: credential.created,
    updated: credential.updated,
    revision: credential.revision,
    issued: credential.issued,
    issuerName: issuer === undefined ? '' : (issuers.get(issuer) ?? plain(issuer, BOUNDS.plugin)),
    issuerTitle:
      credential.issued === undefined
        ? ''
        : presented.issuerTitle(credential.issued.issuerPlugin, credential.issued.issuer),
  };
  if (credential.status === 'unreadable' || credential.status === 'damaged') {
    // Nothing but the id and a time is known of such a record: no label, no type, no kind (`credential_stored.go`).
    return {
      ...base,
      form: credential.status,
      label: labelOf(credential),
      type: '',
      typeWord: '',
      kind: 'none',
      kindWord: KIND_WORDS.none,
      face: faceOf(credential),
      note: STATUS_NOTES[credential.status] ?? '',
      attention: true,
      inputs: NONE,
      failure: undefined,
    };
  }

  const lease = credential.kind === 'issued' ? credential.issued?.lease : undefined;
  const inputs =
    credential.kind === 'issued' && credential.issued !== undefined
      ? inputsOf(credential.issued, chain, presented)
      : NONE;
  // The words of why the last attempt failed name the input it is about, and a failure that needs a person is the line a person reads first: it says what the state alone cannot.
  const failure =
    lease === undefined
      ? undefined
      : failureWords(
          lease.failure,
          aboutOf(lease.input, inputs),
          inputs.find((candidate) => candidate.name === lease.input)?.rejected === true,
        );
  const needsPerson = lease !== undefined && failureNeedsPerson(lease.failure);
  // An issued credential says where its lease stands; one that was entered says its status.
  const words =
    lease === undefined || lease.state === 'unknown' ? undefined : leaseWords(lease.state);
  return {
    ...base,
    form: 'credential',
    label: labelOf(credential),
    type: credential.type,
    typeWord: presented.typeTitle(credential.type),
    kind: credential.kind,
    kindWord: KIND_WORDS[credential.kind],
    face: faceOf(credential),
    note:
      needsPerson && failure !== undefined
        ? failure.line
        : (words?.note ?? STATUS_NOTES[credential.status] ?? ''),
    attention:
      credential.status === 'needs-attention' ||
      (lease !== undefined && leaseNeedsAttention(lease.state)) ||
      needsPerson,
    inputs,
    failure,
  };
}

/** What a row that is no credential of an issuer has to say of the chain: nothing. */
const NO_LINKS = { inputs: NONE, readBy: NONE, failure: undefined, issuerTitle: '' } as const;

/** A binding whose credential the plugin no longer has: one row for the credential's id, with the connections that name it. */
function missingRow(plugin: PluginFacts, id: string, usedBy: readonly UsedBy[]): Row {
  return {
    key: keyOf(plugin.id, id),
    form: 'missing',
    plugin: plugin.id,
    pluginName: plugin.name,
    pluginRunning: plugin.running,
    id,
    label: MISSING.label,
    type: '',
    typeWord: '',
    kind: 'none',
    kindWord: '',
    face: MISSING.face,
    note: MISSING.note,
    attention: true,
    usedBy,
    ...NO_LINKS,
    created: undefined,
    updated: undefined,
    revision: 0,
    issued: undefined,
    issuerName: '',
  };
}

/** A connection's record of bindings that fails authentication. `connection` is empty when the page could not tell whose record it is. */
function recordRow(plugin: PluginFacts, at: string, usedBy: readonly UsedBy[]): Row {
  return {
    key: keyOf(plugin.id, `record:${at}`),
    form: 'record',
    plugin: plugin.id,
    pluginName: plugin.name,
    pluginRunning: plugin.running,
    id: '',
    label: RECORD.label,
    type: '',
    typeWord: '',
    kind: 'none',
    kindWord: '',
    face: RECORD.face,
    note: usedBy.length === 0 ? RECORD.unnamed : RECORD.note,
    attention: true,
    usedBy,
    ...NO_LINKS,
    created: undefined,
    updated: undefined,
    revision: 0,
    issued: undefined,
    issuerName: '',
  };
}

/**
 * Every row of one plugin: its credentials in the host's order (oldest first), then the credentials its bindings name and it no longer has, then its damaged records of bindings. A binding whose credential exists is not dangling (`exists`),
 * and one the credentials read does not list yet (it was made after that read) is left for the read its event asks for.
 */
export function rowsOf(
  plugin: PluginFacts,
  names: ConnectionNames,
  issuers: ReadonlyMap<string, string> = new Map(),
  chain: Chain = NO_CHAIN,
  presented: Presentation = NO_WORDS,
): readonly Row[] {
  const uses = usesOf(plugin, names, presented);
  const rows: Row[] = [];
  const listed = new Set<string>();
  for (const credential of plugin.credentials ?? []) {
    listed.add(credential.id);
    rows.push(
      credentialRow(plugin, credential, uses.get(credential.id) ?? [], issuers, chain, presented),
    );
  }

  const dangling = new Set(
    (plugin.bindings ?? [])
      .filter(
        (binding) =>
          !binding.damaged &&
          !binding.exists &&
          binding.credential !== '' &&
          !listed.has(binding.credential),
      )
      .map((binding) => binding.credential),
  );
  for (const id of dangling) {
    rows.push(missingRow(plugin, id, unserved(uses.get(id) ?? [])));
  }

  const records = (plugin.bindings ?? []).filter((binding) => binding.damaged).length;
  for (const connection of plugin.damaged) {
    rows.push(
      recordRow(
        plugin,
        connection,
        unserved([
          bindingUse(
            plugin.id,
            { connection, slot: '', credential: '', exists: false, damaged: true },
            names,
            presented,
          ),
        ]),
      ),
    );
  }

  for (let unnamed = plugin.damaged.length; unnamed < records; unnamed += 1) {
    rows.push(recordRow(plugin, `#${String(unnamed)}`, []));
  }

  if (plugin.problem !== undefined) {
    rows.push(problemRow(plugin, plugin.problem.text));
  }

  return rows;
}

/** A plugin whose credentials could not be read: one row that says so, with the host's line for why. The rows it had are kept. */
function problemRow(plugin: PluginFacts, text: string): Row {
  return {
    key: keyOf(plugin.id, 'problem'),
    form: 'problem',
    plugin: plugin.id,
    pluginName: plugin.name,
    pluginRunning: plugin.running,
    id: '',
    label: PROBLEM.label,
    type: '',
    typeWord: '',
    kind: 'none',
    kindWord: '',
    face: PROBLEM.face,
    note: text,
    attention: true,
    usedBy: [],
    ...NO_LINKS,
    created: undefined,
    updated: undefined,
    revision: 0,
    issued: undefined,
    issuerName: '',
  };
}

/** By label as plain text (a machine's locale moves no row), then plugin, then id: the order the list opens in. */
const byLabel = (a: Row, b: Row): number =>
  compareText(a.label.toLowerCase(), b.label.toLowerCase()) ||
  compareText(a.label, b.label) ||
  compareText(a.pluginName, b.pluginName) ||
  compareText(a.id, b.id) ||
  compareText(a.key, b.key);

/** No credential is known to be deleted. */
const NOT_GONE: ReadonlySet<string> = new Set<string>();

/**
 * What the host will find when it is first asked for a lease of a recipe whose input credential is gone. It parks the recipe then (`input-gone`), and until something asks it says `idle` (or `issuer-unavailable`) of a recipe that has no cache entry, so a recipe nothing
 * has asked reads Idle, with the input shown as missing, and no way out. The page knows an input is gone when it read the list of the issuer's plugin after the recipe, and the list did not hold it (`gone`, kept by the store, as `keyOf(plugin, id)`: an id is never made again, so
 * a credential that was deleted stays deleted); a list that is older than the recipe, a read that is pending and one that failed say nothing of it, and the host's word stays. Such a recipe is worded as the host words it once it knows: needs attention, with the input that
 * was deleted. A lease the host holds or is making (`active`, `renewing`, `issuing`, `expired`) and a reason the host has already given are the host's word and are kept.
 */
function recorded(
  plugins: readonly PluginFacts[],
  gone: ReadonlySet<string>,
): readonly PluginFacts[] {
  if (gone.size === 0) {
    return plugins;
  }

  return plugins.map((plugin) => ({
    ...plugin,
    credentials: plugin.credentials?.map((credential): CredentialFacts => {
      const issued = credential.kind === 'issued' ? credential.issued : undefined;
      if (
        issued === undefined ||
        (issued.lease.state !== 'idle' && issued.lease.state !== 'issuer-unavailable') ||
        issued.lease.failure !== 'none'
      ) {
        return credential;
      }

      const input = issued.inputs.find((candidate) =>
        gone.has(keyOf(issued.issuerPlugin, candidate.credential)),
      );
      return input === undefined
        ? credential
        : {
            ...credential,
            status: 'needs-attention',
            issued: {
              ...issued,
              lease: {
                ...issued.lease,
                state: 'needs-attention',
                failure: 'input-gone',
                input: input.name,
              },
            },
          };
    }),
  }));
}

/** Every row of every plugin, in the order the list opens in. `gone` is what the store knows was deleted, as `keyOf(plugin, id)`. */
export function rowsOfAll(
  plugins: readonly PluginFacts[],
  names: ConnectionNames,
  gone: ReadonlySet<string> = NOT_GONE,
  presented: Presentation = NO_WORDS,
): readonly Row[] {
  const issuers = new Map(plugins.map((plugin) => [plugin.id, plugin.name]));
  const held = recorded(plugins, gone);
  const chain = chainOf(held, presented);
  const rows = held.flatMap((plugin) => rowsOf(plugin, names, issuers, chain, presented));
  return rows.sort(byLabel);
}
