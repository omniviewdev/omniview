import { parseAppError } from '../errors/parseAppError';
import type { AccessRoute, ResourceReference, Value } from '../resource/v2/domain';
import { encodeRequestJSON } from '../resource/v2/requestJSON';
import { withHostActionConnectionReady } from '../ui/callAction';
import { invokeAction } from './service';

/** One edit of one object, as the host's apply lane takes it: the object by its identity and the incarnation that was read, and the input `{object, expectedRevision}`. */
export interface ApplyRequest {
  readonly route: AccessRoute;
  readonly reference: ResourceReference;
  readonly input: Value;
}

/**
 * What came of an apply. `ok` alone says the object was written. `refused`, `denied` and a `cancelled` that was not `sent` wrote nothing. After a send, a failure that is not a conflict does not say whether the
 * plugin wrote (`unknown`), and neither does a `cancelled` that was `sent`. Every message is the host's own sentence or a fixed one here.
 */
export type ApplyOutcome =
  | { readonly status: 'ok' }
  | { readonly status: 'denied' }
  | { readonly status: 'cancelled'; readonly sent: boolean }
  | { readonly status: 'conflict'; readonly message: string }
  | { readonly status: 'refused'; readonly message: string }
  | { readonly status: 'unknown'; readonly message: string };

/**
 * Run the host's `omniview/resource.apply.v1` for this window: the host reads the object, asks the person in the native window with every change, and writes it fenced by the revision. It is the one write path: nothing here calls a plugin.
 * `signal` stops the wait and cancels the host call. It sends once, and never retries. Never export this client from a shared module: a plugin page runs apply with `runAction`, on its own record.
 */
export async function applyResource(
  pluginID: string,
  request: ApplyRequest,
  signal: AbortSignal,
): Promise<ApplyOutcome> {
  if (signal.aborted) {
    return { status: 'cancelled', sent: false };
  }

  const encoded = encodeRequestJSON(request, [pluginID, 'apply']);
  let sent = false;
  let answered = false;
  let cancel: (() => unknown) | undefined;
  const work = withHostActionConnectionReady(pluginID, request.route, async () => {
    signal.throwIfAborted();
    // The asking way: this window's own save is written with no window. Where the host does ask, it asks in a window of its own and answers when that one did.
    const call = invokeAction('RunAsking', pluginID, 'apply', encoded);
    sent = true;
    cancel = () => call.cancel();
    await call;
    answered = true;
  });

  const { promise, resolve } = Promise.withResolvers<ApplyOutcome>();
  const stop = () => {
    resolve({ status: 'cancelled', sent });
    void Promise.resolve(cancel?.()).catch(() => undefined);
  };

  signal.addEventListener('abort', stop, { once: true });
  void work
    .then(
      () => {
        resolve({ status: 'ok' });
      },
      (cause: unknown) => {
        // The fence that follows a finished call can fail after the host answered: the write is done.
        resolve(answered ? { status: 'ok' } : outcomeOf(cause, sent));
      },
    )
    .finally(() => {
      signal.removeEventListener('abort', stop);
    });
  return promise;
}

function outcomeOf(cause: unknown, sent: boolean): ApplyOutcome {
  // Before the send, what fails is the window's own: a readiness failure can carry a sentence a connection's provider wrote, so none of it is said.
  if (!sent) {
    return { status: 'refused', message: 'The connection is not ready.' };
  }

  const { code, detail, notDispatched } = parseAppError(cause);
  if (code === 'DECLINED') {
    return { status: 'denied' };
  }

  if (code === 'CONFLICT') {
    return { status: 'conflict', message: detail };
  }

  if (code === 'CANCELLED') {
    return { status: 'cancelled', sent: notDispatched !== true };
  }

  return { status: notDispatched === true ? 'refused' : 'unknown', message: detail };
}
