import { parseAppError } from '../errors/parseAppError';
import type { AppError } from '../errors/types';
import type { Value } from '../resource/v2/domain';
import { callPageRun, type CallActionOptions } from './callAction';

/** What a page's `runAction` asks for. The same shape as `callAction`'s: the plugin whose backend runs the action, the request, and a signal that stops the call. */
export type RunActionOptions = CallActionOptions;

/**
 * What came of a `runAction`. It is one of four, and a page reads it by `status`.
 *
 * - `ok`: the action ran, and `value` is what it answered.
 * - `error`: the action was asked for and did not succeed. `code` is the host's class for the failure (`NOT_FOUND`, `CONFLICT`, `TIMEOUT`…) and `message` is the host's public sentence for it. A run that was
 *   sent may have changed something before it failed: the outcome does not say that the action did not run.
 * - `cancelled`: the page's signal stopped the call, or the host cancelled it.
 * - `denied`: the action did not run because it was not approved. The person declined the confirmation, or let it expire, or the host's rules refused the request before it was sent (an action that is not
 *   of the page's own plugin, an action of the host, a target that is not a resource). A page cannot tell these apart, and is not meant to.
 */
export type ActionOutcome =
  | { readonly status: 'ok'; readonly value: Value }
  | { readonly status: 'error'; readonly code: string; readonly message: string }
  | { readonly status: 'cancelled' }
  | { readonly status: 'denied' };

/**
 * The outcome that a rejection of the run lane means. A refusal is `denied` only when the host says the call never reached the plugin: a plugin that answers FORBIDDEN or TIMEOUT after the action was sent
 * has failed, and says so as an `error`. The person's decline is the one class that is a denial wherever it is raised.
 */
function outcomeOf(error: unknown, signal: AbortSignal | undefined): ActionOutcome {
  const problem: AppError = parseAppError(error);
  const code = problem.code;
  if (signal?.aborted === true || code === 'CANCELLED') {
    return { status: 'cancelled' };
  }

  if (code === 'DECLINED' || (problem.notDispatched === true && (code === 'FORBIDDEN' || code === 'TIMEOUT'))) {
    return { status: 'denied' };
  }

  // The outcome holds the class and the host's public sentence of the problem and nothing else: not the request, not the answer, not the text of a transport failure.
  return { status: 'error', code: code ?? problem.type, message: problem.detail };
}

/**
 * Asks the host to run one of the page's own plugin's catalog actions on a resource or a resource type, and answers what came of it (`ActionOutcome`). It never rejects for a failure of the call.
 *
 * The page requests and the person approves. The host treats the call as a run that the window started from a row menu: it admits and validates the target, applies its policy, shows the action's preview
 * where the descriptor declares one, asks for the confirmation that a write or a destructive action needs in the native window and for the consent that a plugin's action needs, and records the run in
 * the activity feed as it does for a person's press. The page cannot approve for the person, pass a flag that skips a question, name an action of the host or run an action of another plugin.
 *
 * It takes an instance or a type target and a finite action. A page that is given another plugin's id answers `denied`. The host holds each window to a small number of runs in flight, and
 * answers a run past it with an `error` of class `RESOURCE_LIMIT`.
 *
 * The page shares its window's JavaScript realm, so this is a narrowed call that the host sanctions, not a security boundary: code in the page can call the host's bindings without it. What the host decides for
 * the person (the question, and the record) it decides on its side of the call.
 *
 * `callAction` stays the quiet lane for reads: it rejects, and it refuses an action that changes anything. Use `runAction` to run one that does.
 */
export async function runAction(input: RunActionOptions): Promise<ActionOutcome> {
  try {
    return { status: 'ok', value: await callPageRun(input) };
  } catch (error) {
    return outcomeOf(error, input.signal);
  }
}
