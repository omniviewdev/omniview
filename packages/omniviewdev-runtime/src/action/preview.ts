import { encodeActionRequestJSON } from '../resource/v2/requestJSON';
import type { HostActionRequest } from './hostTypes';
import { invokeAction } from './service';

export type ActionChangeOp = 'add' | 'replace' | 'remove';

/** One difference a run would make. `path` is a JSON Pointer; `before` and `after` are JSON text, left out when the plugin has none to show. */
export interface ActionPreviewChange {
  readonly path: string;
  readonly op: ActionChangeOp;
  readonly before?: string;
  readonly after?: string;
}

/** What an action would do, as the host redacted and bounded it. Every string is plugin text: draw it as data. */
export interface ActionPreview {
  readonly changes: readonly ActionPreviewChange[];
  readonly warnings: readonly string[];
  readonly blockers: readonly string[];
  /** Only of the host's apply: where what the server would store differs from the edit. `before` is what was asked for, `after` what it would store. */
  readonly server?: readonly ActionPreviewChange[];
}

// The SDK bounds a preview to 32 KiB of compact JSON; the host re-validates it. The cap here is a second fence, not the rule.
const previewLimit = 1 << 20;

function invalid(): never {
  throw new TypeError('Invalid action preview.');
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function texts(value: unknown): readonly string[] {
  if (!Array.isArray(value) || !value.every((item): item is string => typeof item === 'string')) {
    return invalid();
  }

  return value;
}

function change(value: unknown): ActionPreviewChange {
  const { op } = isObject(value) ? value : { op: undefined };
  if (
    !isObject(value) ||
    typeof value.path !== 'string' ||
    (op !== 'add' && op !== 'replace' && op !== 'remove')
  ) {
    return invalid();
  }

  const { before, after } = value;
  if (
    (before !== undefined && typeof before !== 'string') ||
    (after !== undefined && typeof after !== 'string') ||
    Object.keys(value).some(
      (key) => key !== 'path' && key !== 'op' && key !== 'before' && key !== 'after',
    )
  ) {
    return invalid();
  }

  return {
    path: value.path,
    op,
    ...(before === undefined ? undefined : { before }),
    ...(after === undefined ? undefined : { after }),
  };
}

/** Decode the host's answer. Anything outside the SDK's preview shape is refused, never shown. */
export function decodeActionPreview(encoded: string): ActionPreview {
  if (encoded.length > previewLimit) {
    return invalid();
  }

  const value: unknown = JSON.parse(encoded);
  if (
    !isObject(value) ||
    !Array.isArray(value.changes) ||
    Object.keys(value).length !== ('server' in value ? 4 : 3)
  ) {
    return invalid();
  }

  const preview = {
    changes: value.changes.map(change),
    warnings: texts(value.warnings),
    blockers: texts(value.blockers),
  };
  if (!('server' in value)) {
    return preview;
  }

  return Array.isArray(value.server) ? { ...preview, server: value.server.map(change) } : invalid();
}

/**
 * Ask what an action would change. The host calls only the action's dry-run arm: it never runs the action, never asks
 * for a confirmation and never records an activity. A blocker is part of the answer; a refusal or a failure rejects.
 * Never export this client from a shared module. Plugin pages can still call the binding in the window's realm.
 */
export async function previewAction(
  pluginID: string,
  request: HostActionRequest,
  signal?: AbortSignal,
): Promise<ActionPreview> {
  const encoded = encodeActionRequestJSON(request, [pluginID, 'preview']);
  signal?.throwIfAborted();
  const call = invokeAction<string>('Preview', pluginID, encoded);
  const stop = () => {
    void Promise.resolve(call.cancel()).catch(() => undefined);
  };

  signal?.addEventListener('abort', stop, { once: true });
  try {
    return decodeActionPreview(await call);
  } finally {
    signal?.removeEventListener('abort', stop);
  }
}
