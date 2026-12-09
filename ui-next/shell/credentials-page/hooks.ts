import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { SlotDeclaration } from './core/entry';
import type { CredentialsSnapshot, CredentialsStore } from './store';

// How the page's components read its store (`store.ts`): the whole state as one snapshot, the same object until something in it changes. The store listens to the host only while this is mounted.

/** The page's state. */
export function useCredentials(store: CredentialsStore): CredentialsSnapshot {
  return useSyncExternalStore(store.subscribe, store.getSnapshot);
}

const NO_SLOTS: readonly SlotDeclaration[] = [];

/** What the plugins declare as slots, as far as it has been read. */
export type SlotDeclarations = {
  /** The slots a plugin declares: none for one that has not answered, or that could not say. */
  readonly slotsOf: (plugin: string) => readonly SlotDeclaration[];
  /** Every plugin that is wanted has answered, so that a slot that nothing is bound to is known. */
  readonly read: boolean;
};

/**
 * What the plugins that can be asked declare as slots, read one plugin after another while `active` (only the connections' side of the page needs it: the side that lists credentials reads none of it) and kept when it is not, so that going back to the connections does not
 * read again unless the plugins that are asked have changed. A read is cheap and needs no keychain.
 */
export function useSlotDeclarations(store: Pick<CredentialsStore, 'declared'>, offering: ReadonlyArray<{ readonly id: string }>, active: boolean): SlotDeclarations {
  const wanted = offering.map((plugin) => plugin.id).join('\u0000');
  const [held, setHeld] = useState<{ readonly wanted: string; readonly slots: ReadonlyMap<string, readonly SlotDeclaration[]> } | undefined>(undefined);
  useEffect(() => {
    if (!active) {
      return undefined;
    }

    let live = true;
    void (async () => {
      const slots = new Map<string, readonly SlotDeclaration[]>();
      for (const id of wanted === '' ? [] : wanted.split('\u0000')) {
        slots.set(id, (await store.declared(id))?.slots ?? NO_SLOTS);
        if (!live) {
          return;
        }
      }

      setHeld({ wanted, slots });
    })();

    return () => {
      live = false;
    };
  }, [wanted, store, active]);

  const known = held?.wanted === wanted ? held.slots : undefined;
  const slotsOf = useMemo(() => (plugin: string): readonly SlotDeclaration[] => known?.get(plugin) ?? NO_SLOTS, [known]);
  return { slotsOf, read: known !== undefined };
}
