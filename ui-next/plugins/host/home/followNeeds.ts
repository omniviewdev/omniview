import type { HostConnections } from '../../../shell/connections/contracts';
import type { Operations } from '../../../shell/panel/operations/types';
import type { PluginSource } from '../../loader/pluginSource';
import { homeModelOf } from './homeModel';
import { loadedIn, needsOf, waitingRuns, type Need } from './needs';
import { putAway } from './putAway';

const NO_CONNECTIONS = { connections: [], read: new Set<string>(), failed: false };

/** Tells how many lines Home has under Needs you, whether Home is on screen or not: for its button. What changes at once is counted once. Answers what stops it. */
export function followNeeds(
  plugins: PluginSource,
  connections: HostConnections | undefined,
  operations: Pick<Operations, 'getSnapshot' | 'subscribe'>,
): (tell: (count: number) => void) => () => void {
  return (tell) => {
    const runs = waitingRuns(operations);
    const { store, organization, credentials } = connections ?? {};
    let needs: readonly Need[] = [];
    let told = 0;
    let read: readonly unknown[] = [];
    let timer: ReturnType<typeof setTimeout> | undefined;
    const count = (): void => {
      timer = undefined;
      const said = organization?.getSnapshot();
      if (said?.phase === 'asked') {
        return;
      }

      const entries = plugins.getSnapshot();
      const state = store?.getSnapshot() ?? NO_CONNECTIONS;
      const waiting = runs();
      const away = putAway.getSnapshot();
      // A run that goes on, and what else is none of this, changes none of these.
      const badge = credentials?.getSnapshot();
      const now = [entries, state.connections, said, waiting, away, badge];
      if (now.every((one, at) => one === read[at])) {
        return;
      }

      read = now;
      const { asks, rows } = homeModelOf(
        entries,
        state,
        said?.home,
        undefined,
        undefined,
        said?.phase !== 'unread',
      );
      needs = needsOf(
        {
          asks,
          entries,
          connections: state.connections,
          rows,
          runs: waiting,
          credentials: badge,
          away,
          canLoad: true,
          canOpen: true,
          canSet: true,
        },
        needs,
      );
      if (needs.length !== told) {
        told = needs.length;
        tell(told);
      }
    };

    const later = (): void => {
      timer ??= setTimeout(count);
    };

    let before = plugins.getSnapshot();
    // At once: one that starts again may have failed again when the lines are counted. A mark of one that was starting is over too: the person put away a failure that had passed.
    const loaded = (): void => {
      const now = plugins.getSnapshot();
      const [was, is] = [loadedIn(before), loadedIn(now)];
      before = now;
      putAway.dropHere((of) => was(of) || is(of));
      later();
    };

    const stops = [
      plugins.subscribe(loaded),
      ...[store, organization, credentials, operations, putAway].map((one) =>
        one?.subscribe(later),
      ),
    ];
    loaded();
    return () => {
      clearTimeout(timer);
      for (const stop of stops) {
        stop?.();
      }
    };
  };
}
