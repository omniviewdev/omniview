import { useEffect, useState, useSyncExternalStore } from 'react';
import type {
  Listing,
  View as Admitted,
} from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/views/models';
import type { HeldViews } from '../../../shell/plugins-page/viewFiles';
import {
  chooseOverview,
  OWNER_VIEW,
  STARTING_LIMIT_MS,
  type OverviewOffer,
} from '../detail/overviewChoice';
import { windowViewFiles } from '../../../shell/plugins-page/viewFiles';
import { DERIVED_VIEW, type Section, type View } from './view/view';

/** The type a visit asks a file for, in the representation the page reads it in. */
export type ViewedType = {
  readonly plugin: string;
  readonly type: string;
  readonly representation: string;
};

/** The file of the plugin that owns the type, where it fits: the plugin's own type, in one of the representations it names. */
export function ownFile(
  listing: Listing | HeldViews,
  { plugin, type, representation }: ViewedType,
): Admitted | undefined {
  return listing.views.find(
    (view) =>
      view.plugin === plugin &&
      view.provider === plugin &&
      view.type === type &&
      fits(view.representations, representation),
  );
}

const fits = (representations: readonly string[] | undefined, representation: string): boolean =>
  representations === undefined ||
  representations.length === 0 ||
  representations.includes(representation);

/** How long after a person asks anew the file is taken: the host reads an edited file 150 ms after its last write, and then the window reads what the host admits. */
const SETTLE_MS = 500;

/**
 * The view of one visit of the host's page of an object. The plugin's file is taken as it is when it is first asked for: one that changes or goes while the page is open changes nothing until the next visit. `undefined` while the host has not told
 * the views, which lasts `STARTING_LIMIT_MS` at most and then is the host's own view for the visit: the page shows no object before, so that all of a view is in the first frame that shows it. With no `viewed` no file is asked for. A change of `asked` takes the file as it is by then.
 */
export function useOwnView(viewed: ViewedType | undefined, asked = 0): View | undefined {
  const files = windowViewFiles();
  const listing = useSyncExternalStore(files.subscribe, files.getSnapshot);
  const [decided, setDecided] = useState<{ readonly view: View; readonly asked: number }>();
  const [waitedOut, setWaitedOut] = useState(false);
  // What was asked for and is due: a person may ask right after a save, before the host has read the file.
  const [due, setDue] = useState(asked);
  useEffect(() => {
    if (asked === due) {
      return undefined;
    }

    const settle = setTimeout(() => {
      setDue(asked);
    }, SETTLE_MS);
    return () => {
      clearTimeout(settle);
    };
  }, [asked, due]);
  // A file that no longer fits what the page reads is let go, and the view is decided again. So it is when a person asks anew, once the listing can answer: what is drawn stays until then.
  const unfit =
    decided !== undefined &&
    viewed !== undefined &&
    !fits(decided.view.representations, viewed.representation);
  const again =
    decided !== undefined &&
    viewed !== undefined &&
    decided.asked !== due &&
    listing !== undefined &&
    listing.stale !== true &&
    !listing.pending.includes(viewed.plugin);
  let view = unfit || again ? undefined : decided?.view;
  if (view === undefined && viewed !== undefined) {
    const file = listing === undefined ? undefined : ownFile(listing, viewed);
    // With no file in it, a listing that is being read again, or that says the plugin's files are not read yet, is no answer of no file.
    const starting =
      file === undefined &&
      (listing === undefined || listing.stale === true || listing.pending.includes(viewed.plugin));
    let offers: readonly OverviewOffer[] = [];
    if (starting || file !== undefined) {
      offers = [{ id: OWNER_VIEW, exact: true, state: starting ? 'starting' : 'ready' }];
    }

    const choice = chooseOverview({ page: 'host', offers, pick: undefined, waitedOut });
    if (choice.waiting !== true) {
      // What the host admitted is the window's `Section` as it is: the names are the file's.
      view =
        choice.show === OWNER_VIEW && file !== undefined
          ? {
              file: true,
              representations: file.representations,
              sections: file.sections as unknown as readonly Section[],
            }
          : DERIVED_VIEW;
      setDecided({ view, asked: due });
    }
  }

  const waiting = viewed !== undefined && view === undefined;
  useEffect(() => {
    if (!waiting) {
      return undefined;
    }

    const limit = setTimeout(() => {
      setWaitedOut(true);
    }, STARTING_LIMIT_MS);
    return () => {
      clearTimeout(limit);
    };
  }, [waiting]);
  return viewed === undefined ? DERIVED_VIEW : view;
}
