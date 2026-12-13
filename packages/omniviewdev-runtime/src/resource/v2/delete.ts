import type { CancellablePromise } from '@wailsio/runtime';
import { runDeleteBatch, withdrawDeleteBatch } from '../../action/hostClient';
import type { DeleteBatchRequest, DeleteBatchResult } from '../../action/hostTypes';
import { watchActionConnectionReadiness, withConnectionReady } from '../../connection/connectionReadiness';
import { parseAppError } from '../../errors/parseAppError';
import { ErrorTypes, type AppError } from '../../errors/types';
import type { ResourceAddress } from './domain';

export const MAX_RESOURCE_DELETE_TARGETS = 50;

// A lost withdrawal response must not leave a stale approval pending until its full native deadline.
const WITHDRAW_WAIT_MS = 3_000;
const STALE: AppError = {
  type: ErrorTypes.RESOURCE_RESET_REQUIRED, code: 'RESET_REQUIRED', status: 409, title: 'Delete target changed',
  detail: 'The resources are no longer available for deletion. Refresh and select them again.',
  recovery: 'restartQuery', notDispatched: true,
};

function rejectBatch(error: AppError): never {
  throw Object.assign(new Error(error.detail), error);
}

function invalidBatch(detail: string): never {
  return rejectBatch({
    type: ErrorTypes.VALIDATION, code: 'INVALID_REQUEST', status: 400, title: 'Invalid delete targets',
    detail, recovery: 'correctRequest', notDispatched: true,
  });
}

/** Compare exact addresses regardless of scope entry order. This is not an incarnation key. */
export function resourceDeleteAddressKey({ provider, authority, type, scope, id }: ResourceAddress): string {
  const coordinates = scope.map(({ dimension, value }) => [dimension, value]).sort(([a], [b]) => a < b ? -1 : a > b ? 1 : 0);
  return JSON.stringify([provider, authority, type, id, coordinates]);
}

function cancelTransport(call: Pick<CancellablePromise<unknown>, 'cancel'>): void {
  // Cancellation settles the local observation immediately. The separate cleanup reply must not hold the window.
  void call.cancel().catch(() => undefined);
}

function withdrawApproval(pluginID: string, token: string, fallback: () => void): (() => void) | undefined {
  let reply: CancellablePromise<boolean>;
  try {
    reply = withdrawDeleteBatch(pluginID, { token });
  } catch {
    fallback();
    return undefined;
  }

  const deadline = setTimeout(() => { cancelTransport(reply); }, WITHDRAW_WAIT_MS);
  const settled = (acknowledged: boolean) => {
    clearTimeout(deadline);
    if (!acknowledged) fallback();
  };
  void reply.then(settled, () => { settled(false); });
  return () => {
    clearTimeout(deadline);
    cancelTransport(reply);
  };
}

/** Submit one pinned batch. Withdraw admission without discarding the original receipt. */
export async function executeResourceDelete({ pluginID, route, targets, current, watch }: DeleteBatchRequest & {
  readonly pluginID: string;
  readonly current: () => boolean;
  readonly watch?: ((notify: () => void) => () => void) | undefined;
}): Promise<DeleteBatchResult> {
  if (targets.length > MAX_RESOURCE_DELETE_TARGETS) {
    rejectBatch({
      type: ErrorTypes.RESOURCE_LIMIT, code: 'RESOURCE_LIMIT', status: 429, title: 'Too many resources',
      detail: `Select at most ${MAX_RESOURCE_DELETE_TARGETS} resources to delete.`, recovery: 'correctRequest', notDispatched: true,
    });
  }
  if (!pluginID || !route.connection || targets.length === 0) {
    invalidBatch('Select resources from a connected collection.');
  }

  const collection = targets[0].reference.address;
  const addresses = new Set<string>();
  for (const { reference: { address, incarnation }, expectedRevision } of targets) {
    if (!incarnation || !expectedRevision) invalidBatch('Refresh and select resources with a current identity and revision.');
    if (address.provider !== collection.provider || address.authority !== collection.authority || address.type !== collection.type) {
      invalidBatch('Select resources of the same type and authority.');
    }
    const key = resourceDeleteAddressKey(address);
    if (addresses.has(key)) invalidBatch('Select each resource address only once.');
    addresses.add(key);
  }
  if (!current()) rejectBatch(STALE);

  const readiness = new AbortController();
  let withdraw: (() => void) | undefined;
  let invalidated = false;
  let submitted = false;
  let observed: DeleteBatchResult | undefined;
  const retire = () => {
    if (invalidated) return;
    invalidated = true;
    if (withdraw === undefined) readiness.abort(STALE);
    else withdraw();
  };
  const offOrigin = watch?.(() => { if (!invalidated && !current()) retire(); });
  try {
    return await withConnectionReady(pluginID, route.connection, async () => {
      const offReadiness = watchActionConnectionReadiness(pluginID, route.connection, retire);
      let stopWithdrawal: (() => void) | undefined;
      try {
        if (invalidated || !current()) rejectBatch(STALE);
        const token = `${Date.now()}.${crypto.randomUUID()}`;
        const receipt = runDeleteBatch(pluginID, { route, targets }, token);
        submitted = true;
        withdraw = () => {
          stopWithdrawal = withdrawApproval(pluginID, token, () => {
            // Without a native acknowledgement we cannot leave a stale approval pending.
            if (withdraw !== undefined) cancelTransport(receipt);
          });
        };
        if (invalidated) withdraw();
        observed = await receipt;
        return observed;
      } finally {
        withdraw = undefined;
        stopWithdrawal?.();
        offReadiness();
      }
    }, { pinGeneration: true, signal: readiness.signal });
  } catch (cause) {
    // Once observed, receipts survive a post-flight readiness change. A lost reply does not prove no write happened.
    if (observed !== undefined) return observed;
    const error = parseAppError(cause);
    return rejectBatch(submitted ? error : { ...error, notDispatched: true });
  } finally {
    offOrigin?.();
  }
}
