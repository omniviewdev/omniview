import { Call, CancellablePromise } from '@wailsio/runtime';
import { projectActivityRecord } from '../activity/proposals';
import type { ActivityRecord } from '../activity/types';
import { ErrorTypes } from '../errors/types';
import type { Value } from '../resource/v2/domain';
import type { CreateOutcome } from '../ui/createObject';
import type { RunEntry } from '../ui/runs';
import type { ActionAnswer, Approval, DeleteBatchResult } from './hostTypes';

const service = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service';

export function invokeAction<T>(
  method:
    | 'List'
    | 'ListPinned'
    | 'ListHost'
    | 'Get'
    | 'Run'
    | 'RunAsking'
    | 'RunApproved'
    | 'Preview'
    | 'Access'
    | 'Attach'
    | 'Cancel',
  ...args: unknown[]
): CancellablePromise<T> {
  return Call.ByName(`${service}.${method}`, ...args);
}

// Run returns only the member for the requested lane on success.
type RunResults = {
  unary: { value: Value };
  chosen: { value: Value };
  plan: { record?: ActivityRecord; message?: string; sent?: readonly string[] };
  'plan-stop': { value: Value };
  'plan-form': { value: Value };
  read: { value: Value };
  run: ActionAnswer;
  front: ActionAnswer;
  stream: { handle: string };
  tracked: { record: ActivityRecord };
  bulk: { record: ActivityRecord };
  retry: { record: ActivityRecord };
  apply: { record: ActivityRecord };
  host: { record: ActivityRecord };
  delete: { delete: DeleteBatchResult };
  'delete-withdraw': { value: Value };
  'run-withdraw': { value: Value };
  command: { value: Value };
  /** `unknown-press` answers only a create that is sent with `known`, which looks a press up. */
  create: { create: CreateOutcome | { readonly status: 'unknown-press' } };
  'create-withdraw': { value: Value };
  runs: { runs?: readonly RunEntry[] };
  'run-do': { runs?: readonly RunEntry[] };
};

/**
 * One run of a lane. With `approval`, a question the host answers in place of the run is put to the person, and their yes is sent back with the same request: what resolves is always what ran.
 */
export function runAction<Lane extends keyof RunResults>(
  pluginID: string,
  lane: Lane,
  encoded: string,
  approval?: Approval,
  /** With `approval`: hears what ran in the raw Wails reaction, before the promise settles. */
  ran?: (answer: RunResults[Lane]) => void,
): CancellablePromise<RunResults[Lane]> {
  return approval === undefined
    ? invokeAction('Run', pluginID, lane, encoded)
    : approvedRun(approval, ran, pluginID, lane, encoded);
}

/** Nothing ran: the person saw the question and did not say yes. */
const declined = () =>
  Object.assign(new Error('The request was not approved.'), {
    type: ErrorTypes.ACTION_DECLINED,
    code: 'DECLINED',
    title: 'Declined',
    status: 499,
    detail: 'The request was not approved.',
    recovery: 'none',
    notDispatched: true,
  });

function approvedRun<T>(
  { ask, reviewed }: Approval,
  ran: ((answer: T) => void) | undefined,
  ...request: [pluginID: string, lane: string, encoded: string]
): CancellablePromise<T> {
  type Answer = T & { readonly question?: Parameters<Approval['ask']>[0] | null };
  let running: CancellablePromise<Answer>;
  let cancelled = false;
  const send = (question: string | undefined) => {
    // `RunAsking` says that this window draws a question; a caller of `Run` is never answered with one.
    running =
      question === undefined
        ? invokeAction<Answer>('RunAsking', ...request)
        : invokeAction<Answer>('RunApproved', ...request, question);
    return running.then((answer) => {
      if (!answer.question) {
        ran?.(answer);
      }

      return answer;
    });
  };
  // Sent in the caller's own turn, as a run without a question is.
  const first = send(reviewed ? '' : undefined);
  const settle = async (): Promise<T> => {
    let answer = await first;
    while (answer.question) {
      const yes = await ask(answer.question);
      // A cancel takes the dialog away, which answers no: nobody declined, and the caller has its rejection already.
      if (cancelled) {
        break;
      }

      if (!yes) {
        throw declined();
      }

      answer = await send(answer.question.id);
    }

    return answer;
  };

  return new CancellablePromise<T>(
    (resolve, reject) => {
      void settle().then(resolve, reject);
    },
    async (cause) => {
      cancelled = true;
      await running.cancel(cause);
    },
  );
}

export type ActionReceiptObserver = (record: ActivityRecord) => void;

/** Observe admission in the raw Wails reaction, before the projected promise settles. */
export function runRecordedAction(
  pluginID: string,
  lane: 'tracked' | 'bulk' | 'retry',
  encoded: string,
  observe?: ActionReceiptObserver,
  approval?: Approval,
): CancellablePromise<ActivityRecord> {
  let receipt: ActivityRecord | undefined;
  const admitted = ({ record }: { readonly record: ActivityRecord }) => {
    if (receipt === undefined) {
      receipt = projectActivityRecord(record);
      observe?.(receipt);
    }

    return receipt;
  };
  return runAction(pluginID, lane, encoded, approval, admitted).then(admitted);
}
