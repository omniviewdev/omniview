import { ResourceClient } from '@omniviewdev/runtime/api';
import type { ScopeValuesReader } from './values';

/**
 * The runtime's own call (`ResourceClient.ScopeValues`: the SDK's `ScopeValues(plugin, route, dimension)`, which the host makes for the plugin's backend). Needs the Wails runtime, so nothing tests it: the store's tests use a fake. An aborted
 * read is cancelled in the runtime (`cancelOn`), and its answer is not taken whichever way it ends. A list with no value, which Go sends as `null`, is `[]`.
 */
export const productionReader: ScopeValuesReader = async (plugin, connection, dimension, signal) => {
  // A Go nil slice arrives as null: a list with no value.
  const values = (await ResourceClient.ScopeValues(plugin, { connection }, dimension).cancelOn(signal)) as readonly string[] | null;
  return values ?? [];
};
