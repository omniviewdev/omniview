import { ResourceClient } from '@omniviewdev/runtime/api';
import type { ScopeValuesReader } from './values';

/**
 * The runtime's own call (`ResourceClient.ScopeValues`: the SDK's `ScopeValues(plugin, route, dimension)`, which the host makes for the plugin's backend). Needs the Wails runtime, so nothing tests it: the store's tests use a fake. An aborted
 * read is cancelled in the runtime, and its answer is not taken whichever way it ends.
 */
export const productionReader: ScopeValuesReader = async (plugin, connection, dimension, signal) => {
  const call = ResourceClient.ScopeValues(plugin, { connection }, dimension);
  signal.addEventListener(
    'abort',
    () => {
      void call.cancel();
    },
    { once: true },
  );
  return call;
};
