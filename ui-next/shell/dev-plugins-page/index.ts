import { createDevPluginsPage } from './DevPluginsPage';
import { devPluginsClient } from './service';
import { createDevPluginsStore } from './store';

// The Dev plugins page of the host, over the real development service. `ui-next/plugins/host/PluginHost.tsx` registers it (`registerHostPage`) and the window's Problems tool reads the same store (`devPlugins`), so the window has one listener for the service's event; a test
// or a probe registers `createDevPluginsPage(createDevPluginsStore({ client }))` over the in-memory host (`testing.ts`) instead. The generated binding of the service is imported by `service.ts` alone and is not exported from here or from any module a plugin imports.
export { createDevPluginsPage, DEV_PLUGINS_PAGE, DEV_PLUGINS_ROUTE } from './DevPluginsPage';
export { createDevPluginsStore } from './store';
export type { DevPluginsSnapshot, DevPluginsStore } from './store';
export type { Plugin as DevPlugin, Phase as DevPhase } from './core/types';

/** The window's one store of the plugins a developer linked: what the page draws and the Problems tool reads. It listens to the host only while one of them listens to it. */
export const devPlugins = createDevPluginsStore({
  client: devPluginsClient,
  warn: (message, error) => {
    console.warn(message, error);
  },
});

export const devPluginsPage = createDevPluginsPage(devPlugins);
