let presses = 0;
let counting = false;
/** A pointer or a key went down, and the click it makes has not come. */
let down = false;

const count = (event: Event) => {
  if (!event.isTrusted) {
    return;
  }

  switch (event.type) {
    case 'pointerdown':
      down = true;
      presses += 1;
      break;
    case 'keydown':
      down = true;
      // A key that is held clicks again and again, and is one press.
      if (!('repeat' in event && event.repeat === true)) {
        presses += 1;
      }

      break;
    default:
      // A click that nothing went down for is a press too: an assistive tool presses so.
      if (!down) {
        presses += 1;
      }

      down = false;
  }
};

/** Counts the presses of a person in this window from now on. A script makes none: its events are not trusted. */
export function countPresses(): void {
  if (!counting) {
    counting = true;
    for (const type of ['pointerdown', 'keydown', 'click', 'auxclick']) {
      window.addEventListener(type, count, { capture: true, passive: true });
    }
  }
}

/** The number of the last press. */
export const lastPress = (): number => presses;
