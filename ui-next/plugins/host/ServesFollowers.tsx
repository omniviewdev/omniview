import { useCallback, useEffect, useSyncExternalStore } from 'react';
import { useResourceCatalog } from '../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog';
import type { Catalog } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import type { ExtensionAuthority } from './extensionAuthority';
import { servedNeeds, setServed } from './servedNeeds';

// The catalogs that `serves` conditions ask about: one reader for each connection that a placement needs, over the query that every screen of the window shares, so that it is read once, again when the host tells another revision
// (`presentationSignal.ts`), and never for a connection that is not open. What a connection says goes to the authority; a connection that ends, and a placement that no longer asks, takes it back.

const served = (catalog: Catalog) => ({ provider: catalog.provider, types: catalog.types.map(type => type.type), unread: catalog.unread ?? [] });

function Follow({ authority, need }: { readonly authority: ExtensionAuthority; readonly need: string }) {
  const [plugin, connection] = JSON.parse(need) as [string, string];
  const { data } = useResourceCatalog({ pluginID: plugin, route: { connection }, enabled: true, refresh: 'whenStale', select: served });
  useEffect(() => {
    setServed(authority, need, data);
  }, [authority, need, data]);
  useEffect(() => () => {
    setServed(authority, need, undefined);
  }, [authority, need]);
  return null;
}

/** A reader for each line of `servedNeeds`: nothing is read while no placement or page asks. */
export default function ServesFollowers({ authority }: { readonly authority: ExtensionAuthority }) {
  const needs = useSyncExternalStore(useCallback((notify: () => void) => authority.subscribeSlots(notify), [authority]), () => servedNeeds(authority));
  return needs === '' ? null : needs.split('\n').map(need => <Follow key={need} authority={authority} need={need} />);
}
