import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { useResourceCatalog } from '../../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog';
import type { Served } from '../../../../packages/omniviewdev-runtime/src/ui/extensions/outletTests';
import type { ConnectionsStore } from '../connections';
import { servedOf } from '../servedCatalog';
import { servedWords } from './served';
import type { ExtensionsStore } from './store';

// The catalogs of the open connections, for the types that a plugin in development names (`served.ts`). It is loaded and mounted only while the page lists such a plugin. It opens no connection and reads no object: a catalog is the one every screen of the window shares.

type Told = (key: string, catalog: Served | undefined) => void;

function Read({ plugin, connection, id, told }: { readonly plugin: string; readonly connection: string; readonly id: string; readonly told: Told }) {
  const { data, isError } = useResourceCatalog({ pluginID: plugin, route: { connection }, enabled: true, refresh: 'whenStale', select: servedOf });
  // What was read before a read that failed is not what the connection serves now.
  const catalog = isError ? undefined : data;
  useEffect(() => {
    told(id, catalog);
  }, [told, id, catalog]);
  return null;
}

export default function ServedTypes({ store, connections }: { readonly store: ExtensionsStore; readonly connections: ConnectionsStore }) {
  const { connections: listed, loaded, failed } = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  const { asks } = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const [catalogs, setCatalogs] = useState<ReadonlyMap<string, Served | undefined>>(new Map());
  const open = useMemo(() => listed.filter(({ state }) => state === 'connected').map(({ plugin, key }) => ({ plugin, connection: key, id: JSON.stringify([plugin, key]) })), [listed]);
  const told = useCallback<Told>((key, catalog) => {
    setCatalogs(held => (held.has(key) && held.get(key) === catalog ? held : new Map(held).set(key, catalog)));
  }, []);
  useEffect(() => {
    store.setServed(servedWords(asks, open.map(({ plugin, id }) => ({ plugin, catalog: catalogs.get(id) })), loaded && !failed));
  }, [store, asks, open, catalogs, loaded, failed]);
  return open.map(({ plugin, connection, id }) => <Read key={id} plugin={plugin} connection={connection} id={id} told={told} />);
}
