import type {
  CardChange,
  CardResult,
  OrganizationState,
  SaidCard,
  SaidHome,
  SaidPage,
} from '../../../shell/organization/types';
import { addListener } from '../../../listen';

// The window's one copy of what the host says of the connections as a person organized them. It holds what it was told last, for Home, which then draws at once, and for what a plugin opened with no connection falls back to. It keeps nothing of its own.

/** What the store asks of the host. */
export type OrganizationApi = {
  /** Follows one page. `told` is called with each answer, and with nothing when the host cannot give one. Answers the end of it. */
  readonly follow: (page: number, told: (answer: SaidPage | undefined) => void) => () => void;
  /** The person opened the connection, or went to a tab of it. */
  readonly opened: (plugin: string, key: string) => Promise<unknown>;
  /** Takes a connection that is not listed off Home until it is listed again, or brings it back. */
  readonly putAway: (plugin: string, key: string, away: boolean) => Promise<unknown>;
  /** The person knows of what was lost, up to this one. */
  readonly confirm: (noted: number) => Promise<unknown>;
  /** Follows one card, as `follow` does a page. */
  readonly followCard: (
    plugin: string,
    key: string,
    told: (answer: SaidCard | undefined) => void,
  ) => () => void;
  /** The card as it is now. */
  readonly card: (plugin: string, key: string) => Promise<SaidCard>;
  /** A rejection that `isRefusal` knows wrote nothing. After any other nobody knows, and the same change is sent again. */
  readonly change: (change: CardChange) => Promise<CardResult>;
  /** Takes back the change that made a revision, under an operation of its own. */
  readonly undo: (operation: string, revision: number) => Promise<CardResult>;
};

export type OrganizationStore = Omit<OrganizationApi, 'follow'> & {
  readonly getSnapshot: () => OrganizationState;
  readonly subscribe: (listener: () => void) => () => void;
  /** Follows the host until the function it answers is called. */
  readonly attach: () => () => void;
  /** Asks again after the host could not say it. */
  readonly retry: () => void;
  /** The connection of a plugin that was opened last. */
  readonly last: (plugin: string) => string | undefined;
};

const ASKED: OrganizationState = { phase: 'asked' };

/** The pages as one answer, where they are all there and of one epoch: a row is named by its place among all of them. */
function joined(pages: ReadonlyMap<number, SaidPage>): SaidHome | undefined {
  const first = pages.get(0);
  if (first?.favourites === undefined || first.recents === undefined) {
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
    recents: first.recents,
    apps: first.apps ?? [],
    unread: first.unread ?? [],
    keepers: first.keepers ?? [],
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
    for (const listener of [...listeners]) {
      listener();
    }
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
    putAway: api.putAway,
    followCard: api.followCard,
    card: api.card,
    change: api.change,
    undo: api.undo,
    last: (plugin) => state.home?.apps.find((app) => app.plugin === plugin)?.last,
  };
}
