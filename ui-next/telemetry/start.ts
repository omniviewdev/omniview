// The window's telemetry, started when ui-next/main.tsx loads this module, which it imports before anything that calls a
// binding (boot.ts says what starts and what the level is until the host answers). The page answers the host's heartbeat
// pings with `TelemetryClient.Pong` at every level but `off` (heartbeat.ts).

import { TelemetryClient } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import { bootUiTelemetry, type BootedTelemetry } from './boot';
import { pageStartup } from './startup';

export const windowTelemetry: BootedTelemetry = bootUiTelemetry({
  ingest: async (payload) => TelemetryClient.IngestFrontend(payload),
  // The startup marks follow the level the host gives (startup.ts): held until then, dropped at `off`.
  onLevel: (level) => {
    pageStartup?.setLevel(level);
  },
  levels: {
    read: async () => TelemetryClient.Level(),
    subscribe: (listener) => Events.On('telemetry/level', ({ data }) => {
      listener(data);
    }),
  },
  heartbeat: {
    pings: (handler) => Events.On('telemetry/ping', ({ data }) => {
      handler(data);
    }),
    pong: async (seq, pageVisible) => TelemetryClient.Pong(seq, pageVisible),
  },
});

pageStartup?.connect((record) => {
  windowTelemetry.telemetry.startup(record);
});

import.meta.hot?.dispose(async () => windowTelemetry.dispose());
