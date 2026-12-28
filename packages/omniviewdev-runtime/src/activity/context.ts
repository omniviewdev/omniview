import { createContext, useContext, useMemo } from 'react';
import { useOwnerPluginId } from '../hooks/boundPlugin';
import type { ActivityRecord, NotificationOptions } from './types';

export type ActivityContextValue = {
  records: ActivityRecord[];
  /**
   * Why the provider cannot observe the host's activity service right now: a subscription or a
   * heartbeat that failed, and none has made it good. Absent while it can. The records held may be
   * stale while it is set. It clears when a later subscription succeeds, or a later heartbeat does
   * (the subscription is then made again).
   */
  unavailable?: string;
  /** Asks again for the texts of messages where a call did not bring them. */
  readTexts: () => void;
};
export const ActivityContext = createContext<ActivityContextValue | undefined>(undefined);
/**
 * What the provider binds to its store once. It never changes while the provider lives, so a
 * reader of only this wakes on no activity update, however often records change.
 */
export type ActivityActionsValue = {
  /** `plugin` is the one that the page is of. */
  notify: (options: NotificationOptions, plugin?: string) => Promise<ActivityRecord | undefined>;
};
export const ActivityActionsContext = createContext<ActivityActionsValue | undefined>(undefined);
/**
 * Return the activity records and why the service cannot be observed right now (`unavailable`).
 * @throws {Error} If no ActivityProvider is mounted above the caller.
 */
export function useActivities(): ActivityContextValue {
  const value = useContext(ActivityContext);
  if (!value) throw new Error('Activity hooks must be used within ActivityProvider');
  return value;
}
/**
 * Return `notify`, without subscribing to activity records. It resolves to undefined on publication failure.
 * @throws {Error} If no ActivityProvider is mounted above the caller.
 */
export function useNotifications() {
  const value = useContext(ActivityActionsContext);
  if (!value) throw new Error('Activity hooks must be used within ActivityProvider');
  const { notify: tell } = value;
  const plugin = useOwnerPluginId();
  const notify = useMemo(
    () => async (options: NotificationOptions) => tell(options, plugin),
    [tell, plugin],
  );
  return { notify };
}
