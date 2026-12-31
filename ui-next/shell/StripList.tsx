import { Avatar, Icon, Popover, SearchField, Text, tip } from '@omniviewdev/kit';
import {
  Fragment,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from 'react';
import type { ContextIdentity } from './core/tabs/types';
import { useTabLabels } from './labels';
// Its rules are in the strip's stylesheet: a chunk with one of its own cannot be read again by a window that was offline (WebKit never asks again; Chromium takes the list without its style).
import styles from './tabs/TabStrip.module.css';
import { useHiddenCount, useOverflow } from './useOverflow';

// The list of all the tabs of a strip, the top row's and the panel's sessions alike. Each brings its rows.

type StripListProps = {
  readonly scroller: RefObject<HTMLElement | null>;
  /** The tabs of the strip, in order. */
  readonly ids: readonly string[];
  /** What the button and its list are called: `All tabs`. */
  readonly label: string;
  /** The button says how many tabs have no room. */
  readonly counted?: boolean | undefined;
  /** The list holds more than the strip, which are out of view however wide it is. */
  readonly beyond?: boolean | undefined;
  /** The list, drawn while it is open: `StripRows`, which calls `done` when it is to close. */
  readonly children: (done: () => void) => ReactNode;
};

/** The list of all the tabs of a strip (ch16 S49), behind a button at the end of the strip while some face is out of view. The faces are at their narrowest by then, so its coming takes room from the scroller and none from a face. */
export function StripList({
  scroller,
  ids,
  label,
  counted = false,
  beyond = false,
  children,
}: StripListProps) {
  const labels = useTabLabels();
  const overflows = useOverflow(scroller, ids, labels);
  const hidden = useHiddenCount(scroller, ids, counted);
  const [open, setOpen] = useState(false);
  return overflows || beyond || open ? (
    <Button scroller={scroller} label={label} more={hidden} open={open} onOpenChange={setOpen}>
      {children(() => {
        setOpen(false);
      })}
    </Button>
  ) : null;
}

/** The button and the popover it opens. */
function Button({
  scroller,
  more,
  label,
  open,
  onOpenChange,
  children,
}: {
  readonly scroller: RefObject<HTMLElement | null>;
  /** How many tabs have no room, where the button says it. */
  readonly more: number;
  readonly label: string;
  readonly open: boolean;
  readonly onOpenChange: (open: boolean) => void;
  readonly children: ReactNode;
}) {
  const seat = useRef<HTMLSpanElement>(null);
  // The button goes when every face is in view again. Where the keyboard was on it (a list closed by Escape) or in its list (the last tab closed there), it goes to the tab on screen, and to the page where there is none.
  useLayoutEffect(() => {
    const element = seat.current;
    const strip = scroller.current;
    return () => {
      if (!element?.contains(document.activeElement)) {
        return;
      }

      // The tab on screen has its stop once this commit is done: until then it is on the one that closes.
      queueMicrotask(() => {
        if (document.activeElement === document.body) {
          (
            strip?.querySelector<HTMLElement>('[role=tab][tabindex="0"]') ??
            document.querySelector<HTMLElement>('[data-shell-region="island"]')
          )?.focus({ preventScroll: true });
        }
      });
    };
  }, [scroller]);
  return (
    <span
      ref={seat}
      className={styles.allSeat}
      data-all-tabs=""
      data-counted={more > 0 ? '' : undefined}
    >
      <Popover
        label={more > 0 ? `${label}, ${String(more)} more` : label}
        face={
          <>
            {more > 0 ? <Text>{`${String(more)} more`}</Text> : null}
            <Icon name="chevron-down" size={more > 0 ? 12 : 16} />
          </>
        }
        iconOnly={more === 0}
        width="wide"
        align="end"
        open={open}
        onOpenChange={onOpenChange}
      >
        {children}
      </Popover>
    </span>
  );
}

/** A row: a tab of the strip. `name` is what it is called whole, `words` what the search looks in. */
export type StripRow = {
  readonly id: string;
  readonly name: string;
  readonly note?: string | undefined;
  readonly glyph: ReactNode;
  readonly title: string;
  readonly where: string;
  /** The connection that `where` names. */
  readonly whose?: ContextIdentity | undefined;
  readonly words: ReadonlyArray<string | undefined>;
  readonly unsaved: boolean;
  /** What the rows from this one on belong to. Rows of one heading stand together. Absent: the list has none. */
  readonly heading?: StripHeading | undefined;
};

export type StripHeading = {
  readonly key: string;
  readonly name: string;
  readonly glyph: ReactNode;
  /** What stands after its name. */
  readonly mark?: ReactNode;
};

type RowsOf = { readonly heading: StripHeading | undefined; readonly rows: readonly StripRow[] };

/** The rows by their heading, in their order. */
function groupsOf(rows: readonly StripRow[]): readonly RowsOf[] {
  const groups: Array<{ readonly heading: StripHeading | undefined; readonly rows: StripRow[] }> =
    [];
  for (const row of rows) {
    const last = groups.at(-1);
    if (last !== undefined && last.heading?.key === row.heading?.key) {
      last.rows.push(row);
    } else {
      groups.push({ heading: row.heading, rows: [row] });
    }
  }

  return groups;
}

type StripRowsProps = {
  readonly label: string;
  readonly search: string;
  /** What is said where no row matches. */
  readonly none: string;
  readonly rows: readonly StripRow[];
  readonly current: string | null;
  readonly onGo: (id: string) => void;
  /** Closes a tab. It answers whether that is done: one that asks first is not. */
  readonly onClose: (id: string) => boolean;
  readonly onDone: () => void;
  /** What can be done with more than one row, at the foot. */
  readonly foot?: ReactNode;
};

/** The list, with a search over it: the rows whose words hold each word typed. */
export function StripRows({
  label,
  search,
  none,
  rows: all,
  current,
  onGo,
  onClose,
  onDone,
  foot,
}: StripRowsProps) {
  const [query, setQuery] = useState('');
  const prefix = useId();
  const root = useRef<HTMLDivElement>(null);
  // Where the keyboard goes once the row it was on is gone: the one that took its place.
  const refocus = useRef<number | null>(null);
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const rows = all.filter(({ words: held }) => {
    const text = held.join(' ').toLowerCase();
    return words.every((word) => text.includes(word));
  });
  // The keyboard starts in the search, with the tab on screen in sight: a frame after the list is there, when the popover has been shown and has taken the focus itself. A person who is already on a row is left there.
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      const now = root.current?.querySelector('[aria-current]');
      const list = now?.closest(`.${styles.allList}`);
      if (now && list) {
        const row = now.getBoundingClientRect();
        const box = list.getBoundingClientRect();
        list.scrollTop += row.top - box.top - (box.height - row.height) / 2;
      }

      if (root.current !== null && !root.current.contains(document.activeElement)) {
        root.current.querySelector('input')?.focus();
      }
    });
    return () => {
      cancelAnimationFrame(frame);
    };
  }, []);
  const buttons = () =>
    Array.from(root.current?.querySelectorAll<HTMLButtonElement>('[data-tab-row]') ?? []);

  useLayoutEffect(() => {
    if (refocus.current !== null) {
      const found = buttons();
      (
        found[Math.min(refocus.current, found.length - 1)] ?? root.current?.querySelector('input')
      )?.focus();
      refocus.current = null;
    }
  });

  const go = (id: string) => {
    onGo(id);
    onDone();
  };

  // The row at `at` is closed: the keyboard stays in the list.
  const close = (id: string, at: number) => {
    refocus.current = at;
    // A tab that asks first does so over the page: the list gets out of the way of the question.
    if (!onClose(id)) {
      onDone();
    }
  };

  const onKeyDown = (event: KeyboardEvent) => {
    const found = buttons();
    const at = found.indexOf(document.activeElement as HTMLButtonElement);
    if (event.key === 'ArrowDown' || (event.key === 'ArrowUp' && at >= 0)) {
      event.preventDefault();
      const next = at + (event.key === 'ArrowDown' ? 1 : -1);
      (next < 0
        ? root.current?.querySelector('input')
        : found[Math.min(next, found.length - 1)]
      )?.focus();
    } else if ((event.key === 'Delete' || event.key === 'Backspace') && at >= 0) {
      event.preventDefault();
      const row = rows[at];
      if (row) {
        close(row.id, at);
      }
    }
  };

  return (
    <div ref={root} className={styles.allRoot} onKeyDown={onKeyDown}>
      <SearchField
        label={search}
        placeholder={search}
        value={query}
        onValueChange={setQuery}
        onSubmit={() => {
          if (rows[0]) {
            go(rows[0].id);
          }
        }}
      />
      {rows.length === 0 ? <Text tone="muted">{none}</Text> : null}
      <div className={styles.allList}>
        {groupsOf(rows).map(({ heading, rows: held }, at) => (
          <Fragment key={heading?.key ?? ''}>
            {heading === undefined ? null : (
              <div id={`${prefix}${String(at)}`} className={styles.allHeading} aria-hidden="true">
                {heading.glyph}
                <Text variant="caption" tone="muted">
                  {heading.name}
                </Text>
                {heading.mark}
              </div>
            )}
            <ul
              className={styles.allRows}
              aria-label={heading === undefined ? label : undefined}
              aria-labelledby={heading === undefined ? undefined : `${prefix}${String(at)}`}
            >
              {held.map(({ id, name, note, glyph, title, where, whose, unsaved }) => (
                <li key={id} className={styles.allRow}>
                  <button
                    type="button"
                    tabIndex={0}
                    className={styles.allGo}
                    data-tab-row=""
                    aria-label={name}
                    aria-description={note}
                    {...tip(note)}
                    aria-current={id === current ? 'page' : undefined}
                    data-ov-chosen={id === current ? '' : undefined}
                    onClick={() => {
                      go(id);
                    }}
                  >
                    {glyph}
                    <span className={styles.allTitle} dir="auto">
                      <Text>{title}</Text>
                    </span>
                    {where === '' ? null : (
                      <span className={styles.allWhere} dir="auto">
                        {whose === undefined ? null : (
                          <>
                            <Avatar identity={whose} size={16} />{' '}
                          </>
                        )}
                        <Text variant="caption" tone="muted">
                          {where}
                        </Text>
                      </span>
                    )}
                    {unsaved ? <Icon name="dot" /> : null}
                  </button>
                  <button
                    type="button"
                    tabIndex={0}
                    className={styles.allClose}
                    aria-label={`Close ${title}`}
                    onClick={() => {
                      close(
                        id,
                        rows.findIndex((row) => row.id === id),
                      );
                    }}
                  >
                    <Icon name="close" />
                  </button>
                </li>
              ))}
            </ul>
          </Fragment>
        ))}
      </div>
      {foot}
    </div>
  );
}
