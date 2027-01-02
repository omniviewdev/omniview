import type { LogSessionHandover } from '@omniviewdev/runtime/ui/v2';
import type { SessionId } from '../../core/panel';
import type { LogTarget } from './feed';
import type { LogReads } from './reads';

// What is kept of the logs that are open, for a window that loads again (its page crashed, or was reloaded): what each reads, and the session of the host that holds its lines. It is in the tab's sessionStorage, as the capabilities of the terminals are: that
// lives through a reload and ends with the app, as the logs of the host do.

/** One open log: its target's id, the resource of its card, how the reader has it read, and what takes its lines over (`LogFeedHandle.handover`). */
export type KeptLog = LogSessionHandover & {
  readonly target: string;
  readonly resource?: LogTarget['resource'];
  readonly reads: LogReads;
};

export type LogKeep = {
  readonly read: () => Readonly<Record<SessionId, KeptLog>>;
  readonly write: (logs: Readonly<Record<SessionId, KeptLog>>) => void;
};

const KEY = 'omniview.logs.open';
const DATES = new Set(['since', 'from']);

/** The keep of this window. Whatever the storage does (it may be refused, or full), a log goes on: its lines are not there after a reload, and that is all. */
export function sessionLogKeep(scope: {
  readonly sessionStorage: Pick<Storage, 'getItem' | 'setItem'>;
}): LogKeep {
  return {
    read: () => {
      try {
        // Only this file writes the key.
        return (JSON.parse(scope.sessionStorage.getItem(KEY) ?? '{}', (name, value: unknown) =>
          DATES.has(name) && typeof value === 'string' ? new Date(value) : value,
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
