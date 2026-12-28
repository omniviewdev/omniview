import type { ResourceReference, TypeActionTarget } from '../resource/v2/domain';
import { invokeAction } from './service';

/** What the provider answered for the person's own credential. `unknown` is the answer of a provider that cannot tell, and of a call that failed. */
export type ActionAccessState = 'allowed' | 'denied' | 'unknown';

/** One answer. `reason` is the plugin's own text, cleaned and bounded by the host, and only a denial carries one. Draw it as quoted data under the plugin's name. */
export interface ActionAccessAnswer {
  readonly action: string;
  readonly state: ActionAccessState;
  readonly reason?: string;
}

/** The target of one menu and the arm-declaring actions to ask about: an instance action names a reference, a type action a type target, a connection action neither. */
export interface ActionAccessRequest {
  readonly reference?: ResourceReference;
  readonly typeTarget?: TypeActionTarget;
  readonly actions: readonly string[];
}

// The SDK bounds the answers to 16 KiB; the cap here is a second fence, not the rule.
const answerLimit = 1 << 20;

function invalid(): never {
  throw new TypeError('Invalid action access answer.');
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function answer(value: unknown): ActionAccessAnswer {
  if (!isObject(value) || typeof value.action !== 'string') {
    return invalid();
  }

  const { action, state, reason } = value;
  if (
    (state !== 'allowed' && state !== 'denied' && state !== 'unknown') ||
    (reason !== undefined && (typeof reason !== 'string' || state !== 'denied')) ||
    Object.keys(value).some((key) => key !== 'action' && key !== 'state' && key !== 'reason')
  ) {
    return invalid();
  }

  return reason === undefined ? { action, state } : { action, state, reason };
}

/** Decode the host's answer. Anything outside the closed array of answers is refused, never shown. */
export function decodeActionAccess(encoded: string): readonly ActionAccessAnswer[] {
  if (encoded.length > answerLimit) {
    return invalid();
  }

  const value: unknown = JSON.parse(encoded);
  if (!Array.isArray(value)) {
    return invalid();
  }

  const answers = value.map(answer);
  if (new Set(answers.map(({ action }) => action)).size !== answers.length) {
    return invalid();
  }

  return answers;
}

/**
 * Ask the plugin, once, whether the person's own credential allows the arm-declaring actions of one target. The answer can
 * only disable or explain an item: a run asks again and is admitted, asked and recorded as it always is.
 * Ask when a person opens a menu, never for a row on screen. Never export this client from a shared module.
 */
export async function accessActions(
  pluginID: string,
  connection: string,
  request: ActionAccessRequest,
  signal?: AbortSignal,
): Promise<readonly ActionAccessAnswer[]> {
  signal?.throwIfAborted();
  const call = invokeAction<string>('Access', pluginID, connection, JSON.stringify(request));
  const stop = () => {
    void Promise.resolve(call.cancel()).catch(() => undefined);
  };

  signal?.addEventListener('abort', stop, { once: true });
  try {
    return decodeActionAccess(await call);
  } finally {
    signal?.removeEventListener('abort', stop);
  }
}
