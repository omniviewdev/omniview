import type { CancellablePromise } from '@wailsio/runtime';
import { withConnectionReady } from '../connection/connectionReadiness';
import { parseAppError } from '../errors/parseAppError';
import { ErrorTypes, type AppError } from '../errors/types';
import { Action } from '../resource/v2/client';
import type { ActionRequest, Value } from '../resource/v2/domain';

export interface CallActionOptions {
  /** The plugin whose backend runs the action. */
  pluginID: string;
  /**
   * What the host's `Action` takes: the connection (`route`), the action's id, its input as a `Value` (`jsonToValue` makes one), and the instance (`reference`, which carries the incarnation the plugin
   * checks) or the type (`typeTarget`) it runs on. `expectedDescriptor` is optional, as it is for the host.
   */
  request: ActionRequest;
  /** Stops the call: it rejects with the signal's reason at once, cancels the host call when one is in flight, and delivers nothing that arrives afterwards. */
  signal?: AbortSignal;
}

const changed: AppError = {
  type: ErrorTypes.RESOURCE_RESET_REQUIRED, code: 'RESET_REQUIRED', status: 409, title: 'Connection changed',
  detail: 'The connection changed while the action was running, so its answer was not delivered.', recovery: 'restartQuery',
};

/** The one shape a rejection has: an `Error` that holds the host's public problem and nothing else. `parseAppError` reads it back, as it reads a rejection of any other call. */
function rejection(problem: AppError): Error {
  return Object.assign(new Error(problem.detail), problem);
}

/**
 * Runs one action of a plugin's backend and answers its value to the caller, and to nothing else (B-34).
 *
 * It is the reverse of what the main entry's `useExecuteAction` does around the same host call: the answer is not kept in the query client (that hook leaves it in its mutation cache after the component that asked has gone),
 * nothing is invalidated afterwards (a page that wants fresh data asks for it), a failure raises no notification (the caller shows it, in words it chooses) and no activity record is made (the activity
 * lane is the host's `StartResourceAction`, which persists a task and publishes its result as an event). Each call asks the host: none is shared with another, retried or remembered. A value that must not
 * outlive the press that asked for it, such as a stored secret shown on request or a credential typed into a form, is therefore held by the component that asked and by nothing else. That depends on one guard outside this
 * file: Wails writes the arguments and the result of every binding call to its own log at the debug level, and the host never sets that level (`TestTheOptionsHandedToWailsSetNeitherLoggerNorLogLevel`, root package, fails when it
 * does; `credential_service_types.go` gives the reason). Re-check that line of Wails (`messageprocessor_call.go`, "Binding call complete") whenever Wails is upgraded.
 *
 * The connection must be ready. The call never starts it, and it never sends a request on a connection that changed after the call was made, nor delivers an answer that arrives after it changed. The frontend knows only the
 * changes it has heard of; the host fences the rest (the plugin's generation and the source epoch, and a success on a cancelled context is an error).
 *
 * The answer is a `Value`; `valueToJSON` reads it as JSON. A rejection is an `Error` that holds the host's public problem and nothing else (`parseAppError(error)` returns it): not the request, not the answer, not the text of a
 * transport failure, no `cause`. A failure the host did not classify says that the operation could not be completed. A rejection after the request was sent does not say that the action did not run: the wire does not name
 * the stage, and an answer that failed the host's validation or arrived on a changed connection is a rejection too. An aborted call rejects with the signal's own reason at once (`isCancelledError` reads an `AbortError` or a
 * `CancelError` as a cancellation; any other reason is read as the error it is), though a readiness check that is running goes on until it settles, and nothing is sent after it. A call that names no plugin rejects with a plain
 * `Error`: that is a mistake of the caller, not a failure of a call. A page's own copy of this function, given another plugin's id, rejects with FORBIDDEN and the generic detail: the sentence of the refusal is not kept.
 *
 * The host does not ask the person to confirm a `dangerous` action: the press that calls this is the consent, and a caller that runs one is the one that holds it.
 */
export async function callAction({ pluginID, request, signal }: CallActionOptions): Promise<Value> {
  if (pluginID === '') {
    throw new Error('callAction needs the plugin whose action it runs.');
  }

  signal?.throwIfAborted();
  // The connection that is checked is the connection that is asked: a caller that changes its object while the check runs changes neither.
  const { connection } = request.route;
  const sent: ActionRequest = { ...request, route: { connection } };
  let running: CancellablePromise<Value> | undefined;
  let answered = false;
  const work = (async (): Promise<Value> => {
    try {
      return await withConnectionReady(pluginID, connection, async () => {
        signal?.throwIfAborted();
        running = Action(pluginID, sent);
        const value = await running;
        answered = true;
        return value;
      }, { pinGeneration: true });
    } catch (cause) {
      // Only the fence that follows a finished call can fail after it answered: the answer is dropped with it.
      throw rejection(answered ? changed : parseAppError(cause));
    }
  })();
  if (signal === undefined) {
    return work;
  }

  return new Promise<Value>((resolve, reject) => {
    const stop = () => {
      reject(signal.reason);
      if (running !== undefined) {
        void Promise.resolve(running.cancel(signal.reason)).catch(() => undefined);
      }
    };

    signal.addEventListener('abort', stop, { once: true });
    work.then(resolve, reject).finally(() => {
      signal.removeEventListener('abort', stop);
    });
  });
}
