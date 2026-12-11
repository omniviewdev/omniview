import type { ResourceReference } from '@omniviewdev/runtime/ui/v1';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import { Connect, Disconnect, State } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/auditlogconfigurationservice';
import { Close, Read } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/evidencewindowservice';
import type { EvidenceWindow } from './resourceEvidence';

const ACCESS_CHANGES = [
  'connection/status',
  'credential/binding_changed',
  'credential/changed',
  'credential/lease_changed',
  'credential/store_reset',
  'credential/store_status_changed',
  'plugin/unloaded',
] as const;

function wireReference({ address, incarnation }: ResourceReference) {
  return {
    address: {
      provider: address.provider, authority: address.authority, type: address.type, id: address.id,
      scope: address.scope.map(({ dimension, value }) => ({ dimension, value })),
    },
    ...(incarnation === undefined ? {} : { incarnation }),
  };
}

function followSettings(pluginID: string, refresh: () => void) {
  return Events.On('settings/changed', ({ data }) => {
    if (typeof data !== 'object' || data === null || Reflect.get(data, 'pluginId') !== pluginID) {
      return;
    }

    const kind: unknown = Reflect.get(data, 'kind');
    if (kind === 'connection' || kind === 'plugin') {
      refresh();
    }
  });
}

// Keep this binding host-only. The window service, not the import, enforces access.
export const resourceEvidenceService: EvidenceWindow = {
  auditLogs: {
    state: async (pluginID, connectionID, signal) => State(pluginID, connectionID).cancelOn(signal),
    connect: async ({ reference, ...request }, signal) => Connect({
      ...request,
      ...(reference === undefined ? {} : { reference: wireReference(reference) }),
    }).cancelOn(signal),
    disconnect: async (pluginID, connectionID, sourceID, expectedRevision, signal) => Disconnect(pluginID, connectionID, sourceID, expectedRevision).cancelOn(signal),
    follow: (pluginID, refresh) => {
      const stops = [
        followSettings(pluginID, refresh),
        Events.On(`${pluginID}/connection/sync`, refresh),
        onEventsReconnect(refresh),
      ];
      return () => {
        for (const stop of stops) {
          stop();
        } 
      };
    },
  },
  // eslint-disable-next-line @typescript-eslint/promise-function-async -- Preserve the Wails cancellation handle.
  read: ({ pluginID, connectionID, reference, clientToken, from, to, limit, cursor }) => Read({
    pluginID, connectionID, clientToken, from, to, limit, ...(cursor === undefined ? {} : { cursor }),
    reference: wireReference(reference),
  }),
  close: (plugin, connection, token) => {
    void Close(plugin, connection, token).catch(() => undefined);
  },
  watch({ pluginID }, token, invalidate) {
    const stops = [
      Events.On(`evidence/retired/${token}`, invalidate),
      Events.On(`${pluginID}/connection/sync`, invalidate),
      followSettings(pluginID, invalidate),
      ...ACCESS_CHANGES.map(event => Events.On(event, invalidate)),
      onEventsReconnect(invalidate),
    ];
    window.addEventListener('pagehide', invalidate);
    window.addEventListener('offline', invalidate);
    return () => {
      for (const stop of stops) {
        stop();
      }

      window.removeEventListener('pagehide', invalidate);
      window.removeEventListener('offline', invalidate);
    };
  },
};
