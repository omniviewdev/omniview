import type {
  DeleteBatchRequest,
  DeleteBatchResult,
} from '../../../../../packages/omniviewdev-runtime/src/action/host';
import { executeResourceDelete } from '../../../../../packages/omniviewdev-runtime/src/resource/v2/delete';
import type { ActionRunner } from '../run';
import type { ActionStore } from '../store';

export type DeleteActionHost = { readonly store: ActionStore; readonly runner: ActionRunner };

/** Project only a verified page request, never a plugin catalog alias or a synthetic resource. The descriptor is the host catalog's: with no such entry nothing is run. */
export async function runBuiltinDelete(
  { store, runner }: DeleteActionHost,
  pluginID: string,
  request: DeleteBatchRequest,
  current: () => boolean,
  watch: (notify: () => void) => () => void,
  onAnswer: (yes: boolean) => void,
  many?: string,
): Promise<DeleteBatchResult | undefined> {
  const registration = store.registerBuiltinDelete({
    pluginID,
    route: request.route,
    reference: request.targets[0].reference,
  });
  if (registration === undefined) {
    return undefined;
  }

  try {
    return await runner.runDelete(registration.item, {
      request,
      current,
      watch,
      execute: executeResourceDelete,
      many,
      onAnswer,
    });
  } finally {
    registration.release();
  }
}
