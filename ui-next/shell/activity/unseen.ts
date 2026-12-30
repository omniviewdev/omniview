import type { NoticesStore } from '../core/notices';
import { HOST_SOURCE } from '../panel/activity';
import type { Operation } from '../panel/operations/types';

// What nobody has seen yet: the bar, the mark of the tool and the bell ask here, and so they say the same.

const NOBODY: ReadonlySet<string> = new Set();

/** Whose it is. A person waits for what they started, so muting a plugin says nothing of that. */
export const sourceOf = (row: Operation): string => (row.own ? row.source.id : HOST_SOURCE);

/** Whether something of it was run. A batch that nothing of was run has failed at nothing: who stopped it was told why where that happened. */
export const hasRun = ({ batch }: Operation): boolean =>
  batch?.kind !== 'parent' || batch.states.skipped + batch.states.cancelled < batch.total;

/** Whether it counts: an open question, or what ended badly and was not in sight. `muted` are the plugins that are not heard. */
export const isUnseen = (row: Operation, muted: ReadonlySet<string> = NOBODY): boolean =>
  !muted.has(sourceOf(row).toLowerCase()) &&
  (row.asks === true || (row.unread !== undefined && hasRun(row)));

export type Unseen = {
  readonly errors: number;
  readonly warnings: number;
  readonly questions: number;
};

/** A member of a batch that is there counts with it. */
export function unseenOf(rows: readonly Operation[], muted?: ReadonlySet<string>): Unseen {
  const batches = new Set(rows.flatMap((row) => (row.batch?.kind === 'parent' ? [row.id] : [])));
  let errors = 0;
  let warnings = 0;
  let questions = 0;
  for (const row of rows) {
    if (isUnseen(row, muted) && !(row.batch?.kind === 'child' && batches.has(row.batch.parentId))) {
      questions += Number(row.asks === true);
      errors += Number(row.asks !== true && row.unread === 'error');
      warnings += Number(row.asks !== true && row.unread === 'warning');
    }
  }

  return { errors, warnings, questions };
}

export type MutedPlugins = {
  readonly get: () => ReadonlySet<string>;
  readonly subscribe: (listener: () => void) => () => void;
};

/** The plugins that this window mutes, which ends by itself. The same set while they are the same. */
export function mutedOf(notices: Pick<NoticesStore, 'getSnapshot' | 'subscribe'>): MutedPlugins {
  let list = notices.getSnapshot().muted;
  let ids: ReadonlySet<string> = new Set(list.map(({ source }) => source));
  const get = (): ReadonlySet<string> => {
    const now = notices.getSnapshot().muted;
    if (now !== list) {
      list = now;
      ids = new Set(now.map(({ source }) => source));
    }

    return ids;
  };

  return {
    get,
    subscribe: (listener) => {
      let last = get();
      return notices.subscribe(() => {
        const now = get();
        if (now !== last) {
          last = now;
          listener();
        }
      });
    },
  };
}
