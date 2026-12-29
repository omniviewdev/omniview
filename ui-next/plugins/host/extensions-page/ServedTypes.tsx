import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import * as ResourceVisuals from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/derived/resourcevisuals';
import { useResourceCatalog } from '../../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog';
import type { Served } from '../../../../packages/omniviewdev-runtime/src/ui/extensions/outletTests';
import type { TabsStore } from '../../../shell';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import { servedOf } from '../extensions/servedCatalog';
import type { LabelAsk } from './model';
import { labelWords, servedWords } from './served';
import type { ExtensionsStore } from './store';

// The catalogs of the open connections, for the types that a plugin in development names (`served.ts`). It is loaded and mounted only while the page lists such a plugin. It opens no connection and reads no object: a catalog is the one every screen of the window shares.

type Told = (key: string, catalog: Served | undefined) => void;

/** Reads the catalog of one open connection and tells what it serves, under `id`. */
export function ReadCatalog({
  plugin,
  connection,
  id,
  told,
}: {
  readonly plugin: string;
  readonly connection: string;
  readonly id: string;
  readonly told: Told;
}) {
  const { data, isError } = useResourceCatalog({
    pluginID: plugin,
    route: { connection },
    enabled: true,
    refresh: 'whenStale',
    select: servedOf,
  });
  // What was read before a read that failed is not what the connection serves now.
  const catalog = isError ? undefined : data;
  useEffect(() => {
    told(id, catalog);
  }, [told, id, catalog]);
  return null;
}

export default function ServedTypes({
  store,
  connections,
  tabs,
  tabId,
}: {
  readonly store: ExtensionsStore;
  readonly connections: ConnectionsStore;
  readonly tabs: TabsStore;
  readonly tabId: string;
}) {
  const shown = useSyncExternalStore(tabs.subscribe, () => tabs.getSnapshot().active === tabId);
  const {
    connections: listed,
    loaded,
    failed,
  } = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  const { asks, labelAsks } = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const [catalogs, setCatalogs] = useState<ReadonlyMap<string, Served | undefined>>(new Map());
  const open = useMemo(
    () =>
      listed
        .filter(({ state }) => state === 'connected')
        .map(({ plugin, key }) => ({ plugin, connection: key, id: JSON.stringify([plugin, key]) })),
    [listed],
  );
  const told = useCallback<Told>((key, catalog) => {
    setCatalogs((held) =>
      held.has(key) && held.get(key) === catalog ? held : new Map(held).set(key, catalog),
    );
  }, []);
  // The host counts what the window lists now: asked again when a connection or what one serves changes, and when the page is shown again, since what is listed changes while a person is elsewhere. A count that was not answered says nothing.
  const [counts, setCounts] = useState<{
    readonly of: readonly LabelAsk[];
    readonly values: Awaited<ReturnType<typeof ResourceVisuals.LabelUse>>;
  }>();
  useEffect(() => {
    let current = true;
    if (shown && labelAsks.length > 0) {
      ResourceVisuals.LabelUse(
        labelAsks.slice(0, 64).map(({ label, types }) => ({ label, types: types.slice(0, 64) })),
      ).then(
        (next) => {
          if (current) {
            setCounts({ of: labelAsks, values: next });
          }
        },
        () => {
          if (current) {
            setCounts(undefined);
          }
        },
      );
    }

    return () => {
      current = false;
    };
  }, [labelAsks, open, catalogs, shown]);
  useEffect(() => {
    store.setServed(
      new Map([
        ...servedWords(
          asks,
          open.map(({ plugin, id }) => ({ plugin, catalog: catalogs.get(id) })),
          loaded && !failed,
        ),
        ...labelWords(labelAsks, (counts?.of === labelAsks ? counts.values : null) ?? []),
      ]),
    );
  }, [store, asks, labelAsks, counts, open, catalogs, loaded, failed]);
  return open.map(({ plugin, connection, id }) => (
    <ReadCatalog key={id} plugin={plugin} connection={connection} id={id} told={told} />
  ));
}
