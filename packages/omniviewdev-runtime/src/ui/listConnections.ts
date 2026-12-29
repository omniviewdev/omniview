import type { Connection } from '../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import { ListConnections } from '../resource/v2/client';

export interface ListConnectionsOptions {
  /** The plugin whose connections are listed. A contribution is given a copy of this entry in which it is always its own plugin, whatever is passed here. */
  plugin?: string;
}

/**
 * The connections of a plugin as its backend lists them, asked once: what `useConnections` reads, for code that is not a component (an extension command). A failure is the caller's to handle: it rejects with what the call rejected with, where the hook turns it into an empty list.
 */
export async function listConnections({ plugin }: ListConnectionsOptions = {}): Promise<
  Connection[]
> {
  if (plugin === undefined || plugin === '') {
    throw new Error('listConnections needs the plugin whose connections it lists.');
  }

  return ListConnections(plugin);
}
