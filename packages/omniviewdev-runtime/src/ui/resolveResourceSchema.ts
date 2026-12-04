import { connectionReadinessStore, isConnectionReadinessCurrent } from '../connection/connectionReadiness';
import { resolvedResourceTargetLease, type TargetLease } from '../hooks/resource/useResolvedResourceTarget';
import { ResolveTargetEditorSchema } from '../resource/v2/client';
import type { Representation } from '../resource/v2/domain';
import type { ResolvedResourceTarget } from '../resource/v2/host';
import type { EditorSchemaResult, TargetEditorSchemaResult } from '../resource/v2/schema';

export interface ResolveResourceSchemaOptions {
  pluginID: string;
  target: ResolvedResourceTarget;
  representation: Representation;
  signal?: AbortSignal;
}

type Read = {
  readonly cancel: AbortController;
  readonly result: Promise<EditorSchemaResult>;
  waiters: number;
};

const FRESH_FOR_MS = 30_000;
const MAX_FRESH = 8;
const CACHEABLE_STATUSES: readonly EditorSchemaResult['status'][] = ['available', 'absent'];
const pending = new Map<string, Read>();
const fresh = new Map<string, { result: EditorSchemaResult; until: number }>();

function staleTarget() {
  return Object.assign(new Error('Resolve the resource target again before reading its schema.'), {
    code: 'RESET_REQUIRED', title: 'Resource target changed',
  });
}

function object(value: unknown): Record<string, unknown> | undefined {
  if (typeof value === 'object' && value !== null && !Array.isArray(value)) return value as Record<string, unknown>;
  return undefined;
}

function rootedSchema(result: EditorSchemaResult): EditorSchemaResult {
  if (result.status !== 'available') return result;
  const { document, root, ...observation } = result;
  let rendered = document?.schema;
  // The host renders a normalized draft-07 document. Some transports hand over its JSON text.
  if (typeof rendered === 'string') {
    try { rendered = JSON.parse(rendered) as unknown; }
    catch { return { ...observation, status: 'invalid', code: 'INVALID_REQUEST' }; }
  }
  const schema = object(rendered);
  const definitions = object(schema?.definitions);
  const prefix = '#/definitions/';
  if (!document || !schema || !definitions || !root || !/^#\/definitions\/n[1-9]\d*$/.test(root) ||
      !Object.prototype.hasOwnProperty.call(definitions, root.slice(prefix.length))) {
    return { ...observation, status: 'invalid', code: 'INVALID_REQUEST' };
  }
  // Keep local refs in the same document. Flattening a definition would break recursive refs.
  return { ...result, document: { documentId: document.documentId, schema: { ...schema, $ref: root } } };
}

async function readSchema(lease: TargetLease, representation: Representation, signal: AbortSignal, known: EditorSchemaResult | undefined): Promise<EditorSchemaResult> {
  const { pluginID, connection, generation, type, provider, authority, catalogRevision } = lease;
  const { id, revision } = representation;
  const current = () => isConnectionReadinessCurrent(pluginID, connection, generation);
  signal.throwIfAborted();
  const controller = new AbortController();
  const { signal: lifetime } = controller;
  const abort = () => {
    controller.abort(signal.reason);
  };
  signal.addEventListener('abort', abort, { once: true });
  const unsubscribe = connectionReadinessStore(pluginID, connection).subscribe(() => {
    if (!current() && !lifetime.aborted) controller.abort(staleTarget());
  });
  try {
    lifetime.throwIfAborted();
    const request = ResolveTargetEditorSchema(pluginID, {
      request: { route: { connection }, type, target: { representation: { id, revision } } },
      provider, authority, catalogRevision,
      ...(known ? { knownObservation: known.observation } : {}),
    });
    let cancel: (() => void) | undefined;
    try {
      // The runtime builds against ES2020, before Promise.withResolvers.
      const result = await new Promise<TargetEditorSchemaResult>((resolve, reject) => {
        cancel = () => {
          reject(lifetime.reason);
          void request.cancel().catch(() => { /* Retirement already fenced the result. */ });
        };
        void request.then(resolve, reject);
        if (lifetime.aborted) cancel();
        else lifetime.addEventListener('abort', cancel, { once: true });
      });
      lifetime.throwIfAborted();
      if (result.type !== type || result.target.representation?.id !== id || result.target.representation.revision !== revision) {
        throw staleTarget();
      }
      if (result.unchanged) {
        if (!known || known.observation !== result.observation || known.status !== result.status) throw staleTarget();
        return known;
      }
      return rootedSchema(result);
    } finally {
      if (cancel) lifetime.removeEventListener('abort', cancel);
    }
  } finally {
    signal.removeEventListener('abort', abort);
    unsubscribe();
  }
}

/** Reads the editor schema for a current target from the owner's useResolvedResourceTarget. Never connects or mutates. */
export async function resolveResourceSchema({ pluginID, target, representation, signal }: ResolveResourceSchemaOptions): Promise<EditorSchemaResult> {
  signal?.throwIfAborted();
  const lease = resolvedResourceTargetLease(target);
  if (!lease || lease.pluginID !== pluginID) throw staleTarget();
  const { connection, generation, type, provider, authority, catalogRevision } = lease;
  const { id, revision } = representation;
  signal?.throwIfAborted();
  if (id !== lease.representation || !isConnectionReadinessCurrent(pluginID, connection, generation)) throw staleTarget();

  // Object addresses do not distinguish schemas of the same representation.
  const key = JSON.stringify([pluginID, connection, generation, provider, authority, catalogRevision, type, id, revision]);
  const cached = fresh.get(key);
  const known = cached && cached.until > Date.now() ? cached.result : undefined;
  if (cached && !known) fresh.delete(key);

  let read = pending.get(key);
  if (!read) {
    const cancel = new AbortController();
    const result = readSchema(lease, { id, revision }, cancel.signal, known).then(observed => {
      if (!cancel.signal.aborted && isConnectionReadinessCurrent(pluginID, connection, generation) &&
          CACHEABLE_STATUSES.includes(observed.status)) {
        if (!fresh.has(key) && fresh.size >= MAX_FRESH) {
          const oldest = fresh.keys().next().value;
          if (oldest !== undefined) fresh.delete(oldest);
        }
        fresh.set(key, { result: observed, until: Date.now() + FRESH_FOR_MS });
      }
      return observed;
    }).finally(() => {
      if (pending.get(key)?.cancel === cancel) pending.delete(key);
    });
    read = { cancel, result, waiters: 0 };
    pending.set(key, read);
  }
  read.waiters++;

  let abort: (() => void) | undefined;
  try {
    const { result } = read;
    // Each caller owns its own wait, not the shared transport. The runtime builds against ES2020.
    const observed = await (signal ? new Promise<EditorSchemaResult>((resolve, reject) => {
      abort = () => reject(signal.reason);
      void result.then(resolve, reject);
      if (signal.aborted) abort();
      else signal.addEventListener('abort', abort, { once: true });
    }) : result);
    signal?.throwIfAborted();
    if (!isConnectionReadinessCurrent(pluginID, connection, generation)) throw staleTarget();
    // Keep shared observations private; the last waiter can take an uncached result.
    return CACHEABLE_STATUSES.includes(observed.status) || read.waiters > 1 ? structuredClone(observed) : observed;
  } finally {
    if (abort) signal?.removeEventListener('abort', abort);
    if (--read.waiters === 0 && pending.get(key) === read) {
      pending.delete(key);
      read.cancel.abort();
    }
  }
}
