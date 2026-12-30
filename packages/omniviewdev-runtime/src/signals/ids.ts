/**
 * The ids of the window's signal sessions (`backend/pkg/signals/desktop/doc.go`): a UUID that the window chooses, the topic that its payloads come on, and the closing of those that a page before this one left.
 */

import {
  Close,
  ListSessions,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';

export const newSessionId = (): string => crypto.randomUUID();
export const topicOf = (id: string): string => `signals/${id}`;

// Kept on the document's global and not in this module: the runtime can be in a document more than once, and a sweep by a second copy would close the sessions of the first.
const swept = Symbol.for('omniview.signals.swept');
const held = globalThis as { [swept]?: Promise<void> | undefined };

/**
 * Closes, once for a document, every session that the host holds for this window: a page that was loaded again is the same window and holds none of them. No session of this document is called before it has answered, so it can close none
 * of them. A host that does not answer the list closes nothing.
 */
export function sweepSessions(): Promise<void> {
  held[swept] ??= (async () => {
    try {
      const left = await ListSessions();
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
}
