import { Icon, menuTrigger, tip, useMenu, useOpenMenu, type IconName } from '@omniviewdev/kit';
import { useEffect, useId, useRef } from 'react';
import type { HistoryDirection, TabsState } from '../core/tabs';
import { NOWHERE } from './commands';
import { useTabs } from './context';
import { useCanGo, useTabsSelector } from './hooks';
import styles from './NavButtons.module.css';

/** How long an arrow is held before its list opens, and how far down a drag opens it at once. */
const HOLD = 400;
const DRAG = 8;

const placeOf = ({ active, tabs }: TabsState) =>
  active === null ? undefined : tabs[active]?.location;

type NavButtonProps = {
  readonly name: string;
  readonly icon: IconName;
  readonly direction: HistoryDirection;
  readonly menu: string;
};

function NavButton({ name, icon, direction, menu }: NavButtonProps) {
  const store = useTabs();
  /** Why the button does nothing now. A button that cannot act stays focusable with `aria-disabled` and says why (ch16 S6, 14 P2). */
  const reason = useCanGo(store, direction) ? undefined : NOWHERE[direction];
  const reasonId = useId();
  const openMenu = useOpenMenu();
  const held = useRef<{ readonly y: number; readonly timer: number } | undefined>(undefined);
  // The list is open and the button that opened it is still down: what it is let go on is chosen, and the click of the arrow is not a step.
  const listed = useRef(false);
  const letGo = () => {
    window.clearTimeout(held.current?.timer);
    held.current = undefined;
  };

  const list = (button: HTMLElement) => {
    letGo();
    listed.current = true;
    openMenu(button, menu, direction);
    window.addEventListener(
      'pointerup',
      ({ target }) => {
        if (target instanceof Element) {
          target.closest<HTMLElement>('[data-ov-menu-item]')?.click();
        }
      },
      { capture: true, once: true },
    );
  };

  useEffect(
    () => () => {
      window.clearTimeout(held.current?.timer);
    },
    [],
  );
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.button}
      aria-label={name}
      aria-disabled={reason === undefined ? undefined : 'true'}
      aria-describedby={reason === undefined ? undefined : reasonId}
      {...tip(reason === undefined ? name : `${name}\n${reason}`)}
      aria-haspopup={reason === undefined ? 'menu' : undefined}
      {...(reason === undefined ? menuTrigger(menu, direction, 'context') : {})}
      onPointerDown={(event) => {
        letGo();
        listed.current = false;
        // Control click on a Mac is a right click, which opens the list itself.
        if (event.button === 0 && !event.ctrlKey && reason === undefined) {
          const button = event.currentTarget;
          held.current = {
            y: event.clientY,
            timer: window.setTimeout(() => {
              list(button);
            }, HOLD),
          };
        }
      }}
      onPointerMove={(event) => {
        if (held.current !== undefined && event.clientY - held.current.y > DRAG) {
          list(event.currentTarget);
        }
      }}
      onPointerUp={letGo}
      onPointerLeave={letGo}
      onPointerCancel={letGo}
      onClick={(event) => {
        // A key has no press before it (`detail` 0).
        const wasList = listed.current && event.detail !== 0;
        listed.current = false;
        if (reason === undefined && !wasList) {
          store[direction]();
        }
      }}
    >
      <Icon name={icon} size={20} />
      {reason === undefined ? null : (
        <span id={reasonId} hidden>
          {reason}
        </span>
      )}
    </button>
  );
}

/**
 * Back and Forward (ch16 S6, S50): they walk the history of the tab on screen, never another tab's, and switching tabs does not touch it. 30 px faces with a 20 px glyph, 4 px apart.
 * Held, dragged down, right-clicked, or with the menu key, each lists the last ten titles in its direction. Kit part it should become: NavigationButtons, in the top row.
 */
export function NavButtons() {
  const store = useTabs();
  const menu = useMenu(
    (direction) =>
      direction === 'back' || direction === 'forward'
        ? store.historyList(undefined, direction).map(({ index, title }) => ({
            kind: 'action',
            id: String(index),
            label: title,
            onSelect: () => {
              store.goToEntry(index);
            },
          }))
        : null,
    // The list is of the page on screen: it closes when that is another.
    useTabsSelector(store, placeOf),
  );
  return (
    <div className={styles.nav} role="group" aria-label="Navigation">
      <NavButton name="Back" icon="arrow-left" direction="back" menu={menu} />
      <NavButton name="Forward" icon="arrow-right" direction="forward" menu={menu} />
    </div>
  );
}
