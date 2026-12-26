let presses = 0;
let counting = false;

const count = (event: Event) => {
  if (event.isTrusted && !('repeat' in event && event.repeat === true)) {
    presses += 1;
  }
};

/** Counts the presses of a person in this window from now on: a pointer or a key that goes down, and not the repeats of a key that is held. */
export function countPresses(): void {
  if (!counting) {
    counting = true;
    window.addEventListener('pointerdown', count, { capture: true, passive: true });
    window.addEventListener('keydown', count, { capture: true, passive: true });
  }
}

/** The number of the last press. */
export const lastPress = (): number => presses;
