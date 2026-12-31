import { GraphQueryClient } from '@omniviewdev/runtime/api';
import type { GraphHistoryInfo } from '@omniviewdev/runtime/models';

// Whether recording a connection comes to anything, as the host says it. A connection that is recorded is read only as far as its own access reaches, so one whose access reaches no kind of its resources records nothing: the list of
// connections marks it, because a switch that is on says the opposite. The reading is the host's (`Info`, as the Graph page asks it) and the rule is the Graph page's `unrecordable` access state, worded as the page words it.

/**
 * What the host says of one connection's recording. Rejects when the host cannot answer, which marks nothing: not knowing is not a claim. The call is cancelled when `signal` aborts, so a window that hides or a list that changes
 * asks the host for nothing it no longer needs.
 */
export type AccessSource = (
  plugin: string,
  connection: string,
  signal: AbortSignal,
) => Promise<GraphHistoryInfo>;

/** A call of the host that is cancelled when the signal aborts: a window that hides or a list that changes asks the host for nothing it no longer needs. */
export async function cancelledWith<Answer>(
  asked: Promise<Answer> & { readonly cancel: () => unknown },
  signal: AbortSignal,
): Promise<Answer> {
  const cancel = (): void => {
    void asked.cancel();
  };

  if (signal.aborted) {
    cancel();
  } else {
    signal.addEventListener('abort', cancel, { once: true });
  }

  return asked.finally(() => {
    signal.removeEventListener('abort', cancel);
  });
}

/** The host's own reading, cancelled with the signal. A request that names no plugin and no connection asks about the history as a whole. */
export const hostAccess: AccessSource = async (plugin, connection, signal) =>
  cancelledWith(GraphQueryClient.Info({ pluginID: plugin, route: { connection } }), signal);

/** Why a recorded connection records nothing: its own access lets the host read no kind of it (`noAccess`), or the host will not record the kinds it can read (`cannotRecord`). */
export type Nothing = 'noAccess' | 'cannotRecord';

/** Why the history as a whole records nothing: its file can't be used (`file`), or this build has no history (`notInBuild`). */
export type Outage = 'file' | 'notInBuild';

/**
 * Why nothing can be recorded at all, as the host says of the history as a whole, told apart as the Graph page tells it. A reason of `off` is not one: the person turned recording off, and the switches say so.
 */
export function outageOf(info: GraphHistoryInfo): Outage | undefined {
  if (info.available || info.reason === 'off') {
    return undefined;
  }

  return info.reason === 'notInBuild' ? 'notInBuild' : 'file';
}

/**
 * The connection is connected and the host plans kinds of it, but follows none: each is one the connection's own access does not let it read, or one the host will not record. A kind that is being listed (`starting`) or listed
 * again after a wait (`interrupted`) is followed, so a connection that has only begun is never marked, and neither is one that is not connected. It is the Graph page's `unrecordable` state, split as the page splits it: every kind
 * stopped or listed only in part is no access, and anything else is a connection the host cannot record.
 */
export function nothingRecorded(info: GraphHistoryInfo): Nothing | undefined {
  const recording = info.available ? info.recording : undefined;
  if (
    recording?.connected !== true ||
    recording.types.length === 0 ||
    recording.types.some(
      ({ state }) => state === 'recording' || state === 'starting' || state === 'interrupted',
    )
  ) {
    return undefined;
  }

  return recording.types.every(({ state }) => state === 'stopped' || state === 'incomplete')
    ? 'noAccess'
    : 'cannotRecord';
}
