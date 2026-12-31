import { parseAppError } from '../errors/parseAppError';
import type { AppError } from '../errors/types';
import type { Value } from '../resource/v2/domain';
import type { Approval } from '../action/hostTypes';
import {
  callPageApply,
  callPageRun,
  type CallActionOptions,
  type PageApplyHooks,
} from './callAction';

/** What a page's `runAction` asks for. The same shape as `callAction`'s: the plugin whose backend runs the action, the request, and a signal that stops the call. */
export type RunActionOptions = CallActionOptions & {
  /**
   * The person pressed the button of the plugin's own review sheet, which showed what the run does: that press is their yes, and no second question is put for it. The window takes it only from the page in front;
   * the host's own rules still ask where they must.
   */
  readonly reviewed?: boolean | undefined;
};

/**
 * What came of a `runAction`. It is one of four, and a page reads it by `status`.
 *
 * - `ok`: the action ran, and `value` is what it answered. With `activityId` the action is a streaming one and has only started: the plugin accepted it, `value` is null, and the run goes on whatever becomes
 *   of the page. It has not succeeded. The same request, asked again while the run goes on, is answered with the same run and starts nothing. `activityId` is its record in Activity, which ends as the plugin says.
 * - `unchanged` on an `error` or a `cancelled` is the host's word that nothing was changed: it was not sent, or the plugin's answer settles it. Without it the action may have had an effect, whatever `code` is.
 * - `error`: the action was asked for and did not succeed. `code` is the host's class for the failure (`NOT_FOUND`, `CONFLICT`, `TIMEOUT`…) and `message` is the host's public sentence for it. A run that was
 *   sent may have changed something before it failed: only `unchanged` says that it did not. `CONFIRMATION_UNAVAILABLE` always has it: the host needed the person's confirmation and could not ask for it, so no write
 *   was sent (a plugin that answers a dry run may have received the input as one). It is not a `denied`, since nobody said no, and only the host raises it. `ENDING` has it too: Omniview, the plugin or the connection was ending, so nothing was sent. `fields` is there when the page's plugin named what is wrong with the input of its own action: a JSON
 *   Pointer into the action's input and one sentence the plugin wrote for each, at most 32. Show a sentence as text, attributed to the plugin. The apply has no `fields`.
 * - `cancelled`: the page's signal stopped the call, or the host cancelled it. The signal asks a streaming action to stop only until its plugin accepted it: a run that was accepted at that moment goes on, and Activity shows it. The same request is then answered with that run, once also within 30 seconds after its end.
 * - `denied`: the action was not sent. The person declined the confirmation, or let it expire, or the host's rules refused the request before it was sent (an action that is not
 *   of the page's own plugin, an action of the host other than the apply, an apply of a record the page on screen does not show, a target that is not a resource, a permission the host refused), or the
 *   window withdrew an apply because the page on screen changed while it waited. That last one has `withdrawn`: nobody declined anything, and a page says so. A refusal of class FORBIDDEN before anything was
 *   sent, by a rule or for a permission, has `code: 'FORBIDDEN'`: nobody was asked, and a page says that the person may not do it.
 *   Where the login of the connection was not accepted before anything was sent, it has `code: 'UNAUTHORIZED'`: that is no answer of the person, who may have approved it, and a page says that they have to sign in. The others it cannot tell apart, and is not meant to. A decline is remembered for a short time: the same request is `denied` again without asking the person, and so is every request of the action after three of them were declined, or of the plugin after six.
 *   Such an answer has `code: 'PAUSED'` and `retryAfterSeconds`: show `Paused` with the time that is left, since the press looks dead otherwise.
 */
export type ActionOutcome =
  | { readonly status: 'ok'; readonly value: Value; readonly activityId?: string }
  | {
      readonly status: 'error';
      readonly code: string;
      readonly message: string;
      readonly fields?: Readonly<Record<string, string>>;
      readonly unchanged?: true;
    }
  | { readonly status: 'cancelled'; readonly unchanged?: true }
  | {
      readonly status: 'denied';
      readonly withdrawn?: true;
      readonly code?: 'PAUSED' | 'FORBIDDEN' | 'UNAUTHORIZED';
      readonly retryAfterSeconds?: number;
    };

/**
 * The outcome that a rejection of the run lane means. The host decides the classes: the person's decline or silence is `DECLINED`, and a refusal of permission before dispatch is `FORBIDDEN`
 * or `UNAUTHORIZED` with `notDispatched`. A plugin that answers FORBIDDEN after the action was sent has failed, and says so as an `error`, and so does a deadline of the host's own work, a connection that is not
 * ready and a limit.
 */
function outcomeOf(error: unknown, signal: AbortSignal | undefined): ActionOutcome {
  const problem: AppError = parseAppError(error);
  const code = problem.code;
  const settled =
    problem.notDispatched === true || problem.unchanged === true
      ? ({ unchanged: true } as const)
      : undefined;
  if (signal?.aborted === true || code === 'CANCELLED') {
    return { status: 'cancelled', ...settled };
  }

  if (
    code === 'DECLINED' ||
    (problem.notDispatched === true && (code === 'FORBIDDEN' || code === 'UNAUTHORIZED'))
  ) {
    const { retryAfterSeconds } = problem;
    return {
      status: 'denied',
      ...(code === 'FORBIDDEN' || code === 'UNAUTHORIZED'
        ? { code }
        : code === 'DECLINED' && retryAfterSeconds !== undefined
          ? { code: 'PAUSED', retryAfterSeconds }
          : undefined),
    };
  }

  // The outcome holds the class, the host's public sentence of the problem and the plugin's field map and nothing else: not the request, not the answer, not the text of a transport failure.
  const { fields } = problem;
  return {
    status: 'error',
    code: code ?? problem.type,
    message: problem.detail,
    ...(fields === undefined ? undefined : { fields }),
    ...settled,
  };
}

/** `runAction` of a page's apply, as the window's loader sends it (`callPageApply`). Not exported from `ui/v2`. */
export async function runPageApply(
  input: CallActionOptions,
  hooks: PageApplyHooks,
  approval?: Approval,
): Promise<ActionOutcome> {
  try {
    return { status: 'ok', value: await callPageApply(input, hooks, approval) };
  } catch (error) {
    return outcomeOf(error, input.signal);
  }
}

/**
 * Asks the host to run one of the page's own plugin's catalog actions, on a resource, on a resource type or of the plugin itself, and answers what came of it (`ActionOutcome`). It never rejects for a failure of the call.
 *
 * The page requests and the person approves. The host treats the call as a run that the window started from a row menu: it admits and validates the target and applies its policy. When the action is
 * destructive, or its descriptor declares a confirmation, the person is asked in the native window; an action that needs neither runs without a question, as it does from a row menu. A write is
 * recorded in the activity feed as it is for a person's press. A preview is a separate request that this call does not make. The page cannot approve for the person, pass a flag that skips a
 * question or run an action of another plugin. It names no action of the host but one: the apply, `omniview/resource.apply.v1`, of the record the page on screen published as its instance, in the
 * connection it is read in, at the incarnation it read. The window reads the request once, as own data, and sends the request it builds from its own record and a copy of the document. When the page on
 * screen changes before the send, nothing is sent and the page reads `denied`; after it, the window asks the host to withdraw the question, and the page reads `denied` only when the host withdrew it, and the
 * apply's own outcome when the person had said yes. The person is always asked, with the list of changes. The stable build refuses the apply.
 *
 * It takes an instance or a type target, or none with an empty connection for an action of the plugin itself (`PluginActionRequest`): the question then names the plugin and no connection. A finite action answers when it ended, a streaming one that changes something when its plugin accepted it; a streaming read is an `error` of class `UNSUPPORTED`. A page that is given another plugin's id answers `denied`. The host holds each window to a small number of runs that wait for their answer, and
 * answers a run past it, or one that finds the person's confirmation line full, with an `error` of class `RESOURCE_LIMIT`.
 *
 * The page shares its window's JavaScript realm, so this is a narrowed call that the host sanctions, not a security boundary: code in the page can call the host's bindings without it. What the host decides for
 * the person (the question, and the record) it decides on its side of the call.
 *
 * `callAction` is the quiet lane for reads: it rejects instead of answering an outcome, and the host refuses an action that is not a read on it. A page runs a write with `runAction`.
 */
export async function runAction(input: RunActionOptions): Promise<ActionOutcome> {
  return pageRun(input);
}

/** `runAction` of the page in front, for the window's loader alone (not exported from `ui/v2`): a question of the host's is put by `approval`, in the window. */
export function runFrontAction(
  input: CallActionOptions,
  approval: Approval,
): Promise<ActionOutcome> {
  return pageRun(input, approval);
}

async function pageRun(input: CallActionOptions, approval?: Approval): Promise<ActionOutcome> {
  try {
    const { value, activityId } = await callPageRun(input, approval);
    return { status: 'ok', value, ...(activityId === undefined ? undefined : { activityId }) };
  } catch (error) {
    return outcomeOf(error, input.signal);
  }
}
