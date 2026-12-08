import { RailItem, RovingGroup, menuTrigger, sortableItem, useMenu, useSortable } from '@omniviewdev/kit';
import { useCallback, useMemo, useRef, useState } from 'react';
import { beyondDrawn, fitRail, placeAfter, slotsOf } from './core/rail';
import { entryItems, overflowItems, type RailMenuActions } from './railMenus';
import type { ShellRail } from './registration';
import styles from './Rail.module.css';

type RailProps = {
  /** Absent, or with no entries, while the frame is on its way: the track is there, empty, at its rectangle, and no assistive technology reads it. */
  readonly rail: ShellRail | undefined;
  /** An entry was chosen: its id. What it shows is the host's to decide: the host registers it as `current`, and only then is it selected. */
  readonly onSelect: ((id: string) => void) | undefined;
  /** An entry was dropped before another (none: last), by the pointer, by Alt and the arrows, or from its menu. Absent: the entries stay where they are. */
  readonly onMove: ((id: string, before: string | undefined) => void) | undefined;
  /** An entry was taken off the rail, or put back. Absent: none can be. */
  readonly onHide: ((id: string, hidden: boolean) => void) | undefined;
};

/** The id the overflow button has for the focus: it is not an entry, and no entry has this id for the host. */
const MORE = '\u0000more';

/**
 * The rail (ch16 R5, ch12 section 4): a 40 px column of entries, each a kit `RailItem` as wide as the column and 40 px high with a 24 px mark in the middle of it (the plugin's own image, else its glyph, with what has happened to the place as a badge on it), so the room on both sides of the glyph is the
 * same and the whole cell is the target. It is one tab stop in the kit's roving group: the arrows move the focus and select nothing, Enter and Space choose. The entry whose sidebar is shown is `aria-current` and has the
 * accent fill whether or not the focus is in the rail. A tip names every entry and opens at once, as a stripe tool's does. F6 lands on the current entry.
 *
 * The order is the host's, and the person arranges it (`ShellProps.onMoveRail`): an entry is dragged along the column, with a line where it will land (the kit's `useSortable`), moved with Alt and Up or Down, or from its menu
 * (a right click or the Menu key); and it is taken off the rail from the same menu. The entries that were taken off, and the ones that do not fit the column (its height over an entry's, counted once and again only when the
 * column changes size), are the overflow button's menu, the last cell of the column: nothing is ever out of reach, and the rail never scrolls. The button is `aria-current` while the entry that is shown is one of them. Kit part
 * it should become: Rail.
 */
export function Rail({ rail, onSelect, onMove, onHide }: RailProps) {
  if (rail === undefined || rail.entries.length === 0) {
    return <div className={styles.rail} data-shell-part="rail" aria-hidden="true" />;
  }

  return <ArrangedRail rail={rail} onSelect={onSelect} onMove={onMove} onHide={onHide} />;
}

function ArrangedRail({ rail, onSelect, onMove, onHide }: RailProps & { readonly rail: ShellRail }) {
  const { entries, current } = rail;
  // How many entries the column holds: counted when it is attached and again when it changes size, and the render is made again only when that number is another one.
  const [slots, setSlots] = useState(Number.POSITIVE_INFINITY);
  const { drawn, more } = useMemo(() => fitRail(entries, slots), [entries, slots]);
  // What is said to a screen reader about a move, which the eye sees and the ear does not.
  const [said, setSaid] = useState('');
  const track = useRef<HTMLDivElement | null>(null);

  const placed = useMemo(() => entries.filter((entry) => entry.hidden !== true).map((entry) => entry.id), [entries]);
  const move = useCallback(
    (id: string, before: string | undefined) => {
      const entry = entries.find((one) => one.id === id);
      // The cells know only their neighbours: a drop past the last cell is before the first entry of the overflow menu, and not the end of the order.
      const target = before ?? beyondDrawn(entries, drawn, id);
      setSaid(entry === undefined ? '' : `${entry.label} moved to place ${String(placeAfter(placed, id, target))} of ${String(placed.length)}`);
      onMove?.(id, target);
    },
    [entries, drawn, placed, onMove],
  );
  // An entry that was taken off the rail has no cell to go back to: the focus goes to the cell that stands for the rail now.
  const hide = useCallback(
    (id: string, hidden: boolean) => {
      onHide?.(id, hidden);
      requestAnimationFrame(() => {
        if (document.activeElement === null || document.activeElement === document.body) {
          track.current?.querySelector<HTMLElement>('[data-shell-focus]')?.focus({ preventScroll: true });
        }
      });
    },
    [onHide],
  );

  const actions: RailMenuActions = { select: (id) => {
    onSelect?.(id); 
  }, move: onMove === undefined ? undefined : move, hide: onHide === undefined ? undefined : hide };
  const overflow = useMenu(() => overflowItems(entries, more, actions));
  const own = useMenu((key) => (key === undefined ? null : entryItems(entries, key, actions)));
  const sortable = useSortable({ axis: 'block', onMove: move, enabled: onMove !== undefined });

  const hasMore = more.length > 0;
  const holdsCurrent = more.some((entry) => entry.id === current);
  // The cell that holds the tab stop, and the one F6 lands on: the current entry, else the overflow button when the current entry is in its menu, else the first cell.
  const focused = drawn.some((entry) => entry.id === current) ? current : holdsCurrent || drawn.length === 0 ? MORE : drawn[0]?.id;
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
      const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(([change]) => {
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
      {...(onHide === undefined ? {} : { ...menuTrigger(overflow, undefined, 'context'), 'data-ov-menu-label': rail.label })}
    >
      <RovingGroup label={rail.label} kind="column">
        {drawn.map((entry) => (
          <RailItem
            key={entry.id}
            icon={entry.icon}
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
            {...(arrangeable ? { ...menuTrigger(own, entry.id, 'context'), 'data-ov-menu-label': `${entry.label} actions` } : {})}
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
      <span className={styles.said} role="status">
        {said}
      </span>
    </div>
  );
}
