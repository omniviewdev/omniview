/**
 * The update service's Wails binding, and the update client of the window made from it.
 *
 * Plugin code runs in the main window's realm and imports `@omniviewdev/runtime`, `/api`, `/runtime` and `/models`, so a binding exported from any of them is a
 * binding every plugin can call. This one replaces the application. Import it from here, never from the runtime package, and never share it through
 * the loader's shared modules (`ui-next/plugins/loader/shared.ts`).
 *
 * This keeps the calls out of the shared modules. It is not an access check: the Go service cannot tell host code from plugin code in the same window.
 */
import { PluginManager } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import * as UpdateBinding from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/update/updateservice';
import { openExternal } from '../openExternal';
import type { UpdateClient } from './types';

export const hostUpdateClient: UpdateClient = {
  status: async () => UpdateBinding.Status(),
  check: async () => UpdateBinding.Check(),
  download: async () => UpdateBinding.Download(),
  cancel: async () => UpdateBinding.Cancel(),
  activeWork: async () => UpdateBinding.ActiveWork(),
  restart: async (despiteActiveWork) => UpdateBinding.Restart(despiteActiveWork),
  listChannels: async () => UpdateBinding.ListChannels(),
  switchChannel: async (target, copyCurrentData) =>
    UpdateBinding.SwitchChannel(target, copyCurrentData),
  showUpdates: async (check) => UpdateBinding.ShowUpdates(check),
  releaseNotes: async () => UpdateBinding.ReleaseNotes(),
  pluginUpdates: async () => PluginManager.ListPluginUpdates(),
  install: async (pluginID, release) =>
    PluginManager.InstallRegistryRelease(
      pluginID,
      release as Parameters<typeof PluginManager.InstallRegistryRelease>[1],
    ),
  on: (event, listener) =>
    Events.On(event, ({ data }) => {
      listener(data);
    }),
  openURL: openExternal,
};
