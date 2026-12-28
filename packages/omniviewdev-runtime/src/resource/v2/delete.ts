import type { CancellablePromise } from '@wailsio/runtime';
import { runDeleteBatch, withdrawDeleteBatch } from '../../action/hostClient';
import type { Approval, DeleteBatchRequest, DeleteBatchResult } from '../../action/hostTypes';
import {
  watchActionConnectionReadiness,
  withConnectionReady,
} from '../../connection/connectionReadiness';
import { parseAppError } from '../../errors/parseAppError';
import { ErrorTypes, type AppError } from '../../errors/types';
import { addressKey } from './addressKey';

export const MAX_RESOURCE_DELETE_TARGETS = 50;

const WITHDRAW_RETRY_MS = 500;
const WITHDRAW_ATTEMPTS = 3;
const AUXILIARY_REPLY_MS = 3_000;
// Allow 30s for admission, two 600s native execution budgets, and 10s for the receipt.
const RECEIPT_WAIT_MS = 1_240_000;
const RECEIPT_TIMEOUT: AppError = {
  type: ErrorTypes.RESOURCE_TIMEOUT,
  code: 'TIMEOUT',
  status: 408,
  title: 'Deletion outcome unknown',
  detail:
    'The host did not return a deletion receipt. Check Activity and refresh the affected resources before trying again.',
  recovery: 'none',
};
const STALE: AppError = {
  type: ErrorTypes.RESOURCE_RESET_REQUIRED,
  code: 'RESET_REQUIRED',
  status: 409,
  title: 'Delete target changed',
  detail: 'The resources are no longer available for deletion. Refresh and select them again.',
  recovery: 'restartQuery',
  notDispatched: true,
};
// The window took its own question back: the person did not answer it, and is told so.
const CLOSED: AppError = {
  ...STALE,
  title: 'Delete question closed',
  detail:
    'The page or connection changed while the delete question was open, so it was closed. Nothing was deleted.',
};

function rejectBatch(error: AppError): never {
  throw Object.assign(new Error(error.detail), error);
}

function invalidBatch(detail: string): never {
  return rejectBatch({
    type: ErrorTypes.VALIDATION,
    code: 'INVALID_REQUEST',
    status: 400,
    title: 'Invalid delete targets',
    detail,
    recovery: 'correctRequest',
    notDispatched: true,
  });
}

function cancelTransport(call: Pick<CancellablePromise<unknown>, 'cancel'>): void {
  // Cancellation settles the local observation immediately. The separate cleanup reply must not hold the window.
  void call.cancel().catch(() => undefined);
}

/** A control request has its own lifetime. Its reply can never settle the Delete. */
function observeAuxiliary<T>(
  send: () => CancellablePromise<T>,
  settled: (value: T | undefined) => void,
): (() => void) | undefined {
  let reply: CancellablePromise<T>;
  try {
    reply = send();
  } catch {
    settled(undefined);
    return;
  }

  const stop = () => {
    if (deadline === undefined) return false;
    clearTimeout(deadline);
    deadline = undefined;
    return true;
  };
  let deadline: ReturnType<typeof setTimeout> | undefined = setTimeout(() => {
    if (!stop()) return;
    cancelTransport(reply);
    settled(undefined);
  }, AUXILIARY_REPLY_MS);
  const finish = (value?: T) => {
    if (stop()) settled(value);
  };
  void reply.then(finish, () => {
    finish();
  });
  return () => {
    if (stop()) cancelTransport(reply);
  };
}

function withdrawApproval(pluginID: string, token: string): () => void {
  let attemptsLeft = WITHDRAW_ATTEMPTS;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let stopRequest: (() => void) | undefined;
  const request = { token };
  const send = () => {
    retry = undefined;
    attemptsLeft--;
    stopRequest = observeAuxiliary(
      () => withdrawDeleteBatch(pluginID, request),
      (acknowledged) => {
        stopRequest = undefined;
        if (!acknowledged && attemptsLeft > 0) retry = setTimeout(send, WITHDRAW_RETRY_MS);
      },
    );
  };
  send();
  return () => {
    clearTimeout(retry);
    stopRequest?.();
  };
}

/** Send the batch and wait for its receipt. The wait is the host's alone: while a question is with the person no time counts against it. */
async function waitForReceipt(
  send: (approval: Approval | undefined) => CancellablePromise<DeleteBatchResult>,
  approval: Approval | undefined,
): Promise<DeleteBatchResult> {
  let expired = false;
  let watchdog: ReturnType<typeof setTimeout> | undefined;
  const count = () => {
    watchdog = setTimeout(() => {
      expired = true;
      cancelTransport(receipt);
    }, RECEIPT_WAIT_MS);
  };
  const receipt = send(
    approval && {
      ...approval,
      ask: async (question) => {
        clearTimeout(watchdog);
        try {
          return await approval.ask(question);
        } finally {
          count();
        }
      },
    },
  );
  count();
  try {
    return await receipt;
  } catch (cause) {
    if (expired) rejectBatch(RECEIPT_TIMEOUT);
    throw cause;
  } finally {
    clearTimeout(watchdog);
  }
}

/** Submit one batch of exact incarnations. Withdraw admission without discarding the original receipt. */
export async function executeResourceDelete({
  pluginID,
  route,
  targets,
  current,
  watch,
  approval,
}: DeleteBatchRequest & {
  readonly pluginID: string;
  readonly approval?: Approval | undefined;
  readonly current: () => boolean;
  readonly watch?: ((notify: () => void) => () => void) | undefined;
}): Promise<DeleteBatchResult> {
  if (targets.length > MAX_RESOURCE_DELETE_TARGETS) {
    rejectBatch({
      type: ErrorTypes.RESOURCE_LIMIT,
      code: 'RESOURCE_LIMIT',
      status: 429,
      title: 'Too many resources',
      detail: `Select at most ${MAX_RESOURCE_DELETE_TARGETS} resources to delete.`,
      recovery: 'correctRequest',
      notDispatched: true,
    });
  }
  if (!pluginID || !route.connection || targets.length === 0) {
    invalidBatch('Select resources from a connected collection.');
  }

  const collection = targets[0].reference.address;
  const addresses = new Set<string>();
  for (const {
    reference: { address, incarnation },
  } of targets) {
    if (!incarnation) invalidBatch('Refresh and select resources with a current identity.');
    if (
      address.provider !== collection.provider ||
      address.authority !== collection.authority ||
      address.type !== collection.type
    ) {
      invalidBatch('Select resources of the same type and authority.');
    }
    // The address key compares exact addresses whatever order their scope entries are in. It is not an incarnation key. An address with no key is one the host refuses.
    const key = addressKey(address);
    if (key === undefined) invalidBatch('Refresh and select resources with a current identity.');
    if (addresses.has(key)) invalidBatch('Select each resource address only once.');
    addresses.add(key);
  }
  if (!current()) rejectBatch(STALE);

  const readiness = new AbortController();
  let withdraw: (() => void) | undefined;
  let invalidated = false;
  let lost = false;
  let submitted = false;
  let observed: DeleteBatchResult | undefined;
  const retire = () => {
    if (invalidated) return;
    invalidated = true;
    if (withdraw === undefined) readiness.abort(STALE);
    else withdraw();
  };
  const checkCurrent = () => {
    if (!invalidated && !current()) retire();
    return !invalidated;
  };
  const offOrigin = watch?.(checkCurrent);
  try {
    return await withConnectionReady(
      pluginID,
      route.connection,
      async () => {
        const offReadiness = watchActionConnectionReadiness(pluginID, route.connection, () => {
          lost = true;
          retire();
        });
        let stopAuxiliary: (() => void) | undefined;
        try {
          if (!checkCurrent()) rejectBatch(STALE);
          const token = `${Date.now()}.${crypto.randomUUID()}`;
          // A yes given after the page or connection moved sends nothing.
          const asking = approval && {
            ...approval,
            ask: async (question: Parameters<Approval['ask']>[0]) =>
              (await approval.ask(question)) && checkCurrent(),
          };
          const pending = waitForReceipt(
            (held) => runDeleteBatch(pluginID, { route, targets }, token, held),
            asking,
          );
          submitted = true;
          withdraw = () => {
            stopAuxiliary?.();
            stopAuxiliary = withdrawApproval(pluginID, token);
          };
          if (invalidated) withdraw();
          observed = await pending;
          return observed;
        } finally {
          withdraw = undefined;
          stopAuxiliary?.();
          offReadiness();
        }
      },
      { pinGeneration: true, signal: readiness.signal },
    );
  } catch (cause) {
    // Once observed, receipts survive a post-flight readiness change. A lost reply does not prove no write happened.
    if (observed !== undefined) return observed;
    const error = parseAppError(cause);
    const unsent = error.notDispatched === true || !submitted;
    // A connection that went under the delete is why nothing was sent, whatever the error under it speaks of.
    if (lost && unsent && error.code !== 'DECLINED')
      rejectBatch({
        ...CLOSED,
        title: 'Connection lost',
        detail: 'Connection lost. Nothing was sent.',
      });
    if (invalidated && error.code === 'CANCELLED' && unsent) rejectBatch(CLOSED);
    return rejectBatch(submitted ? error : { ...error, notDispatched: true });
  } finally {
    offOrigin?.();
  }
}
