import { projectActivityRecord } from '../activity/proposals';
import { encodeActionEnvelopeJSON, encodeRequestJSON } from '../resource/v2/requestJSON';
import type { BulkActionRequest, ConfirmExtensionCommandRequest, DeleteBatchRequest, RetryActionRequest } from './hostTypes';
import { runAction } from './service';

export const runBulkAction = (pluginID: string, request: BulkActionRequest) =>
  runAction(pluginID, 'bulk', encodeActionEnvelopeJSON(request, [pluginID, 'bulk']))
    .then(({ record }) => projectActivityRecord(record));

export const retryAction = (pluginID: string, request: RetryActionRequest) =>
  runAction(pluginID, 'retry', encodeActionEnvelopeJSON(request, [pluginID, 'retry']))
    .then(({ record }) => projectActivityRecord(record));

export const runDeleteBatch = (pluginID: string, request: DeleteBatchRequest) =>
  runAction(pluginID, 'delete', encodeRequestJSON(request, [pluginID, 'delete']))
    .then(({ delete: result }) => {
      const record = projectActivityRecord(result.record);
      return record === result.record ? result : { ...result, record };
    });

/** Ask the native broker for the live command demand. Never submit an approval. */
export const confirmExtensionCommand = (pluginID: string, request: ConfirmExtensionCommandRequest) =>
  runAction(pluginID, 'command', encodeRequestJSON(request, [pluginID, 'command']))
    .then(({ value }) => {
      if (value.kind !== 'bool' || typeof value.value !== 'boolean') {
        throw new TypeError('Invalid command confirmation result.');
      }
      return value.value;
    });
