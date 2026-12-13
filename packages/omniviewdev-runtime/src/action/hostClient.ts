import { projectActivityRecord } from '../activity/proposals';
import type { Value } from '../resource/v2/domain';
import { encodeActionEnvelopeJSON, encodeRequestJSON } from '../resource/v2/requestJSON';
import type {
  BulkActionRequest, ConfirmExtensionCommandRequest, DeleteBatchRequest, DeleteBatchWithdrawRequest, RetryActionRequest,
} from './hostTypes';
import { runAction, runRecordedAction, type ActionReceiptObserver } from './service';

export const runBulkAction = (pluginID: string, request: BulkActionRequest, observe?: ActionReceiptObserver) =>
  runRecordedAction(pluginID, 'bulk', encodeActionEnvelopeJSON(request, [pluginID, 'bulk']), observe);

export const retryAction = (pluginID: string, request: RetryActionRequest, observe?: ActionReceiptObserver) =>
  runRecordedAction(pluginID, 'retry', encodeActionEnvelopeJSON(request, [pluginID, 'retry']), observe);

export const runDeleteBatch = (pluginID: string, { route, targets }: DeleteBatchRequest, token: string) =>
  runAction(pluginID, 'delete', encodeRequestJSON({ route, targets, token }, [pluginID, 'delete']))
    .then(({ delete: result }) => {
      const record = projectActivityRecord(result.record);
      return record === result.record ? result : { ...result, record };
    });

function nativeDecision({ value }: { value: Value }): boolean {
  if (value.kind !== 'bool' || typeof value.value !== 'boolean') {
    throw new TypeError('Invalid native action decision.');
  }
  return value.value;
}

/** Exchange a native liveness challenge, not a consent decision. Host only. */
export const checkDeleteOrigin = (pluginID: string, { token, challenge }: { token: string; challenge: string }) =>
  runAction(pluginID, 'delete-current', encodeRequestJSON({ token, challenge }, [pluginID, 'delete-current']))
    .then(({ value }) => {
      if (value.kind !== 'string' || typeof value.value !== 'string') {
        throw new TypeError('Invalid native delete origin challenge.');
      }
      return value.value;
    });

/** Withdraw a pending approval without cancelling observation of the original deletion. */
export const withdrawDeleteBatch = (pluginID: string, request: DeleteBatchWithdrawRequest) =>
  runAction(pluginID, 'delete-withdraw', encodeRequestJSON(request, [pluginID, 'delete-withdraw']))
    .then(nativeDecision);

/** Ask the native broker for the live command demand. Never submit an approval. */
export const confirmExtensionCommand = (pluginID: string, request: ConfirmExtensionCommandRequest) =>
  runAction(pluginID, 'command', encodeRequestJSON(request, [pluginID, 'command']))
    .then(nativeDecision);
