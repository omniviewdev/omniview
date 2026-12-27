/**
 * Who is told of a connection whose server answers again under an entry that stayed connected (connectionReadiness). Its generation does not change, so what failed meanwhile, or is read
 * only once, is not read again by itself.
 */
type Returned = (pluginID: string, connectionID: string) => void;
const listeners = new Set<Returned>();
const counts = new Map<string, number>();

/** How often the server of a connection has answered again: what was asked before the last time and failed is told from what was asked since. */
export const connectionReturns = (pluginID: string, connectionID: string): number => counts.get(JSON.stringify([pluginID, connectionID])) ?? 0;

export function onConnectionReturned(listener: Returned): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function tellConnectionReturned(pluginID: string, connectionID: string): void {
  queueMicrotask(() => {
    counts.set(JSON.stringify([pluginID, connectionID]), connectionReturns(pluginID, connectionID) + 1);
    for (const listener of listeners) listener(pluginID, connectionID);
  });
}
