import { PageLineProvider } from '@omniviewdev/kit';
import { useLayoutEffect, useMemo, useSyncExternalStore, type ReactNode } from 'react';
import { addListener } from '../../listen';
import type { PlacesSource } from './types';
import type { ShellLaneFace } from '../registration';
import { ScopeLane } from '../ScopeLane';

/** What the header cell says where no place is on screen. */
export const HOME = 'Home';

/** Whether a page on screen has what it is read in (its namespace) in its own line. */
export type ScopeSeat = {
  readonly taken: () => boolean;
  readonly subscribe: (listener: () => void) => () => void;
  readonly take: () => () => void;
};

export function createScopeSeat(): ScopeSeat {
  let count = 0;
  const listeners = new Set<() => void>();
  const change = (by: number) => {
    const was = count > 0;
    count += by;
    if (was !== count > 0) {
      for (const listener of listeners) {
        listener();
      }
    }
  };
  return {
    taken: () => count > 0,
    subscribe: (listener) => addListener(listeners, listener),
    take: () => {
      change(1);
      return () => {
        change(-1);
      };
    },
  };
}

/** The connection of the page on screen, whose face is the one with a choice that is no dimension's, and what else the person can choose that the page is read in: what the page's own address holds is a fact of what it shows, which the page says. */
export function partsOf(scope: readonly ShellLaneFace[] | undefined): {
  readonly connection: ShellLaneFace | undefined;
  readonly others: readonly ShellLaneFace[];
} {
  const connection = scope?.find(
    (face) =>
      face.role === 'connection' || (face.picker !== undefined && face.dimension === undefined),
  );
  return {
    connection,
    others: scope?.filter((face) => face !== connection && face.picker !== undefined) ?? [],
  };
}

type PageScopeProps = {
  readonly seat: ScopeSeat;
  readonly label: string;
  readonly faces: readonly ShellLaneFace[];
};

function InLine({ seat, label, faces }: PageScopeProps) {
  // A page whose tab is hidden runs no effects, so only the one on screen says that it has it.
  useLayoutEffect(() => seat.take(), [seat]);
  return <ScopeLane label={label} faces={faces} />;
}

/** Around the pages of the window: each has one line, with what it is read in first. */
export function LinedPages({
  places,
  seat,
  label,
  scope,
  children,
}: Omit<PageScopeProps, 'faces'> & {
  readonly places: Pick<PlacesSource, 'getSnapshot' | 'subscribe'>;
  readonly scope: readonly ShellLaneFace[] | undefined;
  readonly children: ReactNode;
}) {
  const before = useMemo(() => {
    const { others } = partsOf(scope);
    return others.length === 0 ? undefined : <InLine seat={seat} label={label} faces={others} />;
  }, [seat, label, scope]);
  const { chosen } = useSyncExternalStore(places.subscribe, places.getSnapshot);
  return (
    <PageLineProvider before={before} said={chosen?.name ?? HOME}>
      {children}
    </PageLineProvider>
  );
}

/** What the page is read in, in the row of the tabs: for a page that has no line. */
export function RowScope({ seat, label, faces }: PageScopeProps) {
  const taken = useSyncExternalStore(seat.subscribe, seat.taken);
  return taken ? null : <ScopeLane label={label} faces={faces} />;
}
