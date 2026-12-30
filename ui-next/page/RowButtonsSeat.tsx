import {
  useMenu,
  useOpenMenu,
  type DataTableRowButtons,
  type MenuItem,
  type MenuSource,
} from '@omniviewdev/kit';
import { useCallback, useLayoutEffect, useMemo, useRef } from 'react';
import { chosenButtons, rowButtonMenu, runRowButton, type OfferedRowButton } from './rowButtons';

// The row buttons of a list whose person added some: loaded only then, so that a list without them carries none of this. It draws nothing; it gives the list what its table takes.

export type RowButtonsSeatProps<TRow> = {
  /** The buttons that can be added, and the ids of the ones the person added. */
  readonly offered: readonly OfferedRowButton[];
  readonly chosen: readonly string[];
  /** The row's menu, as the list makes it when one opens. */
  readonly menuOf: (
    key: string | undefined,
    trigger: Element,
  ) => readonly MenuItem[] | MenuSource | null | undefined;
  readonly menuRevision: unknown;
  readonly getRowKey: (row: TRow) => string;
  readonly rowName: (row: TRow) => string;
  /** Why no row can act now. */
  readonly heldReason: string | undefined;
  readonly publish: (buttons: DataTableRowButtons<TRow>) => void;
};

export default function RowButtonsSeat<TRow>(props: RowButtonsSeatProps<TRow>) {
  const { offered, chosen, heldReason, publish } = props;
  // What is read at a press and by a menu, as the list has it then: its functions are new at each of its renders, and the table's buttons are not.
  const latest = useRef(props);
  useLayoutEffect(() => {
    latest.current = props;
  });
  const added = useMemo(() => chosenButtons(offered, chosen), [offered, chosen]);
  const openAt = useOpenMenu();
  // What a press opens at its button when the item cannot run at once: that item of the row's menu, as the menu has it now.
  const pressMenu = useMenu((pressed, trigger) => {
    const [key, id] = JSON.parse(pressed ?? '[]') as [string?, string?];
    const button = added.find((one) => one.id === id);
    const menu = button === undefined ? null : latest.current.menuOf(key, trigger);
    return button === undefined || menu === null || menu === undefined
      ? null
      : rowButtonMenu(menu, button);
  }, props.menuRevision);
  const onPress = useCallback(
    (row: TRow, id: string, element: HTMLElement) => {
      // A second press closes what the first opened, before the row's menu is asked again: a new opening of a row may end the one on screen, and the press would open it anew.
      if (element.getAttribute('aria-expanded') === 'true') {
        openAt(element, pressMenu, JSON.stringify([latest.current.getRowKey(row), id]));
        return;
      }

      const button = chosenButtons(latest.current.offered, latest.current.chosen).find(
        (one) => one.id === id,
      );
      const key = latest.current.getRowKey(row);
      const menu = button === undefined ? null : latest.current.menuOf(key, element);
      if (
        button !== undefined &&
        menu !== null &&
        menu !== undefined &&
        !runRowButton(menu, button)
      ) {
        openAt(element, pressMenu, JSON.stringify([key, id]));
      }
    },
    [openAt, pressMenu],
  );
  const rowName = useCallback((row: TRow) => latest.current.rowName(row), []);
  useLayoutEffect(() => {
    publish({
      items:
        heldReason === undefined
          ? added
          : added.map((button) => ({ ...button, disabled: heldReason })),
      rowName,
      onPress,
    });
  }, [publish, added, heldReason, rowName, onPress]);
  return null;
}
