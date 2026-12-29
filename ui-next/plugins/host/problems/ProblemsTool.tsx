import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { FindingDetail } from '../checks/FindingDetail';
import { ProblemsBody } from '../../../shell/panel/problems/ProblemsBody';
import type { Coverage, Problems, Resolved } from '../../../shell/panel/problems/types';
import type { OpenSubject } from '../../../shell/panel/subject';
import type { HostConnections } from '../../../shell/connections/contracts';
import type { ConnectionsState } from '../../../shell/connections/types';
import { faceOf, loginActOf } from '../../../shell/connections/words';
import { createProblemsList } from './list';
import type { HostProblems } from '../../../shell/panel/problems/hostProblems';
import { labelIn } from '../../../shell/connections/labels';

// The body of the Problems tool of a window, loaded when the tool is first drawn.

/** One list for each window's problems, so that the search and what was read stay while the panel is closed. */
const LISTS = new WeakMap<HostProblems, Problems>();

const NO_STORE = {
  subscribe: (): (() => void) => () => undefined,
  getSnapshot: (): undefined => undefined,
};

/**
 * What of the window's connections is read now. THE ONE RULE: a connection is read only if it is connected, has no face (nothing pends on it: a login, a start, a check), the host has no gap for it that still lasts, and its checks are on.
 * Everything else is not read. While the list of connections, or a gap the host says it has, is not read yet, nothing is claimed.
 */
function coverageOf(
  connections: HostConnections,
  state: ConnectionsState | undefined,
  off: readonly string[],
  unseen: ReadonlyMap<string, string> | undefined,
): Coverage {
  if (unseen === undefined || state === undefined || (!state.loaded && !state.failed)) {
    return { total: 0, read: 0, unread: [], failed: false, pending: true };
  }

  const unchecked = new Set(off);
  const keyOf = (one: ConnectionsState['connections'][number]): string =>
    `${one.plugin}\n${one.key}`;
  const isRead = (one: ConnectionsState['connections'][number]): boolean =>
    one.state === 'connected' &&
    one.face === undefined &&
    one.loggingIn !== true &&
    !unseen.has(keyOf(one)) &&
    !unchecked.has(keyOf(one));
  const unread = state.connections
    .filter((one) => !isRead(one))
    .map((one) => {
      const { plugin, key, name } = one;
      const act = loginActOf(one);
      // Connected with nothing pending, and still not read: there is nothing to press.
      const said = one.state === 'connected' && one.face === undefined && act === undefined;
      if (said || (act === undefined && (one.state === 'connecting' || one.face !== undefined))) {
        return {
          id: JSON.stringify([plugin, key]),
          label: name,
          state: unchecked.has(keyOf(one)) ? 'Checks off' : said ? 'Not seen' : faceOf(one).word,
          run: undefined,
        };
      }

      const run = () => {
        void (act === undefined
          ? connections.store.connect(plugin, key)
          : connections.store.startOver(plugin, key));
      };

      return {
        id: JSON.stringify([plugin, key]),
        label: `${act === 'Sign in' ? 'Sign in to' : (act ?? 'Connect')} ${name}`,
        state: faceOf(one).word,
        run,
      };
    });
  // One the host has not seen and the list no longer holds, as of a plugin that stopped: it counts, and is not read.
  const listed = new Set(state.connections.map(keyOf));
  const gone = [...unseen]
    .filter(([key]) => !listed.has(key))
    .map(([key, name]) => ({ id: key, label: name, state: 'Not seen', run: undefined }));
  const total = state.connections.length + gone.length;
  return {
    total,
    read: total - unread.length - gone.length,
    unread: [...unread, ...gone],
    failed: state.failed,
    pending: false,
  };
}

export default function ProblemsTool({
  problems,
  open,
  connections,
}: {
  readonly problems: HostProblems;
  readonly open: OpenSubject;
  readonly connections?: HostConnections | undefined;
}) {
  const known = useSyncExternalStore(
    connections?.store.subscribe ?? NO_STORE.subscribe,
    connections?.store.getSnapshot ?? NO_STORE.getSnapshot,
  );
  // What resolved is loaded when there is something of it to say.
  const some = useSyncExternalStore(problems.subscribe, () => {
    const { resolved: entries, unread } = problems.getSnapshot();
    return entries === true || unread === true;
  });
  const [resolved, setResolved] = useState<Resolved>();
  // Its code did not arrive: it is asked for again at a Retry, or when the tool is drawn again.
  const [missing, setMissing] = useState(false);
  useEffect(() => {
    if (some && !missing) {
      import('./resolved')
        .then(({ resolvedOf }) => {
          setResolved(resolvedOf(problems));
        })
        .catch(() => {
          setMissing(true);
        });
    }
  }, [problems, some, missing]);

  let list = LISTS.get(problems);
  if (list === undefined) {
    list = createProblemsList(problems);
    LISTS.set(problems, list);
  }

  const off = useSyncExternalStore(list.subscribe, () => list.getSnapshot().off);
  const gaps = useSyncExternalStore(
    resolved?.subscribe ?? NO_STORE.subscribe,
    () => resolved?.getSnapshot().gaps,
  );
  const answered = useSyncExternalStore(
    resolved?.subscribe ?? NO_STORE.subscribe,
    () => (resolved?.getSnapshot().since ?? '') !== '',
  );
  const lost = useSyncExternalStore(
    problems.subscribe,
    () => problems.getSnapshot().unread === true,
  );
  const lostNow = useSyncExternalStore(problems.subscribe, () => problems.getSnapshot().lost);
  const unreadable =
    useSyncExternalStore(
      resolved?.subscribe ?? NO_STORE.subscribe,
      () => resolved?.getSnapshot().failed === true,
    ) || missing;
  // Undefined while the host says it has gaps that were not read yet, or could not be read the last time.
  const unseen = useMemo(
    () =>
      !lost
        ? new Map<string, string>()
        : answered && !unreadable
          ? new Map(gaps?.filter((gap) => gap.lasts).map((gap) => [gap.key, gap.connection]))
          : undefined,
    [lost, answered, unreadable, gaps],
  );
  const coverage = useMemo(() => {
    if (connections === undefined) {
      return undefined;
    }

    const found = coverageOf(connections, known, off, unseen);
    const retry = (): void => {
      setMissing(false);
      resolved?.retry();
    };

    // Those that the host says are lost, each with what a person can do about it where the list of connections has it.
    const lost = (lostNow ?? []).map((one) => {
      const [plugin, key] = one.split('\n');
      const id = JSON.stringify([plugin, key]);
      return (
        found.unread.find((item) => item.id === id || item.id === one) ?? {
          id,
          label: labelIn(known?.connections ?? [], plugin, key) ?? key,
          state: 'Not seen',
          run: undefined,
        }
      );
    });
    return { ...found, lost, ...(unseen === undefined && unreadable ? { retry } : {}) };
  }, [connections, known, off, unseen, unreadable, resolved, lostNow]);

  return (
    <ProblemsBody
      problems={list}
      open={open}
      resolved={resolved}
      coverage={coverage}
      details={(condition, finding, close, showUnder) => (
        <FindingDetail
          key={condition.key}
          host={problems}
          row={condition.linked === true ? undefined : condition}
          finding={finding}
          open={open}
          close={close}
          showUnder={showUnder}
        />
      )}
    />
  );
}
