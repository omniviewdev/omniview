/** What a person holds down now, and what waits until nothing is held. */
export type Held = {
  readonly any: () => boolean;
  /** Runs `run` now, or once nothing is held any more. Of several that wait, the last one given runs. */
  readonly after: (run: () => void) => void;
  /** Listens to the window from now on; answers what ends it. */
  readonly listen: () => () => void;
};

/** Keys and pointers are kept apart: a key let go says nothing of a pointer that is still down. A window that loses the focus hears no release, so it holds nothing from then on. */
export function createHeld(): Held {
  const keys = new Set<string>();
  const pointers = new Set<number>();
  let waiting: (() => void) | undefined;
  const any = () => keys.size > 0 || pointers.size > 0;
  const freed = () => {
    if (!any() && waiting !== undefined) {
      const run = waiting;
      waiting = undefined;
      run();
    }
  };

  const keyDown = (event: KeyboardEvent) => {
    keys.add(event.code);
  };

  const keyUp = (event: KeyboardEvent) => {
    // While Meta is down macOS tells no release of the other keys.
    if (event.key === 'Meta') {
      keys.clear();
    } else {
      keys.delete(event.code);
    }

    freed();
  };

  const pointerDown = (event: PointerEvent) => {
    pointers.add(event.pointerId);
  };

  const pointerUp = (event: PointerEvent) => {
    pointers.delete(event.pointerId);
    freed();
  };

  const left = () => {
    keys.clear();
    pointers.clear();
    freed();
  };

  return {
    any,
    after: (run) => {
      if (any()) {
        waiting = run;
      } else {
        waiting = undefined;
        run();
      }
    },
    listen: () => {
      // Taken on the way down, so that nothing that stops an event hides a press or its release.
      window.addEventListener('keydown', keyDown, true);
      window.addEventListener('keyup', keyUp, true);
      window.addEventListener('pointerdown', pointerDown, true);
      window.addEventListener('pointerup', pointerUp, true);
      window.addEventListener('pointercancel', pointerUp, true);
      window.addEventListener('blur', left);
      return () => {
        window.removeEventListener('keydown', keyDown, true);
        window.removeEventListener('keyup', keyUp, true);
        window.removeEventListener('pointerdown', pointerDown, true);
        window.removeEventListener('pointerup', pointerUp, true);
        window.removeEventListener('pointercancel', pointerUp, true);
        window.removeEventListener('blur', left);
      };
    },
  };
}
