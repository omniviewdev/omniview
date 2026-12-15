import type { GraphHistoryFollowed, GraphHistoryFollower, GraphHistorySignal } from '@omniviewdev/runtime/api';

// A stand-in for the window's follower of the host's signal (`graphHistoryFollower`), for the tests of a page or a handle that follows the history of a connection. It holds nothing of a host: a test says when something changed and whether the page is live, and
// asks how many pages follow, which is none once every page has gone.
//
//   const double = createFollowerDouble();
//   render(<Page changes={double.follower} />);
//   double.signal({ data: true });   // what the host's event comes to for a page that follows

type Followed = { readonly target: GraphHistoryFollowed | undefined; readonly listener: (change: GraphHistorySignal) => void; readonly data: boolean };
type Watched = { readonly target: GraphHistoryFollowed | undefined; readonly listener: (live: boolean) => void };

export type FollowerDouble = {
  readonly follower: GraphHistoryFollower;
  /** Tells the pages that follow `target`, and those that follow every connection, that the history changed: the flags a test names are set. A page that did not ask for data is not told of it. */
  readonly signal: (flags?: Partial<GraphHistorySignal>, target?: GraphHistoryFollowed) => void;
  /** Says whether pages are told of changes: live until a test says otherwise. A page that is told again after it was not is told once, with every flag it asked for, as the follower does: what changed while it was not told is never told otherwise. */
  readonly live: (live: boolean) => void;
  /** How many pages follow, and how many watch liveness. */
  readonly listening: () => { readonly changes: number; readonly live: number };
  /** What the pages follow now, one entry for each page. */
  readonly followed: () => ReadonlyArray<{ readonly target: GraphHistoryFollowed | undefined; readonly data: boolean }>;
  /**
   * The interests the host was asked to take and to let go of over the double's life, as the window's follower asks: one for each connection followed, taken when the first page follows it and let go of when the last stops. A page that follows, stops and follows again costs
   * the host both.
   */
  readonly interests: () => { readonly taken: number; readonly released: number };
};

const same = (a: GraphHistoryFollowed | undefined, b: GraphHistoryFollowed | undefined): boolean => a?.pluginID === b?.pluginID && a?.connectionID === b?.connectionID;

export function createFollowerDouble(): FollowerDouble {
  const following = new Set<Followed>();
  const watching = new Set<Watched>();
  let isLive = true;
  let taken = 0;
  let released = 0;
  const followsConnection = (target: GraphHistoryFollowed): boolean => [...following].some((entry) => entry.target !== undefined && same(entry.target, target));
  return {
    follower: {
      onChange: (target, listener, options) => {
        const entry: Followed = { target, listener, data: target !== undefined && options?.data === true };
        if (target !== undefined && !followsConnection(target)) {
          taken += 1;
        }

        following.add(entry);
        return () => {
          if (following.delete(entry) && target !== undefined && !followsConnection(target)) {
            released += 1;
          }
        };
      },
      onLive: (target, listener) => {
        const entry: Watched = { target, listener };
        watching.add(entry);
        listener(isLive);
        return () => {
          watching.delete(entry);
        };
      },
    },
    signal: (flags, target) => {
      for (const entry of [...following]) {
        if (entry.target === undefined || same(entry.target, target)) {
          entry.listener({ data: (flags?.data ?? false) && entry.data, recording: flags?.recording ?? false, record: flags?.record ?? false });
        }
      }
    },
    live: (live) => {
      const returned = live && !isLive;
      isLive = live;
      for (const entry of [...watching]) {
        entry.listener(live);
      }

      if (returned) {
        for (const entry of [...following]) {
          entry.listener({ data: entry.data, recording: true, record: true });
        }
      }
    },
    listening: () => ({ changes: following.size, live: watching.size }),
    interests: () => ({ taken, released }),
    followed: () => [...following].map(({ target, data }) => ({ target, data })),
  };
}
