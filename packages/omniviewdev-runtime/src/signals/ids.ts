/**
 * The ids of the window's signal sessions (`backend/pkg/signals/desktop/doc.go`): a UUID that the window chooses, the topic that its payloads come on, and the closing of those that a page before this one left.
 */

import {
  Close,
  ListSessions,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import { parseAppError } from '../errors/parseAppError';

export const newSessionId = (): string => crypto.randomUUID();
export const topicOf = (id: string): string => `signals/${id}`;

// How long is waited before something is asked of the host again: at first, and at most.
export const firstWaitMs = 1000;
export const longestWaitMs = 30_000;

/** Closes a session until the host has taken it: any answer but success and NOT_FOUND leaves the session counted, and is tried again after a wait. A page that goes away leaves it to the sweep. */
export async function closeSession(id: string): Promise<void> {
  for (let waitMs = firstWaitMs; ; waitMs = Math.min(waitMs * 2, longestWaitMs)) {
    try {
      await Close(id);
      return;
    } catch (error) {
      if (parseAppError(error).code === 'NOT_FOUND') {
        return;
      }
    }

    await new Promise((resolve) => {
      setTimeout(resolve, waitMs);
    });
  }
}

// Kept on the document's global and not in this module: the runtime can be in a document more than once, and a sweep by a second copy would close the sessions of the first.
const swept = Symbol.for('omniview.signals.swept');
const spared = Symbol.for('omniview.signals.spared');
const held = globalThis as {
  [swept]?: Promise<void> | undefined;
  [spared]?: Set<string> | undefined;
};

/** Has the sweep leave sessions alone, of which this page reads the logs on (`openSignalLogs`, its option `resume`) or closes each (`closeSession`). It is called before anything asks the host for a session. */
export function spareSessions(ids: Iterable<string>): void {
  held[spared] = new Set([...(held[spared] ?? []), ...ids]);
}

/**
 * Closes, once for a document, every session that the host holds for this window and that was not spared: a page that was loaded again is the same window and holds none of them. No session of this document is called before it has answered, so it
 * can close none of them. A host that does not answer the list closes nothing.
 */
export function sweepSessions(): Promise<void> {
  held[swept] ??= (async () => {
    try {
      const left = (await ListSessions()).filter(({ session }) => !held[spared]?.has(session));
      // A session that another call closed meanwhile is not an error.
      await Promise.all(left.map(async ({ session }) => Close(session).catch(() => undefined)));
    } catch {
      // Without a list there is nothing to close: the host still ends what it holds with the window.
    }
  })();
  return held[swept];
}

/** For a test: as a document that has just started. */
export function resetSweep(): void {
  held[swept] = undefined;
  held[spared] = undefined;
}
