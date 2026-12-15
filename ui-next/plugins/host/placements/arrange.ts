import { PLACEMENTS } from '@omniviewdev/runtime/internal/extensions-v1';
import type { ArrangedItem, ChromeArrangement } from '../../../page/columnLayout';
import { arrangedView, hostOrder, type Arranged, type Arrangement, type Ranked } from '../extensionOrder';
import type { ItemPlacement } from './itemResult';

// The order and hiding of a bar's items: what the person arranged is the layout store's (`chrome` of the layout document), and the authority takes it as one `Arrangement` for each place. The bar holds the host's items beside the offers of plugins, so
// the order that a person sees is one order over both, made with the authority's own functions (`hostOrder`, `arrangedView`), which keeps the order of the plugins' offers what `eligible()` answers for them.

/** The member of the document's `chrome` entry that holds the order of each item placement: a placement the catalogue adds is a type error here until the document holds its items. */
const MEMBER = { 'status-bar': 'statusBar', 'top-bar': 'topBar' } as const satisfies Readonly<Record<ItemPlacement, keyof ChromeArrangement>>;

/** The items a person arranged for one bar, as the layout store holds them. */
export const chromeItemsOf = (arrangement: ChromeArrangement, placement: ItemPlacement): readonly ArrangedItem[] => arrangement[MEMBER[placement]];

/** What a person arranged, as the authority takes it (`setArrangement`): the ids in order, and the ids that are hidden. An id that nothing offers stays in both: whoever keeps the document keeps it, and the authority ignores it. */
export const arrangementOf = (items: readonly ArrangedItem[]): Arrangement => ({
  order: items.map(({ id }) => id),
  hidden: new Set(items.filter(({ hidden }) => hidden === true).map(({ id }) => id)),
});

/**
 * The items of one bar, host's and plugins' together, in the order a person sees them: the host's order (the hint, then ASCII order of the id), and then what the person arranged where the catalogue lets them order and hide (`orderable`, `hideable`): the items they
 * ordered first in the order they gave, and without the ones they hid. `held` is the arrangement as the authority holds it (`arranged`), and none when the person arranged nothing. `items` are never changed.
 */
export function arrangeBar<T extends Ranked>(items: readonly T[], held: Arranged | undefined, placement: ItemPlacement): readonly T[] {
  const sorted = [...items].sort(hostOrder);
  const { orderable, hideable } = PLACEMENTS[placement];
  return held === undefined ? sorted : arrangedView(sorted, (item) => item.id, held, { orderable, hideable });
}
