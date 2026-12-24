// The words of the page that the window needs before the page's body is loaded: its name, what a tab says for a route, why it is not offered, and what its loading says when it fails. They are in this file and not in `words.ts` so
// that the registration (`index.ts`, `page.tsx`) does not hold the page's other strings: those are loaded with the body.

/** What the tab and the palette call the page. */
export const PAGE = 'Graph';

/** What the tab says for a route: the page, and the resource it is about when it names one. */
export const pageTitle = (resource: string | undefined): string => (resource === undefined ? PAGE : `${PAGE} · ${resource}`);

/** Why the window does not offer the page: asked of a route that names it in a build with no graph history. */
export const NOT_IN_THIS_BUILD = 'Resource history is not in this version of Omniview.';

/** What the page says when its body could not be loaded or failed to draw: the host's own sentence for a page of its own that failed (`PluginHost`), with the page's Retry. */
export const FAILED_TO_DISPLAY = 'This page failed to display.';

/** What it says once Retry has failed too: the code of the page is not coming, and the window can be reloaded, which asks for it with a new load (an engine may keep a module that failed to load until the document is loaded again). */
export const COULD_NOT_LOAD = 'The Graph page could not be loaded.';
export const COULD_NOT_LOAD_HINT = 'Try again, or reload the window if it keeps failing.';
/** What it says when the page's styles did not load: a new attempt would not ask for them again, so only a new document can recover it. */
export const STYLES_NOT_LOADED_HINT = 'Its styles did not load. Reload the window to try again.';
export const RETRY = 'Retry';
export const RELOAD_WINDOW = 'Reload window';
