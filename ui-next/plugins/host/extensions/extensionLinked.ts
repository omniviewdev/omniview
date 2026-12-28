import type { LinkedResource } from '@omniviewdev/kit';
import type { PluginGraphClient } from '@omniviewdev/runtime/api';
import type { LinkedRowV2, LinkedV2, OfferLinkedV2 } from '@omniviewdev/runtime/ui/extensions/v2';

// What a contributor to a page is linked to: one read of the host for each contributor and subject, which asks about each selection its offers and conditions make, and what each is answered. The host decides: nothing here filters or guesses.

/** What the host answered one ask: its verdict over every link, and the rows. */
export type AskRows = {
  readonly linked: PluginGraphClient.AskAnswer['linked'];
  readonly rows: readonly LinkedRowV2[];
  readonly truncated: boolean;
  readonly coverage: PluginGraphClient.AskAnswer['coverage'];
  /** A type the ask names that the contributor's plugin does not have. */
  readonly refused?: string | undefined;
  /** The types of an ask of another plugin that are not shared with the contributor. */
  readonly notLent?: readonly string[] | undefined;
  /** What each row's handle names, which a contributor is never given: a press on the row opens it ([linkedTargetsFor]). */
  readonly targets: ReadonlyMap<string, LinkedResource>;
};
/** What the host read for one contributor, by ask, or why it has nothing. */
export type LinkedAnswer =
  | Exclude<LinkedV2, { readonly state: 'ready' }>
  | { readonly state: 'ready'; readonly asks: ReadonlyMap<string, AskRows> };
/** The one read a contributor asks of a page's subject, for the load of the contributor that asks it. */
export type LinkedWant = {
  readonly contributor: string;
  readonly load: string;
  readonly asks: readonly PluginGraphClient.LinkedAsk[];
};
/** What one offer bound to a point of the page reads: what it declares, and what its binding's condition asks. */
export type LinkedUse = {
  readonly contributor: string;
  readonly load: string;
  readonly linked: OfferLinkedV2 | undefined;
  /** The offer is not open: nothing is read of its `linked`, only what its conditions test, as it would be read open. */
  readonly closed?: boolean | undefined;
  readonly when:
    | ReadonlyArray<{
        readonly linked?: string | undefined;
        readonly of?: string | undefined;
        readonly field?: string | undefined;
        readonly equals?: unknown;
      }>
    | undefined;
};

const LOADING: LinkedV2 = Object.freeze({ state: 'loading' });

/** Which ask a selection is: the same for every offer and condition that selects the same. */
export const askId = (
  kinds: readonly string[],
  relationships: readonly string[] | undefined,
  weak: boolean,
  of?: string,
): string =>
  JSON.stringify([
    [...kinds].sort(),
    relationships ? [...relationships].sort() : null,
    weak,
    ...(of === undefined ? [] : [of]),
  ]);

function askOf(
  kinds: readonly string[],
  relationships: readonly string[] | undefined,
  weak: boolean,
  of: string | undefined,
): PluginGraphClient.LinkedAsk {
  return {
    id: askId(kinds, relationships, weak, of),
    ...(of === undefined ? {} : { of }),
    kinds: [...kinds].sort(),
    ...(relationships ? { relationships: [...relationships].sort() } : {}),
    ...(weak ? { weak } : {}),
  };
}

/** One read for each contributor that reads links, with an ask for each selection. A condition names no relationship, and takes the probable links when its offer does. */
export function wantsOf(uses: readonly LinkedUse[]): LinkedWant[] {
  const wants = new Map<string, { load: string; asks: Map<string, PluginGraphClient.LinkedAsk> }>();
  for (const { contributor, load, linked, closed, when } of uses) {
    const weak = linked?.includeWeak === true;
    const asks = [
      ...(linked && !closed ? [askOf(linked.kinds, linked.relationships, weak, linked.of)] : []),
      ...(when?.flatMap((test) =>
        test.linked === undefined ? [] : [askOf([test.linked], undefined, weak, test.of)],
      ) ?? []),
    ];
    if (!asks.length) {
      continue;
    }

    let want = wants.get(contributor);
    if (!want) {
      wants.set(contributor, (want = { load, asks: new Map() }));
    }

    for (const ask of asks) {
      want.asks.set(ask.id, ask);
    }
  }

  return [...wants]
    .sort(([a], [b]) => (a < b ? -1 : 1))
    .map(([contributor, { load, asks }]) => ({ contributor, load, asks: [...asks.values()] }));
}

const askFor = (answer: LinkedAnswer | undefined, offer: OfferLinkedV2): AskRows | undefined =>
  answer?.state === 'ready'
    ? answer.asks.get(askId(offer.kinds, offer.relationships, offer.includeWeak === true, offer.of))
    : undefined;

/** What a row an offer was given names, by its handle. */
export const linkedTargetOf = (
  answer: LinkedAnswer | undefined,
  offer: OfferLinkedV2,
  handle: string,
): LinkedResource | undefined => askFor(answer, offer)?.targets.get(handle);

/** What an offer is shown of its contributor's read: the answer to its own ask. */
export function linkedFor(answer: LinkedAnswer | undefined, offer: OfferLinkedV2): LinkedV2 {
  if (answer?.state !== 'ready') {
    return answer ?? LOADING;
  }

  const ask = askFor(answer, offer);
  return ask
    ? Object.freeze({
        state: 'ready',
        rows: ask.rows,
        coverage: ask.coverage,
        truncated: ask.truncated,
        ...(ask.notLent ? { notLent: ask.notLent } : {}),
      })
    : LOADING;
}

/**
 * Whether a subject is linked to a kind of a contributor, or of the plugin `of`, as a condition asks. It holds unless the host says there is no such link: what is not known is not absent, and neither is what a read that failed, or one of a subject nothing is recorded of, did not say. Before the
 * first answer, and in a window that reads no links, nothing is said.
 */
export function holdsLink(
  answer: LinkedAnswer | undefined,
  kind: string,
  weak: boolean,
  of?: string,
): boolean {
  if (answer?.state !== 'ready') {
    return answer?.state === 'failed' || answer?.state === 'not-recorded';
  }

  const ask = answer.asks.get(askId([kind], undefined, weak, of));
  return ask !== undefined && ask.linked !== 'no';
}
