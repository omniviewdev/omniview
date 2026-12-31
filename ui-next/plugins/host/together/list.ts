import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import type {
  UnionBinding,
  UnionSnapshot,
  UnionViewClient,
} from '../../../../packages/omniviewdev-runtime/src/viewdata/unionView';
import { addListener, tellAll } from '../../../listen';
import type { TabId, TabsStore } from '../../../shell/core/tabs';
import type { createRows } from './rows';
import { REFRESH_LIMIT_MS } from '../../../page/useRefreshFeedback';
import { ends, isComing, isSilent } from './coverage';
import { createArrivals, type Arrived, type Presence } from './arrivals';

/** What a list asks of the host: it is the window's own, and no plugin is given it. */
export type TogetherApi = {
  readonly open: (
    binding: UnionBinding,
    fields: readonly string[],
    signal: AbortSignal,
  ) => Promise<UnionViewClient>;
};

/** Which connections: those that the person ticked, or a folder of Home that the host follows. `known` is who was in it last, for a folder that is gone. */
export type Members =
  | { readonly connections: readonly string[]; readonly folder?: undefined }
  | { readonly folder: string; readonly known: readonly string[] };

export type ListState = {
  readonly union: UnionSnapshot | undefined;
  readonly arrived: Arrived;
  /** The list could not be opened at all. */
  readonly failed?: string | undefined;
  /** Its folder is gone: the list goes on with who was in it. */
  readonly gone?: boolean | undefined;
};

export type TogetherList = {
  readonly getSnapshot: () => ListState;
  readonly subscribe: (listener: () => void) => () => void;
  readonly change: (members: Members) => void;
  /** Reads all again and tries those that gave no rows, or reads one that has some. */
  /** `false`: the time was over before all had answered. */
  readonly refresh: (connection?: string) => Promise<boolean>;
  /** Shows the rows that wait. */
  readonly release: () => void;
  readonly visible: (shown: boolean) => void;
  /** Where the person is, asked when rows come. */
  readonly watch: (presence: () => Presence) => void;
  readonly close: () => void;
};

const NOBODY: Presence = { engaged: false, touched: false };
const NONE: ReadonlyMap<string, ReadonlyMap<string, HostRecord>> = new Map();

/** The host does not have what the list was opened for. */
const goneFor = (error: unknown): boolean => parseAppError(error).code === 'NOT_FOUND';

/** How long after its last move a list that is scrolled stands still. */
export const STILL_MS = 150;

/** How long the host has for its first answer. A list that has none by then says so and can be tried again. */
export const ANSWER_MS = 20_000;

const wishOf = (members: Members): Pick<UnionBinding, 'connections' | 'folder'> =>
  members.folder === undefined ? { connections: members.connections } : { folder: members.folder };

/** One list of the window over the host's view of it. It outlives the page that draws it while the tab is hidden, and connects nothing. */
export function openList(
  api: TogetherApi,
  binding: Omit<UnionBinding, 'connections' | 'folder'>,
  members: Members,
  fields: readonly string[],
): TogetherList {
  const listeners = new Set<() => void>();
  const arrivals = createArrivals();
  let presence = (): Presence => NOBODY;
  let client: UnionViewClient | undefined;
  let stop: AbortController | undefined;
  let wanted = members;
  let shown = true;
  let closed = false;
  // One that the host ended is opened again by itself once, and then when a person asks or comes back to it.
  let mended = false;
  let later: ReturnType<typeof setTimeout> | undefined;
  let late: ReturnType<typeof setTimeout> | undefined;
  let state: ListState = {
    union: undefined,
    arrived: { shown: NONE, held: [], early: new Map(), came: 0 },
  };

  const say = (next: Partial<ListState>): void => {
    state = { ...state, failed: undefined, ...next };
    tellAll(listeners);
  };

  const read = (): void => {
    clearTimeout(later);
    if (client !== undefined) {
      const union = client.getSnapshot();
      // Rows that may not be seen any more go at once, whatever moves.
      const here = new Set(
        union.parts.flatMap(({ member, arrived }) => (arrived ? [member.connection] : [])),
      );
      if (
        presence().moving === true &&
        !ends(union.state.phase) &&
        [...state.arrived.shown.keys()].every((connection) => here.has(connection))
      ) {
        later = setTimeout(read, STILL_MS);
        return;
      }

      const ended = ends(union.state.phase);
      if (union.answer !== undefined || ended) {
        clearTimeout(late);
      }

      say({ union, arrived: arrivals.take(union.parts, presence()) });
      if (ended && union.state.phase !== 'denied' && !mended) {
        mended = true;
        void start(wishOf(wanted));
      }
    }
  };

  /** The folder is in Home, or is back there. */
  const found = (): void => {
    if (state.gone === true) {
      state = { ...state, gone: undefined };
      tellAll(listeners);
    }
  };

  const start = async (wish: Pick<UnionBinding, 'connections' | 'folder'>): Promise<void> => {
    stop?.abort();
    void client?.close();
    client = undefined;
    const mine = new AbortController();
    stop = mine;
    clearTimeout(late);
    late = setTimeout(() => {
      if (stop === mine) {
        mine.abort();
        void client?.close();
        client = undefined;
        say({ failed: 'The host did not answer.' });
      }
    }, ANSWER_MS);
    try {
      const opened = await api.open({ ...binding, ...wish }, fields, mine.signal);
      if (mine.signal.aborted) {
        void opened.close();
        return;
      }

      client = opened;
      if (wish.folder !== undefined) {
        found();
      }

      opened.subscribe(read);
      if (!shown) {
        void opened.visible(false);
      }

      read();
    } catch (error) {
      if (mine.signal.aborted) {
        return;
      }

      clearTimeout(late);
      if (wish.folder !== undefined && wanted.folder !== undefined && goneFor(error)) {
        say({ gone: true });
        if (wanted.known.length > 0) {
          await start({ connections: wanted.known });
        }

        return;
      }

      console.error('[list] a list over several connections did not open', error);
      say({ failed: error instanceof Error ? error.message : String(error) });
    }
  };

  void start(wishOf(members));
  return {
    getSnapshot: () => state,
    subscribe: (listener) => addListener(listeners, listener),
    watch: (next) => {
      presence = next;
    },
    release: () => {
      arrivals.release();
      read();
    },
    change: (next) => {
      wanted = next;
      if (client === undefined) {
        void start(wishOf(next));
        return;
      }

      const wish = wishOf(next);
      const asked = client;
      asked.change(wish).then(
        () => {
          // Another list that was opened meanwhile has found out for itself.
          if (wish.folder !== undefined && wanted === next && client === asked) {
            found();
          }
        },
        (error: unknown) => {
          console.warn('[list] the connections of a list did not change', error);
          // The rows there are not of those that the list is said to have.
          if (wanted === next && client === asked && !closed) {
            void start(wish);
          }
        },
      );
    },
    refresh: async (connection) => {
      if (client === undefined || ends(client.getSnapshot().state.phase)) {
        await start(wishOf(wanted));
        return true;
      }

      const wish = wishOf(wanted);
      if (state.gone === true && connection === undefined && wish.folder !== undefined) {
        try {
          await client.change(wish);
          found();
          return true;
        } catch {
          // It is not there: the list goes on with who was in it.
        }
      }

      return client.refresh(connection);
    },
    visible: (next) => {
      if (shown === next || closed) {
        return;
      }

      shown = next;
      if (next) {
        mended = false;
        read();
        if (client === undefined && state.failed !== undefined) {
          // It ended while nobody looked.
          void start(wishOf(wanted));
          return;
        }
      }

      client?.visible(next).catch(() => {
        // The host let go of it meanwhile, and its folder may be gone.
        if (shown && !closed) {
          void start(wishOf(wanted));
        }
      });
    },
    close: () => {
      closed = true;
      stop?.abort();
      clearTimeout(late);
      clearTimeout(later);
      listeners.clear();
      void client?.close();
    },
  };
}

/** A list with the rows that were made of it: kept with it, so that a page that is drawn anew makes none again. */
export type DrawnList = TogetherList & { readonly rows: ReturnType<typeof createRows<unknown>> };

export type TogetherLists = {
  /** The list of a tab, which is opened where the tab has none of this key. */
  readonly of: (tab: TabId, key: string, open: () => DrawnList) => DrawnList;
};

/** The lists of the window's tabs. One lives while its tab is at its page and has it mounted. */
export function createLists(tabs: Pick<TabsStore, 'getSnapshot' | 'subscribe'>): TogetherLists {
  const lists = new Map<TabId, { readonly key: string; readonly list: DrawnList }>();
  tabs.subscribe(() => {
    const { mounted, active } = tabs.getSnapshot();
    for (const [tab, { list }] of lists) {
      if (tab !== active && !mounted.includes(tab)) {
        lists.delete(tab);
        list.close();
      }
    }
  });
  return {
    of: (tab, key, open) => {
      const was = lists.get(tab);
      if (was?.key === key) {
        return was.list;
      }

      const list = open();
      lists.set(tab, { key, list });
      was?.list.close();
      return list;
    },
  };
}

/** How long after a refresh the list may take to say what came of it. */
const LATE_MS = 1000;

/** A person's Refresh of a list. It is over once nothing that it brings is on its way, and fails where a connection did not answer: the page says then that it did not finish. */
export async function refreshAll(
  list: Pick<TogetherList, 'getSnapshot' | 'subscribe' | 'refresh'>,
) {
  const partsNow = () => list.getSnapshot().union?.parts ?? [];
  const isAnswered = await list.refresh();
  if (isAnswered) {
    await new Promise<void>((resolve) => {
      let isLate = false;
      const look = (): void => {
        const parts = partsNow();
        // One that was silent is tried again: that the list says a moment later.
        if (isComing(parts) || (isSilent(parts) && !isLate)) {
          return;
        }

        clearTimeout(late);
        clearTimeout(limit);
        stop();
        resolve();
      };
      const late = setTimeout(() => {
        isLate = true;
        look();
      }, LATE_MS);
      // The page has given up by then.
      const limit = setTimeout(() => {
        stop();
        resolve();
      }, REFRESH_LIMIT_MS);
      const stop = list.subscribe(look);
      look();
    });
  }

  if (!isAnswered || isSilent(partsNow())) {
    throw new Error('a connection of the list did not answer');
  }
}
