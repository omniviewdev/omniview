import { ownKey } from '../../../shell/ownKey';

// Where the window keeps that a panel is starting. One whose last start never finished (its view held the window) is drawn closed, or every object of its type would hold it again, after a restart too. Only the marks that stood when the window started
// say so: a mark that another window or page sets while it draws the same panel is of a start that is going on.
const STARTING = ownKey('ov.panel.starting:');

let unfinished: ReadonlySet<string> = new Set();

/** Reads what never finished, once as the window starts. Where the window keeps nothing, all did. */
export function readPanelStarts(): void {
  try {
    unfinished = new Set(
      Object.keys(window.localStorage)
        .filter((key) => key.startsWith(STARTING))
        .map((key) => key.slice(STARTING.length)),
    );
  } catch {
    unfinished = new Set();
  }
}

/** Whether the start of a panel's view never finished. */
export const stuck = (offer: string): boolean => unfinished.has(offer);

export function starting(offer: string, on: boolean): void {
  try {
    if (on) {
      window.localStorage.setItem(STARTING + offer, '1');
    } else {
      window.localStorage.removeItem(STARTING + offer);
    }
  } catch {
    // A window that keeps nothing keeps no guard.
  }
}

/** The person opens the panel: it is tried again. */
export function retried(offer: string): void {
  unfinished = new Set([...unfinished].filter((one) => one !== offer));
  starting(offer, false);
}
