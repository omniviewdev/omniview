import React from 'react';
import { parseAppError } from '../errors/parseAppError';
import { onEventsReconnect } from '../eventsReconnect';
import { activityClient } from './client';
import {
  ActivityActionsContext,
  ActivityContext,
  type ActivityActionsValue,
  type ActivityContextValue,
} from './context';
import { ActivityStore, captureReconnectSnapshot, connectActivityStore } from './store';
import type { NotificationOptions } from './types';

export type ActivityProviderProps = { children: React.ReactNode };

/** Mount once above consumers. Host owns work; this bridge owns observation only. */
export function ActivityProvider({ children }: ActivityProviderProps) {
  const [store] = React.useState(() => new ActivityStore());
  const { records } = React.useSyncExternalStore(
    store.subscribe,
    store.getSnapshot,
    store.getSnapshot,
  );
  // The provider cannot observe the service: a subscription or a heartbeat failed, and none has made it good.
  const [unavailable, setUnavailable] = React.useState<string>();

  React.useEffect(() => {
    let stopped = false;
    let heartbeating = false;
    let reconnectRead = 0;
    let reconnectReadFailed = false;
    let observer = new AbortController();
    // Whether the store is being fed. A heartbeat renews the producer lease, not the subscription,
    // so only the subscription says whether the provider can observe.
    let feed: 'attaching' | 'attached' | 'failed' = 'attaching';
    const connect = async () => {
      observer.abort();
      observer = new AbortController();
      const { signal } = observer;
      feed = 'attaching';
      try {
        await connectActivityStore(store, activityClient, signal);
        if (!stopped && !signal.aborted) {
          feed = 'attached';
          setUnavailable(undefined);
        }
      } catch (cause) {
        if (!stopped && !signal.aborted) {
          feed = 'failed';
          setUnavailable(parseAppError(cause).detail);
        }
      }
    };
    const refreshCaller = (applySnapshot = store.captureSnapshot(), retryOnFailure = true) => {
      const read = ++reconnectRead;
      reconnectReadFailed = false;
      void activityClient.snapshot().then(
        (snapshot) => {
          if (!stopped) applySnapshot(snapshot);
        },
        () => {
          if (!stopped && retryOnFailure && read === reconnectRead) reconnectReadFailed = true;
        },
      );
    };
    // The sentence of a lease the host did not renew, or nothing when it did.
    const renew = async () => {
      try {
        await activityClient.heartbeat();
        return undefined;
      } catch (cause) {
        return parseAppError(cause).detail;
      }
    };
    const heartbeat = async () => {
      if (stopped || heartbeating) return;
      heartbeating = true;
      try {
        const failure = await renew();
        if (stopped) return;
        if (failure !== undefined) setUnavailable(failure);
        // Recover observation/capability only. Never replay a producer mutation. A heartbeat that
        // got through while the subscription is down makes it again, and the provider can observe
        // when that succeeds.
        if (failure !== undefined || feed === 'failed') await connect();
        else if (reconnectReadFailed) refreshCaller();
      } finally {
        heartbeating = false;
      }
    };
    // Nothing is replayed to a socket that opens again: what the host told while the page's events socket was down is lost to the page, so the records are read again each time one
    // opens (the runtime hears the sockets made after its first subscriber: the first read of the page is connect()'s). Whether the host is there is the heartbeat's to say.
    const stopReconnect = onEventsReconnect(() => {
      const apply = store[captureReconnectSnapshot](() => {
        if (!stopped) refreshCaller(store.captureSnapshot(), false);
      });
      refreshCaller(apply);
    });
    void connect();
    void heartbeat();
    const timer = setInterval(() => {
      void heartbeat();
    }, 10000);
    return () => {
      stopped = true;
      clearInterval(timer);
      observer.abort();
      stopReconnect();
    };
  }, [store]);
  const actions = React.useMemo<ActivityActionsValue>(
    () => ({
      notify: async ({ title, severity, details }: NotificationOptions, plugin?: string) => {
        try {
          const record = await activityClient.publishMessage({
            presentation: { title, details },
            severity,
            ...(plugin === undefined ? {} : { source: { pluginID: plugin } }),
          });
          store.applyRecord(record);
          return record;
        } catch {
          // The notice tells of a failure that its caller holds as well; a host that takes none is told of by `unavailable`.
          return undefined;
        }
      },
    }),
    [store],
  );
  const value = React.useMemo<ActivityContextValue>(
    () => ({ records, unavailable, readTexts: store.readTexts }),
    [records, unavailable, store],
  );
  return (
    <ActivityActionsContext.Provider value={actions}>
      <ActivityContext.Provider value={value}>{children}</ActivityContext.Provider>
    </ActivityActionsContext.Provider>
  );
}
