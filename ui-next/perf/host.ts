import { Call, Events } from '@wailsio/runtime';
import { copyToClipboard } from '../shell';
import type { WkPerfHost } from './store';

// The window's own runtime as the profiling indicator's host: the event the recorder publishes its status on, and the methods of its binding (`internal/wkperf`). The binding exists only in the profiling build and the committed
// bindings are generated without it, so it is called by name, as the probe does (`internal/wkperf/boot.js`).
const SERVICE = 'github.com/omniviewdev/omniview/internal/wkperf.Service.';
const STATUS_EVENT = 'wkperf/status';

export const wailsHost: WkPerfHost = {
  onStatus: (listener) =>
    Events.On(STATUS_EVENT, (event) => {
      listener(event.data);
    }),
  status: async () => (await Call.ByName(`${SERVICE}Status`)) as unknown,
  watch: async (window) => (await Call.ByName(`${SERVICE}Watch`, window)) as unknown,
  unwatch: async (window) => {
    await Call.ByName(`${SERVICE}Unwatch`, window);
  },
  revealTrace: async () => {
    await Call.ByName(`${SERVICE}RevealTrace`);
  },
  copy: copyToClipboard,
};
