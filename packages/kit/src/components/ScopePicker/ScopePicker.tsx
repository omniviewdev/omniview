import {
  Fragment,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { restoreFocus } from '../../shared/restoreFocus';
import { whenUsedElsewhere, whenWindowLeft } from '../../shared/usedElsewhere';
import { domId, partsOf, type Range } from '../../shared/textMatch';
import { Avatar } from '../Avatar';
import { Icon } from '../Icon';
import { menuTrigger } from '../Menu';
import { Status } from '../Status';
import { filterOptions, type Matched } from './core/filter';
import { offered, toggled } from './core/many';
import { placePicker, type Placement } from './core/place';
import type {
  ScopePickerAction,
  ScopePickerMany,
  ScopePickerModel,
  ScopePickerOption,
  ScopePickerProps,
} from './types';
import { fadeOut } from '../../shared/fadeOut';
import styles from './ScopePicker.module.css';

// Mount only while open. The native popover uses the top layer, so no ancestor clips it and no z-index is needed.
// A press outside it or a browser close request closes it. Its placement is measured from the trigger; scrolling or resizing closes it.
//
// Focus stays in the field, which names the active option (`aria-activedescendant`). Options are not Tab stops: Tab leaves the picker and goes on from the trigger.
// The caller decides what a choice does. In single-choice mode it may mark an option busy, apply the choice or give the option a reason.

/** The most that the field takes: the palette's own limit, so a pasted page of text never lands in the live region. */
const MAX_QUERY = 256;
const PAGE_SIZE = 8;

/** Tolerance for a fractional scroll offset clamped to the new content extent. */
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
function typedText(picker: ScopePickerModel, query: string): string {
  const shown = filterOptions(picker.options, query).length;
  const value =
    shown === 0 && picker.many?.accept === true
      ? offered(query, picker.options, picker.many.chosen)
      : undefined;
  return value === undefined
    ? countText(picker.title, shown, picker.options.length, query)
    : `Use "${value}"`;
}

/** What the list says, and the live region with it, when a query keeps nothing. */
const noMatches = (query: string): string => `No matches for "${query}"`;

/** The keys of the two rows that are no option. An option's id never holds a NUL, so neither key is one's. */
const ALL_KEY = '\u0000all';
const USE_KEY = '\u0000use';
const ACTION_KEY = '\u0000action';

/** A row of the list: an option, and in a picker of several choices also the row of every value (first) and the row that takes what was typed (last). */
type Row =
  | { readonly kind: 'all'; readonly key: typeof ALL_KEY }
  | { readonly kind: 'use'; readonly key: typeof USE_KEY; readonly value: string }
  | { readonly kind: 'action'; readonly key: string; readonly action: ScopePickerAction }
  | {
      readonly kind: 'option';
      readonly key: string;
      readonly option: ScopePickerOption;
      readonly ranges: Matched<ScopePickerOption>['ranges'];
    };

/** The rows a query leaves. The row of every value is only there while nothing is typed, and the row of a typed value only where the picker takes one. */
function rowsOf(
  results: ReadonlyArray<Matched<ScopePickerOption>>,
  many: ScopePickerMany | undefined,
  query: string,
  options: readonly ScopePickerOption[],
  actions: readonly ScopePickerAction[],
): Row[] {
  const rows: Row[] = [];
  if (many !== undefined && query.trim() === '') {
    rows.push({ kind: 'all', key: ALL_KEY });
  }

  for (const { option, ranges } of results) {
    rows.push({ kind: 'option', key: option.id, option, ranges });
  }

  if (many?.accept === true) {
    const value = offered(query, options, many.chosen);
    if (value !== undefined) {
      rows.push({ kind: 'use', key: USE_KEY, value });
    }
  }

  if (query.trim() === '') {
    for (const [index, action] of actions.entries()) {
      rows.push({ kind: 'action', key: `${ACTION_KEY}${String(index)}`, action });
    }
  }

  return rows;
}

/**
 * What a change of the options says aloud: an option that has turned busy says its state and its name ("Connecting… north"), one that has gained a reason says its name and the reason ("north: certificate has expired"). Text
 * that did not change is not here, so it is not said again. When several things changed at once, the last one is what is said.
 */
function changeText(
  before: readonly ScopePickerOption[],
  after: readonly ScopePickerOption[],
): string | undefined {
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

/** Measure the popup and its trigger; `core/place.ts` decides where the popup stands. */
function placeNow(popup: HTMLElement, anchor: HTMLElement): Placement {
  const { documentElement } = popup.ownerDocument;
  const size = popup.getBoundingClientRect();
  return placePicker(
    anchor.getBoundingClientRect(),
    { width: size.width, height: size.height },
    { width: documentElement.clientWidth, height: documentElement.clientHeight },
  );
}

/** A label as the filter cut it: the matched runs in weight 600 and the rest plain. The runs never move, so the place of a run in the text is its key. */
function Label({ text, ranges }: { readonly text: string; readonly ranges: readonly Range[] }) {
  const runs = [];
  let at = 0;
  for (const part of partsOf(text, ranges)) {
    runs.push(<Fragment key={at}>{part.match ? <b>{part.text}</b> : part.text}</Fragment>);
    at += part.text.length;
  }

  return runs;
}

/**
 * A searchable single- or multi-selection popup. Mount it only while open; `useScopePicker` can manage the trigger.
 * @category Pickers
 * @icon building-2
 */
export function ScopePicker({ picker, anchor, id, onClose, menu, onFocusLost }: ScopePickerProps) {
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
    return {
      text: picker.note === undefined || picker.note === '' ? count : `${picker.note} ${count}`,
      counts: true,
    };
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
  const rows = rowsOf(results, many, query, picker.options, [
    ...(picker.action === undefined ? [] : [picker.action]),
    ...(picker.actions ?? []),
  ]);
  const found = rows.findIndex((row) => row.key === activeId);
  const activeIndex = found >= 0 ? found : rows.length > 0 ? 0 : -1;
  const activeRow = rows[activeIndex];
  const triggerOf = (row: Row | undefined) =>
    menu === undefined || row?.kind !== 'option' ? {} : menuTrigger(menu, row.option.id, 'context');
  const listId = `${ids}-list`;
  const hintId = `${ids}-hint`;
  const hinted = picker.note !== undefined && picker.note !== '';
  const optionId = (optionKey: string): string => domId(`${ids}-option`, optionKey);
  const empty = picker.options.length === 0;
  // What the list says where it has no row for what is asked: that it is empty, or that nothing matches. Where the picker takes what is typed, its row is what the list says (`Use "west"`), and neither notice is.
  const takesTyped = rows.some((row) => row.kind === 'use');
  const note = takesTyped
    ? ''
    : empty
      ? picker.empty
      : results.length === 0
        ? noMatches(query.trim())
        : '';

  // Mounting is opening: the popover goes to the top layer, is placed from the rectangle of the face and its own (and again when a clamp moves the face, below), and the field takes the keyboard. The popup is `position: fixed` whether or not the engine has the Popover API, so
  // where it has none (an engine that does not know the attribute) it is simply the open box it is drawn as, which clips only under an ancestor with a transform, a filter or containment.
  useLayoutEffect(() => {
    const popup = root.current;
    const input = field.current;
    if (popup === null || input === null) {
      return undefined;
    }

    if (typeof popup.showPopover === 'function') {
      showPopover(popup);
    }

    setPlacement(placeNow(popup, anchor));
    input.focus({ preventScroll: true });
    return () => {
      fadeOut(popup);
    };
  }, [anchor]);

  // Return focus only when it was lost. A press or Tab that moved it to another control keeps it there.
  useLayoutEffect(
    () => () => {
      queueMicrotask(() => {
        restoreFocus(
          anchor.ownerDocument,
          anchor,
          onFocusLost === undefined
            ? undefined
            : () => {
                onFocusLost(anchor);
              },
        );
      });
    },
    [anchor, onFocusLost],
  );

  // Where the group was scrolled to when the popup opened, and at each scroll since. A group whose content gets narrower (a choice made the face's text shorter) has its offset clamped by the browser, which fires `scroll` with no one having scrolled. The group's
  // furthest offset also moves when the content gets wider or narrower and nothing scrolls, so it says nothing of a scroll: a scroll is a clamp when the offset before it is past the furthest the group can go now, and every other is the person's.
  const offset = useRef(0);
  useLayoutEffect(() => {
    offset.current = Math.abs(anchor.parentElement?.scrollLeft ?? 0);
  }, [anchor]);

  // A scroll that moves the trigger closes the popup. Clamping the immediate container's horizontal offset repositions it instead.
  useEffect(() => {
    const doc = anchor.ownerDocument;
    const view = doc.defaultView;
    const lane = anchor.parentElement;
    const onScroll = (event: Event): void => {
      const target = event.target;
      if (!(target instanceof Node) || !target.contains(anchor)) {
        return;
      }

      if (target === lane) {
        const before = offset.current;
        offset.current = Math.abs(lane.scrollLeft);
        if (before - (lane.scrollWidth - lane.clientWidth) > SUBPIXEL) {
          if (root.current !== null) {
            setPlacement(placeNow(root.current, anchor));
          }

          return;
        }
      }

      onClose();
    };

    // The browser closes an `auto` popover with the release of a press outside it, which never comes where the press moves the window.
    const stops = [
      whenUsedElsewhere(
        doc,
        (node) => root.current?.contains(node) === true || anchor.contains(node),
        onClose,
      ),
      whenWindowLeft(view, onClose),
    ];
    doc.addEventListener('scroll', onScroll, true);
    view?.addEventListener('resize', onClose);
    return () => {
      for (const stop of stops) {
        stop();
      }

      view?.removeEventListener('resize', onClose);
      doc.removeEventListener('scroll', onScroll, true);
    };
  }, [anchor, onClose]);

  // After a draw the keyboard moved the active option in, or the popup opened on: the option is brought into view.
  useLayoutEffect(() => {
    if (reveal.current) {
      reveal.current = false;
      root.current
        ?.querySelector<HTMLElement>('[role="option"][data-active]')
        ?.scrollIntoView?.({ block: 'nearest' });
    }
  });

  /** Closes the popup; the focus goes back to the face when it was asked to (a person's Escape, Tab, or a choice that was the current option), and otherwise stays where the person put it. */
  const leave = (restore: boolean): void => {
    if (restore) {
      anchor.focus({ preventScroll: true });
    }

    onClose();
  };

  /** A single choice closes on the current option or no option. Other enabled options are applied by the caller. */
  const choose = (option: ScopePickerOption | undefined, onChoose: (id: string) => void): void => {
    if (option?.disabled === true) {
      return;
    }

    if (option === undefined || option.id === picker.current) {
      leave(true);
    } else if (option.busy !== true) {
      onChoose(option.id);
    }
  };

  /** Report the whole multi-selection. An empty list is every value. */
  const toggle = (row: Row | undefined, choice: ScopePickerMany): void => {
    if (row?.kind === 'all') {
      choice.onChange([]);
      setSaid({ text: choice.all, counts: false });
    } else if (row?.kind === 'use') {
      choice.onChange([...choice.chosen, row.value]);
      setSaid({ text: `${row.value} chosen`, counts: false });
      setQuery('');
      setActiveId(undefined);
    } else if (row?.kind === 'option' && row.option.busy !== true && row.option.disabled !== true) {
      const next = toggled(choice.chosen, row.option.id);
      choice.onChange(next);
      setSaid({
        text: `${row.option.label} ${next.includes(row.option.id) ? 'chosen' : 'removed'}${next.length === 0 ? `. ${choice.all}` : ''}`,
        counts: false,
      });
    }
  };

  /** What a press on a row, or Enter on the active one, does. */
  const press = (row: Row | undefined): void => {
    if (picker.many !== undefined) {
      toggle(row, picker.many);
    } else if (row?.kind === 'action') {
      onClose();
      row.action.onSelect();
    } else {
      choose(row?.kind === 'option' ? row.option : undefined, picker.onChoose);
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
        moveTo(activeIndex + PAGE_SIZE);
        break;
      case 'PageUp':
        event.preventDefault();
        moveTo(activeIndex - PAGE_SIZE);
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
      data-ov-area="floating"
      popover="auto"
      data-side={placement?.side}
      data-ov-scope-picker="popup"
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
        // The focus went to another control (F6, a script): the popup closes and the focus stays where it went. The face is not another control.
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
      <div className={styles.search} data-ov-scope-picker="search">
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
          data-ov-scope-picker="input"
          onChange={(event) => {
            const typed = event.target.value;
            reveal.current = true;
            setQuery(typed);
            // Narrowed, the first match is active; with nothing typed any more the list is whole again and the row it opened on is the active one.
            setActiveId(typed.trim() === '' ? resting : undefined);
            setSaid({ text: typedText(picker, typed), counts: true });
          }}
          onKeyDown={onKeyDown}
          {...dataAttributes(triggerOf(activeRow))}
        />
      </div>
      <div className={styles.heading} aria-hidden="true" data-ov-scope-picker="heading">
        {picker.title}
      </div>
      <div className={styles.body} data-ov-scope-picker="body">
        {!hinted ? null : (
          <p id={hintId} className={styles.hint} data-ov-scope-picker="hint">
            {picker.note}
          </p>
        )}
        {note === '' ? null : (
          <p className={styles.note} data-ov-scope-picker="note">
            {note}
          </p>
        )}
        <div
          id={listId}
          className={styles.list}
          data-ov-chooser="always"
          role="listbox"
          aria-label={picker.title}
          aria-multiselectable={many === undefined ? undefined : true}
          data-ov-scope-picker="list"
        >
          {rows.map((row, index) => {
            const option = row.kind === 'option' ? row.option : undefined;
            const isCurrent =
              row.kind === 'all'
                ? many?.chosen.length === 0
                : option !== undefined &&
                  (many === undefined
                    ? option.id === picker.current
                    : many.chosen.includes(option.id));
            const reason = option?.reason ?? '';
            const detail = option?.detail ?? '';
            return (
              <div
                key={row.key}
                id={optionId(row.key)}
                className={styles.option}
                role="option"
                aria-selected={isCurrent}
                aria-disabled={
                  option?.busy === true || option?.disabled === true ? true : undefined
                }
                data-active={index === activeIndex ? '' : undefined}
                data-ov-chosen={index === activeIndex ? '' : undefined}
                data-ov-scope-picker={row.kind}
                {...dataAttributes(triggerOf(row))}
                onClick={() => {
                  press(row);
                }}
                onPointerMove={(event) => {
                  onPointerMove(event, row.key);
                }}
              >
                {(row.kind === 'option' || row.kind === 'action') && many === undefined ? (
                  <span className={styles.mark} aria-hidden="true">
                    {isCurrent ? '•' : ''}
                  </span>
                ) : (
                  <span
                    className={styles.box}
                    data-checked={isCurrent ? '' : undefined}
                    aria-hidden="true"
                  >
                    {isCurrent ? <Icon name="check" size={12} /> : null}
                  </span>
                )}
                <span className={styles.icon}>
                  {option?.identity === undefined ? (
                    <Icon name={row.kind === 'action' ? row.action.icon : picker.icon} />
                  ) : (
                    <Avatar identity={option.identity} size={16} />
                  )}
                </span>
                {row.kind === 'option' ? (
                  <>
                    {/* A space between grid items is not drawn but separates the label and state for readers. */}
                    <span className={styles.label} data-ov-clip="">
                      <Label text={row.option.label} ranges={row.ranges} />
                    </span>{' '}
                    {/* A state is said where it asks for a look; that a value is there, or chosen, is what the row and its box say. */}
                    {row.option.state.role === 'info' ? null : (
                      <span className={styles.state} data-ov-scope-picker="state">
                        <Status
                          role={row.option.state.role}
                          refinement={row.option.state.refinement}
                        >
                          {row.option.state.word}
                        </Status>
                      </span>
                    )}
                  </>
                ) : (
                  <span className={styles.label} data-ov-clip="">
                    {row.kind === 'action'
                      ? row.action.label
                      : row.kind === 'all'
                        ? many?.all
                        : `Use "${row.value}"`}
                  </span>
                )}
                {reason === '' ? null : (
                  <>
                    {' '}
                    <span
                      className={styles.reason}
                      data-ov-scope-picker="reason"
                      data-ov-tip={reason.trim() === '' ? undefined : reason}
                    >
                      {reason}
                    </span>
                  </>
                )}
                {reason !== '' || detail === '' ? null : (
                  <>
                    {' '}
                    <span
                      className={styles.detail}
                      data-ov-scope-picker="detail"
                      data-ov-tip={detail.trim() === '' ? undefined : detail}
                    >
                      {detail}
                    </span>
                  </>
                )}
              </div>
            );
          })}
        </div>
      </div>
      <div
        className={styles.hidden}
        role="status"
        aria-live="polite"
        aria-atomic="true"
        data-ov-scope-picker="live"
      >
        {said.text}
      </div>
    </div>
  );
}
