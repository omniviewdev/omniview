import type { QueryClient } from '@tanstack/react-query';
import * as React from 'react';
import { Open } from '../resource/v2/plugin-graph-client';
import type { ObjectBinding } from './binding';

/** What the host said a handle names: the subject of its object binding, or why it did not open. */
export type Opened = { readonly handle: string; readonly subject?: ObjectBinding['subject']; readonly error?: unknown };

/** The resource that the handle of an object binding names, for the plugin of the binding; `undefined` while the host is asked, and for a binding that has no handle. A handle is asked once. */
export function useOpenedHandle(queryClient: QueryClient, plugin: string | undefined, handle: string | undefined): Opened | undefined {
  const [held, setHeld] = React.useState<Opened>();
  React.useEffect(() => {
    if (plugin === undefined || handle === undefined) return;
    let current = true;
    queryClient.fetchQuery({ queryKey: ['omniview', 'graph-handle', plugin, handle], queryFn: async () => Open(plugin, handle), staleTime: Infinity, retry: false }).then(
      ({ route, reference }) => { if (current) setHeld({ handle, subject: { route, reference: reference! } }); },
      (error: unknown) => { if (current) setHeld({ handle, error }); },
    );
    return () => { current = false; };
  }, [queryClient, plugin, handle]);
  return held?.handle === handle ? held : undefined;
}
