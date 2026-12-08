import type { AccessRoute, Catalog as ResourceCatalog } from '@omniviewdev/runtime/models';
import { cancellable, type Cancellable } from './core/lane';
import type { KindsPort } from './core/types';

// The names of the kinds of a connection, as its plugin gives them in its catalog: the history names a kind by its type token, and the page says it as the plugin does.

/** What the page asks of the connection's plugin: the runtime's `ResourceClient`. */
export type KindsClient = {
  readonly catalog: (plugin: string, route: AccessRoute) => Cancellable<ResourceCatalog>;
};

export function createKindsPort(client: KindsClient): KindsPort {
  return (plugin, connection) => {
    const call = client.catalog(plugin, { connection });
    return cancellable(
      Promise.resolve(call).then(({ types }): ReadonlyMap<string, string> => new Map(types.map((entry) => [entry.type, entry.displayName === '' ? entry.type : entry.displayName]))),
      () => {
        call.cancel();
      },
    );
  };
}
