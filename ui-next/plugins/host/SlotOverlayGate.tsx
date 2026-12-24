import { lazy, Suspense, useSyncExternalStore, type ComponentProps } from 'react';
import type { SlotOverlay } from './SlotOverlay';

// The overlay is for a person who turned it on: its layer is loaded then and not with the window. One that cannot be loaded draws nothing, and the window stays.
const Overlay = lazy(async () => import('./SlotOverlay').then(loaded => ({ default: loaded.SlotOverlay }), () => ({ default: (_: ComponentProps<typeof SlotOverlay>) => null })));

export function SlotOverlayGate(props: ComponentProps<typeof SlotOverlay>) {
  const on = useSyncExternalStore(props.slots.subscribe, props.slots.getSnapshot);
  return on && props.authority !== null ? <Suspense fallback={null}><Overlay {...props} /></Suspense> : null;
}
