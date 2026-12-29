import { HOST_OWNER, PLACEMENTS } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ExtensionAuthority } from '../extensions/extensionAuthority';
import type { HostItemStore } from '../../../shell/chrome/hostItems';
import type { ItemPlacement } from '../../../shell/chrome/itemFace';

// What the window asks of a bar's point before anything that draws its items is read: whether there is anything at it at all. Both questions are the authority's index and the host's own items, and read no module of a contributor.

/** The point of a bar in the authority: `host/<id>`. */
export const pointOf = (placement: ItemPlacement): string =>
  `${HOST_OWNER}/${PLACEMENTS[placement].hostPoint.id}`;

/**
 * Whether the bar has something to arrange: an offer the authority admits at its point (not turned off, and within its contributor's window) or an item of the host's own. It is not whether anything is drawn: a condition on the tab on screen, the person's hiding
 * and the caps are the item controller's, and an item that is hidden is still one the person can bring back. A point with none has nothing to load for.
 */
export const hasItems = (
  authority: ExtensionAuthority,
  hostItems: HostItemStore,
  placement: ItemPlacement,
): boolean =>
  hostItems.items(placement).length > 0 || authority.point(pointOf(placement)).length > 0;
