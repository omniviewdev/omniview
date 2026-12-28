import type { ExtensionEdge } from './extensionContract';

// What a contributor's limit at a point (the placement's `contributor` cap in `placements.v2.json`) can leave out, as far as the declarations alone can tell, with no page and no facts (the catalogue is not made for one place: it is made from what plugins declare). A placement shows the first offers of a
// contributor, in the host's order, whose conditions hold for its facts, up to the limit. So an offer is out of a place wherever as many offers of its contributor as the limit come before it and hold there, and whether that is every place or some depends on their
// conditions and its own, which are tests of the facts: two `equals` tests of one scalar fact for different values are never both true, so such offers never crowd each other, where two `includes` tests of one list can both hold.

type When = ExtensionEdge['when'];

/** One offer of a contributor at a point, as the limit sees it. */
export type Offered = {
  readonly id: string;
  readonly label: string;
  readonly when: When;
  /** Whether it is offered wherever its conditions hold. A menu item that opens a view is not: its surface may have no place to open it in. */
  readonly sure: boolean;
};

/** Whether some facts can meet both conditions. Only two `equals` tests of one scalar fact for different values cannot: a list holds any number of members, so two `includes` tests of one list can both be true. */
const compatible = (a: When, b: When): boolean =>
  !a?.some(
    (x) =>
      x.field !== undefined &&
      'equals' in x &&
      b?.some((y) => 'equals' in y && y.field === x.field && y.equals !== x.equals),
  );

type Test = NonNullable<When>[number];
// A test of a label of the resource or of the connection is taken as like no other: an offer with one is left out of no other's way by the catalogue's words. A test of the type is like one of the same selectors: the columns of one list all make one.
const same = (x: Test, y: Test): boolean =>
  x.type !== undefined
    ? JSON.stringify(x.type) === JSON.stringify(y.type)
    : x.linked !== undefined
      ? y.linked === x.linked && y.of === x.of
      : x.field !== undefined &&
        y.field === x.field &&
        ('equals' in x
          ? 'equals' in y && y.equals === x.equals
          : 'includes' in y && y.includes === x.includes);

/** Whether `other` holds wherever `row` does: every test of `other` is a test of `row`, and an offer with no condition holds wherever its point is placed. */
const holdsWith = (other: When, row: When): boolean =>
  other?.every((x) => row?.some((y) => same(x, y))) !== false;

/**
 * What the limit can do to `row`, given the offers of its contributor that come before it at its point in the host's order (`before`). Nothing (`undefined`) while fewer than `limit` of them could hold where it does. Else it can be left out: `always`
 * when `limit` of them are offered wherever it holds, so that it is never shown (`among`: the first of those); otherwise only where enough of them hold (`among`: every one that could hold beside it).
 */
export function crowdOf<T extends Offered>(
  limit: number,
  before: readonly T[],
  row: Offered,
): { readonly always: boolean; readonly among: readonly T[] } | undefined {
  const together = before.filter((other) => compatible(other.when, row.when));
  if (together.length < limit) {
    return undefined;
  }

  const fills = together.filter((other) => other.sure && holdsWith(other.when, row.when));
  return fills.length >= limit
    ? { always: true, among: fills.slice(0, limit) }
    : { always: false, among: together };
}

/** The offers a sentence names: the first three by their labels (with their IDs where two share a label), then how many more. */
export function namesOf(rows: readonly Offered[]): string {
  const shown = rows.slice(0, 3);
  const alike = new Set(shown.map((row) => row.label)).size < shown.length;
  const names = shown.map((row) => (alike ? `${row.label} (${row.id})` : row.label));
  const more = rows.length - shown.length;
  const last = names.pop() ?? '';
  return more > 0
    ? `${[...names, last].join(', ')} and ${String(more)} more`
    : names.length === 0
      ? last
      : `${names.join(', ')} and ${last}`;
}
