import { useMenu, useOpenMenu, type DataTableRowButtons, type MenuItem, type MenuSource } from '@omniviewdev/kit';
import { useCallback, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react';
import { chosenButtons, offButtons, rowButtonMenu, runRowButton, type OfferedRowButton } from './rowButtons';

// The row buttons of a list whose person added some: loaded only then, so that a list without them carries none of this. It draws nothing a person sees; it gives the list what its table takes.

export type RowButtonsSeatProps<TRow> = {
  /** The buttons that can be added, and the ids of the ones the person added. */
  readonly offered: readonly OfferedRowButton[];
  readonly chosen: readonly string[];
  /** The row's menu, as the list makes it when one opens. */
  readonly menuOf: (key: string | undefined, trigger: Element) => readonly MenuItem[] | MenuSource | null | undefined;
  readonly menuRevision: unknown;
  readonly getRowKey: (row: TRow) => string;
  readonly rowName: (row: TRow) => string;
  /** Why no row can act now. */
  readonly heldReason: string | undefined;
  /** The rows: what a button can do on one is found out when a person turns to it, and again when they change. */
  readonly rows: unknown;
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
    return button === undefined || menu === null || menu === undefined ? null : rowButtonMenu(menu, button);
  }, props.menuRevision);
  const onPress = useCallback((row: TRow, id: string, element: HTMLElement) => {
    // A second press closes what the first opened, before the row's menu is asked again: a new opening of a row may end the one on screen, and the press would open it anew.
    if (element.getAttribute('aria-expanded') === 'true') {
      openAt(element, pressMenu, JSON.stringify([latest.current.getRowKey(row), id]));
      return;
    }

    const button = chosenButtons(latest.current.offered, latest.current.chosen).find((one) => one.id === id);
    const key = latest.current.getRowKey(row);
    const menu = button === undefined ? null : latest.current.menuOf(key, element);
    if (button !== undefined && menu !== null && menu !== undefined && !runRowButton(menu, button)) {
      openAt(element, pressMenu, JSON.stringify([key, id]));
    }
  }, [openAt, pressMenu]);
  const rowName = useCallback((row: TRow) => latest.current.rowName(row), []);
  // Where the seat stands, so that the rows beside it are heard.
  const [page, setPage] = useState<HTMLElement | null>(null);
  const stand = useCallback((anchor: HTMLSpanElement | null) => {
    setPage(anchor?.parentElement ?? null);
  }, []);
  const off = useOffButtons(page, latest, added, props.rows);
  useLayoutEffect(() => {
    publish({ items: heldReason === undefined ? added : added.map((button) => ({ ...button, disabled: heldReason })), rowName, onPress, off });
  }, [publish, added, heldReason, rowName, onPress, off]);
  return <span ref={stand} hidden />;
}

/** How long the pointer rests on a row before the row is asked: one it only crosses is not. */
const REST_MS = 80;

/**
 * What the buttons cannot do on the row a person has turned to: the one with the focus at once, the one under the pointer once it rests. The row's menu is followed while the row is the one, as an open menu is, so that what the menu learns
 * (whether the person may, what the host has read) is shown. Nothing is asked while a menu is open: asking again may end it.
 */
function useOffButtons<TRow>(page: HTMLElement | null, latest: RefObject<RowButtonsSeatProps<TRow>>, added: readonly OfferedRowButton[], rows: unknown) {
  const [off, setOff] = useState<{ readonly key: string; readonly why: Readonly<Record<string, string>> }>();
  useLayoutEffect(() => {
    if (page === null) {
      return undefined;
    }

    let at: string | undefined;
    let stop: (() => void) | undefined;
    let resting: ReturnType<typeof setTimeout> | undefined;
    const rest = () => {
      clearTimeout(resting);
      resting = undefined;
    };

    const leave = () => {
      rest();
      stop?.();
      stop = undefined;
      at = undefined;
      setOff(undefined);
    };

    const ask = (row: Element) => {
      const key = row.getAttribute('data-ov-menu-key')!;
      if (key === at || page.ownerDocument.querySelector('[data-ov-menu-popup]') !== null) {
        return;
      }

      leave();
      at = key;
      const menu = latest.current.menuOf(key, row.querySelector('button[data-ov-menu]:not([data-ov-row-button])') ?? row);
      if (menu === null || menu === undefined) {
        return;
      }

      const say = (items: readonly MenuItem[]) => {
        setOff({ key, why: offButtons(items, added) });
      };

      if ('subscribe' in menu) {
        say(menu.items);
        // A menu that ends says nothing of the row: what was said of it stays.
        stop = menu.subscribe((next) => {
          if (next !== null) {
            say(next);
          }
        });
      } else {
        say(menu);
      }
    };

    const rowAt = (target: EventTarget | null) => (target instanceof Element ? target.closest('tbody tr[data-ov-menu-key]') : null);
    const focused = ({ target }: Event) => {
      const row = rowAt(target);
      if (row !== null) {
        rest();
        ask(row);
      }
    };

    const pointed = ({ target }: Event) => {
      const row = rowAt(target);
      rest();
      if (row !== null && row.getAttribute('data-ov-menu-key') !== at) {
        resting = setTimeout(() => {
          ask(row);
        }, REST_MS);
      }
    };

    page.addEventListener('focusin', focused);
    page.addEventListener('pointerover', pointed);
    page.addEventListener('pointerleave', rest);
    return () => {
      page.removeEventListener('focusin', focused);
      page.removeEventListener('pointerover', pointed);
      page.removeEventListener('pointerleave', rest);
      leave();
    };
  }, [page, latest, added, rows]);
  return off;
}
