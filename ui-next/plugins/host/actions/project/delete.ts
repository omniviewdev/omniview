import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import type { DeleteBatchRequest, DeleteBatchResult } from '../../../../../packages/omniviewdev-runtime/src/action/host';
import { executeResourceDelete } from '../../../../../packages/omniviewdev-runtime/src/resource/v2/delete';
import type { ActionRunner } from '../run';
import type { ActionStore } from '../store';
import { BUILTIN_DELETE_ACTION } from '../types';

const DESCRIPTOR: ActionDescriptor = Object.freeze({
  id: BUILTIN_DELETE_ACTION, label: 'Delete', description: 'Delete the selected resources.', icon: 'trash',
  scope: 'instance', effect: 'destructive', streaming: false, bulk: true,
  confirmation: Object.freeze({ title: 'Delete resources?', label: 'Delete' }),
});

export type DeleteActionHost = {
  readonly store: ActionStore;
  readonly runner: ActionRunner;
};

/** Project only a verified page request, never a plugin catalog alias or a synthetic resource. */
export async function runBuiltinDelete(
  { store, runner }: DeleteActionHost,
  pluginID: string,
  request: DeleteBatchRequest,
  current: () => boolean,
  watch: (notify: () => void) => () => void,
): Promise<DeleteBatchResult | undefined> {
  const registration = store.registerBuiltinDelete({ pluginID, route: request.route, reference: request.targets[0].reference }, DESCRIPTOR);
  if (registration === undefined) {
    return undefined;
  }

  try {
    return await runner.runDelete(registration.item, { request, current, watch, execute: executeResourceDelete });
  } finally {
    registration.release();
  }
}
