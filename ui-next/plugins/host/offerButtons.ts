import type { OfferedRowButton } from '../../page/rowButtons';
import { bindingLabel } from './detailPlacements';
import type { ExtensionBinding } from './extensionAuthority';

/** What a row's menu shows in place of the host's points while the host has not read the row (`resourcePlaces`). */
export const READING_ID = 'extension:host:reading';

/**
 * The items other plugins offer to the rows of a list, as buttons a person can add: each with the id its item has in the row's menu, and a neutral glyph, since an offer names none. `waits` is the item that stands for it while the row is
 * read. One that opens what is linked is part of its plugin's submenu and is left out.
 */
export function offerButtons(bindings: readonly ExtensionBinding[], { waits, listedAt }: { readonly waits?: string; readonly listedAt?: () => string | undefined } = {}): readonly OfferedRowButton[] {
  return bindings.flatMap((binding) => {
    const { declaration, point, offer } = binding;
    if (declaration.kind !== 'menu' || declaration.action.kind === 'openLinked') {
      return [];
    }

    const listed = listedAt === undefined ? undefined : () => listedAt() === point;
    return [{ id: `offer:${point}:${offer}`, item: `extension:${point}:${offer}`, label: bindingLabel(binding, bindings.filter((other) => other.point === point)), icon: 'puzzle' as const, waits, listed }];
  });
}
