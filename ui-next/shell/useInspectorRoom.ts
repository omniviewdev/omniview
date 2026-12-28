import { useEffect, useEffectEvent, useSyncExternalStore } from 'react';
import type { ShellInspector } from './registration';

/**
 * The least window, in px, that draws the right region: the page keeps 360 px (the mock's least page width, `--frame-page-min`) beside the 40 px rail and its 5 px gutter, the 244 px sidebar and its 5 px gutter, the region's 5 px gutter and its 360 px,
 * and the window's two 5 px gutters (360 + 40 + 5 + 244 + 5 + 5 + 360 + 10). The region does not give way and is not an overlay (the mock turns it into one in a narrower frame): in a narrower window it is not drawn. The native window's
 * least size, 1280 x 800, is above it; only a browser can be narrower.
 */
export const INSPECTOR_MIN_WINDOW = 1029;

/** Whether the window is wide enough to draw the right region now: the rule `useInspectorRoom` applies, which a page can ask before it shows anything. */
export const inspectorRoom = (): boolean => window.innerWidth >= INSPECTOR_MIN_WINDOW;

type Width = {
  readonly subscribe: (notify: () => void) => () => void;
  readonly room: () => boolean;
};

/** The window's width, read and listened to only while a registration has a region: a window without one holds no listener and reads nothing. */
const watched: Width = {
  subscribe: (notify) => {
    window.addEventListener('resize', notify);
    return () => {
      window.removeEventListener('resize', notify);
    };
  },
  room: inspectorRoom,
};
const unwatched: Width = { subscribe: () => () => undefined, room: () => true };

/**
 * Whether the window is wide enough to draw the right region. When a registration has one and the window is not, the owner is asked to close it (`onClose`), once each time that becomes so: when it is registered in a narrow window and
 * when the window narrows. The shell never closes it itself, and a window that widens again draws the region of a registration that is still there.
 */
export function useInspectorRoom(inspector: ShellInspector | undefined): boolean {
  const width = inspector === undefined ? unwatched : watched;
  const room = useSyncExternalStore(width.subscribe, width.room);
  const refused = inspector !== undefined && !room;
  const ask = useEffectEvent(() => {
    inspector?.onClose();
  });
  useEffect(() => {
    if (refused) {
      ask();
    }
  }, [refused, inspector]); // another registration while the window is narrow (another tab was shown) is asked too

  return room;
}
