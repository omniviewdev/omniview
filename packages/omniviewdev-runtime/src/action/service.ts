import { Call, type CancellablePromise } from '@wailsio/runtime';
import { projectActivityRecord } from '../activity/proposals';
import type { ActivityRecord } from '../activity/types';
import type { Value } from '../resource/v2/domain';
import type { ActionAnswer, DeleteBatchResult } from './hostTypes';

const service = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service';

export function invokeAction<T>(
  method: 'List' | 'ListPinned' | 'ListHost' | 'Get' | 'Run' | 'Preview' | 'Access' | 'Attach' | 'Cancel',
  ...args: unknown[]
): CancellablePromise<T> {
  return Call.ByName(`${service}.${method}`, ...args);
}

// Run returns only the member for the requested lane on success.
type RunResults = {
  unary: { value: Value };
  chosen: { value: Value };
  read: { value: Value };
  run: ActionAnswer;
  stream: { handle: string };
  tracked: { record: ActivityRecord };
  bulk: { record: ActivityRecord };
  retry: { record: ActivityRecord };
  apply: { record: ActivityRecord };
  host: { record: ActivityRecord };
  delete: { delete: DeleteBatchResult };
  'delete-current': { value: Value };
  'delete-withdraw': { value: Value };
  'run-withdraw': { value: Value };
  command: { value: Value };
};

export function runAction<Lane extends keyof RunResults>(
  pluginID: string,
  lane: Lane,
  encoded: string,
): CancellablePromise<RunResults[Lane]> {
  return invokeAction('Run', pluginID, lane, encoded);
}

export type ActionReceiptObserver = (record: ActivityRecord) => void;

/** Observe admission in the raw Wails reaction, before the projected promise settles. */
export function runRecordedAction(
  pluginID: string, lane: 'tracked' | 'bulk' | 'retry', encoded: string, observe?: ActionReceiptObserver,
): CancellablePromise<ActivityRecord> {
  return runAction(pluginID, lane, encoded).then(({ record }) => {
    const receipt = projectActivityRecord(record);
    observe?.(receipt);
    return receipt;
  });
}
