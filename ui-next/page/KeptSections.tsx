import { Activity, Fragment, useContext, useState, useSyncExternalStore, type ReactNode } from 'react';
import { countedDrafts, DraftScope } from '../shell/useHeldDraft';

// The sections of one strip, as far as they are drawn: the one on screen, and every other in which a form holds typed text, kept out of sight with it (`Activity`, as a tab's page is kept). A section that holds nothing is drawn as it was before this: one
// place, which the section chosen next takes over.

type Place = { readonly key: number; readonly section: string };

/** What each place holds, told after the commit that held or let go: the holding is done where nothing may be drawn again (`useHeldDraft`). */
function createPlaces() {
  const counts = new Map<number, ReturnType<typeof countedDrafts>>();
  const listeners = new Set<() => void>();
  const changed = () => {
    queueMicrotask(() => {
      for (const listener of [...listeners]) {
        listener();
      }
    });
  };

  return {
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    /** The places that hold text, as text. */
    holding: (): string => [...counts].flatMap(([key, drafts]) => (drafts.holds() ? [key] : [])).join(' '),
    /** One for the life of a place, so that its drafts are not taken anew at each draw. */
    draftsOf: (key: number, around: Parameters<typeof countedDrafts>[0]) => {
      let drafts = counts.get(key);
      if (drafts === undefined) {
        counts.set(key, drafts = countedDrafts(around, changed));
      }

      return drafts;
    },
  };
}

/** The places after `current` came on screen: those that hold text stay, and it takes the first that holds none. The same list when nothing changes. */
function arranged(places: readonly Place[], current: string, holds: (key: number) => boolean, has: (section: string) => boolean): readonly Place[] {
  const own = places.find((place) => place.section === current);
  const free = own ?? places.find((place) => !holds(place.key));
  const next = places.flatMap((place) => {
    if (place === free) {
      return [own === undefined ? { key: place.key, section: current } : place];
    }

    return holds(place.key) && has(place.section) ? [place] : [];
  });
  if (free === undefined) {
    next.push({ key: Math.max(-1, ...places.map((place) => place.key)) + 1, section: current });
  }

  return next.length === places.length && next.every((place, index) => place === places[index]) ? places : next;
}

/** `has` says whether the strip still has a section: one that is gone takes what it held with it. `children` draws a section, the same whether it is on screen or not. */
export function KeptSections({ current, has, children }: { readonly current: string; readonly has: (section: string) => boolean; readonly children: (section: string) => ReactNode }) {
  const around = useContext(DraftScope);
  const [store] = useState(createPlaces);
  const held = useSyncExternalStore(store.subscribe, store.holding);
  const [places, setPlaces] = useState<readonly Place[]>(() => [{ key: 0, section: current }]);
  const holding = new Set(held.split(' '));
  const next = arranged(places, current, (key) => holding.has(String(key)), has);
  if (next !== places) {
    setPlaces(next);
  }

  return (
    <Fragment>
      {next.map((place) => (
        <Activity key={place.key} mode={place.section === current ? 'visible' : 'hidden'}>
          <DraftScope value={store.draftsOf(place.key, around).scope}>{children(place.section)}</DraftScope>
        </Activity>
      ))}
    </Fragment>
  );
}
