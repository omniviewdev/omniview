// Whose Overview of an object a person sees (V6, contract 6 as amended by step 10). One pure function: what is there to show, what the person picked and whether the wait for a plugin that starts is over.

/** The host's own view of the type. */
export const HOST_VIEW = 'omniview';
/** The view of the plugin that owns the type. */
export const OWNER_VIEW = 'owner';

/** A view that fits the object. One that is off, gone or does not fit is not listed, so that a pick of it is kept and not used. */
export type OverviewOffer = {
  /** `OWNER_VIEW`, or the id of another plugin's offer. */
  readonly id: string;
  /** Its `when` names the type itself, and no pattern. */
  readonly exact: boolean;
  /** `starting`: its plugin is not up yet. `failed`: its code threw, or took too long. A view that is a file is always `ready`. */
  readonly state: 'ready' | 'starting' | 'failed';
};

export type OverviewVisit = {
  /** The host's page of the object, or a page that the owner wrote. */
  readonly page: 'host' | 'plugin';
  readonly offers: readonly OverviewOffer[];
  /** What the person chose for the type: `HOST_VIEW`, `OWNER_VIEW` or an offer's id. */
  readonly pick: string | undefined;
  /** The wait for a plugin that starts is over. */
  readonly waitedOut: boolean;
};

export type OverviewChoice = {
  /** What is drawn: `HOST_VIEW`, `OWNER_VIEW` or an offer's id. */
  readonly show: string;
  /** Still bars stand while the plugin of `show` starts. */
  readonly waiting?: true;
  /** The view that failed, which `show` stands in for. */
  readonly failed?: string;
};

/** How long still bars stand for a plugin that starts, before the host's own view is drawn for the visit. */
export const STARTING_LIMIT_MS = 5000;

/** What shows where the person chose nothing that is there: the owner's, else the one other view, else the one of those that name the type itself, else the host's. On a page the owner wrote, the owner's. */
function unpicked({ page, offers }: OverviewVisit): string {
  if (page === 'plugin' || offers.some(({ id }) => id === OWNER_VIEW)) {
    return OWNER_VIEW;
  }

  const exact = offers.filter((offer) => offer.exact);
  const first = exact.length > 0 ? exact : offers;
  // Install order never decides: two that are equal are neither.
  return first.length === 1 && first[0] !== undefined ? first[0].id : HOST_VIEW;
}

export function chooseOverview(visit: OverviewVisit): OverviewChoice {
  const { page, offers, pick, waitedOut } = visit;
  // The host's view is always there, and so is the tab of a page that its owner wrote.
  const there = (id: string) =>
    id === HOST_VIEW ||
    (id === OWNER_VIEW && page === 'plugin') ||
    offers.some((offer) => offer.id === id);
  const show = pick !== undefined && there(pick) ? pick : unpicked(visit);
  const offer = offers.find(({ id }) => id === show);
  const fallback =
    page === 'plugin' ||
    (show !== OWNER_VIEW && offers.some(({ id, state }) => id === OWNER_VIEW && state === 'ready'))
      ? OWNER_VIEW
      : HOST_VIEW;
  if (offer?.state === 'starting') {
    return waitedOut ? { show: fallback } : { show, waiting: true };
  }

  return offer?.state === 'failed' ? { show: fallback, failed: show } : { show };
}
