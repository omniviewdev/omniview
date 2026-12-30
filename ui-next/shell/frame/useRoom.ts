import { useCallback, useLayoutEffect, useState, useSyncExternalStore } from 'react';
import { isFramelessWindow, isFullscreenWindow, isNativeWindow } from '../core/native';

const onResize = (listener: () => void): (() => void) => {
  window.addEventListener('resize', listener);
  return () => {
    window.removeEventListener('resize', listener);
  };
};

/** The width of the window. */
export const useWindowWidth = (): number => useSyncExternalStore(onResize, () => window.innerWidth);

/** Whether the system draws the window's own controls over the row (`TopRow`). The app's window on Windows has none of the system's: the row ends with its own (`WindowControls`). */
export function useWindowControls(): boolean {
  const [native] = useState(
    () =>
      isNativeWindow() && !isFramelessWindow() && !window.navigator.platform.startsWith('Linux'),
  );
  return !useSyncExternalStore(onResize, isFullscreenWindow) && native;
}

/** What a letter takes where nothing can measure it. */
const LETTER = 7;
let context: CanvasRenderingContext2D | null | undefined;
const known = new Map<string, number>();

/** The width of one line of text, without a layout of the page. */
function widthOf(text: string, font: string): number {
  const id = `${font}\n${text}`;
  let width = known.get(id);
  if (width === undefined) {
    try {
      context ??= document.createElement('canvas').getContext('2d');
    } catch {
      context = null;
    }

    if (context) {
      context.font = font;
    }

    width = Math.ceil(context?.measureText(text).width ?? text.length * LETTER);
    known.set(id, width);
  }

  return width;
}

/**
 * Measures text in the type of the row, whose chip `probe` is attached to: that chip changes its size with the type and its scale, and all is measured again then.
 */
export function useTextWidth(): {
  readonly probe: (element: HTMLElement | null) => (() => void) | undefined;
  /** The width of the chip itself. */
  readonly own: number;
  readonly width: (text: string, strong?: boolean) => number;
} {
  const [type, setType] = useState({ family: 'sans-serif', size: 13, own: 0 });
  const probe = useCallback((element: HTMLElement | null) => {
    if (element === null) {
      return undefined;
    }

    const read = (): void => {
      known.clear();
      const { fontFamily, fontSize } = getComputedStyle(element);
      setType({
        family: fontFamily || 'sans-serif',
        size: Number.parseFloat(fontSize) || 13,
        own: element.getBoundingClientRect().width,
      });
    };

    read();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(read);
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, []);
  // The face may come after the first frame, in the same width.
  useLayoutEffect(() => {
    const fonts = document.fonts as FontFaceSet | undefined;
    const again = (): void => {
      known.clear();
      setType((now) => ({ ...now }));
    };

    fonts?.addEventListener('loadingdone', again);
    return () => {
      fonts?.removeEventListener('loadingdone', again);
    };
  }, []);
  return {
    probe,
    own: type.own,
    width: (text, strong = false) =>
      widthOf(
        text,
        `${strong ? '600' : '400'} ${String(strong ? type.size - 1 : type.size)}px ${type.family}`,
      ),
  };
}
