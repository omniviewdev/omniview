import { Call, type CancellablePromise } from '@wailsio/runtime';
import type { ActivityRecord } from '../activity/types';
import type { Value } from '../resource/v2/domain';
import type { DeleteBatchResult } from './hostTypes';

const service = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service';

export function invokeAction<T>(
  method: 'List' | 'ListPinned' | 'Get' | 'Run' | 'Attach' | 'Cancel',
  ...args: unknown[]
): CancellablePromise<T> {
  return Call.ByName(`${service}.${method}`, ...args);
}

// Run returns only the member for the requested lane on success.
type RunResults = {
  unary: { value: Value };
  stream: { handle: string };
  tracked: { record: ActivityRecord };
  bulk: { record: ActivityRecord };
  retry: { record: ActivityRecord };
  delete: { delete: DeleteBatchResult };
  'delete-withdraw': { value: Value };
  command: { value: Value };
};

export function runAction<Lane extends keyof RunResults>(
  pluginID: string,
  lane: Lane,
  encoded: string,
): CancellablePromise<RunResults[Lane]> {
  return invokeAction('Run', pluginID, lane, encoded);
}
