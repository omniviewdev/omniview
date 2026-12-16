import { StaleIndicator } from '@omniviewdev/kit';
import type { GraphHistoryFollowed, GraphHistoryFollower } from '@omniviewdev/runtime/api';
import { useEffect, useState } from 'react';

// The mark of a page that follows the history of the host and is not told when it changes. Every page that follows the history through the window's follower draws it when the follower says that the page is not live (the host has not granted what the
// page follows with, let go of it, or the page's events do not reach it), so that a page that no longer learns of changes says so and is not left showing what may be out of date. It is the kit's stale mark, the warning glyph alone, and the same one
// wherever it is drawn: what a page that is not live shows is what may be out of date. It appears once the page has been not live for the kit's grace, so a page that is on its way to being live (it has asked, and the host has not answered yet) never shows it.

/** What the mark is called: its name, and the whole of its tip. It is never drawn. */
export const NOT_LIVE = 'Not live';

/** What it means, read to assistive technology after its name and drawn nowhere. */
export const NOT_LIVE_DESCRIPTION = 'Changes are not arriving, so what is shown may be out of date.';

/**
 * Whether the follower tells the page of the changes of `target` (the recording and the record of every connection when none), which is false until the host has granted what the page follows with, and whether what the page shows through the connections its links
 * reach is told of as well: a page that is told of less than it shows may be out of date, as one that is told of nothing may.
 */
export function useLive(changes: GraphHistoryFollower, target?: GraphHistoryFollowed): boolean {
  const [live, setLive] = useState(false);
  const pluginID = target?.pluginID;
  const connectionID = target?.connectionID;
  useEffect(
    () =>
      changes.onLive(pluginID === undefined || connectionID === undefined ? undefined : { pluginID, connectionID }, (isLive, complete) => {
        setLive(isLive && complete);
      }),
    [changes, pluginID, connectionID],
  );
  return live;
}

/** The mark for a page that follows through `changes` and asks the follower itself. */
export function NotLive({ changes, target }: { readonly changes: GraphHistoryFollower; readonly target?: GraphHistoryFollowed }) {
  return useLive(changes, target) ? null : <StaleIndicator label={NOT_LIVE} description={NOT_LIVE_DESCRIPTION} />;
}

/** The same mark for a page that keeps whether it is live itself, as the model of the Graph page does. */
export function NotLiveMark({ live }: { readonly live: boolean }) {
  return live ? null : <StaleIndicator label={NOT_LIVE} description={NOT_LIVE_DESCRIPTION} />;
}
