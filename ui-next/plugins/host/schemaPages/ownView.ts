import { useEffect, useState, useSyncExternalStore } from 'react';
import type { Listing, View as Admitted } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/views/models';
import { chooseOverview, OWNER_VIEW, STARTING_LIMIT_MS, type OverviewOffer } from '../overviewChoice';
import { windowViewFiles } from '../viewFiles';
import { DERIVED_VIEW, type Section, type View } from './view/view';

/** The type a visit asks a file for, in the representation the page reads it in. */
export type ViewedType = { readonly plugin: string; readonly type: string; readonly representation: string };

/** The file of the plugin that owns the type, where it fits: the plugin's own type, in one of the representations it names. */
export function ownFile(listing: Listing, { plugin, type, representation }: ViewedType): Admitted | undefined {
  return listing.views.find((view) => view.plugin === plugin && view.provider === plugin && view.type === type
    && (view.representations === undefined || view.representations.length === 0 || view.representations.includes(representation)));
}

/**
 * The view of one visit of the host's page of an object. The plugin's file is taken as it is when it is first asked for: one that changes or goes while the page is open changes nothing until the next visit. `undefined` while the host has not told
 * the views, which lasts `STARTING_LIMIT_MS` at most and then is the host's own view for the visit: the page shows no object before, so that all of a view is in the first frame that shows it. With no `viewed` no file is asked for.
 */
export function useOwnView(viewed: ViewedType | undefined): View | undefined {
  const files = windowViewFiles();
  const listing = useSyncExternalStore(files.subscribe, files.getSnapshot);
  const [decided, setDecided] = useState<View>();
  const [waitedOut, setWaitedOut] = useState(false);
  let view = decided;
  if (view === undefined && viewed !== undefined) {
    const file = listing === undefined ? undefined : ownFile(listing, viewed);
    let offers: readonly OverviewOffer[] = [];
    if (listing === undefined || file !== undefined) {
      offers = [{ id: OWNER_VIEW, exact: true, state: listing === undefined ? 'starting' : 'ready' }];
    }

    const choice = chooseOverview({ page: 'host', offers, pick: undefined, waitedOut });
    if (choice.waiting !== true) {
      // What the host admitted is the window's `Section` as it is: the names are the file's.
      view = choice.show === OWNER_VIEW && file !== undefined ? { file: true, sections: file.sections as unknown as readonly Section[] } : DERIVED_VIEW;
      setDecided(view);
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
