import { Call, Events } from '@wailsio/runtime';
import { copyToClipboard } from '../shell';
import type { WkPerfHost } from './store';

// The window's own runtime as the profiling indicator's host: the event the recorder publishes its status on, and the two methods of its binding (`internal/wkperf`). The binding exists only in the profiling build and the committed
// bindings are generated without it, so it is called by name, as the probe does (`internal/wkperf/boot.js`).
const SERVICE = 'github.com/omniviewdev/omniview/internal/wkperf.Service.';
const STATUS_EVENT = 'wkperf/status';

export const wailsHost: WkPerfHost = {
  onStatus: (listener) =>
    Events.On(STATUS_EVENT, (event) => {
      listener(event.data);
    }),
  status: async (watch) => (await Call.ByName(`${SERVICE}Status`, watch)) as unknown,
  revealTrace: async () => {
    await Call.ByName(`${SERVICE}RevealTrace`);
  },
  copy: copyToClipboard,
};
