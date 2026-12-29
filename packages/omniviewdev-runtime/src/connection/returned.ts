import { addListener } from '../listen';

/**
 * Who is told of a connection whose server answers again under an entry that stayed connected (connectionReadiness). Its generation does not change, so what failed meanwhile, or is read
 * only once, is not read again by itself.
 */
type Returned = (pluginID: string, connectionID: string) => void;
const listeners = new Set<Returned>();

export function onConnectionReturned(listener: Returned): () => void {
  return addListener(listeners, listener);
}

export function tellConnectionReturned(pluginID: string, connectionID: string): void {
  queueMicrotask(() => {
    for (const listener of listeners) listener(pluginID, connectionID);
  });
}
