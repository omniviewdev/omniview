// Tuning for source views. Internal to the runtime: this module is not part of the package's public exports.

/** The host closes a hidden view after `viewdata.HiddenPause`. Only a pull or a returning reader needs to check the clock. */
const HIDDEN_PAUSE_MS = 5_000;
export function hiddenPausePassed(hiddenAt: number | undefined): boolean {
  return hiddenAt !== undefined && performance.now() - hiddenAt >= HIDDEN_PAUSE_MS;
}

/**
 * How long a collection's source view stays open after its last observer leaves, so a quick return reuses it. Connection readiness
 * lingers as long (`READINESS_LINGER_MS`), so the generation that keys a returning page's catalog, target and view is still current.
 */
export const VIEW_LINGER_MS = 300_000;

/**
 * The most released views kept open at once. Past it, the view released longest ago closes at once, those that only a prefetch acquired before those a page left (`PREFETCH_VIEW_LINGER_MS`). A page such as an overview holds several.
 * A view that only a prefetch acquired and has just been released is the last of those to go, and then it goes itself: it never costs a page's view its place.
 */
export const MAX_LINGERING_VIEWS = 16;

/**
 * The most records the released views may hold together, which bounds the memory they keep. Past it, the views released longest ago
 * close at once, in the same order. The view a page released last always stays, however many it holds.
 */
export const MAX_LINGERING_RECORDS = 10_000;

/** How long a view that only a prefetch acquired stays open after its release: a hover that no click follows keeps no source open for minutes. */
export const PREFETCH_VIEW_LINGER_MS = 30_000;
