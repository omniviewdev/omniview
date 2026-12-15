// The order of what contributors offer at one place, and what a person did to it. The authority counts every cap in this order (`extensionAuthority.ts`: what a placement lists, what a demand may begin, what the catalogue says of a crowd), so that none of them can disagree about
// which offer comes first.

/** What a person arranged at one place (`ExtensionOutlet.place`): the qualified IDs of the offers they ordered, first to last, and of the offers they hid. An ID that nothing offers there is ignored here; whoever keeps the arrangement keeps it. */
export type Arrangement = { readonly order: readonly string[]; readonly hidden: ReadonlySet<string> };

/** An arrangement as the authority holds it: copied, each ID once, with the place of each ordered ID. */
export type Arranged = Arrangement & { readonly rank: ReadonlyMap<string, number> };

/** The host's order of offers: ascending by qualified ID in UTF-16 units, as the default `sort()` does. Never by label, locale, install order or completion time. */
export const hostOrder = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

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
  (a?.order.length ?? 0) === (b?.order.length ?? 0) && (a?.order ?? []).every((id, index) => b?.order[index] === id);

/** Whether two arrangements hide the same offers. */
export const sameHidden = (a: Arranged | undefined, b: Arranged | undefined): boolean =>
  (a?.hidden.size ?? 0) === (b?.hidden.size ?? 0) && [...a?.hidden ?? []].every(id => b?.hidden.has(id) === true);

/**
 * The items of a place in the order it takes them: without the ones a person hid, where the catalogue lets them (`hideable`); the ones they ordered first, in the order they gave, where the catalogue lets them (`orderable`); and the rest as they came, which is the host's order
 * (`hostOrder`). A hidden item takes no place of a cap, so a cap is counted over this and never over what was offered. `items` are never changed.
 */
export function arrangedView<T>(items: readonly T[], idOf: (item: T) => string, held: Arranged, flags: { readonly orderable: boolean; readonly hideable: boolean }): readonly T[] {
  const shown = flags.hideable ? items.filter(item => !held.hidden.has(idOf(item))) : [...items];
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
