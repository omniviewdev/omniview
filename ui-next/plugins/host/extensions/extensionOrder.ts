import { OFFER_ORDER, type ExtensionOffer } from '@omniviewdev/runtime/internal/extensions-v2';
import { compareText } from '../../../shell/core/values';

// The order of what contributors offer at one place, and what a person did to it. The authority counts every cap in this order (`extensionAuthority.ts`: what a placement lists, what a demand may begin, what the catalogue says of a crowd), so that none of them can disagree about
// which offer comes first.

/** What a person arranged at one place (`ExtensionOutlet.place`): the qualified IDs of the offers they ordered, first to last, and of the offers they hid. An ID that nothing offers there is ignored here; whoever keeps the arrangement keeps it. */
export type Arrangement = {
  readonly order: readonly string[];
  readonly hidden: ReadonlySet<string>;
};

/** An arrangement as the authority holds it: copied, each ID once, with the place of each ordered ID. */
export type Arranged = Arrangement & { readonly rank: ReadonlyMap<string, number> };

/** What an offer gives of its place among the others: its qualified ID and its `order` hint. */
export type Ranked = { readonly id: string; readonly hint: number };

/** The hint of an offer: the one it gives, within the range the catalogue gives (`OFFER_ORDER`), and the default of the range for an offer that gives none. Only an offer at a point the host declares gives one. */
export const hintOf = (offer: ExtensionOffer): number => offer.order ?? OFFER_ORDER.default;

/** The host's order of offers: ascending by their hint, and by qualified ID in UTF-16 units where hints are equal, as the default `sort()` does. Never by label, locale, install order or completion time. */
export const hostOrder = (a: Ranked, b: Ranked): number =>
  a.hint - b.hint || compareText(a.id, b.id);

/** What a person arranged, as the authority holds it. An arrangement that orders and hides nothing is none. */
export function arranged(next: Arrangement | undefined): Arranged | undefined {
  if (next === undefined) {
    return undefined;
  }

  const order = [...new Set(next.order)];
  return order.length === 0 && next.hidden.size === 0
    ? undefined
    : { order, hidden: new Set(next.hidden), rank: new Map(order.map((id, index) => [id, index])) };
}

/** Whether two arrangements order their offers alike. */
export const sameOrder = (a: Arranged | undefined, b: Arranged | undefined): boolean =>
  (a?.order.length ?? 0) === (b?.order.length ?? 0) &&
  (a?.order ?? []).every((id, index) => b?.order[index] === id);

/** Whether two arrangements hide the same offers. */
export const sameHidden = (a: Arranged | undefined, b: Arranged | undefined): boolean =>
  (a?.hidden.size ?? 0) === (b?.hidden.size ?? 0) &&
  [...(a?.hidden ?? [])].every((id) => b?.hidden.has(id) === true);

/**
 * The items of a place in the order it takes them: without the ones a person hid, where the catalogue lets them (`hideable`); the ones they ordered first, in the order they gave, where the catalogue lets them (`orderable`); and the rest as they came, which is the host's order
 * (`hostOrder`). A hidden item takes no place of a cap, so a cap is counted over this and never over what was offered. `items` are never changed.
 */
export function arrangedView<T>(
  items: readonly T[],
  idOf: (item: T) => string,
  held: Arranged,
  flags: { readonly orderable: boolean; readonly hideable: boolean },
): readonly T[] {
  const shown = flags.hideable ? items.filter((item) => !held.hidden.has(idOf(item))) : [...items];
  if (flags.orderable) {
    // An item that was not ordered is equal to every other, and the sort is stable: they stay as they came.
    const rankOf = (item: T): number => held.rank.get(idOf(item)) ?? Infinity;
    shown.sort((a, b) => {
      const first = rankOf(a);
      const second = rankOf(b);
      return first === second ? 0 : first < second ? -1 : 1;
    });
  }

  return shown;
}
