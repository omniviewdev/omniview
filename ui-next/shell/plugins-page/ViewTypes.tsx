import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { Served } from '../../../packages/omniviewdev-runtime/src/ui/extensions/outletTests';
import type { View } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/views/models';
import type { ConnectionsRead } from '../../plugins/host/connections/types';
import { selectorKey } from '../../plugins/host/extensions-page/model';
import { servedWords } from '../../plugins/host/extensions-page/served';
import { ReadCatalog } from '../../plugins/host/extensions-page/ServedTypes';

/** A type that a view file names and no open connection has, with what was asked of the connections in words. */
export type Unserved = { readonly type: string; readonly words: string };

// The types that the view files of a plugin in development name, asked of its open connections as the Extensions page asks them of the types its conditions name (`served.ts`). It is loaded and mounted only on the page of such a plugin. It opens no connection and
// reads no object, and it says nothing of a type while a catalog that may hold it is not read.
export default function ViewTypes({
  connections,
  plugin,
  views,
  told,
}: {
  readonly connections: ConnectionsRead;
  readonly plugin: string;
  readonly views: readonly View[];
  readonly told: (unserved: readonly Unserved[]) => void;
}) {
  const {
    connections: listed,
    loaded,
    failed,
  } = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  const open = useMemo(
    () =>
      listed
        .filter((one) => one.plugin === plugin && one.state === 'connected')
        .map(({ key }) => key),
    [listed, plugin],
  );
  const [catalogs, setCatalogs] = useState<ReadonlyMap<string, Served | undefined>>(new Map());
  const read = useCallback((key: string, catalog: Served | undefined) => {
    setCatalogs((held) =>
      held.has(key) && held.get(key) === catalog ? held : new Map(held).set(key, catalog),
    );
  }, []);
  useEffect(() => {
    const selectors = views
      .filter((view) => view.plugin === plugin)
      .map((view) => ({ provider: view.provider, type: view.type }));
    const said = servedWords(
      selectors,
      open.map((key) => ({ plugin, catalog: catalogs.get(key) })),
      loaded && !failed,
    );
    told(
      selectors.flatMap((selector) => {
        const answer = said.get(selectorKey(selector));
        return answer?.none === true ? [{ type: selector.type, words: answer.words }] : [];
      }),
    );
  }, [views, plugin, open, catalogs, loaded, failed, told]);
  return open.map((key) => (
    <ReadCatalog key={key} plugin={plugin} connection={key} id={key} told={read} />
  ));
}
