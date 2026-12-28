import type { AccessRoute } from '@omniviewdev/runtime/ui/v2';
import {
  captureConnectionReadiness,
  connectionReadinessStore,
  watchActionConnectionReadiness,
} from '../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';

const noop = () => undefined;

/** Keep an existing ready generation for an opening or draft without probing a cold route. */
export function pinActionReadiness(
  pluginID: string,
  { connection }: AccessRoute,
): {
  current(): boolean;
  /** Whether the pin is over though its connection is still there: it was made again, or is interrupted. */
  madeAgain(): boolean;
  /** Whether the connection was removed. */
  removed(): boolean;
  watch(notify: () => void): () => void;
} {
  const initial = captureConnectionReadiness(pluginID, connection);
  let pin = initial?.current() === true ? initial : undefined;
  let revoked = false;
  let listeners: Set<() => void> | undefined;
  let release: (() => void) | undefined;

  function retainPin(): void {
    if (pin !== undefined && (listeners?.size ?? 0) > 0 && release === undefined) {
      release = watchActionConnectionReadiness(pluginID, connection, () => {
        revoked = true;
        listeners?.forEach((notify) => {
          notify();
        });
      });
    }
  }

  function current(): boolean {
    if (revoked) {
      return false;
    }

    // A cold route is not probed. Once another observer or the native readiness
    // check makes it ready, keep that first generation for the rest of this intent.
    if (pin === undefined) {
      const observed = captureConnectionReadiness(pluginID, connection);
      if (observed?.current() !== true) {
        return true;
      }

      pin = observed;
    }

    if (!pin.current()) {
      return false;
    }

    retainPin();
    return !revoked;
  }

  function removed(): boolean {
    return connectionReadinessStore(pluginID, connection).getSnapshot().phase === 'not-found';
  }

  return {
    current,
    madeAgain: () => !current() && !removed(),
    removed,
    watch(notify) {
      if (!current()) {
        notify();
        return noop;
      }

      const watching = (listeners ??= new Set());
      watching.add(notify);
      retainPin();
      return () => {
        watching.delete(notify);
        if (watching.size === 0) {
          release?.();
          release = undefined;
        }
      };
    },
  };
}
