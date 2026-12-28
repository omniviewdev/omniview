import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useState,
  useSyncExternalStore,
  type ComponentProps,
} from 'react';
import type { SlotOverlay } from './SlotOverlay';

// The overlay is for a person who turned it on: its layer is loaded then and not with the window. One that cannot be loaded is said, and the switch goes off, so that the next press loads it anew.
type Props = ComponentProps<typeof SlotOverlay>;

function Lost({ onLost }: { readonly onLost: () => void }) {
  useEffect(() => {
    onLost();
  }, [onLost]);
  return null;
}

const overlay = () =>
  lazy(async () =>
    import('./SlotOverlay').then(
      (loaded) => ({ default: loaded.SlotOverlay }),
      () => ({ default: Lost as never }),
    ),
  );

export function SlotOverlayGate({
  onUnloaded,
  ...props
}: Props & { readonly onUnloaded: () => void }) {
  const { slots } = props;
  const on = useSyncExternalStore(slots.subscribe, slots.getSnapshot);
  const [Overlay, setOverlay] = useState(overlay);
  const lost = useCallback(() => {
    slots.set(false);
    setOverlay(overlay);
    onUnloaded();
  }, [slots, onUnloaded]);
  return on && props.authority !== null ? (
    <Suspense fallback={null}>
      <Overlay {...props} {...{ onLost: lost }} />
    </Suspense>
  ) : null;
}
