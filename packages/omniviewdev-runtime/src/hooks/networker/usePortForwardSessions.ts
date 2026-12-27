import { useEffect } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ClosePortForwardSession, RunningPortForwardSessions } from '../../networker';
import { Events } from '@wailsio/runtime';
import { openExternalURL } from '../../openExternal';
import { useNotifications } from '../../activity/context';
import { createErrorHandler, parseAppError } from '../../errors/parseAppError';

const ALL_SESSIONS_KEY = ['networker', 'portforward', 'all-sessions'] as const;

/**
 * Global hook providing a view of all active port-forward sessions across all plugins.
 * Listens to Wails events for real-time updates instead of polling.
 */
export function usePortForwardSessions() {
  const { notify } = useNotifications();
  const queryClient = useQueryClient();

  const sessions = useQuery({
    queryKey: [...ALL_SESSIONS_KEY],
    queryFn: async () =>
      RunningPortForwardSessions().catch((e: unknown) => {
        const appErr = parseAppError(e);
        // Suppress "not found" — means no networker plugins are loaded
        if (appErr.detail.includes('not found')) return [];
        throw e;
      }),
    retry: false,
  });

  // Listen for session lifecycle events from the Go backend and invalidate the query cache.
  useEffect(() => {
    const cancelCreated = Events.On('core/networker/portforward/created', () => {
      queryClient.invalidateQueries({ queryKey: [...ALL_SESSIONS_KEY] });
    });
    const cancelClosed = Events.On('core/networker/portforward/closed', () => {
      queryClient.invalidateQueries({ queryKey: [...ALL_SESSIONS_KEY] });
    });
    // Its tunnel broke, or its plugin stopped.
    const cancelEnded = Events.On('core/networker/portforward/ended', () => {
      queryClient.invalidateQueries({ queryKey: [...ALL_SESSIONS_KEY] });
    });

    return () => {
      cancelCreated();
      cancelEnded();
      cancelClosed();
    };
  }, [queryClient]);

  // The host says which run: a forward that ended stays in its list of all, and is not in this one.
  const activeSessions = sessions.data ?? [];

  const closeMutation = useMutation({
    mutationFn: async (sessionID: string) => ClosePortForwardSession(sessionID),
    onError: createErrorHandler(notify, 'Failed to close port forwarding session'),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: [...ALL_SESSIONS_KEY] });
    },
  });

  return {
    sessions,
    activeSessions,
    closeSession: closeMutation.mutateAsync,
    openInBrowser: (localPort: number) => openExternalURL(`http://localhost:${localPort}`),
  };
}

export { ALL_SESSIONS_KEY };
export default usePortForwardSessions;
