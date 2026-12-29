import type { OfferedRowButton } from '../../../page/rowButtons';
import { bindingLabel } from './detailPlacements';
import type { ExtensionBinding } from '../extensions/extensionAuthority';
import { commandActionOf } from '../extensions/extensionDeclarations';

/** What a row's menu shows in place of the host's points while the host has not read the row (`resourcePlaces`). */
export const READING_ID = 'extension:host:reading';

type Naming = {
  readonly waits?: string;
  readonly listedAt?: () => string | undefined;
  /** The labels of the list's own items. */
  readonly reserved: ReadonlySet<string>;
  readonly pluginName: (plugin: string) => string;
  /** Whether the backend action an offer runs destroys, as far as its catalogue has been read. */
  readonly destroys: (binding: ExtensionBinding) => boolean;
};

/**
 * The items other plugins offer to the rows of a list, as buttons a person can add: each with the id its item has in the row's menu, and a neutral glyph, since an offer names none. A button says whose it is, as the menu does: its plugin's
 * name stands in its label, and groups it where the buttons are chosen; one named like an item of the list's own is told apart. `waits` is the item that stands for it while the row is read. One that opens what is linked is part of its
 * plugin's submenu and is left out.
 */
export function offerButtons(
  bindings: readonly ExtensionBinding[],
  { waits, listedAt, reserved, pluginName, destroys }: Naming,
): readonly OfferedRowButton[] {
  return bindings.flatMap((binding) => {
    const { declaration, point, offer } = binding;
    if (declaration.kind !== 'menu' || declaration.action.kind === 'openLinked') {
      return [];
    }

    const whose = pluginName(offer.slice(0, offer.indexOf('/')));
    const label = `${bindingLabel(
      binding,
      bindings.filter((other) => other.point === point),
      reserved,
    )} · ${whose}`;
    const listed = listedAt === undefined ? undefined : () => listedAt() === point;
    const destructive =
      commandActionOf(declaration)?.confirm?.destructive === true || destroys(binding)
        ? (true as const)
        : undefined;
    return [
      {
        id: `offer:${point}:${offer}`,
        item: `extension:${point}:${offer}`,
        label,
        group: whose,
        icon: 'puzzle' as const,
        waits,
        listed,
        destructive,
      },
    ];
  });
}
