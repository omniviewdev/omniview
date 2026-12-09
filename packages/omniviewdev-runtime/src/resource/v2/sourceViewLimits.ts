// Tuning for source views. Internal to the runtime: this module is not part of the package's public exports.

/** Minimum time between listener deliveries for one source view. */
export const MIN_DELIVERY_INTERVAL_MS = 100;

/**
 * How long a collection's source view stays open after its last observer leaves, so a quick return reuses it. Connection readiness
 * lingers as long (`READINESS_LINGER_MS`), so the generation that keys a returning page's catalog, target and view is still current.
 */
export const VIEW_LINGER_MS = 300_000;

/** The most released views kept open at once. Past it, the view released longest ago closes at once. A page such as an overview holds several. */
export const MAX_LINGERING_VIEWS = 16;

/**
 * The most records the released views may hold together, which bounds the memory they keep. Past it, the views released longest ago
 * close at once. The view released last always stays, however many it holds.
 */
export const MAX_LINGERING_RECORDS = 10_000;

/** How long a view that only a prefetch acquired stays open after its release: a hover that no click follows keeps no source open for minutes. */
export const PREFETCH_VIEW_LINGER_MS = 30_000;
