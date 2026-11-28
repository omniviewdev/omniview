import type { PortForwardResourceOpts } from './types';
import { ALL_SESSIONS_KEY } from './usePortForwardSessions';
import { FindPortForwardSessionRequest } from '../../bindings/github.com/omniviewdev/plugin-sdk/pkg/v1/networker/models';
import { openExternalURLOrReport } from '../../openExternal';
import {
  ClosePortForwardSession,
  FindPortForwardSessions,
  StartResourcePortForwardingSession,
  type PortForwardSessionRequest,
} from '../../networker';
import { useNotifications } from '../../activity/context';
import { createErrorHandler, parseAppError } from '../../errors/parseAppError';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useResolvedPluginId } from '../useResolvedPluginId';
import { observeFrontendOperation } from '../../telemetry/frontendSpans';

function portForwardProtocol(protocol: string | undefined): 'tcp' | 'udp' | 'other' {
  const value = (protocol || 'TCP').toLowerCase();
  return value === 'tcp' || value === 'udp' ? value : 'other';
}

/**
 * Programatically forward a port from a resource object to the host.
 */
export function useResourcePortForwarder({
  pluginID: explicitPluginID,
  connectionID,
  resourceID,
}: {
  pluginID?: string;
  connectionID: string;
  resourceID: string;
}) {
  const pluginID = useResolvedPluginId(explicitPluginID);
  const queryKey = ['networker', 'portforward', 'sessions', pluginID, connectionID, resourceID];

  const { notify } = useNotifications();
  const queryClient = useQueryClient();

  const sessions = useQuery({
    queryKey,
    queryFn: async () =>
      observeFrontendOperation(
        'frontend.port_forward.operation',
        { plugin_id: pluginID, operation: 'lookup' },
        FindPortForwardSessions(
          pluginID,
          connectionID,
          FindPortForwardSessionRequest.createFrom({
            resource_id: resourceID,
            connection_id: connectionID,
          }),
        ),
      ).catch((e: unknown) => {
        const appErr = parseAppError(e);
        // "not found" means the plugin doesn't have the networker capability — not an error.
        if (appErr.detail.includes('not found')) {
          return [];
        }
        void notify({
          title: 'Failed to fetch port forward sessions',
          severity: 'error',
          details: appErr.detail,
        });
        return [];
      }),
    retry: false,
  });

  const forwardMutation = useMutation({
    mutationFn: async ({ opts }: { opts: PortForwardResourceOpts }) => {
      const sessionOpts: PortForwardSessionRequest = {
        local_port: opts.localPort || 0,
        remote_port: opts.remotePort,
        protocol: opts.protocol || 'TCP',
        connection_type: 'RESOURCE',
        connection: {
          resource_data: opts.resource,
          reference: opts.reference,
          route: opts.route,
          connection_id: connectionID,
          plugin_id: pluginID,
          resource_id: opts.resourceId,
          resource_key: opts.resourceKey,
        },
        labels: opts.labels ?? {},
        params: opts.parameters ?? {},
      };

      const attempt = (async () => {
        const started = await StartResourcePortForwardingSession(pluginID, connectionID, sessionOpts);
        if (!started) throw new Error('Failed to start port forwarding: null response');
        return started;
      })();
      const result = await observeFrontendOperation(
        'frontend.port_forward.operation',
        { plugin_id: pluginID, operation: 'start', protocol: portForwardProtocol(opts.protocol) },
        attempt,
      );
      if (opts.openInBrowser) {
        // The host checks the address, and a refusal (the port is one of the host's own) does not undo a forward that started.
        void openExternalURLOrReport(`http://localhost:${result.local_port}`, (error) => {
          void notify({
            title: 'Port forwarding started, but the browser could not be opened',
            severity: 'warning',
            details: parseAppError(error).detail,
          });
        });
      }
      return result;
    },
    onError: createErrorHandler(notify, 'Failed to start port forwarding session'),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey }),
        queryClient.invalidateQueries({ queryKey: [...ALL_SESSIONS_KEY] }),
      ]);
    },
  });

  const closeMutation = useMutation({
    mutationFn: async ({ opts }: { opts: { sessionID: string } }) =>
      observeFrontendOperation(
        'frontend.port_forward.operation',
        { plugin_id: pluginID, operation: 'close' },
        ClosePortForwardSession(opts.sessionID),
      ),
    onError: createErrorHandler(notify, 'Failed to close port forwarding session'),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey }),
        queryClient.invalidateQueries({ queryKey: [...ALL_SESSIONS_KEY] }),
      ]);
    },
  });

  return {
    sessions,
    forward: forwardMutation.mutateAsync,
    close: closeMutation.mutateAsync,
  };
}

export default useResourcePortForwarder;
