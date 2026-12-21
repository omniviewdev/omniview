import type { VisualKey, VisualReader } from '@omniviewdev/runtime/ui/v2';
import { useMemo, useSyncExternalStore } from 'react';

/** The packs of some types as a drawing read them: the same object until the hints of one of the types change. */
export type GraphPacks = Pick<VisualReader, 'get'>;

function copyOf(keys: readonly VisualKey[], source: VisualReader): GraphPacks {
  const held = new Map(keys.map((key) => [key, source.get(key)] as const));
  return { get: (key) => held.get(key) };
}

/** Not a hook: it keeps what the last answer of the store was, and mutates it, which a component must not. */
function storeOf(keys: readonly VisualKey[], source: VisualReader) {
  let packs = copyOf(keys, source);
  return {
    subscribe: (listener: () => void) => {
      const stops = keys.map((key) => source.subscribe(key, listener));
      return () => {
        for (const stop of stops) {
          stop();
        }
      };
    },
    snapshot: (): GraphPacks => {
      if (keys.some((key) => packs.get(key)?.graph !== source.get(key)?.graph)) {
        packs = copyOf(keys, source);
      }

      return packs;
    },
  };
}

/**
 * The packs of `keys` for a drawing made from their hints. The store tells a change only through `subscribe`, never by what `get` answered when the drawing was made, so the drawing is given a copy of what was there and made again when the hints of one of the
 * types change: the same object until then, as `useSyncExternalStore` needs. A change of style that leaves the hints alone draws nothing again.
 */
export function useGraphPacks(keys: readonly VisualKey[], source: VisualReader): GraphPacks {
  const store = useMemo(() => storeOf(keys, source), [keys, source]);
  return useSyncExternalStore(store.subscribe, store.snapshot);
}
