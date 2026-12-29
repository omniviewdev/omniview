import { REVOCATION_CAUSES } from './revocations';
import type { RevocationFacts, RevocationReason, RevocationState } from './revocations';
import type {
  BindAnswer,
  BindingFacts,
  CredentialEvent,
  CredentialFacts,
  CredentialKind,
  CredentialPlugin,
  CredentialStatus,
  InputFacts,
  IssuedFacts,
  LeaseFacts,
  LeaseFailure,
  LeaseState,
  Recovery,
  ResetLoss,
  StoreStatus,
} from './types';
import { BOUNDS, countOf, instantOf, plain } from './text';
import { compareText } from '../../core/values';

// What the page keeps of what the service answers. Each reader takes the members it names and no others, and builds a new object from them: whatever else an answer carries (a member of a newer host, one that a defect put there) is not
// copied, so it cannot reach a screen, a snapshot or a log. Text is bounded and cleaned here (`text.ts`), before it enters the store; a word of the host's is one of the words it promised, or `unknown`; a list Go sent as `null` is empty.

type Loose = Readonly<Record<string, unknown>>;

const NOTHING: Loose = Object.freeze({});

/** The members of a value that is an object, and none for anything else. */
const looseOf = (value: unknown): Loose =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? (value as Loose) : NOTHING;

/** The longest id or key the page keeps as it came: ids are matched against each other and against the window's own, never drawn, so they are not cleaned, and one that is not text or is absurdly long is nothing. */
const ID_MAX = 512;
const idOf = (value: unknown): string =>
  typeof value === 'string' && value.length <= ID_MAX ? value : '';

function wordOf<T extends string>(value: unknown, known: readonly T[]): T | undefined {
  return known.find((word) => word === value);
}

const RECOVERIES: readonly Recovery[] = ['none', 'retry', 'user'];
const STATUSES: readonly CredentialStatus[] = ['ready', 'needs-attention', 'unreadable', 'damaged'];
const KINDS: readonly CredentialKind[] = ['stored', 'issued'];
const LEASE_STATES: readonly LeaseState[] = [
  'idle',
  'issuing',
  'active',
  'renewing',
  'expired',
  'needs-attention',
  'issuer-unavailable',
];
const REVOCATION_STATES: readonly RevocationState[] = [
  'serving',
  'owed',
  'revoked',
  'unknown',
  'failed',
  'not-needed',
];
const REVOCATION_REASONS: ReadonlyArray<Exclude<RevocationReason, ''>> = [
  'unreachable',
  'plugin-not-running',
  'sign-in',
  'access',
  'not-now',
  'store-locked',
  'issuer-cannot',
  'no-state',
  'attempt-unknown',
  'issuer-removed',
  'login-deleted',
  'refused',
  'expired-first',
  'unreadable',
];
const LEASE_FAILURES: readonly LeaseFailure[] = [
  'unavailable',
  'access-required',
  'not-configured',
  'sign-in',
  'refused',
  'rejected',
  'input-gone',
  'input-sign-in',
];

/** The most inputs of one issued credential the page keeps: an issuer declares a few. */
const INPUT_MAX = 16;

/** The host's sentence of what the keystore of the platform is missing, cleaned and bounded, or nothing where it says none. */
const adviceOf = (value: unknown): { readonly advice?: string } => {
  const advice = plain(value, BOUNDS.sentence);
  return advice === '' ? {} : { advice };
};

/** The state of the store: whether it can be used, why not, whether the cause clears by itself, and what the keystore says is missing. */
export function statusOf(wire: unknown): StoreStatus {
  const status = looseOf(wire);
  return {
    usable: status.usable === true,
    reason: plain(status.reason, 64),
    recovery: wordOf(status.recovery, RECOVERIES) ?? 'unknown',
    ...adviceOf(status.advice),
  };
}

/** What the answer of a reset says that it could not revoke, and, apart from that, the leases that could never be revoked: nothing where it says none of either, or says nothing (a host that does not tell it, and every status that is not the answer of a reset). */
export function resetLossOf(wire: unknown): ResetLoss | undefined {
  const answer = looseOf(wire);
  const count = countOf(answer.unrevoked);
  const unrevocable = countOf(answer.unrevocable);
  return count === 0 && unrevocable === 0
    ? undefined
    : {
        count,
        until: instantOf(answer.unrevokedUntil),
        unrevocable,
        unrevocableUntil: instantOf(answer.unrevocableUntil),
      };
}

function leaseOf(wire: unknown): LeaseFacts {
  const lease = looseOf(wire);
  return {
    state: wordOf(lease.state, LEASE_STATES) ?? 'unknown',
    expires: instantOf(lease.expires),
    failure:
      lease.failure === '' || lease.failure === undefined
        ? 'none'
        : (wordOf(lease.failure, LEASE_FAILURES) ?? 'unknown'),
    input: plain(lease.input, BOUNDS.slot),
  };
}

/** The credentials an issued credential reads, by the name of the input each fills, in the order of the names: the ids are the issuer's plugin's credentials, and no material. */
function inputsOf(wire: unknown): readonly InputFacts[] {
  const inputs: InputFacts[] = [];
  for (const [key, value] of Object.entries(looseOf(wire))) {
    const name = plain(key, BOUNDS.slot);
    const credential = typeof value === 'string' ? plain(value, BOUNDS.id) : '';
    if (name !== '' && credential !== '' && inputs.length < INPUT_MAX) {
      inputs.push({ name, credential });
    }
  }

  return inputs.sort((a, b) => compareText(a.name, b.name));
}

function issuedOf(wire: unknown): IssuedFacts | undefined {
  const issued = looseOf(wire);
  if (issued === NOTHING) {
    return undefined;
  }

  const parameters = looseOf(issued.parameters);
  return {
    issuerPlugin: idOf(issued.issuerPlugin),
    issuer: plain(issued.issuer, BOUNDS.issuer),
    candidate: plain(parameters.candidate, BOUNDS.candidate),
    maxLeaseSeconds: countOf(parameters.maxLeaseSeconds),
    inputs: inputsOf(issued.inputs),
    lease: leaseOf(issued.lease),
  };
}

/** The credentials of a plugin, once each by id, in the order the host sent them (oldest first). A record with no id is nothing: there is no credential to name. */
export function credentialsOf(wire: unknown): readonly CredentialFacts[] {
  if (!Array.isArray(wire)) {
    return [];
  }

  const seen = new Set<string>();
  const credentials: CredentialFacts[] = [];
  for (const item of wire as readonly unknown[]) {
    const record = looseOf(item);
    const id = plain(record.id, BOUNDS.id);
    if (id === '' || seen.has(id)) {
      continue;
    }

    seen.add(id);
    credentials.push({
      id,
      type: plain(record.type, BOUNDS.type),
      label: plain(record.label, BOUNDS.label),
      created: instantOf(record.created),
      updated: instantOf(record.updated),
      revision: countOf(record.revision),
      status: wordOf(record.status, STATUSES) ?? 'unknown',
      kind:
        record.kind === '' || record.kind === undefined
          ? 'none'
          : (wordOf(record.kind, KINDS) ?? 'unknown'),
      issued: issuedOf(record.issued),
    });
  }

  return credentials;
}

/** The bindings of a plugin. A damaged record has no slot and no credential; a binding of the all-connections list has the connection's key, and a damaged record of that list has none. */
export function bindingsOf(wire: unknown): readonly BindingFacts[] {
  if (!Array.isArray(wire)) {
    return [];
  }

  return (wire as readonly unknown[]).map((item) => {
    const binding = looseOf(item);
    return {
      connection: idOf(binding.connection),
      slot: plain(binding.slot, BOUNDS.slot),
      credential: plain(binding.credential, BOUNDS.id),
      exists: binding.exists === true,
      damaged: binding.damaged === true,
    };
  });
}

/** The plugins that declare the capability, once each by id; the name is the manifest's, or the id where the manifest names none. */
export function pluginsOf(wire: unknown): readonly CredentialPlugin[] {
  if (!Array.isArray(wire)) {
    return [];
  }

  const seen = new Set<string>();
  const plugins: CredentialPlugin[] = [];
  for (const item of wire as readonly unknown[]) {
    const record = looseOf(item);
    const id = idOf(record.id);
    if (id === '' || seen.has(id)) {
      continue;
    }

    seen.add(id);
    const icon = plain(record.icon, BOUNDS.plugin);
    const iconUrl = typeof record.iconUrl === 'string' ? record.iconUrl : '';
    plugins.push({
      id,
      name: plain(record.name, BOUNDS.plugin) || plain(id, BOUNDS.plugin),
      running: record.running === true,
      ...(record.builtin === true ? { builtin: true } : {}),
      ...(icon === '' ? {} : { icon }),
      ...(iconUrl === '' ? {} : { iconUrl }),
    });
  }

  return plugins;
}

const ANSWERS: ReadonlyArray<BindAnswer['result']> = ['unchanged', 'next-start', 'restarted'];

/**
 * What the host answered of a change of a binding it accepted: the word for what became of the connection (`unknown` for one of a newer host), whether it stopped before the restart it was asked for, and the host's own error when that restart failed. That error is kept
 * as the host sent it and is decoded by the store (`parseAppError`) into the one thing the page reads of it, its code: no text of it is drawn.
 */
export function bindAnswerOf(wire: unknown): BindAnswer {
  const answer = looseOf(wire);
  return {
    result: wordOf(answer.result, ANSWERS) ?? 'unknown',
    stopped: answer.stoppedMeanwhile === true,
    restart: answer.restart ?? undefined,
  };
}

/** The most leases the page keeps: the host's journal holds 128 that are live and 32 that ended, and this leaves room for a host that holds more. */
const REVOCATION_MAX = 512;

/**
 * The leases of the issuers that revoke, once each by the id of the issue that made them, in the order the host sent them (newest first). Each takes the members it names and none other: the host sends ids, the label the person gave the credential, fixed words and
 * times, and a word of a newer host is `other`. A record with no id is nothing: there is no lease to name.
 */
export function revocationsOf(wire: unknown): readonly RevocationFacts[] {
  if (!Array.isArray(wire)) {
    return [];
  }

  const seen = new Set<string>();
  const found: RevocationFacts[] = [];
  for (const item of wire.slice(0, REVOCATION_MAX) as readonly unknown[]) {
    const entry = looseOf(item);
    const id = idOf(entry.id);
    if (id === '' || seen.has(id)) {
      continue;
    }

    seen.add(id);
    found.push({
      id,
      issuerPlugin: idOf(entry.issuerPlugin),
      issuer: plain(entry.issuer, BOUNDS.issuer),
      credential: idOf(entry.credentialID),
      label: plain(entry.label, BOUNDS.label),
      state: wordOf(entry.state, REVOCATION_STATES) ?? 'other',
      cause: wordOf(entry.cause, REVOCATION_CAUSES) ?? 'other',
      reason:
        entry.reason === '' || entry.reason === undefined
          ? ''
          : (wordOf(entry.reason, REVOCATION_REASONS) ?? 'other'),
      attempts: countOf(entry.attempts),
      ended: instantOf(entry.ended),
      last: instantOf(entry.last),
      next: instantOf(entry.next),
      settled: instantOf(entry.settled),
      notAfter: instantOf(entry.notAfter),
    });
  }

  return found;
}

/** The names of the host's six events. */
export const EVENTS = Object.freeze({
  changed: 'credential/changed',
  lease: 'credential/lease_changed',
  binding: 'credential/binding_changed',
  status: 'credential/store_status_changed',
  reset: 'credential/store_reset',
  revocation: 'credential/revocation_changed',
});

/**
 * The event a payload says, or `undefined` for one that does not say what it should (no credential named, and for the events of a plugin no plugin): the page reads again for a change it can place, and ignores a message it cannot. Only ids and fixed words are read: the host
 * sends no label, no lease handle and no reference in any of them.
 */
export function eventOf(name: string, data: unknown): CredentialEvent | undefined {
  const payload = looseOf(data);
  const plugin = idOf(payload.pluginID);
  switch (name) {
    case EVENTS.changed: {
      // A credential is the host's, and the event names no plugin: every plugin's list may show it.
      const credential = idOf(payload.credentialID);
      return credential === ''
        ? undefined
        : { kind: 'changed', credential, change: plain(payload.change, 32) };
    }

    case EVENTS.lease:
      return plugin === ''
        ? undefined
        : { kind: 'lease', plugin, credential: idOf(payload.credentialID) };
    case EVENTS.binding:
      return plugin === ''
        ? undefined
        : {
            kind: 'binding',
            plugin,
            connection: idOf(payload.connectionID),
            slot: plain(payload.slot, BOUNDS.slot),
            change: plain(payload.change, 32),
          };
    case EVENTS.status:
      return {
        kind: 'status',
        status: {
          usable: payload.usable === true,
          reason: plain(payload.reason, 64),
          recovery: plain(payload.recovery, 16),
          ...adviceOf(payload.advice),
        },
      };
    case EVENTS.revocation: {
      // The entry that moved: the page reads the list again, so the id is only what says that the event is about a lease.
      const id = idOf(payload.id);
      return id === '' ? undefined : { kind: 'revocation', id };
    }

    case EVENTS.reset:
      return { kind: 'reset' };
    default:
      return undefined;
  }
}
