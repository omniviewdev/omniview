import type { AreaKey } from '../core/tabs';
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
import { TickList } from './TickList';
import type { PlacesSource, SwitcherRow, SwitcherSection } from './types';

/** Puts the connection of a row into the page on screen, which waits for one. It answers whether that is done. */
type Fill = (row: SwitcherRow) => boolean;
type Act = NonNullable<ShellScopePicker['actions']>[number];
/** The mark of the last row, which is no connection. */
const SEVERAL = 'several';

/** The ticks of the list in which several are ticked, for the page they are for, and what was typed when it opened. */
type Draft = {
  readonly typed: string;
  readonly at: AreaKey;
  /** Which are ticked, once somebody ticked one, and which the list on screen began with: another list of the same place has its own. */
  readonly ticked?: { readonly from: string; readonly now: readonly string[] };
};

/** What stays of a draft when its list is only put out of the way. */
const putAway = (draft: Draft | undefined): Draft | undefined =>
  draft?.ticked === undefined ? undefined : { ...draft, typed: '' };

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
      data-active={active ? '' : undefined}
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
  onSeveral,
}: {
  readonly places: PlacesSource;
  /** What can be done with the connection on screen. */
  readonly acts: readonly Act[];
  readonly listId: string;
  readonly fill: Fill | undefined;
  readonly onClose: () => void;
  /** Turns the list into the one in which several are ticked, with what was typed. */
  readonly onSeveral: (typed: string) => void;
}) {
  // It asks the places at each draw. The compiler would keep their first answer, for they are one object as long as the window lives.
  'use no memo';
  useSyncExternalStore(places.subscribe, places.getSnapshot);
  const sections = places.switcher();
  const [query, setQuery] = useState('');
  const [marked, setMarked] = useState<string>();
  const list = useRef<HTMLDivElement>(null);
  const typed = query.trim() !== '';
  const several = places.several?.label();
  const drawn: readonly SwitcherSection[] = typed
    ? [{ id: 'found', label: 'Connections', rows: foundIn(sections, query) }]
    : sections;
  const rows = drawn.flatMap((section) => section.rows);
  // The last row is no connection: it is reached by the arrows as they are, and stays there whatever is typed.
  const onLast = several !== undefined && marked === SEVERAL;
  // The mark stays on its connection when the list changes. Before one is chosen it is on the first that is not already on screen.
  const active = onLast
    ? undefined
    : (rows.find(({ id }) => id === marked) ??
      (typed ? rows[0] : (rows.find((_, at) => drawn[0]?.id !== 'here' || at > 0) ?? rows[0])));
  const idOf = (row: SwitcherRow): string => `${listId}-${encodeURIComponent(row.id)}`;
  useEffect(() => {
    list.current?.querySelector<HTMLElement>('[data-active]')?.scrollIntoView({ block: 'nearest' });
  }, [active?.id, onLast]);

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
      const ids = [...rows.map(({ id }) => id), ...(several === undefined ? [] : [SEVERAL])];
      const at = ids.indexOf(onLast ? SEVERAL : (active?.id ?? ''));
      setMarked(ids[Math.min(Math.max(at + by, 0), ids.length - 1)]);
    } else if (
      event.key === 'Enter' &&
      // On a button of the list it presses that.
      event.target instanceof HTMLInputElement &&
      !event.nativeEvent.isComposing
    ) {
      event.preventDefault();
      if (onLast || (active === undefined && several !== undefined)) {
        onSeveral(query);
        return;
      }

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
          aria-activedescendant={onLast ? `${listId}-several` : active && idOf(active)}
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
              <div className={styles.label}>
                {/* The group has this name. */}
                <span aria-hidden="true">
                  <Text variant="caption" tone="muted">
                    {label}
                  </Text>
                </span>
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
        {several === undefined ? null : (
          <div
            id={`${listId}-several`}
            role="option"
            aria-selected={onLast}
            className={styles.several}
            data-active={onLast ? '' : undefined}
            data-ov-chosen={onLast ? '' : undefined}
            onPointerMove={() => {
              setMarked(SEVERAL);
            }}
            onClick={() => {
              onSeveral(query);
            }}
          >
            <Icon name="layers" />
            <Text>{several}</Text>
            {places.several?.shortcut?.() === undefined ? null : (
              <Text variant="caption" tone="muted">
                {places.several.shortcut() ?? ''}
              </Text>
            )}
          </div>
        )}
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
  onOver,
  children,
}: {
  readonly places: PlacesSource;
  readonly acts: readonly Act[];
  /** What is on screen, and what is read of it beside its name. */
  readonly name: string;
  readonly said?: string | undefined;
  readonly asked?: ShellScopePicker['asked'];
  readonly fill?: Fill | undefined;
  /** The pointer is over it, or has left. */
  readonly onOver?: ((over: boolean) => void) | undefined;
  readonly children: ReactNode;
}) {
  // As in `List`: the page on screen, the list and its ticks are asked for at each draw.
  'use no memo';
  const id = useId();
  useSyncExternalStore(places.subscribe, places.getSnapshot);
  const [open, setOpen] = useState(false);
  // Ticks are a draft: a press beside the list puts it away with them, and only its own buttons, Escape or another page end them.
  const [draft, setDraft] = useState<Draft>();
  const at = useSyncExternalStore(places.subscribe, places.here);
  if (draft !== undefined && draft.at !== at) {
    // Another page came: they are not for it.
    setDraft(undefined);
    setOpen(false);
  }

  const ticks = open && draft !== undefined ? places.several?.list() : undefined;
  const began = JSON.stringify(ticks?.ticked);
  const { several } = places;
  useEffect(
    () =>
      several?.asked(() => {
        if (several.label() !== undefined) {
          setDraft((now) => now ?? { typed: '', at: places.here() });
          setOpen(true);
        }
      }),
    [several, places],
  );
  const trigger = useRef<HTMLButtonElement>(null);
  const popup = useRef<HTMLDivElement>(null);
  useEffect(
    () =>
      asked?.(() => {
        setOpen(true);
      }),
    [asked],
  );
  const kept = draft !== undefined;
  // In the commit that draws it, so that the next letter typed is the first of the search.
  useLayoutEffect(() => {
    if (open) {
      popup.current?.showPopover();
      popup.current?.querySelector('input')?.focus({ preventScroll: true });
    }
  }, [open, kept]);
  useEffect(() => {
    if (!open) {
      return undefined;
    }

    const leave = (): void => {
      setOpen(false);
      setDraft(putAway);
    };
    const holds = (node: Node): boolean =>
      popup.current?.contains(node) === true || trigger.current?.contains(node) === true;
    // Who looks something up in another app finds the list as it was on the way back.
    const stops = [
      whenUsedElsewhere(document, holds, leave),
      ...(kept ? [] : [whenWindowLeft(window, leave)]),
    ];
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  }, [open, kept]);
  const close = (): void => {
    trigger.current?.focus({ preventScroll: true });
    setOpen(false);
    setDraft(undefined);
  };
  return (
    <div className={styles.seat}>
      <button
        ref={trigger}
        type="button"
        tabIndex={0}
        className={styles.cell}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        aria-label={said === undefined ? `Switch from ${name}` : `Switch from ${name}, ${said}`}
        data-shell-part="headerCell"
        data-shell-focus=""
        onPointerEnter={() => {
          onOver?.(true);
        }}
        onPointerLeave={() => {
          onOver?.(false);
        }}
        onClick={() => {
          setDraft(putAway);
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
          role="dialog"
          aria-label={ticks === undefined ? 'Connections' : ticks.title}
          data-shell-part="switcher"
        >
          {ticks === undefined ? (
            <List
              places={places}
              acts={acts}
              listId={id}
              fill={fill}
              onClose={close}
              onSeveral={(typed) => {
                setDraft({ typed, at });
              }}
            />
          ) : (
            <TickList
              list={ticks}
              listId={id}
              typed={draft?.typed ?? ''}
              ticked={draft?.ticked?.from === began ? draft.ticked.now : ticks.ticked}
              onTicked={(ticked) => {
                setDraft((one) => one && { ...one, ticked: { from: began, now: ticked } });
              }}
              onClose={close}
            />
          )}
        </div>
      ) : null}
    </div>
  );
}
