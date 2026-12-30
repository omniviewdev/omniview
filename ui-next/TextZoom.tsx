import { DEFAULT_TEXT_SIZE, TEXT_SIZES, type TextSize } from '@omniviewdev/kit';
import { useEffect, useRef } from 'react';
import { useChordRoute, withinChordTarget } from './shell/chords/router';

/**
 * The menu's zoom commands (View > Zoom In, Zoom Out, Reset Zoom) and the step each takes on the text size scale; 0 is the default size. The host sends one to the
 * window it was chosen in alone: the text size is the app's, so they work in every window, one with no plugin host included, and behind a modal.
 */
export const ZOOM_COMMANDS: Readonly<Record<string, -1 | 0 | 1>> = {
  'host.view.zoomIn': 1,
  'host.view.zoomOut': -1,
  'host.view.zoomReset': 0,
};

export type TextZoomProps = {
  /** The host commands the native menu sends this window. */
  readonly commands: ((listener: (command: unknown) => void) => () => void) | undefined;
  /** The size the window paints, or `undefined` before the host has said it. */
  readonly size: () => TextSize | undefined;
  /** Saves a size, and answers once the window paints what the host then holds: whether the save was taken. */
  readonly save: (size: TextSize) => Promise<boolean>;
};

/** The window's zoom: the native menu's items, and Mod and =. It draws nothing, and is a chunk of its own that the window fetches as it starts. */
export default function TextZoom({ commands, size, save }: TextZoomProps) {
  /** Takes one step of the text size, after the steps asked for before it. */
  const zoomBy = useRef<(step: -1 | 0 | 1) => void>(undefined);
  useEffect(() => {
    const zoom = async (step: -1 | 0 | 1) => {
      const painted = size();
      const next =
        painted === undefined
          ? undefined
          : step === 0
            ? DEFAULT_TEXT_SIZE
            : TEXT_SIZES[TEXT_SIZES.indexOf(painted) + step];
      if (next !== undefined && next !== painted) {
        await save(next);
      }
    };

    // One step at a time: each is taken from the size the one before it left painted, so two quick presses are two steps.
    let tail = Promise.resolve();
    const step = (by: -1 | 0 | 1) => {
      tail = tail.then(async () => zoom(by));
    };

    zoomBy.current = step;
    return commands?.((command) => {
      const by =
        typeof command === 'string' && Object.hasOwn(ZOOM_COMMANDS, command)
          ? ZOOM_COMMANDS[command]
          : undefined;
      if (by !== undefined) {
        step(by);
      }
    });
  }, [commands, size, save]);

  // The menu binds Mod and the plus key, which on most layouts is the shifted press. The press people make, Mod and =, is the page's (the keymap's `zoom` route).
  // An editor and a terminal keep it.
  useChordRoute('zoom', (event, { target, keymap }) => {
    if (
      keymap.route('zoom', event) === undefined ||
      withinChordTarget(target, '.monaco-editor, .xterm')
    ) {
      return;
    }

    event.preventDefault();
    if (!event.repeat) {
      zoomBy.current?.(1);
    }
  });

  return null;
}
