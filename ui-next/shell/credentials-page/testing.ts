import type { ConnectionState, HostConnection } from '../../plugins/host/connections';
import { REASON_CODES } from './core/words';
import type { CredentialEvent, CredentialPlugin, CredentialsClient, WireBinding, WireBindingResult, WireCredential, WireDeclarations, WireLease, WireStatus } from './core/types';
import type { ConnectionSource, Schedule } from './store';

// The credential service in memory, for tests and probes; nothing in the product imports this file. It answers as the host's service does where the page depends on it: the status never waits on a prompt and a list may; a store that cannot be used
// refuses a list with the host's envelope for its reason (a build with no keychain answers every list empty, as the service does); an issued credential carries its lease; a list of the bindings of every connection names a damaged record without a
// connection, and a list for one connection names it. What the host tells the window is told by `emit`, and what a call is waiting on is let go by `release`, so a test decides what happens between two reads.

/** The status of a store that can be used. */
export const USABLE: WireStatus = { usable: true, reason: '', recovery: 'none' };

/** A store that is not usable, with the words of its reason: the recovery the host gives each. */
export function unusable(reason: string, recovery: 'retry' | 'user'): WireStatus {
  return { usable: false, reason, recovery };
}

const LOCKED = unusable('custody-locked', 'retry');
const NO_KEYCHAIN = unusable('no-custody', 'user');

const AT = '2026-12-01T09:30:00.000Z';

/** A credential that was entered. */
export function stored(over: Partial<WireCredential> & { readonly id: string }): WireCredential {
  return { type: 'core.bearer/v1', label: over.id, created: AT, updated: AT, revision: 1, status: 'ready', kind: 'stored', ...over };
}

/** A credential a plugin issues, with where its lease stands and the credentials it reads, by input. `status` follows the lease as the host's does: it needs attention when the lease does. */
export function issued(over: Partial<WireCredential> & { readonly id: string; readonly lease?: Partial<WireLease>; readonly inputs?: Readonly<Record<string, string>> }): WireCredential {
  const { lease, inputs, ...rest } = over;
  const state = lease?.state ?? 'idle';
  return {
    type: 'core.bearer/v1', label: over.id, created: AT, updated: AT, revision: 0, status: state === 'needs-attention' ? 'needs-attention' : 'ready', kind: 'issued',
    issued: { issuerPlugin: 'delta-vault', issuer: 'tokens', parameters: { candidate: 'renewable', maxLeaseSeconds: 0 }, inputs: inputs ?? {}, lease: { state, failure: '', input: '', ...lease } },
    ...rest,
  };
}

/** A record the host cannot read, or one that fails authentication: nothing but its id and a time is known. */
export function record(id: string, status: 'unreadable' | 'damaged'): WireCredential {
  return { id, type: '', label: '', created: AT, updated: AT, revision: 0, status, kind: '' };
}

/** The world with the lease of one issued credential moved, as the host's cache moves it: the credential needs attention when its lease does. */
export function withLease(world: World, plugin: string, id: string, lease: Partial<WireLease>): World {
  const credentials = (world.credentials[plugin] ?? []).map((entry) => {
    if (entry.id !== id || entry.issued === undefined || entry.issued === null) {
      return entry;
    }

    const moved = { ...entry.issued.lease, ...lease };
    return { ...entry, status: moved.state === 'needs-attention' ? 'needs-attention' : 'ready', issued: { ...entry.issued, lease: moved } };
  });
  return { ...world, credentials: { ...world.credentials, [plugin]: credentials } };
}

/** A binding of a connection's slot to a credential; `exists` is whether the plugin still has the credential. */
export function bound(connection: string, slot: string, credential: string, over: Partial<WireBinding> = {}): WireBinding {
  return { connection, slot, credential, exists: true, status: 'ready', damaged: false, ...over };
}

/** A connection's record of bindings that fails authentication, as the list of every connection says it: no connection, no slot, no credential. */
export const DAMAGED_RECORD: WireBinding = { connection: '', slot: '', credential: '', exists: false, status: '', damaged: true };

/** The sentences the host puts in the envelope of a refusal (`credential_service_errors.go`), for the reasons the tests and the probe use: the page shows none of them (it has words of its own), and reads the CODE. */
const HOST_SENTENCES: Readonly<Record<string, string>> = {
  'custody-locked': 'The system keychain is locked, so credentials cannot be read or saved. Unlock it, then try again.',
  'no-custody': 'Omniview has no keychain to protect credentials with right now, so they cannot be read or saved.',
  io: 'Omniview could not read or write the credential store. The change may or may not have been made: reload the list to check before you try again.',
  damaged: 'The credential store file is damaged, so the stored credentials cannot be used on this installation.',
};

/** The envelope the host rejects a call with when the store cannot be used (`credential_service_errors.go`): a type, the stable code of the reason, a title and the host's sentence. */
export function storeError(reason: string): Error {
  const code = Object.entries(REASON_CODES).find(([, candidate]) => candidate === reason)?.[0] ?? 'CREDENTIAL_STORE_UNAVAILABLE';
  return new Error(JSON.stringify({ type: 'omniview:credential/store-unavailable', code, title: 'Credential store unavailable', status: 424, detail: HOST_SENTENCES[reason] ?? 'The credential store cannot be used right now. Try again; if it keeps failing, restart Omniview.' }));
}

/** A refusal as the host words it for a code that is not the store's (a deadline, a failure it does not classify). */
export function refusal(type: string, code: string, status: number, detail: string): Error {
  return new Error(JSON.stringify({ type, code, title: 'Credential operation failed', status, detail }));
}

const abortError = (): Error => new DOMException('The operation was aborted.', 'AbortError');

type Declarations = NonNullable<WireDeclarations>;

const field = (name: string, secret: boolean, over: Partial<Declarations['types'][number]['fields'][number]> = {}): Declarations['types'][number]['fields'][number] => ({ name, secret, required: true, format: 'text', multiline: false, maxBytes: 4096, ...over });
const NO_TYPES: Declarations = { reason: '', maxLabelBytes: 256, types: [] };

/** What the plugins of the world let a person enter, when the world says nothing: a bearer token, a username and password, and the SDK's canonical types with fields of several lines, as it declares them (`pkg/credential/material.go`): a certificate chain with its private key, an SSH key, and an SSH certificate with its key. */
const DECLARED: Readonly<Record<string, Declarations>> = {
  atlas: {
    reason: '',
    maxLabelBytes: 256,
    types: [
      { id: 'core.bearer/v1', fields: [field('token', true, { format: 'bearer-token' })] },
      { id: 'core.basic/v1', fields: [field('username', false, { maxBytes: 256 }), field('password', true)] },
      { id: 'core.x509/v1', fields: [field('certificate_chain', false, { format: 'pem-certificate-chain', multiline: true, maxBytes: 65_536 }), field('private_key', true, { format: 'pem-private-key', multiline: true, maxBytes: 65_536 })] },
      { id: 'core.ssh-key/v1', fields: [field('private_key', true, { format: 'openssh-private-key', multiline: true, maxBytes: 65_536 })] },
      { id: 'core.ssh-cert/v1', fields: [field('certificate', false, { format: 'openssh-user-certificate', maxBytes: 65_536 }), field('private_key', true, { format: 'openssh-private-key', multiline: true, maxBytes: 65_536 })] },
    ],
    slots: [
      { name: 'api', accepts: ['core.bearer/v1', 'core.basic/v1', 'core.x509/v1'] },
      { name: 'deploy', accepts: ['core.bearer/v1'] },
    ],
  },
  borealis: { reason: '', maxLabelBytes: 256, types: [{ id: 'core.opaque/v1', fields: [field('value', true)] }], slots: [{ name: 'login', accepts: ['core.opaque/v1'] }] },
};

export type World = {
  readonly status: WireStatus;
  readonly plugins: readonly CredentialPlugin[];
  /** The credentials of each plugin, oldest first. */
  readonly credentials: Readonly<Record<string, readonly WireCredential[]>>;
  /** The bindings of each plugin, as the list of every connection says them. */
  readonly bindings: Readonly<Record<string, readonly WireBinding[]>>;
  /** The connections, by plugin, whose record of bindings is damaged: a list for one of them says so. */
  readonly damaged?: Readonly<Record<string, readonly string[]>> | undefined;
  /** What each plugin lets a person enter; absent, the twin's own table. A plugin that is not running declares nothing: the host says it is not loaded. */
  readonly declarations?: Readonly<Record<string, Declarations>> | undefined;
  /** The connections that run, as `[plugin, connection]` pairs: a change of a binding that applies now restarts these, and only these. */
  readonly running?: ReadonlyArray<readonly [string, string]> | undefined;
  /** The connections whose restart the host fails, by `plugin/connection`, with the code of the error it answers with. */
  readonly restarts?: Readonly<Record<string, string>> | undefined;
};

export type Call = {
  readonly name: 'status' | 'credentials' | 'bindings' | 'plugins' | 'reset' | 'remove' | 'declarations' | 'create' | 'replace' | 'rename' | 'bind' | 'unbind';
  readonly plugin?: string | undefined;
  readonly connection?: string | undefined;
  readonly id?: string | undefined;
  /** What a person sent to the host, kept here for a test to read: the page keeps none of it. */
  readonly type?: string | undefined;
  readonly label?: string | undefined;
  readonly material?: Readonly<Record<string, string>> | undefined;
  /** What a person asked of a binding, kept for a test to read. */
  readonly slot?: string | undefined;
  readonly credential?: string | undefined;
  readonly apply?: string | undefined;
};

export type Twin = {
  readonly client: CredentialsClient;
  /** Every call the page has made, in order. */
  readonly calls: Call[];
  /** What the host tells the window. */
  readonly emit: (event: CredentialEvent) => void;
  /** The inventory changed, as the host says it. */
  readonly emitInventory: () => void;
  /** The events connection dropped and came back. */
  readonly emitReconnect: () => void;
  /** Changes what the service holds, and says nothing: a window that asks next reads it. */
  readonly set: (patch: Partial<World>) => void;
  readonly world: () => World;
  /** Makes the next call of a kind (and of a plugin, when named) wait until `release` or until it is cancelled. */
  readonly hold: (name: Call['name'], plugin?: string) => void;
  /** Makes every call of a kind (and of a plugin, when named) reject with `error`, until it is given none. */
  readonly fail: (name: Call['name'], plugin: string | undefined, error: Error | undefined) => void;
  /** Lets the held calls go, and holds no more of that kind. */
  readonly release: (name?: Call['name']) => void;
  /** How many calls are pending now, and the most that ever were at once. */
  readonly pending: () => number;
  readonly peak: () => number;
  /** How many handlers are listening now. */
  readonly listeners: () => { readonly events: number; readonly inventory: number; readonly reconnect: number };
};

/** The credential service in memory over `initial`. */
export function createTwin(initial: World): Twin {
  let world = initial;
  const calls: Call[] = [];
  const events = new Set<(event: CredentialEvent) => void>();
  const inventory = new Set<() => void>();
  const reconnect = new Set<() => void>();
  const held = new Set<string>();
  const failing = new Map<string, Error>();
  const gates = new Set<{ readonly name: string; readonly go: () => void }>();
  let inflight = 0;
  let most = 0;

  /** A call: counted while it is pending, held when the test says so, and ended at once by its signal. */
  async function serve<T>(call: Call, signal: AbortSignal, answer: () => T): Promise<T> {
    signal.throwIfAborted();
    calls.push(call);
    inflight += 1;
    most = Math.max(most, inflight);
    try {
      if (held.has(call.name) || (call.plugin !== undefined && held.has(`${call.name}:${call.plugin}`))) {
        await new Promise<void>((resolve, reject) => {
          const gate = { name: call.name, go: resolve };
          gates.add(gate);
          signal.addEventListener('abort', () => {
            gates.delete(gate);
            reject(abortError());
          }, { once: true });
        });
      }

      signal.throwIfAborted();
      const error = failing.get(`${call.name}:${call.plugin ?? ''}`) ?? failing.get(call.name);
      if (error !== undefined) {
        throw error;
      }

      return answer();
    } finally {
      inflight -= 1;
    }
  }

  const notify = (event: CredentialEvent): void => {
    for (const listener of [...events]) {
      listener(event);
    }
  };

  /** Whether the store can be read now: usable, or a build with no keychain, whose lists are empty. */
  const readable = (): 'yes' | 'empty' | 'no' => (world.status.usable ? 'yes' : world.status.reason === 'no-custody' && world.status.recovery === 'user' ? 'empty' : 'no');

  /** What a plugin declares: its types and slots, and nothing while it is not running (the host says it is not loaded). */
  const declarationsOf = (plugin: string): Declarations => (world.plugins.some((candidate) => candidate.id === plugin && candidate.running) ? (world.declarations?.[plugin] ?? DECLARED[plugin] ?? NO_TYPES) : { ...NO_TYPES, reason: 'not-loaded' });

  /**
   * What a change of a binding comes to, as the host answers it: the binding is saved and the windows are told; one that was as asked already is `unchanged`; a connection that runs is restarted when the change applies now (`restarted`), and that restart may fail with the
   * host's own error, the binding saved all the same. A clear removes a dangling binding, and the damaged record of a connection's bindings (whatever slot it is given).
   */
  const landed = (plugin: string, connection: string, slot: string, credential: string | undefined, apply: string): WireBindingResult => {
    const list = world.bindings[plugin] ?? [];
    const own = list.find((entry) => !entry.damaged && entry.connection === connection && entry.slot === slot);
    const damagedHere = world.damaged?.[plugin]?.includes(connection) === true;
    if (credential === undefined ? own === undefined && !damagedHere : own?.credential === credential) {
      return { result: 'unchanged', stoppedMeanwhile: false };
    }

    let next = list.filter((entry) => entry !== own);
    let damaged = world.damaged;
    if (credential === undefined && damagedHere) {
      damaged = { ...world.damaged, [plugin]: (world.damaged?.[plugin] ?? []).filter((key) => key !== connection) };
      const record = next.findIndex((entry) => entry.damaged);
      next = next.filter((_, index) => index !== record);
    }

    if (credential !== undefined) {
      next = [...next, bound(connection, slot, credential)];
    }

    world = { ...world, bindings: { ...world.bindings, [plugin]: next }, damaged };
    notify({ kind: 'binding', plugin, connection, slot, change: credential === undefined ? 'cleared' : 'set' });
    if (apply !== 'now' || world.running?.some(([owner, key]) => owner === plugin && key === connection) !== true) {
      return { result: 'next-start', stoppedMeanwhile: false };
    }

    const code = world.restarts?.[`${plugin}/${connection}`];
    return code === undefined
      ? { result: 'restarted', stoppedMeanwhile: false }
      : { result: 'restarted', stoppedMeanwhile: false, restart: { type: 'omniview:credential/store-unavailable', title: 'Credential unavailable', status: 424, code, detail: 'The host could not start the connection on this credential.' } };
  };

  const client: CredentialsClient = {
    status: async (signal) => serve({ name: 'status' }, signal, () => world.status),
    credentials: async (plugin, signal) => serve({ name: 'credentials', plugin }, signal, () => {
      const state = readable();
      if (state === 'no') {
        throw storeError(world.status.reason);
      }

      return state === 'empty' ? [] : [...(world.credentials[plugin] ?? [])];
    }),
    bindings: async (plugin, connection, signal) => serve({ name: 'bindings', plugin, connection }, signal, () => {
      const state = readable();
      if (state === 'no') {
        throw storeError(world.status.reason);
      }

      if (state === 'empty') {
        return [];
      }

      const all = world.bindings[plugin] ?? [];
      if (connection === '') {
        return [...all];
      }

      const own = all.filter((binding) => !binding.damaged && binding.connection === connection);
      return world.damaged?.[plugin]?.includes(connection) === true ? [{ ...DAMAGED_RECORD, connection }] : own;
    }),
    plugins: async (signal) => serve({ name: 'plugins' }, signal, () => [...world.plugins]),
    // The host tells the windows when a reset has begun, then erases, then tells the status if it moved; a build with no keychain stays what it is. A failed reset (`fail('reset', undefined, error)`) rejects with the error alone and erases nothing.
    reset: async () =>
      serve({ name: 'reset' }, new AbortController().signal, () => {
        notify({ kind: 'reset' });
        const before = world.status;
        world = { ...world, status: readable() === 'empty' ? before : USABLE, credentials: {}, bindings: {}, damaged: undefined };
        if (world.status.usable !== before.usable) {
          notify({ kind: 'status', status: world.status });
        }

        return world.status;
      }),
    // The host removes the credential, one it cannot read included, and tells the windows. A failed delete (`fail('remove', plugin, error)`) rejects with the error alone and removes nothing.
    remove: async (plugin, id) =>
      serve({ name: 'remove', plugin, id }, new AbortController().signal, () => {
        world = { ...world, credentials: { ...world.credentials, [plugin]: (world.credentials[plugin] ?? []).filter((credential) => credential.id !== id) } };
        notify({ kind: 'changed', plugin, credential: id, change: 'deleted' });
      }),
    // What the plugin lets a person enter: its types and slots, and nothing while it is not running (the host says it is not loaded).
    declarations: async (plugin, signal) => serve({ name: 'declarations', plugin }, signal, () => declarationsOf(plugin)),
    // The host keeps what a person entered, checks it against the type as a new credential's, and tells the windows.
    create: async (plugin, request) =>
      serve({ name: 'create', plugin, type: request.type, label: request.label, material: request.material }, new AbortController().signal, () => {
        const id = `cr-entered-${String(calls.filter((call) => call.name === 'create').length)}`;
        const now = new Date().toISOString();
        world = { ...world, credentials: { ...world.credentials, [plugin]: [...(world.credentials[plugin] ?? []), stored({ id, label: request.label, type: request.type, created: now, updated: now })] } };
        notify({ kind: 'changed', plugin, credential: id, change: 'created' });
      }),
    replace: async (plugin, id, material) =>
      serve({ name: 'replace', plugin, id, material }, new AbortController().signal, () => {
        const now = new Date().toISOString();
        world = { ...world, credentials: { ...world.credentials, [plugin]: (world.credentials[plugin] ?? []).map((credential) => (credential.id === id ? { ...credential, revision: credential.revision + 1, updated: now, status: 'ready' } : credential)) } };
        notify({ kind: 'changed', plugin, credential: id, change: 'replaced' });
      }),
    rename: async (plugin, id, label) =>
      serve({ name: 'rename', plugin, id, label }, new AbortController().signal, () => {
        world = { ...world, credentials: { ...world.credentials, [plugin]: (world.credentials[plugin] ?? []).map((credential) => (credential.id === id ? { ...credential, label } : credential)) } };
        notify({ kind: 'changed', plugin, credential: id, change: 'renamed' });
      }),
    // The host checks what a binding needs before it changes anything (the plugin runs, the slot is declared, the credential is the plugin's and of a type the slot takes) and refuses with its fixed codes.
    bind: async (plugin, connection, slot, credential, apply) =>
      serve({ name: 'bind', plugin, connection, slot, credential, apply }, new AbortController().signal, () => {
        const declared = declarationsOf(plugin);
        const slotted = declared.slots?.find((candidate) => candidate.name === slot);
        const held = (world.credentials[plugin] ?? []).find((entry) => entry.id === credential);
        if (declared.reason !== '') {
          throw refusal('omniview:plugin/not-loaded', 'CREDENTIAL_PLUGIN_NOT_BOUND', 409, 'The plugin is not running with credential support.');
        } else if (slotted === undefined) {
          throw refusal('omniview:validation', 'CREDENTIAL_BINDING_SLOT_UNKNOWN', 422, 'The plugin declares no such slot.');
        } else if (held === undefined) {
          throw refusal('omniview:resource/not-found', 'CREDENTIAL_NOT_FOUND', 404, 'The credential was not found.');
        } else if (!(slotted.accepts ?? []).includes(held.type)) {
          throw refusal('omniview:validation', 'CREDENTIAL_BINDING_TYPE_MISMATCH', 422, 'The slot does not take a credential of this type.');
        }

        return landed(plugin, connection, slot, credential, apply);
      }),
    unbind: async (plugin, connection, slot, apply) =>
      serve({ name: 'unbind', plugin, connection, slot, apply }, new AbortController().signal, () => {
        if (declarationsOf(plugin).reason !== '') {
          throw refusal('omniview:plugin/not-loaded', 'CREDENTIAL_PLUGIN_NOT_BOUND', 409, 'The plugin is not running with credential support.');
        }

        return landed(plugin, connection, slot, undefined, apply);
      }),
    onEvent: (listener) => {
      events.add(listener);
      return () => {
        events.delete(listener);
      };
    },
    onInventoryChanged: (listener) => {
      inventory.add(listener);
      return () => {
        inventory.delete(listener);
      };
    },
    onReconnect: (listener) => {
      reconnect.add(listener);
      return () => {
        reconnect.delete(listener);
      };
    },
  };

  return {
    client,
    calls,
    emit: notify,
    emitInventory: () => {
      for (const listener of [...inventory]) {
        listener();
      }
    },
    emitReconnect: () => {
      for (const listener of [...reconnect]) {
        listener();
      }
    },
    set: (patch) => {
      world = { ...world, ...patch };
    },
    world: () => world,
    hold: (name, plugin) => {
      held.add(plugin === undefined ? name : `${name}:${plugin}`);
    },
    fail: (name, plugin, error) => {
      const key = plugin === undefined ? name : `${name}:${plugin}`;
      if (error === undefined) {
        failing.delete(key);
      } else {
        failing.set(key, error);
      }
    },
    release: (name) => {
      for (const key of [...held]) {
        if (name === undefined || key === name || key.startsWith(`${name}:`)) {
          held.delete(key);
        }
      }

      for (const gate of [...gates]) {
        if (name === undefined || gate.name === name) {
          gates.delete(gate);
          gate.go();
        }
      }
    },
    pending: () => inflight,
    peak: () => most,
    listeners: () => ({ events: events.size, inventory: inventory.size, reconnect: reconnect.size }),
  };
}

// ---------------------------------------------------------------------------------------------------------------------------
// The store's two timers, on a table a test fires.

/** The wait on a burst of events and the wait on a read, held as a table so that no test waits on the wall clock: a test fires the timer it means, by its delay. */
export type ManualClock = {
  readonly schedule: Schedule;
  readonly pending: () => number;
  readonly delays: () => number[];
  readonly fire: (ms: number) => void;
};

export function manualClock(): ManualClock {
  const due = new Map<number, { readonly run: () => void; readonly ms: number }>();
  let next = 1;
  return {
    schedule: (run, ms) => {
      const id = next;
      next += 1;
      due.set(id, { run, ms });
      return () => {
        due.delete(id);
      };
    },
    pending: () => due.size,
    delays: () => [...due.values()].map(({ ms }) => ms),
    fire: (ms) => {
      for (const [id, timer] of [...due]) {
        if (timer.ms === ms) {
          due.delete(id);
          timer.run();
        }
      }
    },
  };
}

// ---------------------------------------------------------------------------------------------------------------------------
// The window's connections, as the page reads them.

/** A connection of a plugin as the window lists it; `code` is the host's code for why its start failed, when it classified one. */
export function connection(plugin: string, key: string, name: string, state: ConnectionState = 'connected', code?: string): HostConnection {
  return { plugin, key, name, state, reason: undefined, ...(code === undefined ? {} : { code }) };
}

export type FakeConnections = {
  readonly source: ConnectionSource;
  readonly set: (list: readonly HostConnection[], loaded?: boolean) => void;
  readonly listeners: () => number;
  /** How many times the page asked the window to read its connections again. */
  readonly reads: () => number;
};

/** The window's connection store, as far as the page reads it: a list a test changes. */
export function fakeConnections(initial: readonly HostConnection[] = [], loaded = true): FakeConnections {
  let state = { loaded, failed: false, connections: initial };
  let asked = 0;
  const listeners = new Set<() => void>();
  return {
    source: {
      getSnapshot: () => state,
      subscribe: (listener) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      refresh: async () => {
        asked += 1;
      },
    },
    set: (list, ready = true) => {
      state = { loaded: ready, failed: false, connections: list };
      for (const listener of [...listeners]) {
        listener();
      }
    },
    listeners: () => listeners.size,
    reads: () => asked,
  };
}

// ---------------------------------------------------------------------------------------------------------------------------
// The worlds the page is drawn over in its probes and its tests. The names are invented: the host knows no plugin.

const MINUTE = 60_000;

const ISSUER: CredentialPlugin = { id: 'delta-vault', name: 'Delta Vault', running: true };

/**
 * A store holding everything the page has a word for: entered and issued credentials, each lease state, a credential that needs attention, a record the host cannot read and one that fails authentication, a binding whose credential is gone, a
 * connection's damaged record of bindings, and a plugin with nothing yet. `now` is the instant the leases are counted from.
 */
export function filled(now: number): World {
  const at = (minutes: number): string => new Date(now + minutes * MINUTE).toISOString();
  return {
    status: USABLE,
    plugins: [
      { id: 'atlas', name: 'Atlas Deploy', running: true },
      { id: 'borealis', name: 'Borealis Registry', running: true },
      { id: 'cirrus', name: 'Cirrus Metrics', running: false },
      ISSUER,
    ],
    credentials: {
      atlas: [
        stored({ id: 'cr-ci-token', label: 'ci-token', type: 'core.bearer/v1', created: '2026-11-20T08:00:00.000Z', updated: '2026-12-02T10:15:00.000Z', revision: 3 }),
        stored({ id: 'cr-dev-login', label: 'dev-login', type: 'core.basic/v1', created: '2026-11-21T08:00:00.000Z', updated: '2026-11-21T08:00:00.000Z' }),
        stored({ id: 'cr-mesh-cert', label: 'mesh client certificate', type: 'core.x509/v1', status: 'needs-attention', created: '2026-11-22T08:00:00.000Z', updated: '2026-12-03T07:45:00.000Z', revision: 2 }),
        issued({ id: 'cr-active', label: 'deploy token', lease: { state: 'active', expires: at(42) }, inputs: { login: 'cr-vault-login' }, created: '2026-11-25T08:00:00.000Z' }),
        issued({ id: 'cr-renewing', label: 'build token', lease: { state: 'renewing', expires: at(7) }, inputs: { login: 'cr-vault-login' }, created: '2026-11-25T09:00:00.000Z' }),
        issued({ id: 'cr-idle', label: 'nightly job', lease: { state: 'idle', failure: 'access-required' }, created: '2026-11-26T08:00:00.000Z' }),
        issued({ id: 'cr-issuing', label: 'preview token', lease: { state: 'issuing', failure: 'input-sign-in', input: 'login' }, inputs: { login: 'cr-vault-login' }, created: '2026-11-26T09:00:00.000Z' }),
        issued({ id: 'cr-expired', label: 'audit token', lease: { state: 'expired', expires: at(-3) }, created: '2026-11-26T10:00:00.000Z' }),
        issued({ id: 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA', label: 'release token', lease: { state: 'needs-attention', failure: 'input-gone', input: 'login' }, inputs: { login: 'cr-vault-gone' }, created: '2026-11-27T08:00:00.000Z' }),
        issued({ id: 'cr-away', label: 'archive token', lease: { state: 'issuer-unavailable', failure: 'unavailable' }, created: '2026-11-27T09:00:00.000Z', issued: { issuerPlugin: 'delta-vault', issuer: 'tokens', parameters: { candidate: 'fixed', maxLeaseSeconds: 300 }, lease: { state: 'issuer-unavailable', failure: 'unavailable' } } }),
        record('cr-record-unreadable', 'unreadable'),
        record('cr-record-damaged', 'damaged'),
      ],
      borealis: [stored({ id: 'cr-registry', label: 'registry key', type: 'core.opaque/v1', created: '2026-11-23T08:00:00.000Z' })],
      cirrus: [],
      // The issuer's plugin holds the credential its issued credentials read: a login its target rejected.
      'delta-vault': [stored({ id: 'cr-vault-login', label: 'vault login', type: 'delta.login/v1', status: 'needs-attention', created: '2026-11-19T08:00:00.000Z', updated: '2026-12-04T09:00:00.000Z', revision: 2 })],
    },
    bindings: {
      atlas: [
        bound('production', 'api', 'cr-ci-token'),
        bound('staging', 'api', 'cr-ci-token'),
        bound('production', 'deploy', 'cr-active'),
        bound('review', 'api', 'cr-renewing'),
        bound('legacy', 'api', 'cr-removed', { exists: false, status: '' }),
        bound('sandbox', 'api', 'cr-record-damaged', { exists: true, status: 'damaged' }),
        DAMAGED_RECORD,
      ],
      borealis: [bound('registry', 'login', 'cr-registry')],
      cirrus: [],
    },
    damaged: { atlas: ['sandbox'] },
  };
}

export const FILLED_CONNECTIONS: readonly HostConnection[] = [
  connection('atlas', 'production', 'Production', 'connected'),
  connection('atlas', 'staging', 'Staging', 'disconnected'),
  connection('atlas', 'review', 'Review apps', 'unauthorized'),
  connection('atlas', 'sandbox', 'Sandbox', 'failed'),
  connection('borealis', 'registry', 'Main registry', 'connected'),
];

/** The worlds, by the name the probe's address gives them. */
export function worlds(now: number): Readonly<Record<string, World>> {
  const none: World = { status: USABLE, plugins: [], credentials: {}, bindings: {} };
  const empty: World = { status: USABLE, plugins: [{ id: 'atlas', name: 'Atlas Deploy', running: true }, ISSUER], credentials: { atlas: [] }, bindings: { atlas: [] } };
  return {
    // Nothing to list: no plugin declares the capability.
    none,
    // Plugins that declare it, with nothing stored.
    empty,
    // The store is locked by the keychain: the host says trying again can help.
    locked: { ...empty, status: LOCKED },
    // A build with no keychain: only another build ends it, and the lists are empty.
    nokeychain: { ...empty, status: NO_KEYCHAIN },
    // A store whose file is damaged: only a person ends it.
    damaged: { ...empty, status: unusable('damaged', 'user') },
    filled: filled(now),
  };
}
