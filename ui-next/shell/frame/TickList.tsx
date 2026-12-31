import { Avatar, Button, Checkbox, Icon, StatusMark, Text } from '@omniviewdev/kit';
import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { platformOf } from '../core/chords';
import { chordGlyphs } from '@omniviewdev/kit';
import { saidOf } from '../doubt';
import { Plate } from '../Plate';
import styles from './Switcher.module.css';
import type { TickList as Ticks, TickRow, TickSection } from './types';

/** The rows that hold each word that was typed. */
const foundIn = (
  sections: readonly TickSection[],
  query: string,
): ReadonlyArray<TickSection & { readonly whole: boolean }> => {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  return words.length === 0
    ? sections
    : sections.flatMap((section) => {
        const rows = section.rows.filter(({ name, detail, environment }) => {
          const text = [name, section.label, detail, environment?.word].join(' ').toLowerCase();
          return words.every((word) => text.includes(word));
        });
        return rows.length === 0 ? [] : [{ ...section, rows }];
      });
};

function Row({
  row,
  id,
  folder,
  ticked,
  active,
  off,
  onPoint,
  onTick,
}: {
  readonly row: TickRow;
  readonly id: string;
  readonly folder: string;
  readonly ticked: boolean;
  readonly active: boolean;
  /** Why it cannot be ticked. */
  readonly off: string | undefined;
  readonly onPoint: () => void;
  readonly onTick: () => void;
}) {
  const { name, environment, detail, state } = row;
  const said = saidOf(environment);
  // Production has a plate, and so has a word that may not hold; any other word stands in the line.
  const caption = [said === undefined ? environment?.word : undefined, detail]
    .filter(Boolean)
    .join(' · ');
  return (
    <div
      id={id}
      role="option"
      aria-selected={ticked}
      aria-disabled={off === undefined ? undefined : true}
      aria-label={[
        name,
        said?.word ?? environment?.word,
        said?.doubt,
        folder,
        detail,
        state.word,
        ticked ? 'ticked' : 'not ticked',
        off,
      ]
        .filter(Boolean)
        .join(', ')}
      className={styles.row}
      data-active={active ? '' : undefined}
      data-ov-chosen={active ? '' : undefined}
      data-ov-tip={off ?? (row.short === undefined ? undefined : name)}
      // The keys stay with the field.
      onMouseDown={(event) => {
        event.preventDefault();
      }}
      onPointerMove={onPoint}
      onClick={onTick}
    >
      {/* The row is what is pressed and what is read. */}
      <span className={styles.box} inert>
        <Checkbox checked={ticked} disabledReason={off} onCheckedChange={() => undefined} />
      </span>
      <Avatar identity={row.identity} size={24} />
      <span className={styles.ticked}>
        <Text>{row.short ?? name}</Text>
        <Plate environment={environment} />
        {caption === '' ? null : (
          <Text variant="caption" tone="muted">
            {caption}
          </Text>
        )}
      </span>
      <span className={styles.state}>
        <StatusMark role={state.role} />
        <Text variant="caption" tone="muted">
          {state.word}
        </Text>
      </span>
    </div>
  );
}

/** The list in which the connections of one list are ticked. The ticks are a draft: nothing behind it changes before its button, and nothing connects before that press. */
export function TickList({
  list,
  listId,
  typed,
  ticked,
  onTicked,
  onClose,
}: {
  readonly list: Ticks;
  readonly listId: string;
  /** What was typed in the list that it came from. */
  readonly typed: string;
  /** The ids that are ticked: whoever opens the list holds them, for they outlast it. */
  readonly ticked: readonly string[];
  readonly onTicked: (ticked: readonly string[]) => void;
  readonly onClose: () => void;
}) {
  const [query, setQuery] = useState(typed);
  const [marked, setMarked] = useState<string>();
  const [started] = useState(ticked);
  const [said, setSaid] = useState('');
  const box = useRef<HTMLDivElement>(null);
  const mac = platformOf(navigator) === 'mac';
  const drawn = foundIn(list.sections, query);
  const rows = drawn.flatMap((section) => section.rows);
  // Before a row is marked it is on the first that is not ticked: the next press adds one.
  const active =
    rows.find(({ id }) => id === marked) ?? rows.find(({ id }) => !started.includes(id)) ?? rows[0];
  const idOf = (row: TickRow): string => `${listId}-${encodeURIComponent(row.id)}`;
  useEffect(() => {
    box.current?.querySelector<HTMLElement>('[data-active]')?.scrollIntoView({ block: 'nearest' });
  }, [active?.id]);

  const all = list.sections.flatMap((section) => section.rows);
  const chosen = ticked.flatMap((id) => all.find((row) => row.id === id) ?? []);
  const full = chosen.length >= list.most;
  const button = list.button(chosen);
  const tick = (row: TickRow | undefined): void => {
    if (row === undefined) {
      return;
    }

    setMarked(row.id);
    if (ticked.includes(row.id)) {
      onTicked(ticked.filter((id) => id !== row.id));
      setSaid(`${row.name} not ticked`);
    } else if (full) {
      setSaid(list.full);
    } else {
      onTicked([...ticked, row.id]);
      setSaid(`${row.name} ticked`);
    }
  };

  const apply = (): void => {
    if (button.off !== undefined) {
      setSaid(button.off);
      return;
    }

    onClose();
    list.apply(chosen.map(({ id }) => id));
  };

  const onKeyDown = (event: KeyboardEvent): void => {
    const by = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    const inField = event.target instanceof HTMLInputElement;
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      // What was typed goes first, and the ticks at the next press.
      if (query === '') {
        onClose();
      } else {
        setQuery('');
        setMarked(undefined);
      }
    } else if (event.key === 'Enter' && (mac ? event.metaKey : event.ctrlKey)) {
      event.preventDefault();
      apply();
    } else if (inField && by !== undefined && !event.altKey && !event.metaKey && !event.ctrlKey) {
      event.preventDefault();
      const at = rows.findIndex((row) => row === active);
      setMarked(rows[Math.min(Math.max(at + by, 0), rows.length - 1)]?.id);
    } else if (inField && event.key === 'Enter' && !event.nativeEvent.isComposing) {
      event.preventDefault();
      tick(active);
    }
  };

  return (
    <div className={styles.body} onKeyDown={onKeyDown} data-shell-part="tickList">
      <div className={styles.head}>
        <Text variant="title">{list.title}</Text>
      </div>
      <div className={styles.field}>
        <Icon name="search" />
        <input
          role="combobox"
          aria-label={list.find}
          aria-expanded="true"
          aria-controls={listId}
          aria-activedescendant={active && idOf(active)}
          placeholder={list.find}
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
        ref={box}
        id={listId}
        className={styles.list}
        role="listbox"
        aria-multiselectable="true"
        data-ov-chooser="always"
        aria-label={list.title}
      >
        {rows.length === 0 ? (
          <p className={styles.none}>
            <Text tone="muted">
              {query.trim() === '' ? list.empty : `Nothing matches “${query.trim()}”`}
            </Text>
          </p>
        ) : null}
        {drawn.map(({ id, label, rows: held, whole }) => {
          const open = held.filter((row) => !ticked.includes(row.id));
          const fits = chosen.length + open.length <= list.most;
          return (
            <div key={id} role="group" aria-label={label}>
              <div className={styles.label}>
                <Text variant="caption" tone="muted">
                  {label}
                </Text>
                {whole && held.length > 1 && open.length > 0 ? (
                  <button
                    type="button"
                    tabIndex={0}
                    className={styles.act}
                    aria-disabled={fits ? undefined : true}
                    data-ov-tip={fits ? undefined : list.full}
                    onClick={() => {
                      if (fits) {
                        onTicked([...ticked, ...open.map((row) => row.id)]);
                        setSaid(`${String(open.length)} ticked`);
                      }
                    }}
                  >
                    Tick all {held.length}
                  </button>
                ) : null}
              </div>
              {held.map((row) => {
                const on = ticked.includes(row.id);
                return (
                  <Row
                    key={row.id}
                    row={row}
                    id={idOf(row)}
                    folder={label}
                    ticked={on}
                    active={row === active}
                    off={!on && full ? list.full : undefined}
                    onPoint={() => {
                      setMarked(row.id);
                    }}
                    onTick={() => {
                      tick(row);
                    }}
                  />
                );
              })}
            </div>
          );
        })}
      </div>
      <div className={styles.foot}>
        <span className={styles.hint}>
          <Text variant="caption" tone="muted">
            {`Ticking connects nothing. ${chordGlyphs('Enter', mac ? 'mac' : 'other')} ticks · ${chordGlyphs('Mod+Enter', mac ? 'mac' : 'other')} shows the list`}
          </Text>
        </span>
        <Button variant="secondary" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="primary" disabledReason={button.off} onClick={apply}>
          {button.label}
        </Button>
      </div>
      <span className={styles.said} aria-live="polite">
        {said}
      </span>
    </div>
  );
}
