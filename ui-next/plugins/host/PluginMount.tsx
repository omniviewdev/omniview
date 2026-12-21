import { PluginIdentityContext } from '@omniviewdev/runtime';
import type { ReactNode } from 'react';

/**
 * The owning host view's statement of whose code is drawn below it: the plugin id of the bundle being mounted, taken from the mount and never from the plugin. `useBinding` reads it to name the plugin in a graph binding (G8 PR 5a). Each surface that
 * mounts plugin code (a page and its outlets, the sidebar and its facts, a panel session, a warm-up) wraps it in this once, so no shared component branches on a plugin. It is host narrowing, not isolation: plugin code shares the window's realm.
 */
export function PluginMount({ plugin, children }: { readonly plugin: string; readonly children: ReactNode }) {
  return <PluginIdentityContext.Provider value={plugin}>{children}</PluginIdentityContext.Provider>;
}
