import { StaleIndicator } from '@omniviewdev/kit';

// The mark of a page that follows the history of the host and is not told when it changes. Every page that follows the graph through a binding draws it when the binding says that nothing keeps its answer current (the host has not granted the watch the answer depends on,
// let go of it, or the page's events do not reach it), so that a page that no longer learns of changes says so and is not left showing what may be out of date. It is the kit's stale mark, the warning glyph alone, and the same one wherever it is drawn: what a page that is not live
// shows is what may be out of date. It appears once the page has been not live for the kit's grace, so a page that is on its way to being live (it has asked, and the host has not answered yet) never shows it.

/** What the mark is called: its name, and the whole of its tip. It is never drawn. */
export const NOT_LIVE = 'Not live';

/** What it means, read to assistive technology after its name and drawn nowhere. */
export const NOT_LIVE_DESCRIPTION =
  'Changes are not arriving, so what is shown may be out of date.';

/** The mark for a page that knows whether the host keeps it current: from the state of its binding. */
export function NotLiveMark({ live }: { readonly live: boolean }) {
  return live ? null : <StaleIndicator label={NOT_LIVE} description={NOT_LIVE_DESCRIPTION} />;
}
