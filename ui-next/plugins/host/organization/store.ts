import type { OrganizationState, SaidHome, SaidPage } from '../../../shell/organization/types';
import { addListener, tellAll } from '../../../listen';
import type { OrganizationStore, OrganizationApi } from '../../../shell/organization/contracts';

const ASKED: OrganizationState = { phase: 'asked' };

/** The pages as one answer, where they are all there and of one epoch: a row is named by its place among all of them. */
function joined(pages: ReadonlyMap<number, SaidPage>): SaidHome | undefined {
  const first = pages.get(0);
  if (
    first?.favourites === undefined ||
    first.recents === undefined ||
    first.loose === undefined ||
    first.headings === undefined ||
    first.offers === undefined ||
    first.by === undefined
  ) {
    return undefined;
  }

  const all = Array.from({ length: first.pages }, (_, at) => pages.get(at));
  if (!all.every((page) => page?.version.epoch === first.version.epoch)) {
    return undefined;
  }

  return {
    rows: all.flatMap((page) => page?.rows ?? []),
    asks: first.asks ?? [],
    favourites: first.favourites,
    folders: first.folders ?? [],
    loose: first.loose,
    headings: first.headings,
    offers: first.offers,
    by: first.by,
    look: first.look,
    recents: first.recents,
    apps: first.apps ?? [],
    unread: first.unread ?? [],
    keepers: first.keepers ?? [],
    last: first.last,
    revision: first.version.revision,
  };
}

export function createOrganization(api: OrganizationApi): OrganizationStore {
  let state = ASKED;
  let attached = false;
  const pages = new Map<number, SaidPage>();
  const follows = new Map<number, () => void>();
  const listeners = new Set<() => void>();

  const publish = (next: OrganizationState): void => {
    state = next;
    tellAll(listeners);
  };

  const drop = (from: number): void => {
    for (const [page, stop] of [...follows]) {
      if (page >= from) {
        follows.delete(page);
        pages.delete(page);
        stop();
      }
    }
  };

  const follow = (page: number): void => {
    let ended = false;
    let stop: (() => void) | undefined;
    follows.set(page, () => {
      ended = true;
      stop?.();
    });
    stop = api.follow(page, (answer) => {
      if (!ended) {
        told(page, answer);
      }
    });
    // It may have ended while it began.
    if (ended as boolean) {
      stop();
    }
  };

  const told = (page: number, answer: SaidPage | undefined): void => {
    if (answer === undefined) {
      // What was told stays: it is not less true than nothing.
      publish({ ...state, phase: 'unread' });
      return;
    }

    pages.set(page, answer);
    if (page === 0) {
      drop(Math.max(1, answer.pages));
      for (let next = 1; next < answer.pages; next += 1) {
        if (!follows.has(next)) {
          follow(next);
        }
      }
    }

    const home = joined(pages);
    if (home !== undefined) {
      publish({ phase: 'ready', home });
    }
  };

  return {
    getSnapshot: () => state,
    subscribe: (listener) => addListener(listeners, listener),
    attach: () => {
      attached = true;
      follow(0);
      return () => {
        attached = false;
        drop(0);
      };
    },
    retry: () => {
      if (attached) {
        drop(0);
        follow(0);
      }
    },
    opened: api.opened,
    confirm: api.confirm,
    setLook: api.setLook,
    putAway: api.putAway,
    followCard: api.followCard,
    card: api.card,
    followFolder: api.followFolder,
    folder: api.folder,
    change: api.change,
    undo: api.undo,
    last: (plugin) => state.home?.apps.find((app) => app.plugin === plugin)?.last,
  };
}
