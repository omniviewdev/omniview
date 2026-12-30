import {
  RailItem,
  RovingGroup,
  menuTrigger,
  sortableItem,
  useMenu,
  useSortable,
} from '@omniviewdev/kit';
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { fitRail, placeAfter, slotsOf } from './core/rail';
import { entryItems, menuRevision, overflowItems, type RailMenuActions } from './railMenus';
import type { ShellRail, ShellRailEntry } from './registration';
import styles from './Rail.module.css';

type RailProps = {
  /** Absent, or with no entries, while the frame is on its way: the track is there, empty, at its rectangle, and no assistive technology reads it. */
  readonly rail: ShellRail | undefined;
  /** An entry was chosen: its id. What it shows is the host's to decide: the host registers it as `current`, and only then is it selected. */
  readonly onSelect: ((id: string) => void) | undefined;
  /** An entry of the bottom group (`ShellRail.footer`) was chosen: its id among the group's. */
  readonly onSelectFooter?: ((id: string) => void) | undefined;
  /** An entry was dropped before another (none: last), by the pointer, by Alt and the arrows, or from its menu. Absent: the entries stay where they are. */
  readonly onMove: ((id: string, before: string | undefined) => void) | undefined;
  /** An entry was taken off the rail, or put back. Absent: none can be. */
  readonly onHide: ((id: string, hidden: boolean) => void) | undefined;
};

/** The id the overflow button has for the focus: it is not an entry, and no entry has this id for the host. */
const MORE = '\u0000more';

const NO_FOOTER: readonly ShellRailEntry[] = [];

/**
 * The rail (ch16 R5, ch12 section 4): a 40 px column of square `RailItem` targets with centred 28 px artwork or 24 px fallback glyphs.
 * It is one tab stop in the kit's roving group: the arrows move the focus and select nothing, Enter and Space choose. The entry whose sidebar is shown is `aria-current` and keeps its
 * accent bar whether or not the focus is in the rail. A tip names every entry and opens at once, as a stripe tool's does. F6 lands on the current entry.
 *
 * The order is the host's, and the person arranges it (`ShellProps.onMoveRail`): an entry is dragged along the column, with a line where it will land (the kit's `useSortable`), moved with Alt and Up or Down, or from its menu
 * (a right click or the Menu key); and it is taken off the rail from the same menu. The entries that were taken off, and the ones that do not fit the column (its height over an entry's, counted once and again only when the
 * column changes size), are the overflow button's menu, the last cell of the column: nothing is ever out of reach, and the rail never scrolls. The button is `aria-current` while the entry that is shown is one of them. Kit part
 * it should become: Rail.
 *
 * The bottom group (`ShellRail.footer`, CU7) is pinned to the bottom of the column, apart from the entries: the host's own pages, which are not places of a plugin. It is a named group of its own, one more tab stop with the same keys, its entries are named by the same tip and the one whose page is on screen is
 * `aria-current`, and it holds the room it needs before the entries above it do: they give way to the overflow button. It is not arranged: no menu, no drag, no hiding.
 */
export function Rail({ rail, onSelect, onSelectFooter, onMove, onHide }: RailProps) {
  if (rail === undefined || rail.entries.length === 0) {
    return <div className={styles.rail} data-shell-part="rail" aria-hidden="true" />;
  }

  return (
    <ArrangedRail
      rail={rail}
      onSelect={onSelect}
      onSelectFooter={onSelectFooter}
      onMove={onMove}
      onHide={onHide}
    />
  );
}

function ArrangedRail({
  rail,
  onSelect,
  onSelectFooter,
  onMove,
  onHide,
}: RailProps & { readonly rail: ShellRail }) {
  const { entries, current } = rail;
  // How many entries the column holds: counted when it is attached and again when it changes size, and the render is made again only when that number is another one.
  const [slots, setSlots] = useState(Number.POSITIVE_INFINITY);
  const footer = rail.footer?.entries ?? NO_FOOTER;
  // The bottom group takes its cells first: the entries are fitted to what is left.
  const { drawn, more } = useMemo(
    () => fitRail(entries, slots - footer.length),
    [entries, slots, footer.length],
  );
  // What is said to a screen reader about a move, which the eye sees and the ear does not.
  const [said, setSaid] = useState('');
  const track = useRef<HTMLDivElement | null>(null);
  // The cell of the rail that last had the focus, for as long as it has it. A cell that goes away (the column has no room for it now, the person took it off the rail, the host moved it out) takes the focus with it, and no
  // event of React says so: the focus is on nothing, and the next Tab starts from the top of the window.
  const held = useRef<Element | null>(null);

  const placed = useMemo(
    () => entries.filter((entry) => entry.hidden !== true).map((entry) => entry.id),
    [entries],
  );
  const move = useCallback(
    (id: string, before: string | undefined) => {
      const entry = entries.find((one) => one.id === id);
      setSaid(
        entry === undefined
          ? ''
          : `${entry.label} moved to place ${String(placeAfter(placed, id, before))} of ${String(placed.length)}`,
      );
      onMove?.(id, before);
    },
    [entries, placed, onMove],
  );

  const actions: RailMenuActions = {
    select: (id) => {
      onSelect?.(id);
    },
    move: onMove === undefined ? undefined : move,
    hide: onHide,
  };
  // An open menu is a snapshot of what it was opened on, and Move up and Move down act on the order it saw: the host, or another window, can change that under it, and the menu is then dismissed.
  const revision = menuRevision(entries, more);
  const overflow = useMenu(() => overflowItems(entries, more, actions), revision);
  const own = useMenu(
    (key) => (key === undefined ? null : entryItems(entries, key, actions)),
    revision,
  );
  // The cells hold the first entries of the order and the overflow menu the rest: the sortable is given the order whole, so that a key, or a drop at the end of the cells, moves along it and not along the cells.
  const sortable = useSortable({
    axis: 'block',
    onMove: move,
    enabled: onMove !== undefined,
    order: placed,
  });

  // The focus of a cell that is gone goes to the overflow button, where the entry is now if it is anywhere, else to the cell that stands for the rail. A focus that was not on a cell is left where it is.
  useLayoutEffect(() => {
    const lost = held.current;
    if (lost === null || lost.isConnected) {
      return;
    }

    held.current = null;
    const { activeElement, body } = lost.ownerDocument;
    if (activeElement === null || activeElement === body) {
      const cells = track.current;
      (
        cells?.querySelector<HTMLElement>('[data-shell-part="railMore"]') ??
        cells?.querySelector<HTMLElement>('[data-shell-focus]')
      )?.focus({ preventScroll: true });
    }
  });

  const hasMore = more.length > 0;
  const holdsCurrent = more.some((entry) => entry.id === current);
  // The cell that holds the tab stop, and the one F6 lands on: the current entry, else the overflow button when the current entry is in its menu, else the first cell.
  // The page of the bottom group on screen is where F6 lands, and the entries above hold no landing then.
  const footerCurrent =
    rail.footer?.entries.some((entry) => entry.id === rail.footer?.current) === true
      ? rail.footer?.current
      : undefined;
  const focused =
    footerCurrent === undefined
      ? drawn.some((entry) => entry.id === current)
        ? current
        : holdsCurrent || drawn.length === 0
          ? MORE
          : drawn[0]?.id
      : undefined;
  const arrangeable = onMove !== undefined || onHide !== undefined;

  // The kit's `useSortable` binds the track's pointer and key handlers; the track's height is counted here, once now and again when it changes.
  const attach = useCallback(
    (element: HTMLDivElement | null) => {
      track.current = element;
      const stopSorting = sortable(element);
      if (element === null) {
        return stopSorting;
      }

      setSlots(slotsOf(element.clientHeight));
      const observer =
        typeof ResizeObserver === 'undefined'
          ? undefined
          : new ResizeObserver(([change]) => {
              setSlots(slotsOf(change?.contentRect.height ?? element.clientHeight));
            });
      observer?.observe(element);
      return () => {
        observer?.disconnect();
        stopSorting?.();
      };
    },
    [sortable],
  );

  return (
    <div
      ref={attach}
      className={styles.rail}
      data-shell-part="rail"
      data-shell-region="rail"
      onFocus={(event) => {
        held.current = event.target instanceof Element ? event.target : null;
      }}
      onBlur={() => {
        held.current = null;
      }}
    >
      <div
        className={styles.cells}
        {...(onHide === undefined
          ? {}
          : { ...menuTrigger(overflow, undefined, 'context'), 'data-ov-menu-label': rail.label })}
      >
        <RovingGroup label={rail.label} kind="column" data-ov-tip-side="right">
          {drawn.map((entry) => (
            <RailItem
              key={entry.id}
              icon={entry.icon}
              brand={entry.brand}
              image={entry.image}
              status={entry.status}
              label={entry.label}
              problem={entry.problem}
              current={entry.id === current}
              data-shell-focus={entry.id === focused ? '' : undefined}
              onClick={() => {
                onSelect?.(entry.id);
              }}
              {...(onMove === undefined ? {} : sortableItem(entry.id))}
              {...(arrangeable
                ? {
                    ...menuTrigger(own, entry.id, 'context'),
                    'data-ov-menu-label': `${entry.label} actions`,
                  }
                : {})}
            />
          ))}
          {hasMore ? (
            <RailItem
              icon="ellipsis"
              label={rail.moreLabel ?? 'More'}
              current={holdsCurrent}
              aria-haspopup="menu"
              data-shell-focus={focused === MORE ? '' : undefined}
              data-shell-part="railMore"
              {...menuTrigger(overflow)}
            />
          ) : null}
        </RovingGroup>
      </div>
      {footer.length === 0 ? null : (
        <div className={styles.foot}>
          <RovingGroup label={rail.footer?.label ?? ''} kind="column" data-ov-tip-side="right">
            {footer.map((entry) => (
              <RailItem
                key={entry.id}
                icon={entry.icon}
                brand={entry.brand}
                image={entry.image}
                status={entry.status}
                badge={entry.badge}
                label={entry.label}
                problem={entry.problem}
                current={entry.id === footerCurrent}
                data-shell-focus={entry.id === footerCurrent ? '' : undefined}
                data-shell-part="railFooter"
                onClick={() => {
                  onSelectFooter?.(entry.id);
                }}
              />
            ))}
          </RovingGroup>
        </div>
      )}
      <span className={styles.said} role="status">
        {said}
      </span>
    </div>
  );
}
