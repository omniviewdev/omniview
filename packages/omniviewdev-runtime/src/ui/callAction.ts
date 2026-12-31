import type { CancellablePromise } from '@wailsio/runtime';
import type { ActionAnswer, Approval, HostActionRequest } from '../action/hostTypes';
import { AnsweredAction, type ActionLane } from '../action/native';
import { runAction } from '../action/service';
import {
  watchActionConnectionReadiness,
  withActionConnectionReady,
} from '../connection/connectionReadiness';
import { parseAppError } from '../errors/parseAppError';
import { ErrorTypes, type AppError } from '../errors/types';
import type { AccessRoute, ActionRequest, PluginActionRequest, Value } from '../resource/v2/domain';
import {
  encodeResourceActionRequestJSON,
  ResourceActionTargetError,
} from '../resource/v2/requestJSON';

export interface CallActionOptions {
  /** The plugin whose backend runs the action. */
  pluginID: string;
  /**
   * What the host's unary action takes: the connection (`route`), the action's id, its input as a `Value` (`jsonToValue` makes one), and the instance (`reference`, which carries the incarnation the plugin
   * checks) or the type (`typeTarget`) it runs on. `expectedDescriptor` is optional, as it is for the host. An action of the plugin itself names an empty connection and neither target.
   */
  request: ActionRequest | PluginActionRequest;
  /** Stops the call: it rejects with the signal's reason at once, cancels the host call when one is in flight, and delivers nothing that arrives afterwards. */
  signal?: AbortSignal;
}

export type CallHostActionOptions = Omit<CallActionOptions, 'request'> & {
  request: HostActionRequest;
  /** Check the host's selected action once, immediately before send, after authorization and encoding. */
  current?: () => boolean;
  /** Authorize a live host demand after readiness. A refusal never sends the action. */
  authorize?: () => Promise<boolean>;
  /** The person's yes, where the host asks the window for it. Without it the host asks in its own window, or the lane never asks. */
  approval?: Approval;
};

const changed: AppError = {
  type: ErrorTypes.RESOURCE_RESET_REQUIRED,
  code: 'RESET_REQUIRED',
  status: 409,
  title: 'Connection changed',
  detail: 'The connection changed while the action was running, so its answer was not delivered.',
  recovery: 'restartQuery',
};

const staleTarget: AppError = {
  type: ErrorTypes.RESOURCE_RESET_REQUIRED,
  code: 'RESET_REQUIRED',
  status: 409,
  title: 'Action target changed',
  detail: 'The action target changed before the action was sent.',
  recovery: 'restartQuery',
};

const forbidden: AppError = {
  type: ErrorTypes.RESOURCE_FORBIDDEN,
  code: 'FORBIDDEN',
  status: 403,
  title: 'Access denied',
  detail: 'The operation is not permitted.',
  recovery: 'none',
};

/** The one shape a rejection has: an `Error` that holds the host's public problem and nothing else. `parseAppError` reads it back, as it reads a rejection of any other call. */
export function rejection(problem: AppError): Error {
  const raised = Object.assign(new Error(problem.detail), problem);
  raisedHere.add(raised);
  return raised;
}

/** The rejections that this file made itself, as against what a check it waited on threw. */
const raisedHere = new WeakSet<Error>();

/**
 * What a page's run says of a failure before its action was sent. Everything on that side is the host's refusal and says so (`notDispatched`). A readiness failure carries a
 * sentence that a connection's provider may have written (`ConnectionStatus.error` and `details`), so a run says the class's own fixed sentence and nothing the provider wrote.
 */
function beforeSending(cause: unknown, ready: boolean): AppError {
  if (cause instanceof ResourceActionTargetError) {
    return { ...forbidden, notDispatched: true };
  }

  const problem = parseAppError(cause);
  // Once the readiness wait has ended, what fails is the call's own (its encoding, its fence, its caller): the generic public problem it already is.
  if (ready || problem.code === 'CANCELLED' || (cause instanceof Error && raisedHere.has(cause))) {
    return { ...problem, notDispatched: true };
  }

  const refusal =
    problem.code === 'FORBIDDEN' ||
    problem.code === 'UNAUTHORIZED' ||
    problem.code === 'NOT_FOUND' ||
    problem.code === 'CONNECTION_ERROR'
      ? problem.code
      : 'UNAVAILABLE';
  const sentence =
    refusal === 'NOT_FOUND'
      ? 'The connection was not found.'
      : refusal === 'CONNECTION_ERROR'
        ? 'The connection is not connected.'
        : 'The connection is not ready.';
  return {
    ...parseAppError({ code: refusal, title: 'Connection not ready', message: sentence }),
    notDispatched: true,
  };
}

/**
 * Runs one action of a plugin's backend and answers its value to the caller, and to nothing else (B-34).
 *
 * The answer is not kept in the query client (a mutation would leave it in the cache after the component that asked has gone),
 * nothing is invalidated afterwards (a page that wants fresh data asks for it), and the caller shows failures instead of the runtime raising a notification. The host leaves quiet reads out of activity
 * and applies its activity policy to other actions. Each call asks the host: none is shared with another, retried or remembered by the runtime. A value that must not
 * outlive the press that asked for it, such as a stored secret shown on request or a credential typed into a form, is therefore held by the component that asked and by nothing else. That depends on one guard outside this
 * file: Wails writes the arguments and the result of every binding call to its own log at the debug level, and the host never sets that level (`TestWailsApplicationsKeepPrivateDataOutOfLogs`, `internal/repolayout`, fails when it
 * does; `credential_service_types.go` gives the reason). Re-check that line of Wails (`messageprocessor_call.go`, "Binding call complete") whenever Wails is upgraded.
 *
 * An action of the plugin itself (`PluginActionRequest`) says an empty connection and names no resource and no type. Only a page that declares `scope: 'plugin'` may send one: the window refuses it from any other page with FORBIDDEN. Nothing needs to be connected for it, and the plugin's handler has no client of any connection.
 *
 * Otherwise the connection must be ready. A fresh, event-tracked connected snapshot can avoid a readiness check. The call never starts the connection, sends on a changed connection, or delivers an answer that arrives after it changed. The frontend knows only the
 * changes it has heard of; the host fences the rest (the plugin's generation and the source epoch, and a success on a cancelled context is an error).
 *
 * The answer is a `Value`; `valueToJSON` reads it as JSON. A rejection is an `Error` that holds the host's public problem and nothing else (`parseAppError(error)` returns it): not the request, not the answer, not the text of a
 * transport failure, no `cause`. A failure the host did not classify says that the operation could not be completed. A rejection after the request was sent does not say that the action did not run: the wire does not name
 * the stage, and an answer that failed the host's validation or arrived on a changed connection is a rejection too. An aborted call rejects with the signal's own reason at once (`isCancelledError` reads an `AbortError` or a
 * `CancelError` as a cancellation; any other reason is read as the error it is), though a readiness check that is running goes on until it settles, and nothing is sent after it. A call that names no plugin rejects with a plain
 * `Error`: that is a mistake of the caller, not a failure of a call. A page's own copy of this function, given another plugin's id, rejects with FORBIDDEN and the generic detail: the sentence of the refusal is not kept.
 *
 * Use this caller-only lane for quiet finite reads. It runs an action that reads and no other: the host refuses an action whose descriptor says `write` or `destructive`, before anything is
 * asked or recorded, with FORBIDDEN and a sentence that says to use `runAction` (an action with no effect, or one this host does not know, is never admitted to the catalog: it answers
 * INVALID_REQUEST). That is a breaking change for a page that ran a write through this call. A read that declares a confirmation still asks the person first, as it did. The host holds the
 * questions that pages' calls put to the person to a share of its queue (at most half of it for one window), and a confirmation that the person declined is answered again as declined,
 * without a question, for a short time: the problem (`parseAppError`) then has `retryAfterSeconds`, and a page says `Paused`.
 */
export function callAction(input: CallActionOptions): Promise<Value> {
  return callOnce(input, 'read', true).then(valueOf);
}

/**
 * The page's run lane, as `runAction` (`./runAction.ts`) uses it. The host runs the action as a window's run: it asks the person in the native window when the action needs it, records a
 * change, and bounds the runs a window has in flight. A refusal before the action is sent says so (`notDispatched`) and never carries a sentence the connection's provider wrote.
 * Not exported from `ui/v2`: a page gets `runAction`, which answers an outcome and not a rejection.
 */
export function callPageRun(input: CallActionOptions, approval?: Approval): Promise<ActionAnswer> {
  return callOnce({ ...input, approval }, approval === undefined ? 'run' : 'front', true);
}

/** What the window's loader holds a page's apply to on the run lane (`ui-next/plugins/loader/pageApplyGate.ts`). */
export type PageApplyHooks = {
  /** Checked once, immediately before send, after readiness and encoding: `false` refuses the call before anything is sent. */
  readonly current: () => boolean;
  /** Told when the request is handed to the host: from then on only the host can say what came of it. */
  readonly sent: () => void;
};

/**
 * A page's apply of the host's `omniview/resource.apply.v1`, as the window's loader sends it: `callPageRun`, with the window's check of the page on screen immediately before send and word of the send.
 * Not exported from `ui/v2`.
 */
export function callPageApply(
  input: CallActionOptions,
  hooks: PageApplyHooks,
  approval?: Approval,
): Promise<Value> {
  return callOnce(
    { ...input, approval },
    approval === undefined ? 'run' : 'front',
    true,
    hooks,
  ).then(valueOf);
}

/**
 * Withdraws the window's page apply of `request`'s resource that the person has not approved yet, on the run lane's withdrawal (`run-withdraw`), and answers whether the host withdrew it. After the person's
 * yes it withdraws nothing, and the apply answers its own outcome. Not exported from `ui/v2`.
 */
export async function withdrawPageApply(
  pluginID: string,
  request: HostActionRequest,
): Promise<boolean> {
  const { encoded } = encodeResourceActionRequestJSON(request, [pluginID, 'run-withdraw']);
  const { value } = await runAction(pluginID, 'run-withdraw', encoded);
  return value.kind === 'bool' && value.value;
}

/** Run a unary action from the host, including connection and plugin actions. */
export function callHostAction(options: CallHostActionOptions): Promise<Value> {
  return callOnce(options, 'unary', false).then(valueOf);
}

/**
 * Fence a host action around its connection, if any. If the operation obtains
 * a durable record or stream handle, capture it inside the callback: the
 * connection can change after the host replies. Authorization in `beforeDispatch`
 * is followed by a synchronous readiness check before `operation` begins.
 */
export function withHostActionConnectionReady<T>(
  pluginID: string,
  { connection }: AccessRoute,
  operation: () => Promise<T>,
  beforeDispatch?: () => Promise<void>,
): Promise<T> {
  if (connection !== '')
    return withActionConnectionReady(pluginID, connection, operation, beforeDispatch);

  // Plugin scope has no readiness to check. Defer dispatch so cancellation can be armed first.
  return beforeDispatch
    ? Promise.resolve().then(beforeDispatch).then(operation)
    : Promise.resolve().then(operation);
}

/** Retain the current readiness generation while the host observes a result. */
export function watchHostActionReadiness(
  pluginID: string,
  { connection }: AccessRoute,
  invalidated: () => void,
): () => void {
  return connection === ''
    ? () => {}
    : watchActionConnectionReadiness(pluginID, connection, invalidated);
}

function requireCurrent(
  signal: AbortSignal | undefined,
  current: (() => boolean) | undefined,
): void {
  if (current && !current()) throw rejection(staleTarget);
  signal?.throwIfAborted();
}

const valueOf = ({ value }: ActionAnswer): Value => value;

async function callOnce(
  { pluginID, request, signal, current, authorize, approval }: CallHostActionOptions,
  lane: ActionLane,
  resourceOnly: boolean,
  page?: PageApplyHooks,
): Promise<ActionAnswer> {
  if (pluginID === '') {
    throw new Error('callAction needs the plugin whose action it runs.');
  }

  signal?.throwIfAborted();
  // The connection that is checked is the connection that is asked: a caller that changes its object while the check runs changes neither.
  const { connection } = request.route;
  const sent: HostActionRequest = { ...request, route: { connection } };
  // A page's request on a resource or a type that lost its connection is not one of the plugin itself, and neither is an apply.
  const isOfPlugin =
    connection === '' &&
    page === undefined &&
    sent.reference === undefined &&
    sent.typeTarget === undefined;
  if (resourceOnly && !isOfPlugin && (typeof connection !== 'string' || connection === ''))
    throw rejection({ ...forbidden, notDispatched: true });
  let running: CancellablePromise<ActionAnswer> | undefined;
  let answered = false;
  const currentTarget = resourceOnly ? page?.current : current;
  const beforeDispatch =
    resourceOnly || authorize === undefined
      ? undefined
      : async () => {
          signal?.throwIfAborted();
          if (!(await authorize())) throw rejection(forbidden);
        };
  const beforeSend =
    signal || currentTarget
      ? () => {
          requireCurrent(signal, currentTarget);
          page?.sent();
        }
      : undefined;
  let ready = false;
  let sending = false;
  const dispatch = async (): Promise<ActionAnswer> => {
    ready = true;
    signal?.throwIfAborted();
    // Untyped callers of the curated entry cannot send an action of a connection.
    running = AnsweredAction(
      pluginID,
      sent,
      resourceOnly && !isOfPlugin,
      beforeSend,
      lane,
      approval,
    );
    sending = true;
    const answer = await running;
    answered = true;
    if (answer.activityId !== undefined) goesOn = answer;
    return answer;
  };
  let goesOn: ActionAnswer | undefined;
  const work = (async (): Promise<ActionAnswer> => {
    try {
      // An action that borrows a connection runs on one of its owner's: that is the one to be ready. A page cannot run one.
      const readyIn = (!resourceOnly && sent.expectedDescriptor?.connectionOwner) || pluginID;
      return await withHostActionConnectionReady(readyIn, sent.route, dispatch, beforeDispatch);
    } catch (cause) {
      // A run that goes on is told whatever became of the connection: a page that read an error would start it again.
      if (goesOn) return goesOn;
      // Only the fence that follows a finished call can fail after it answered: the answer is dropped with it.
      if (answered) throw rejection(changed);
      if ((lane === 'run' || lane === 'front') && !sending)
        throw rejection(beforeSending(cause, ready));
      throw rejection(
        cause instanceof ResourceActionTargetError ? forbidden : parseAppError(cause),
      );
    }
  })();
  if (signal === undefined) {
    return work;
  }

  return new Promise<ActionAnswer>((resolve, reject) => {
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
