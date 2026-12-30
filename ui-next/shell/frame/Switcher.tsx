import {
  Avatar,
  Icon,
  StatusMark,
  Text,
  whenUsedElsewhere,
  whenWindowLeft,
} from '@omniviewdev/kit';
import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import { platformOf } from '../core/chords';
import type { ShellScopePicker } from '../registration';
import styles from './Switcher.module.css';
import type { PlacesSource, SwitcherRow, SwitcherSection } from './types';

/** Puts the connection of a row into the page on screen, which waits for one. It answers whether that is done. */
type Fill = (row: SwitcherRow) => boolean;
type Act = NonNullable<ShellScopePicker['actions']>[number];

/** The rows that hold each word that was typed, those whose name begins with it first. */
export function foundIn(
  sections: readonly SwitcherSection[],
  query: string,
): readonly SwitcherRow[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const all = sections.flatMap(({ rows }) => rows);
  const rank = ({ name }: SwitcherRow): number => {
    const said = name.toLowerCase();
    return said.startsWith(words[0]) ? 0 : words.every((word) => said.includes(word)) ? 1 : 2;
  };
  return all
    .filter(({ name, app, folder, word, detail }) => {
      const text = [name, folder, word, detail, app].join(' ').toLowerCase();
      return words.every((one) => text.includes(one));
    })
    .sort((a, b) => rank(a) - rank(b));
}

function Row({
  row,
  id,
  active,
  onPoint,
  onGo,
}: {
  readonly row: SwitcherRow;
  readonly id: string;
  readonly active: boolean;
  readonly onPoint: () => void;
  readonly onGo: (apart: boolean) => void;
}) {
  const { name, folder, app, word, detail, state, open } = row;
  return (
    <div
      id={id}
      role="option"
      aria-selected={active}
      aria-label={[name, word, folder, detail, app, state.word, open ? 'shows its tab' : undefined]
        .filter(Boolean)
        .join(', ')}
      className={styles.row}
      data-ov-chosen={active ? '' : undefined}
      onPointerMove={onPoint}
      onClick={(event) => {
        onGo(event.metaKey || event.ctrlKey);
      }}
    >
      <Avatar identity={row.identity} size={24} />
      <span className={styles.names}>
        <Text>{name}</Text>
        <Text variant="caption" tone="muted">
          {[word, folder, detail, app].filter(Boolean).join(' · ')}
        </Text>
      </span>
      {open ? (
        <Text variant="caption" tone="muted">
          Shows its tab
        </Text>
      ) : null}
      <span className={styles.state}>
        <StatusMark role={state.role} />
        <Text variant="caption" tone="muted">
          {state.word}
        </Text>
      </span>
    </div>
  );
}

/** The list that goes to any connection: a search over it, and the nearest ones first while nothing is typed. */
function List({
  places,
  acts,
  listId,
  fill,
  onClose,
}: {
  readonly places: PlacesSource;
  /** What can be done with the connection on screen. */
  readonly acts: readonly Act[];
  readonly listId: string;
  readonly fill: Fill | undefined;
  readonly onClose: () => void;
}) {
  // It follows what the places follow.
  useSyncExternalStore(places.subscribe, places.getSnapshot);
  const sections = places.switcher();
  const [query, setQuery] = useState('');
  const [marked, setMarked] = useState<string>();
  const list = useRef<HTMLDivElement>(null);
  const typed = query.trim() !== '';
  const drawn: readonly SwitcherSection[] = typed
    ? [{ id: 'found', label: 'Connections', rows: foundIn(sections, query) }]
    : sections;
  const rows = drawn.flatMap((section) => section.rows);
  // The mark stays on its connection when the list changes. Before one is chosen it is on the first that is not already on screen.
  const active =
    rows.find(({ id }) => id === marked) ??
    (typed ? rows[0] : (rows.find((_, at) => drawn[0]?.id !== 'here' || at > 0) ?? rows[0]));
  const idOf = (row: SwitcherRow): string => `${listId}-${encodeURIComponent(row.id)}`;
  useEffect(() => {
    list.current?.querySelector<HTMLElement>('[data-active]')?.scrollIntoView({ block: 'nearest' });
  }, [active?.id]);

  const go = (row: SwitcherRow | undefined, apart: boolean): void => {
    if (row !== undefined) {
      onClose();
      if (apart || fill?.(row) !== true) {
        places.choose(row.id, apart);
      }
    }
  };

  const onKeyDown = (event: KeyboardEvent): void => {
    const by = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (by !== undefined && !event.altKey && !event.metaKey && !event.ctrlKey) {
      event.preventDefault();
      const at = rows.findIndex((row) => row === active);
      setMarked(rows[Math.min(Math.max(at + by, 0), rows.length - 1)]?.id);
    } else if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
      event.preventDefault();
      go(active, platformOf(navigator) === 'mac' ? event.metaKey : event.ctrlKey);
    } else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      onClose();
    }
  };

  return (
    <div className={styles.body} onKeyDown={onKeyDown}>
      <div className={styles.field}>
        <Icon name="search" />
        <input
          role="combobox"
          aria-label="Go to a connection"
          aria-expanded="true"
          aria-controls={listId}
          aria-activedescendant={active && idOf(active)}
          placeholder="Go to a connection"
          autoComplete="off"
          spellCheck={false}
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
            setMarked(undefined);
          }}
        />
      </div>
      <div
        ref={list}
        id={listId}
        className={styles.list}
        role="listbox"
        data-ov-chooser="always"
        aria-label="Connections"
      >
        {rows.length === 0 ? (
          <p className={styles.none}>
            <Text tone="muted">
              {typed ? `No connection matches “${query.trim()}”` : 'No connections'}
            </Text>
          </p>
        ) : null}
        {drawn.map(({ id, label, rows: held }) => (
          <div key={id} role="group" aria-label={label}>
            {held.length === 0 ? null : (
              <div className={styles.label} aria-hidden="true">
                <Text variant="caption" tone="muted">
                  {label}
                </Text>
                {id === 'here'
                  ? acts.map((act) => (
                      <button
                        key={act.label}
                        type="button"
                        tabIndex={0}
                        className={styles.act}
                        onClick={() => {
                          onClose();
                          act.onSelect();
                        }}
                      >
                        {act.label}
                      </button>
                    ))
                  : null}
              </div>
            )}
            {held.map((row) => (
              <Row
                key={row.id}
                row={row}
                id={idOf(row)}
                active={row === active}
                onPoint={() => {
                  setMarked(row.id);
                }}
                onGo={(apart) => {
                  go(row, apart);
                }}
              />
            ))}
          </div>
        ))}
      </div>
    </div>
  );
}

/** The cell that heads the tabs, which opens the way to any other connection. */
export function Switcher({
  places,
  acts,
  name,
  said,
  asked,
  fill,
  children,
}: {
  readonly places: PlacesSource;
  readonly acts: readonly Act[];
  /** What is on screen, and what is read of it beside its name. */
  readonly name: string;
  readonly said?: string | undefined;
  readonly asked?: ShellScopePicker['asked'];
  readonly fill?: Fill | undefined;
  readonly children: ReactNode;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const popup = useRef<HTMLDivElement>(null);
  useEffect(
    () =>
      asked?.(() => {
        setOpen(true);
      }),
    [asked],
  );
  // In the commit that draws it, so that the next letter typed is the first of the search.
  useLayoutEffect(() => {
    if (open) {
      popup.current?.showPopover();
      popup.current?.querySelector('input')?.focus({ preventScroll: true });
    }
  }, [open]);
  useEffect(() => {
    if (!open) {
      return undefined;
    }

    const leave = (): void => {
      setOpen(false);
    };
    const holds = (node: Node): boolean =>
      popup.current?.contains(node) === true || trigger.current?.contains(node) === true;
    const stops = [whenUsedElsewhere(document, holds, leave), whenWindowLeft(window, leave)];
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  }, [open]);
  const close = (): void => {
    trigger.current?.focus({ preventScroll: true });
    setOpen(false);
  };
  return (
    <div className={styles.seat}>
      <button
        ref={trigger}
        type="button"
        tabIndex={0}
        className={styles.cell}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        aria-label={said === undefined ? `Switch from ${name}` : `Switch from ${name}, ${said}`}
        data-shell-part="headerCell"
        data-shell-focus=""
        onClick={() => {
          setOpen(!open);
        }}
      >
        {children}
        <Icon name="chevron-down" size={12} />
      </button>
      {open ? (
        <div
          ref={popup}
          popover="manual"
          className={styles.popup}
          data-ov-area="floating"
          data-shell-part="switcher"
        >
          <List places={places} acts={acts} listId={id} fill={fill} onClose={close} />
        </div>
      ) : null}
    </div>
  );
}
