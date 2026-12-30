import { useCallback, useEffect, useSyncExternalStore } from 'react';
import { visualStore } from './host';
import type { VisualKey } from './keys';
import type { VisualStyle } from './types';

/** The default the host made for a connection is the kit's `Avatar`'s to draw: to any other reader the connection has no visual until somebody chose one. */
const chosen = (style: VisualStyle | undefined): VisualStyle | undefined =>
  style?.auto === true ? undefined : style;

/**
 * The visual the host resolved for `key`, else the default of `typeKey`, else none (the caller draws its fallback). It subscribes to those two
 * keys alone and re-renders only when one of them changes. To draw the visual, use the kit's `ResourceGlyph`, which reads the same store.
 */
export function useVisual(key?: VisualKey, typeKey?: VisualKey): VisualStyle | undefined {
  const subscribe = useCallback(
    (listener: () => void) => {
      const stopOwn = key ? visualStore.subscribe(key, listener) : undefined;
      const stopType = typeKey ? visualStore.subscribe(typeKey, listener) : undefined;
      return () => {
        stopOwn?.();
        stopType?.();
      };
    },
    [key, typeKey],
  );
  const get = useCallback(
    () =>
      chosen(key ? visualStore.get(key) : undefined) ??
      (typeKey ? visualStore.get(typeKey) : undefined),
    [key, typeKey],
  );
  return useSyncExternalStore(subscribe, get, get);
}

/**
 * Keeps the host telling this window about `key` while the component is mounted, for a key no open view covers: a tab's resource, a palette or
 * Problems row. Watches are counted and sent in batches; a resource's watch covers its parts. Rows of a view never need one, and neither does a
 * described thing (`like:`), which the store watches for whoever reads it.
 */
export function useWatchedVisual(key?: VisualKey): void {
  useEffect(() => (key ? visualStore.watch(key) : undefined), [key]);
}
