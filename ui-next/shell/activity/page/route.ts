import type { TabsStore } from '../../core/tabs/store';
import type { Route } from '../../core/tabs/types';
import type { Operations } from '../../panel/operations/types';
import { nameOf } from '../model';

/** The page of the operations among the host's: every one of them, or with `id` the one. */
export const OPERATIONS_PAGE = 'operations';

const textOf = ({ params }: Route, key: string): string | undefined => {
  const value = params[key];
  return typeof value === 'string' && value !== '' ? value : undefined;
};

export const runOf = (route: Route): string | undefined => textOf(route, 'id');

/** The names of the runs that a tab shows, as their records have them now. */
const names = new Map<string, string>();

/** What the tab of a run says: a route holds the id alone, so that nothing of a run is left in a tab when its record is gone. */
export const runNameOf = (route: Route): string | undefined => names.get(runOf(route) ?? '');

/** Keeps the tabs of the runs named as their records are. */
export function followRunNames(
  operations: Pick<Operations, 'getSnapshot' | 'subscribe'>,
  tabs: Pick<TabsStore, 'getSnapshot' | 'subscribe' | 'refresh'>,
): () => void {
  const sync = () => {
    const shown = new Set(
      Object.values(tabs.getSnapshot().tabs).flatMap(({ location: { route } }) =>
        route.kind === undefined &&
        route.plugin === 'host' &&
        route.contribution === OPERATIONS_PAGE
          ? [runOf(route)]
          : [],
      ),
    );
    if (shown.size === 0 && names.size === 0) {
      return;
    }

    const { rows, messages } = operations.getSnapshot();
    const now = new Map(
      [...rows, ...messages].filter(({ id }) => shown.has(id)).map((row) => [row.id, nameOf(row)]),
    );
    if (now.size === names.size && [...now].every(([id, name]) => names.get(id) === name)) {
      return;
    }

    names.clear();
    now.forEach((name, id) => names.set(id, name));
    tabs.refresh('host');
  };

  const stops = [operations.subscribe(sync), tabs.subscribe(sync)];
  sync();
  return () => {
    stops.forEach((stop) => {
      stop();
    });
  };
}
