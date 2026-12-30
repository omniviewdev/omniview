import type { LogSessionOpenRequest } from '@omniviewdev/runtime/ui/v2';
import type { SessionId } from '../../core/panel';
import type { LogTarget } from './feed';

// What is kept of the logs that are open, for a window that loads again (its page crashed, or was reloaded): what each reads, and up to when it was read. It is in the tab's sessionStorage, as the capabilities of the terminals are: that lives through a reload
// and ends with the app, so what is found there was open in this window a moment ago.

/** One open log: its target's id, the resource of its card, and the request that reads it on. */
export type KeptLog = {
  readonly target: string;
  readonly resource?: LogTarget['resource'];
  readonly request: LogSessionOpenRequest;
  /** The request does not reach back to the latest line of each source. */
  readonly missing?: boolean;
};

export type LogKeep = {
  readonly read: () => Readonly<Record<SessionId, KeptLog>>;
  readonly write: (logs: Readonly<Record<SessionId, KeptLog>>) => void;
};

const KEY = 'omniview.logs.open';

/** The keep of this window. Whatever the storage does (it may be refused, or full), a log goes on: it is not followed again after a reload, and that is all. */
export function sessionLogKeep(scope: {
  readonly sessionStorage: Pick<Storage, 'getItem' | 'setItem'>;
}): LogKeep {
  return {
    read: () => {
      try {
        // Only this file writes the key.
        return (JSON.parse(scope.sessionStorage.getItem(KEY) ?? '{}', (name, value: unknown) =>
          name === 'sinceTime' && typeof value === 'string' ? new Date(value) : value,
        ) ?? {}) as Record<SessionId, KeptLog>;
      } catch {
        return {};
      }
    },
    write: (logs) => {
      try {
        scope.sessionStorage.setItem(KEY, JSON.stringify(logs));
      } catch {
        // As above.
      }
    },
  };
}
