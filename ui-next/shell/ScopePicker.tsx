import { Icon, Status, tip } from '@omniviewdev/kit';
import { Fragment, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react';
import { LIMITS, partsOf, type Range } from './core/palette';
import { filterOptions, type Matched } from './core/picker/filter';
import { offered, toggled } from './core/picker/many';
import { placePicker, type Placement } from './core/picker/place';
import { restoreFocus } from './palette/focus';
import { domId } from './palette/words';
import type { ShellPickerMany, ShellPickerOption, ShellScopePicker } from './registration';
import styles from './ScopePicker.module.css';

// The popup a scope face opens (HM1): a list of the things that face can say, with a field above it to narrow the list by typing. It is mounted by the face only while it is open, so a closed picker draws nothing and listens to
// nothing. It is the browser's own popover (`popover="auto"`, the top layer): no ancestor clips it, nothing needs a z-index, and a press outside it, or the browser's own close request, closes it. It is placed once, from the face's
// rectangle (core/picker/place.ts), and never follows the face: resizing the window or scrolling the scope group closes it.
//
// The focus stays in the field and names the active option (`aria-activedescendant`), as the palette's does, so an option is not a Tab stop: Tab leaves the picker and the browser goes on from the face. What the picker does with a
// choice is the host's: it says which id was chosen and stays open until the host answers (the option goes busy, then is the current one, which closes the picker, or it gains a reason).

/** The most that the field takes: the palette's own limit, so a pasted page of text never lands in the live region. */
const MAX_QUERY = 256;

/** The pixels an offset may be past the furthest the group can go and still be at it: an offset is fractional (a zoom, a screen of more than one device pixel to a pixel) where the extent it is held against is a whole number. */
const SUBPIXEL = 1;

/** The first option of a list that was just opened or narrowed: the browser's own `showPopover` throws where the popover is open already (a development build mounts an effect twice), and there is nothing to do then. */
function showPopover(element: HTMLElement): void {
  try {
    element.showPopover();
  } catch {
    // It is open already.
  }
}

/** What the live region says of how many options there are, and how many a query kept. */
function countText(title: string, shown: number, total: number, query: string): string {
  const typed = query.trim();
  if (typed === '') {
    return `${title}: ${String(total)}`;
  }

  return shown === 0 ? noMatches(typed) : `${title}: ${String(shown)} of ${String(total)}`;
}

/** What the live region says of a query: the count, and where the list keeps nothing but offers the typed value as its one row, that row. */
function typedText(picker: ShellScopePicker, query: string): string {
  const shown = filterOptions(picker.options, query).length;
  const value = shown === 0 && picker.many?.accept === true ? offered(query, picker.options, picker.many.chosen) : undefined;
  return value === undefined ? countText(picker.title, shown, picker.options.length, query) : `Use "${value}"`;
}

/** What the list says, and the live region with it, when a query keeps nothing. */
const noMatches = (query: string): string => `No matches for "${query}"`;

/** The keys of the two rows that are no option. An option's id never holds a NUL, so neither key is one's. */
const ALL_KEY = '\u0000all';
const USE_KEY = '\u0000use';

/** A row of the list: an option, and in a picker of several choices also the row of every value (first) and the row that takes what was typed (last). */
type Row =
  | { readonly kind: 'all'; readonly key: typeof ALL_KEY }
  | { readonly kind: 'use'; readonly key: typeof USE_KEY; readonly value: string }
  | { readonly kind: 'option'; readonly key: string; readonly option: ShellPickerOption; readonly ranges: Matched<ShellPickerOption>['ranges'] };

/** The rows a query leaves. The row of every value is only there while nothing is typed, and the row of a typed value only where the picker takes one. */
function rowsOf(results: ReadonlyArray<Matched<ShellPickerOption>>, many: ShellPickerMany | undefined, query: string, options: readonly ShellPickerOption[]): Row[] {
  const rows: Row[] = results.map(({ option, ranges }) => ({ kind: 'option', key: option.id, option, ranges }));
  if (many === undefined) {
    return rows;
  }

  const value = many.accept === true ? offered(query, options, many.chosen) : undefined;
  return [...(query.trim() === '' ? [{ kind: 'all', key: ALL_KEY } as const] : []), ...rows, ...(value === undefined ? [] : [{ kind: 'use', key: USE_KEY, value } as const])];
}

/**
 * What a change of the options says aloud: an option that has turned busy says its state and its name ("Connecting… north"), one that has gained a reason says its name and the reason ("north: certificate has expired"). Text
 * that did not change is not here, so it is not said again. When several things changed at once, the last one is what is said.
 */
function changeText(before: readonly ShellPickerOption[], after: readonly ShellPickerOption[]): string | undefined {
  const was = new Map(before.map((option) => [option.id, option]));
  let said: string | undefined;
  for (const option of after) {
    const earlier = was.get(option.id);
    const reason = option.reason ?? '';
    if (earlier === undefined) {
      continue;
    }

    if (option.busy === true && earlier.busy !== true) {
      said = `${option.state.word} ${option.label}`;
    } else if (reason !== '' && reason !== earlier.reason) {
      said = `${option.label}: ${reason}`;
    }
  }

  return said;
}

/**
 * What the live line says. `counts` is true while it says how many options there are, or how many a query left of them: that is said again when the options change. What changed (a choice, a state, a reason) is said once and stays until
 * something else is said, so a count never takes its place.
 */
type Told = { readonly text: string; readonly counts: boolean };

/** Where the popup stands for the face as it is now: the rectangle of the face, the size the popup measures and the window; `core/picker/place.ts` decides. */
function placeNow(popup: HTMLElement, anchor: HTMLElement): Placement {
  const { documentElement } = popup.ownerDocument;
  const size = popup.getBoundingClientRect();
  return placePicker(anchor.getBoundingClientRect(), { width: size.width, height: size.height }, { width: documentElement.clientWidth, height: documentElement.clientHeight });
}

/** A label as the filter cut it: the matched runs in weight 600 and the rest plain. The runs never move, so the place of a run in the text is its key. */
function Label({ text, ranges }: { readonly text: string; readonly ranges: readonly Range[] }) {
  return (
    <>
      {partsOf(text, ranges).map((part, index, parts) => (
        <Fragment key={parts.slice(0, index).reduce((at, before) => at + before.text.length, 0)}>{part.match ? <b>{part.text}</b> : part.text}</Fragment>
      ))}
    </>
  );
}

type ScopePickerProps = {
  readonly picker: ShellScopePicker;
  /** The face's button: the popup is placed from its rectangle, and gives it the focus back. */
  readonly anchor: HTMLElement;
  /** The id of the popup, which the face's `aria-controls` names while it is open. */
  readonly id: string;
  /** The popup is done: the face stops drawing it. */
  readonly onClose: () => void;
};

/**
 * The popup of a face that has a picker: an input row (a search glyph and a field named by the picker's title), the title as a muted heading, and the listbox. The keys, which are the field's: ArrowDown and ArrowUp move the active
 * option and stop at the ends (PageDown and PageUp move by 8; Home and End go to the first and the last while the field is empty, and are the caret's while it is not); typing narrows the list and makes the first match active (the
 * current option when the field is empty again); Enter chooses the active option, which closes the picker when it is the current one and does nothing when it is busy; Escape closes and gives the focus back to the face; Tab and
 * Shift+Tab close it and leave the focus on the face, so the browser goes on from there. A press on an option is Enter on it. Where the host gives `many`, the list is a multi-select: a first row of every value, then a check row for
 * each option, and Enter, Space (while the field is empty) or a press toggles the row and reports the whole new list, `[]` being every value; the picker stays open. Kit part it should become: a listbox popup.
 */
export function ScopePicker({ picker, anchor, id, onClose }: ScopePickerProps) {
  const ids = useId();
  const root = useRef<HTMLDivElement>(null);
  const field = useRef<HTMLInputElement>(null);
  /** The keyboard moved the active option, or the list was narrowed, or it has just opened: the active option is brought into view once it has been drawn. A move by the pointer is not (the option is under it). */
  const reveal = useRef(true);
  /** Where the pointer was last seen: a move onto an option counts only when the pointer really moved (a list that scrolls under a still pointer must not steal the keyboard's option). */
  const pointer = useRef({ x: -1, y: -1 });
  const [placement, setPlacement] = useState<Placement | undefined>(undefined);
  const [query, setQuery] = useState('');
  /** The active option's id. The list opens on the current option; an id that is not in the list (the query kept others, the host took it away) is the first option. */
  const { many } = picker;
  /** The row the list opens on, and comes back to when the field is empty again: the current option of one choice; of several, the first row (every value). */
  const resting = many === undefined ? picker.current : undefined;
  const [activeId, setActiveId] = useState<string | undefined>(resting);
  // What the picker says about itself when it opens: its note, then how many options there are.
  const [said, setSaid] = useState<Told>(() => {
    const count = countText(picker.title, picker.options.length, picker.options.length, '');
    return { text: picker.note === undefined || picker.note === '' ? count : `${picker.note} ${count}`, counts: true };
  });
  const [seen, setSeen] = useState(picker.options);

  // The options the host hands over change while the popup is open. It marks one busy, then gives it a reason: what changed is said once, when it changed. It also reads the values after the popup opened, so the count said at the open is of a list
  // that is drawn a moment later: where the line says a count, a change in how many there are, or in how many the query leaves, says it again. A change that is no change in that text (the host answers with the same options) says nothing.
  if (seen !== picker.options) {
    setSeen(picker.options);
    const told = changeText(seen, picker.options);
    if (told !== undefined) {
      setSaid({ text: told, counts: false });
    } else if (said.counts) {
      const now = typedText(picker, query);
      if (now !== typedText({ ...picker, options: seen }, query)) {
        setSaid({ text: now, counts: true });
      }
    }
  }

  const results = filterOptions(picker.options, query);
  const rows = rowsOf(results, many, query, picker.options);
  const found = rows.findIndex((row) => row.key === activeId);
  const activeIndex = found >= 0 ? found : rows.length > 0 ? 0 : -1;
  const activeRow = rows[activeIndex];
  const listId = `${ids}-list`;
  const hintId = `${ids}-hint`;
  const hinted = picker.note !== undefined && picker.note !== '';
  const optionId = (optionKey: string): string => domId(`${ids}-option`, optionKey);
  const empty = picker.options.length === 0;
  // What the list says where it has no row for what is asked: that it is empty, or that nothing matches. Where the picker takes what is typed, its row is what the list says (`Use "west"`), and neither notice is.
  const takesTyped = rows.some((row) => row.kind === 'use');
  const note = takesTyped ? '' : empty ? picker.empty : results.length === 0 ? noMatches(query.trim()) : '';

  // Mounting is opening: the popover goes to the top layer, is placed from the rectangle of the face and its own (and again when a clamp moves the face, below), and the field takes the keyboard. The popup is `position: fixed` whether or not the engine has the Popover API, so
  // where it has none (an engine that does not know the attribute) it is simply the open box it is drawn as, which clips only under an ancestor with a transform, a filter or containment.
  useLayoutEffect(() => {
    const popup = root.current;
    const input = field.current;
    if (popup === null || input === null) {
      return;
    }

    if (typeof popup.showPopover === 'function') {
      showPopover(popup);
    }

    setPlacement(placeNow(popup, anchor));
    input.focus({ preventScroll: true });
  }, [anchor]);

  // Leaving gives the focus back to the face, where the keyboard was, but only a focus that was lost: a press on another control that took the focus, or the Tab that left, keeps what it chose (the palette's rule). A choice that the host
  // answered by moving the page draws the lane again with the page of the new value, and the button the person was on is gone with it: the face is found again by its label, which is what the person was on.
  useLayoutEffect(() => {
    const label = anchor.dataset.scopeFace;
    return () => {
      queueMicrotask(() => {
        const drawnAgain = anchor.isConnected || label === undefined ? undefined : [...anchor.ownerDocument.querySelectorAll<HTMLElement>('[data-shell-part="scopeFace"][aria-haspopup="listbox"]')].find((face) => face.dataset.scopeFace === label);
        restoreFocus({ element: drawnAgain ?? anchor });
      });
    };
  }, [anchor]);

  // Where the group was scrolled to when the popup opened, and at each scroll since. A group whose content gets narrower (a choice made the face's text shorter) has its offset clamped by the browser, which fires `scroll` with no one having scrolled. The group's
  // furthest offset also moves when the content gets wider or narrower and nothing scrolls, so it says nothing of a scroll: a scroll is a clamp when the offset before it is past the furthest the group can go now, and every other is the person's.
  const offset = useRef(0);
  useLayoutEffect(() => {
    offset.current = Math.abs(anchor.parentElement?.scrollLeft ?? 0);
  }, [anchor]);

  // The popup follows the face through a clamp and no other scroll: close it if the window resizes or its anchor moves in the header's horizontal scroller by a scroll the person made.
  useEffect(() => {
    const view = anchor.ownerDocument.defaultView;
    const lane = anchor.parentElement;
    const onScroll = (): void => {
      const before = offset.current;
      offset.current = lane === null ? 0 : Math.abs(lane.scrollLeft);
      const clamped = lane !== null && before - (lane.scrollWidth - lane.clientWidth) > SUBPIXEL;
      if (!clamped) {
        onClose();
      } else if (root.current !== null) {
        setPlacement(placeNow(root.current, anchor));
      }
    };

    lane?.addEventListener('scroll', onScroll);
    view?.addEventListener('resize', onClose);
    return () => {
      view?.removeEventListener('resize', onClose);
      lane?.removeEventListener('scroll', onScroll);
    };
  }, [anchor, onClose]);

  // After a draw the keyboard moved the active option in, or the popup opened on: the option is brought into view.
  useLayoutEffect(() => {
    if (reveal.current) {
      reveal.current = false;
      root.current?.querySelector<HTMLElement>('[role="option"][data-active]')?.scrollIntoView?.({ block: 'nearest' });
    }
  });

  /** Closes the popup; the focus goes back to the face when it was asked to (a person's Escape, Tab, or a choice that was the current option), and otherwise stays where the person put it. */
  const leave = (restore: boolean): void => {
    if (restore) {
      anchor.focus({ preventScroll: true });
    }

    onClose();
  };

  /** What Enter does with an option, and so what a press on one does: the current option, or none, only closes the picker; a busy option is not chosen again; any other is the host's to answer. */
  const choose = (option: ShellPickerOption | undefined): void => {
    if (option === undefined || option.id === picker.current) {
      leave(true);
    } else if (option.busy !== true) {
      picker.onChoose(option.id);
    }
  };

  /** What Enter does with a row of a picker of several choices, and so what a press on one does: the host is told the WHOLE new list ([] is every value) and the picker stays open. A busy option is not chosen. */
  const toggle = (row: Row | undefined, choice: ShellPickerMany): void => {
    if (row?.kind === 'all') {
      choice.onChange([]);
      setSaid({ text: choice.all, counts: false });
    } else if (row?.kind === 'use') {
      choice.onChange([...choice.chosen, row.value]);
      setSaid({ text: `${row.value} chosen`, counts: false });
      setQuery('');
      setActiveId(undefined);
    } else if (row !== undefined && row.option.busy !== true) {
      const next = toggled(choice.chosen, row.option.id);
      choice.onChange(next);
      setSaid({ text: `${row.option.label} ${next.includes(row.option.id) ? 'chosen' : 'removed'}${next.length === 0 ? `. ${choice.all}` : ''}`, counts: false });
    }
  };

  /** What a press on a row, or Enter on the active one, does. */
  const press = (row: Row | undefined): void => {
    if (many !== undefined) {
      toggle(row, many);
    } else {
      choose(row?.kind === 'option' ? row.option : undefined);
    }
  };

  /** The active row moves to the one at `index`, and stops at the ends. */
  const moveTo = (index: number): void => {
    const next = rows[Math.max(0, Math.min(rows.length - 1, index))];
    if (next !== undefined) {
      reveal.current = true;
      setActiveId(next.key);
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>): void => {
    // A key the input method is composing with is the method's, and a chord with Control, Alt or Command is the platform's.
    if (event.nativeEvent.isComposing || event.altKey || event.ctrlKey || event.metaKey) {
      return;
    }

    const { key } = event;
    if (key === 'Tab') {
      // Not prevented: the focus is on the face when the browser takes the key, so it goes on from there (to the next stop, or to the previous with Shift).
      leave(true);
      return;
    }

    if (event.shiftKey) {
      return;
    }

    switch (key) {
      case 'ArrowDown':
        event.preventDefault();
        moveTo(activeIndex + 1);
        break;
      case 'ArrowUp':
        event.preventDefault();
        moveTo(activeIndex - 1);
        break;
      case 'PageDown':
        event.preventDefault();
        moveTo(activeIndex + LIMITS.page);
        break;
      case 'PageUp':
        event.preventDefault();
        moveTo(activeIndex - LIMITS.page);
        break;
      case 'Home':
      case 'End':
        // The caret's while there is text to move it in: only an empty field gives them to the list.
        if (query === '') {
          event.preventDefault();
          moveTo(key === 'Home' ? 0 : rows.length - 1);
        }

        break;
      case 'Enter':
        event.preventDefault();
        press(activeRow);
        break;
      case ' ':
        // A space is a character of the query once there is one: only an empty field gives it to the list, where it toggles as Enter does.
        if (many !== undefined && query === '') {
          event.preventDefault();
          press(activeRow);
        }

        break;
      case 'Escape':
        // The picker's alone: nothing else of the window takes this press for its own.
        event.preventDefault();
        event.stopPropagation();
        leave(true);
        break;
      default:
        break;
    }
  };

  const onPointerMove = (event: PointerEvent<HTMLDivElement>, optionKey: string): void => {
    if (event.pointerType === 'touch') {
      return;
    }

    const moved = event.clientX !== pointer.current.x || event.clientY !== pointer.current.y;
    pointer.current = { x: event.clientX, y: event.clientY };
    if (moved) {
      setActiveId(optionKey);
    }
  };

  return (
    <div
      ref={root}
      id={id}
      className={styles.popup}
      popover="auto"
      data-side={placement?.side}
      data-shell-part="picker"
      style={{
        '--_left': placement === undefined ? undefined : `${String(placement.left)}px`,
        '--_edge': placement === undefined ? undefined : `${String(placement.edge)}px`,
        '--_max': placement === undefined ? undefined : `${String(placement.maxHeight)}px`,
      }}
      onToggle={(event) => {
        // The browser closed it (a press outside, its own close request): the face stops drawing it. The focus goes back to the face only if it was lost; a press that landed on another control took the focus there.
        if (event.newState === 'closed') {
          onClose();
        }
      }}
      onBlur={(event) => {
        // The focus went to another control (F6, a script): the popup closes and the focus stays where it went. The face is not another control, and a focus that went nowhere (the window lost it) leaves the popup open.
        const next = event.relatedTarget;
        if (next instanceof Node && !event.currentTarget.contains(next) && !anchor.contains(next)) {
          onClose();
        }
      }}
      onMouseDown={(event) => {
        // A press anywhere in the popup but the field must not take the focus from the field, where the keys go. The field is pressed to put the caret in it.
        if (event.target !== field.current) {
          event.preventDefault();
        }
      }}
    >
      <div className={styles.search} data-shell-part="pickerSearch">
        <span className={styles.lead}>
          <Icon name="search" />
        </span>
        <input
          ref={field}
          className={styles.input}
          type="text"
          role="combobox"
          aria-label={picker.title}
          aria-autocomplete="list"
          aria-expanded="true"
          aria-controls={listId}
          aria-describedby={hinted ? hintId : undefined}
          aria-activedescendant={activeRow === undefined ? undefined : optionId(activeRow.key)}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          maxLength={MAX_QUERY}
          placeholder={picker.placeholder}
          value={query}
          data-shell-part="pickerInput"
          onChange={(event) => {
            const typed = event.target.value;
            reveal.current = true;
            setQuery(typed);
            // Narrowed, the first match is active; with nothing typed any more the list is whole again and the row it opened on is the active one.
            setActiveId(typed.trim() === '' ? resting : undefined);
            setSaid({ text: typedText(picker, typed), counts: true });
          }}
          onKeyDown={onKeyDown}
        />
      </div>
      <div className={styles.heading} aria-hidden="true" data-shell-part="pickerHeading">
        {picker.title}
      </div>
      <div className={styles.body} data-shell-part="pickerBody">
        {!hinted ? null : (
          <p id={hintId} className={styles.hint} data-shell-part="pickerHint">
            {picker.note}
          </p>
        )}
        {note === '' ? null : (
          <p className={styles.note} data-shell-part="pickerNote">
            {note}
          </p>
        )}
        <div id={listId} className={styles.list} role="listbox" aria-label={picker.title} aria-multiselectable={many === undefined ? undefined : true} data-shell-part="pickerList">
          {rows.map((row, index) => {
            const rowProps = {
              id: optionId(row.key),
              className: styles.option,
              role: 'option',
              'data-active': index === activeIndex ? '' : undefined,
              onClick: () => {
                press(row);
              },
              onPointerMove: (event: PointerEvent<HTMLDivElement>) => {
                onPointerMove(event, row.key);
              },
            };
            if (row.kind !== 'option') {
              const isAll = row.kind === 'all';
              const everyValue = isAll && many?.chosen.length === 0;
              return (
                <div key={row.key} {...rowProps} aria-selected={everyValue} data-shell-part={isAll ? 'pickerAll' : 'pickerUse'}>
                  <span className={styles.box} data-checked={everyValue ? '' : undefined} aria-hidden="true">
                    {everyValue ? <Icon name="check" size={12} /> : null}
                  </span>
                  <span className={styles.icon}>
                    <Icon name={picker.icon} />
                  </span>
                  <span className={styles.label} data-ov-clip="">
                    {isAll ? many?.all : `Use "${row.value}"`}
                  </span>
                </div>
              );
            }

            const { option, ranges } = row;
            const isCurrent = many === undefined ? option.id === picker.current : many.chosen.includes(option.id);
            const reason = option.reason ?? '';
            const detail = option.detail ?? '';
            return (
              <div key={row.key} {...rowProps} aria-selected={isCurrent} aria-disabled={option.busy === true ? true : undefined} data-shell-part="pickerOption">
                {many === undefined ? (
                  <span className={styles.mark} aria-hidden="true">
                    {isCurrent ? '•' : ''}
                  </span>
                ) : (
                  <span className={styles.box} data-checked={isCurrent ? '' : undefined} aria-hidden="true">
                    {isCurrent ? <Icon name="check" size={12} /> : null}
                  </span>
                )}
                <span className={styles.icon}>
                  <Icon name={picker.icon} />
                </span>
                {/* The parts are spaced as words: the name a reader of the markup finds is a sentence, "north Connected". A space between grid items is not drawn. */}
                <span className={styles.label} data-ov-clip="">
                  <Label text={option.label} ranges={ranges} />
                </span>{' '}
                <span className={styles.state} data-shell-part="pickerState">
                  <Status role={option.state.role}>{option.state.word}</Status>
                </span>
                {reason === '' ? null : (
                  <>
                    {' '}
                    <span className={styles.reason} data-shell-part="pickerReason" {...tip(reason)}>
                      {reason}
                    </span>
                  </>
                )}
                {reason !== '' || detail === '' ? null : (
                  <>
                    {' '}
                    <span className={styles.detail} data-shell-part="pickerDetail" {...tip(detail)}>
                      {detail}
                    </span>
                  </>
                )}
              </div>
            );
          })}
        </div>
      </div>
      <div className={styles.hidden} role="status" aria-live="polite" aria-atomic="true" data-shell-part="pickerLive">
        {said.text}
      </div>
    </div>
  );
}
