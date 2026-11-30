// What the calls that open pages are held to (EX8, LH1). A contributed command's `openPage` (`extensionCommand.ts`) and a custom page's (`CustomPageContextV1.openPage`, `contributions.ts`, `askedPage`) take the same few short texts as parameters, and a page's new tabs come in a bounded burst,
// so that a loop with a bug in a plugin's page opens a handful of tabs and not a window full.

/** What `openPage` takes of the parameters of a page: how many, and how long each name and each value is. */
export const MAX_PARAMS = 16;
export const MAX_PARAM = 1024;

/** How many new tabs one page may open in any `NEW_TAB_WINDOW_MS`: a page that loops over `openPage` with `newTab` opens this many and is told once. */
export const MAX_NEW_TABS = 8;
export const NEW_TAB_WINDOW_MS = 1000;

/**
 * At most `limit` takes in any `windowMs`. `take()` says whether this one may go and, for one that may not, whether it is the first refusal of its burst, so that a flood is said once and not for every call. A refusal takes nothing: when the window has passed, takes go again. The clock is `performance.now` and is
 * given by a test.
 */
export function createBurst(limit: number, windowMs: number, now: () => number = () => performance.now()): () => { readonly allowed: boolean; readonly first: boolean } {
  let taken: number[] = [];
  let said = Number.NEGATIVE_INFINITY;
  return () => {
    const at = now();
    taken = taken.filter((when) => at - when < windowMs);
    if (taken.length < limit) {
      taken.push(at);
      return { allowed: true, first: false };
    }

    const first = at - said >= windowMs;
    if (first) {
      said = at;
    }

    return { allowed: false, first };
  };
}
