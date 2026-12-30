// Provenance: carried as an engine from omniviewdev/ui at 65bbefb, packages/base-ui/src/system/useVirtualizerSnapshot.ts (last changed by 877ab26).
// The body is unchanged. It adapts TanStack Virtual's imperative core to React with useSyncExternalStore: the snapshot object changes only
// when the virtual item array or the total size changes, so a scroll event that moves no row boundary renders nothing. Register: T-05.
import { useEffect, useLayoutEffect, useState, useSyncExternalStore } from 'react';
import {
  Virtualizer,
  elementScroll,
  observeElementOffset,
  type VirtualItem,
  type VirtualizerOptions,
} from '@tanstack/react-virtual';
import { addListener } from '../shared/listen';
import { followSize } from '../shared/useMeasure';

type DefaultedOptions = 'observeElementRect' | 'observeElementOffset' | 'scrollToFn';
export type VirtualizerSnapshotOptions<TScroll extends Element, TItem extends Element> = Omit<
  VirtualizerOptions<TScroll, TItem>,
  DefaultedOptions
> &
  Partial<Pick<VirtualizerOptions<TScroll, TItem>, DefaultedOptions>>;

// The core's own observer is a second one on the scroll element, and one that is told of an element a render of the measures' observer has
// just resized is a page error. So the size is followed through that one observer.
function observeElementRect<TScroll extends Element, TItem extends Element>(
  instance: Virtualizer<TScroll, TItem>,
  report: (rect: { width: number; height: number }) => void,
) {
  const element = instance.scrollElement;
  return element === null ? undefined : followSize(element as Element as HTMLElement, report);
}

const useIsomorphicLayoutEffect = typeof document === 'undefined' ? useEffect : useLayoutEffect;

function createVirtualizerStore<TScroll extends Element, TItem extends Element>(
  options: VirtualizerSnapshotOptions<TScroll, TItem>,
) {
  const instance = new Virtualizer<TScroll, TItem>({
    observeElementRect,
    observeElementOffset,
    scrollToFn: elementScroll,
    ...options,
  });
  const listeners = new Set<() => void>();
  let snapshot: { virtualItems: VirtualItem[]; totalSize: number } | undefined;
  return {
    instance,
    subscribe(listener: () => void) {
      return addListener(listeners, listener);
    },
    notify() {
      for (const listener of listeners) {
        listener();
      }
    },
    getSnapshot() {
      const virtualItems = instance.getVirtualItems();
      const totalSize = instance.getTotalSize();
      if (snapshot?.virtualItems !== virtualItems || snapshot.totalSize !== totalSize) {
        snapshot = { virtualItems, totalSize };
      }

      return snapshot;
    },
  };
}

/** Adapts the imperative Virtual core lifecycle to React's snapshot subscription contract. */
export function useVirtualizerSnapshot<TScroll extends Element, TItem extends Element>(
  options: VirtualizerSnapshotOptions<TScroll, TItem>,
) {
  const [store] = useState(() => createVirtualizerStore(options));
  const { instance } = store;
  // Match the official adapter: synchronize options during render, mount once,
  // and reconnect observers after every commit. React owns all DOM positioning.
  instance.setOptions({
    observeElementRect,
    observeElementOffset,
    scrollToFn: elementScroll,
    ...options,
    onChange: (virtualizer, sync) => {
      store.notify();
      options.onChange?.(virtualizer, sync);
    },
  });
  useIsomorphicLayoutEffect(() => instance._didMount(), [instance]);
  useIsomorphicLayoutEffect(() => {
    instance._willUpdate();
  });
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot, store.getSnapshot);
  return {
    ...snapshot,
    measureElement: instance.measureElement,
    scrollToIndex: instance.scrollToIndex,
    measure: instance.measure,
  };
}
