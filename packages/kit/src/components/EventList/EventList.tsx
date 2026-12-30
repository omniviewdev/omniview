// A list of events, newest first as the caller orders them: each a row of one height, so that a list of tens of thousands mounts a screenful. It is a listbox with one Tab stop: the focus stays on the list and the row it is on is the active
// descendant, which stays mounted wherever it is scrolled, so that the list always names it. A row is drawn from its entry alone: a newer version of an event is another object, and no other row is drawn again.
// A reader who has scrolled back keeps the rows where they are while newer events come; one at the top sees them.
import {
  memo,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { timeText } from '../../signals/timeText';
import { isSeverity, SEVERITY_PRESENTATION } from '../../signals/severity';
import type { Severity } from '../../signals/vocabulary';
import { Icon } from '../Icon';
import { useWindowedRows } from '../TimelineList/useWindowedRows';
import { tip } from '../TooltipHost';
import styles from './EventList.module.css';

/** One event of a list: what happened, how serious it is, and to what. */
export type EventListEntry = {
  /** Names the event among the others. A newer version of it keeps its id. */
  readonly id: string;
  /** When it last happened, in ms since the epoch. */
  readonly at: number;
  readonly severity: Severity;
  readonly reason: string;
  readonly message: string;
  /** How often it happened; drawn when it is more than one. */
  readonly count?: number | undefined;
  /** What it is about, in words. */
  readonly subject?: string | undefined;
};

export type EventListProps = DataAttributes & {
  readonly 'aria-label': string;
  /** In the order they are shown, each id once. */
  readonly events: readonly EventListEntry[];
  /** `local` or an IANA name; the viewer's own when left out. */
  readonly timeZone?: string | undefined;
  /** Makes a row choosable: a press, Enter or Space on it asks for this. */
  readonly onSelect?: ((id: string) => void) | undefined;
  /** The event the caller holds as chosen: the list says it is selected, brings it into view when it changes and lands on it when it takes the focus. */
  readonly selectedId?: string | undefined;
  /** What is said of a list with no event. That events are loading, could not be read or have ended is the caller's to say, beside the list. */
  readonly emptyText?: string | undefined;
};

/** The height of a row, in px, as the stylesheet makes it. */
const ROW = 44;
/** The most characters of a plugin's text that a row holds: it shows one line. */
const SHOWN = 500;
const NO_HEADERS: readonly number[] = [];

// Cut on a whole character: a high surrogate at the edge goes with its pair.
const cut = (text: string): string => {
  if (text.length <= SHOWN) {
    return text;
  }

  const edge = text.charCodeAt(SHOWN - 1);
  return `${text.slice(0, edge >= 0xd800 && edge <= 0xdbff ? SHOWN - 1 : SHOWN)}…`;
};

type RowProps = {
  readonly entry: EventListEntry;
  readonly id: string;
  readonly index: number;
  readonly size: number;
  readonly active: boolean;
  readonly selected: boolean | undefined;
  readonly zone: string | undefined;
  readonly measure: (element: Element | null) => void;
};

const Row = memo(function Row({
  entry,
  id,
  index,
  size,
  active,
  selected,
  zone,
  measure,
}: RowProps) {
  // A severity is a plugin's word: one that is not on the scale is said to be unknown.
  const known = isSeverity(entry.severity) ? SEVERITY_PRESENTATION[entry.severity] : undefined;
  const word = known?.word ?? 'Unknown';
  const times = entry.count !== undefined && entry.count > 1 ? entry.count : undefined;
  const reason = cut(entry.reason);
  const subject = entry.subject === undefined ? '' : cut(entry.subject);
  const message = cut(entry.message);
  const name = [
    timeText(entry.at, 'datetime', { zone }),
    word,
    reason,
    subject,
    times === undefined ? '' : `${String(times)} times`,
    message,
  ]
    .filter((part) => part !== '')
    .join('. ');
  return (
    <div
      ref={measure}
      id={id}
      role="option"
      className={styles.row}
      aria-label={name}
      aria-posinset={index + 1}
      aria-setsize={size}
      aria-selected={selected}
      data-index={index}
      data-ov-part="row"
      data-ov-active={active ? '' : undefined}
      data-ov-chosen={selected ? (active ? '' : 'quiet') : undefined}
    >
      <span
        {...dataAttributes(tip(timeText(entry.at, 'datetime', { zone })))}
        className={styles.time}
      >
        {timeText(entry.at, 'time', { zone })}
      </span>
      <span className={styles.severity} data-ov-severity={entry.severity}>
        {known === undefined ? null : <Icon name={known.glyph} size={12} />}
        {word}
      </span>
      <b className={styles.reason} data-ov-clip="">
        {reason}
      </b>
      {subject === '' ? null : (
        <span className={styles.subject} data-ov-clip="">
          {subject}
        </span>
      )}
      {times === undefined ? null : <span className={styles.count}>{`×${String(times)}`}</span>}
      {message === '' ? null : (
        <span className={styles.message} data-ov-selectable="" data-ov-clip="">
          {message}
        </span>
      )}
    </div>
  );
});

/**
 * Events of something, newest first as the caller orders them, each a row of one height with its time, severity, reason, subject and message.
 *
 * It is a listbox with one Tab stop. Up and Down move one row, Home and End to the first and last, Page Up and Page Down about one screen; Enter or Space
 * chooses the row where `onSelect` is given. A reader who has scrolled back keeps their place while newer events come. Props are closed: no `className`, no
 * `style`; `data-*` passes through.
 * @category Logs & history
 * @icon activity
 */
export function EventList({
  'aria-label': label,
  events,
  timeZone,
  onSelect,
  selectedId,
  emptyText = 'No events.',
  ...rest
}: EventListProps) {
  const uid = useId();
  const scroller = useRef<HTMLDivElement>(null);
  const zone = timeZone === 'local' ? undefined : timeZone;
  // The active row is kept by its id: events that come before it move it down, and it stays active. When its event goes, the row where it was is active.
  const [at, setAt] = useState<{ readonly id: string; readonly index: number } | undefined>(
    undefined,
  );
  const count = events.length;
  const found =
    at === undefined
      ? -1
      : events[at.index]?.id === at.id
        ? at.index
        : events.findIndex((entry) => entry.id === at.id);
  const selectedIndex = useMemo(
    () => (selectedId === undefined ? -1 : events.findIndex((entry) => entry.id === selectedId)),
    [events, selectedId],
  );
  const active =
    count === 0
      ? -1
      : at === undefined
        ? Math.max(selectedIndex, 0)
        : found >= 0
          ? found
          : Math.min(at.index, count - 1);
  const choosable = onSelect !== undefined || selectedId !== undefined;
  const virtual = useWindowedRows({
    count,
    enabled: true,
    getScrollElement: () => scroller.current,
    estimateSize: () => ROW,
    getItemKey: (index) => events[index]?.id ?? String(index),
    headerOf: NO_HEADERS,
    headerHeight: 0,
    // None beyond the view: the active row is mounted besides, and the rows are within the budget of a list.
    overscan: 0,
    step: 1,
  });

  // Events that come or go above what a reader who has scrolled back sees move the scroll with them, before anything is painted.
  const shown = useRef(events);
  // Where the last scroll event had the list: by the time the events are replaced, the browser has already pulled a list that became shorter back.
  const scrolled = useRef(0);
  useLayoutEffect(() => {
    const before = shown.current;
    shown.current = events;
    const node = scroller.current;
    const top = scrolled.current;
    if (before === events || node === null || top <= 0) {
      return;
    }

    const first = Math.floor(top / ROW);
    const end = Math.min(before.length, first + Math.ceil(node.clientHeight / ROW) + 1);
    // The place is held by the first row in view that happened when it did: one that happened again has gone to where the newest are. When none is left, by the first that is still there.
    let moved: number | undefined;
    for (let index = first; index < end; index += 1) {
      const entry = before[index];
      const now =
        events[index]?.id === entry?.id
          ? index
          : events.findIndex((other) => other.id === entry?.id);
      if (now < 0) {
        continue;
      }

      if (events[now]?.at === entry?.at) {
        moved = now - index;
        break;
      }

      moved ??= now - index;
    }

    if (moved !== undefined && moved !== 0) {
      node.scrollTop = top + moved * ROW;
      scrolled.current = node.scrollTop;
    }
  }, [events]);

  const showSelected = useEffectEvent(() => {
    if (selectedIndex >= 0) {
      virtual.scrollToIndex(selectedIndex, { align: 'auto' });
    }
  });
  useLayoutEffect(() => {
    showSelected();
  }, [selectedId]);

  const go = (next: number) => {
    const to = Math.min(Math.max(next, 0), count - 1);
    const entry = events[to];
    if (entry !== undefined) {
      setAt({ id: entry.id, index: to });
      virtual.scrollToIndex(to, { align: 'auto' });
    }
  };

  const choose = (index: number) => {
    const entry = events[index];
    if (entry !== undefined) {
      onSelect?.(entry.id);
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.nativeEvent.isComposing || event.altKey || event.ctrlKey || event.metaKey) {
      return;
    }

    const page = Math.max(1, Math.floor((scroller.current?.clientHeight ?? ROW) / ROW) - 1);
    switch (event.key) {
      case 'ArrowDown':
        go(active + 1);
        break;
      case 'ArrowUp':
        go(active - 1);
        break;
      case 'Home':
        go(0);
        break;
      case 'End':
        go(count - 1);
        break;
      case 'PageDown':
        go(active + page);
        break;
      case 'PageUp':
        go(active - page);
        break;
      case 'Enter':
      case ' ':
        if (!event.repeat) {
          choose(active);
        }

        break;
      default:
        return;
    }

    event.preventDefault();
  };

  // The focus lands on the selected event.
  const onFocus = (event: FocusEvent<HTMLDivElement>) => {
    const entry = events[selectedIndex];
    if (event.target === event.currentTarget && entry !== undefined) {
      setAt({ id: entry.id, index: selectedIndex });
    }
  };

  // A press outside the words of a message lets go of text that was selected, which the rows that cannot be selected would otherwise keep, and every later press would end.
  const onMouseDown = (event: MouseEvent<HTMLDivElement>) => {
    if (!(
      event.target instanceof Element && event.target.closest('[data-ov-selectable]') !== null
    )) {
      window.getSelection()?.removeAllRanges();
    }
  };

  const onClick = (event: MouseEvent<HTMLDivElement>) => {
    // A press that ends a selection of text is that, and chooses nothing.
    const selection = window.getSelection();
    if (
      selection !== null &&
      !selection.isCollapsed &&
      event.currentTarget.contains(selection.anchorNode)
    ) {
      return;
    }

    const row = event.target instanceof Element ? event.target.closest('[data-index]') : null;
    const index = row === null ? Number.NaN : Number(row.getAttribute('data-index'));
    const entry = events[index];
    if (entry !== undefined) {
      setAt({ id: entry.id, index });
      choose(index);
    }
  };

  // The rows of the window in the normal flow, with empty room above, between and below of the height the rows there have.
  const windowed = () => {
    const nodes: ReactNode[] = [];
    let edge = 0;
    const space = (key: string, height: number) => (
      <div
        key={key}
        className={styles.space}
        aria-hidden="true"
        style={{ '--_height': `${String(height)}px` }}
      />
    );
    let items = virtual.items;
    if (active >= 0 && !items.some((item) => item.index === active)) {
      items = [...items, { index: active, start: active * ROW, size: ROW }].sort(
        (a, b) => a.index - b.index,
      );
    }

    for (const item of items) {
      const entry = events[item.index];
      if (entry === undefined) {
        continue;
      }

      if (item.start > edge) {
        nodes.push(space(`before-${entry.id}`, item.start - edge));
      }

      edge = item.start + item.size;
      const selected = choosable ? entry.id === selectedId : undefined;
      nodes.push(
        <Row
          key={entry.id}
          entry={entry}
          id={`${uid}-${String(item.index)}`}
          index={item.index}
          size={count}
          active={item.index === active}
          selected={selected}
          zone={zone}
          measure={virtual.measure}
        />,
      );
    }

    nodes.push(space('after', Math.max(0, virtual.totalSize - edge)));
    return nodes;
  };

  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="events">
      {count === 0 ? <p className={styles.empty}>{emptyText}</p> : null}
      <div
        ref={scroller}
        className={styles.scroller}
        role="listbox"
        data-ov-scrolls="view"
        data-ov-chooser=""
        aria-label={label}
        aria-activedescendant={active < 0 ? undefined : `${uid}-${String(active)}`}
        tabIndex={0}
        data-ov-scroll-region=""
        data-ov-part="scroller"
        onFocus={onFocus}
        onKeyDown={onKeyDown}
        onClick={onClick}
        onMouseDown={onMouseDown}
        onScroll={(event) => {
          scrolled.current = event.currentTarget.scrollTop;
        }}
      >
        {windowed()}
      </div>
    </div>
  );
}
