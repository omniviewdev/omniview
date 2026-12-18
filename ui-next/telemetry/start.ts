// The window's telemetry, started when ui-next/main.tsx loads this module, which it imports before anything that calls a
// binding (boot.ts says what starts and what the level is until the host answers).

import { TelemetryClient } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import { bootUiTelemetry, type BootedTelemetry } from './boot';

export const windowTelemetry: BootedTelemetry = bootUiTelemetry({
  ingest: async (payload) => TelemetryClient.IngestFrontend(payload),
  levels: {
    read: async () => TelemetryClient.Level(),
    subscribe: (listener) => Events.On('telemetry/level', ({ data }) => {
      listener(data);
    }),
  },
});

import.meta.hot?.dispose(async () => windowTelemetry.dispose());
