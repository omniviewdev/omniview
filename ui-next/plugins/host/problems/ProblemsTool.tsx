import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { FindingDetail } from '../checks/FindingDetail';
import { ProblemsBody } from '../../../shell/panel/problems/ProblemsBody';
import type { Coverage, Problems, Resolved } from '../../../shell/panel/problems/types';
import type { OpenSubject } from '../../../shell/panel/subject';
import type { ConnectionsState, HostConnections } from '../connections';
import { faceOf, loginActOf } from '../connections/words';
import { createProblemsList } from './list';
import type { HostProblems } from './store';

// The body of the Problems tool of a window, loaded when the tool is first drawn.

/** One list for each window's problems, so that the search and what was read stay while the panel is closed. */
const LISTS = new WeakMap<HostProblems, Problems>();

const NO_STORE = { subscribe: (): (() => void) => () => undefined, getSnapshot: (): undefined => undefined };

/** What of the window's connections is read now: the connected ones whose checks are not turned off. */
function coverageOf(connections: HostConnections, state: ConnectionsState | undefined, off: readonly string[]): Coverage {
  if (state === undefined || (!state.loaded && !state.failed)) {
    return { total: 0, read: 0, unread: [], failed: false, pending: true };
  }

  const unchecked = new Set(off);
  const isOff = (one: ConnectionsState['connections'][number]): boolean => one.state === 'connected' && unchecked.has(`${one.plugin}\n${one.key}`);
  // One that waits for its login reads nothing yet, whatever its state says.
  const unread = state.connections.filter((one) => one.state !== 'connected' || one.loggingIn === true || isOff(one)).map((one) => {
    const { plugin, key, name } = one;
    const act = loginActOf(one);
    if (isOff(one)) {
      return { id: JSON.stringify([plugin, key]), label: name, state: 'Checks off', run: undefined };
    }

    const run = one.state === 'connecting' ? undefined : () => {
      void (act === undefined ? connections.store.connect(plugin, key) : connections.store.startOver(plugin, key));
    };

    return { id: JSON.stringify([plugin, key]), label: `${act === 'Sign in' ? 'Sign in to' : (act ?? 'Connect')} ${name}`, state: faceOf(one).word, run };
  });
  return { total: state.connections.length, read: state.connections.length - unread.length, unread, failed: state.failed, pending: false };
}

export default function ProblemsTool({ problems, open, connections }: { readonly problems: HostProblems; readonly open: OpenSubject; readonly connections?: HostConnections | undefined }) {
  const known = useSyncExternalStore(connections?.store.subscribe ?? NO_STORE.subscribe, connections?.store.getSnapshot ?? NO_STORE.getSnapshot);
  // What resolved is loaded when there is something of it to say.
  const some = useSyncExternalStore(problems.subscribe, () => {
    const { resolved: entries, unread } = problems.getSnapshot();
    return entries === true || unread === true;
  });
  const [resolved, setResolved] = useState<Resolved>();
  useEffect(() => {
    if (some) {
      // One that does not arrive leaves the open list as it is, and is asked for again when the tool is drawn again.
      import('./resolved').then(({ resolvedOf }) => {
        setResolved(resolvedOf(problems));
      }).catch(() => undefined);
    }
  }, [problems, some]);

  let list = LISTS.get(problems);
  if (list === undefined) {
    list = createProblemsList(problems);
    LISTS.set(problems, list);
  }

  const off = useSyncExternalStore(list.subscribe, () => list.getSnapshot().off);
  const coverage = useMemo(() => (connections === undefined ? undefined : coverageOf(connections, known, off)), [connections, known, off]);

  return (
    <ProblemsBody
      problems={list}
      open={open}
      resolved={resolved}
      coverage={coverage}
      details={(condition, finding, close) => <FindingDetail key={condition.key} host={problems} row={condition} finding={finding} open={open} close={close} />}
    />
  );
}
