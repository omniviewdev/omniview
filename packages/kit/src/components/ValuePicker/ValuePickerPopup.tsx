import {
  useCallback,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type PointerEvent,
} from 'react';
import { isTyping, typeahead, type Typed } from '../../shared/typeahead';
import { useVirtualRows, type VirtualRow } from '../../table/useVirtualRows';
import { heightOf, useMeasure } from '../../shared/useMeasure';
import type { FacetVisual } from '../FacetLabel';
import { Icon } from '../Icon';
import { MARGIN, placeMenu, type MenuPlacement } from '../Menu/placement';
import { OptionRow } from './OptionRow';
import type { ValuePickerOption } from './ValuePicker';
import styles from './ValuePicker.module.css';

/** The popup is at least this wide, in px (the mock's `min-width: max(280px, …)`), and as wide as its trigger when that is wider. */
const MIN_WIDTH = 280;
/** Rows mounted beyond the viewport on each side: the table's measured value. */
const OVERSCAN = 8;
/** What a row is until the probe has been measured: the row tokens at 100% text size, for one line and for two. */
const ONE_LINE = 24;
const TWO_LINES = 40;
/** The rows that stand for the window while the list has no size: more than the 242 px of the list holds, at the least row height. */
const FIRST_SCREEN = 20;

type Placed = MenuPlacement & { readonly width: number };

const ALL = Symbol('all');
const USE_QUERY = Symbol('use query');
const REMOVE = Symbol('remove');
const NO_VALUES: readonly string[] = [];
type RowKey = string | typeof ALL | typeof USE_QUERY | typeof REMOVE;

type Selection =
  | {
      readonly kind: 'single';
      /** The value that is chosen, or the empty text for none: the row it names is the one the list opens on, and the one that is ticked. */
      readonly value: string;
      readonly onChoose: (value: string) => void;
    }
  | {
      readonly kind: 'multiple';
      readonly value: readonly string[];
      readonly onValueChange: (value: readonly string[]) => void;
      readonly allOption?: string | undefined;
      readonly allCount?: string | undefined;
      readonly allowRemove?: boolean | undefined;
      readonly onUseQuery?: ((query: string) => void) | undefined;
    };

export type PickerPopupOption = ValuePickerOption & {
  readonly countLabel?: string | undefined;
  /** What stands before the label, where the option is no connection (`identity`): a registered glyph in a hue, or the identity's own image (`FacetLabel`). */
  readonly visual?: FacetVisual | undefined;
};
export type PickerDismissal = 'escape' | 'tab' | 'outside' | 'anchor-moved';

/** Why an option cannot be chosen: its reason, when it has one. An empty reason is no reason, as everywhere in the kit. */
export function reasonOf(option: ValuePickerOption | undefined): string | undefined {
  const reason = option?.disabledReason;
  return reason === undefined || reason.trim() === '' ? undefined : reason;
}

/** The row an event came from: the list has one handler for every row, and a row says its place. */
function rowAt(target: EventTarget): number | undefined {
  const row = target instanceof Element ? target.closest('[role="option"]') : null;
  const index = row === null ? Number.NaN : Number(row.getAttribute('data-ov-index'));
  return Number.isInteger(index) ? index : undefined;
}

type PopupProps = {
  /** Resolve the current trigger, including after a filter folds into its overflow button. */
  readonly anchor: () => HTMLButtonElement | null;
  readonly listId: string;
  readonly name: string;
  readonly options: readonly PickerPopupOption[];
  readonly selection: Selection;
  readonly searchable: boolean;
  /** The name of the search field, where the owner has a better one than "Search <name>". */
  readonly searchName?: string | undefined;
  /** Controlled text and suggestions. Omit to keep the ValuePicker's local search. */
  readonly search?:
    | {
        readonly label?: string | undefined;
        readonly value: string;
        readonly onChange: (query: string) => void;
        readonly readOnly?: boolean | undefined;
      }
    | undefined;
  readonly status?: string | undefined;
  readonly quietStatus?: boolean | undefined;
  /** Empty copy for the suggestions, independent of actions such as Any state or Use exact value. */
  readonly emptyMessage?: string | undefined;
  readonly pending?: boolean | undefined;
  /** Fit the trigger's lane horizontally and follow its scroll and resize. Omit to use the viewport. */
  readonly withinLane?: boolean | undefined;
  readonly onClose: (reason: PickerDismissal) => void;
};

/**
 * The open popup of a value picker: a search field and a list of the options, mounted only while it is open. The focus stays in the field (in
 * the list when there is no field) and the active row is the field's `aria-activedescendant`, so the keys move through the list while the text
 * is typed. The list is windowed (the table's engine), so what is mounted is a screenful whatever the number of options; and it has one click
 * handler and one pointer handler for all its rows, which read the row they came from.
 */
export function ValuePickerPopup({
  anchor,
  listId,
  name,
  options,
  selection,
  searchable,
  searchName,
  search,
  status,
  quietStatus,
  emptyMessage,
  pending,
  withinLane,
  onClose,
}: PopupProps) {
  const popup = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const probe = useRef<HTMLSpanElement>(null);
  /** Where the pointer was last seen over the list: a move to that same place is the engine's, not the pointer's. */
  const seen = useRef<{ readonly x: number; readonly y: number } | null>(null);
  const dismissed = useRef(false);
  /** What was typed to move to an option, in a list of one choice. */
  const typed = useRef<Typed | undefined>(undefined);
  const [localQuery, setLocalQuery] = useState('');
  const [placement, setPlacement] = useState<Placed>();
  const [announcement, setAnnouncement] = useState<{
    readonly value: readonly string[];
    readonly text: string;
  }>();

  const query = search?.value ?? localQuery;
  const needle = query.trim().toLowerCase();
  const controlled = search !== undefined;
  const visible = useMemo(
    () =>
      controlled || needle === ''
        ? options
        : options.filter(
            (option) =>
              option.label.toLowerCase().includes(needle) ||
              ((reasonOf(option) ?? option.description)?.toLowerCase().includes(needle) ?? false),
          ),
    [options, needle, controlled],
  );
  const lines = useMemo(
    () =>
      options.some((option) => option.description !== undefined || reasonOf(option) !== undefined)
        ? 2
        : 1,
    [options],
  );
  const value = selection.kind === 'multiple' ? selection.value : NO_VALUES;
  // A list of one choice has the one chosen value, or none (a value no option has is none; an option may have the empty string); a list of several has what the caller holds.
  const only =
    selection.kind === 'single' && options.some((option) => option.value === selection.value)
      ? selection.value
      : undefined;
  const chosen = useMemo(() => new Set(only === undefined ? value : [only]), [value, only]);
  const allOption = selection.kind === 'multiple' ? selection.allOption : undefined;
  // In a controlled search only matching values (and pinned choices) stay. Any and Remove are commands, not suggestions.
  const all =
    allOption !== undefined &&
    (needle === '' || (!controlled && allOption.toLowerCase().includes(needle)))
      ? allOption
      : undefined;
  const offset = all === undefined ? 0 : 1;
  const useQuery =
    selection.kind === 'multiple' &&
    selection.onUseQuery !== undefined &&
    needle !== '' &&
    !chosen.has(query) &&
    !visible.some((option) => option.value === query)
      ? `Use “${query}”`
      : undefined;
  const useIndex = offset + visible.length;
  const remove =
    selection.kind === 'multiple' && selection.allowRemove === true && value.length > 0;
  const removeIndex = useIndex + (useQuery === undefined ? 0 : 1);
  const count = removeIndex + (remove ? 1 : 0);
  const message =
    status ??
    (emptyMessage !== undefined
      ? visible.length === 0
        ? emptyMessage
        : undefined
      : count === 0
        ? options.length === 0
          ? 'No options available'
          : 'No matches'
        : undefined);
  // A background scan changes the visual message, not the existing live announcement.
  const [lastStatus, setLastStatus] = useState(message);
  if (quietStatus === false && message !== lastStatus) {
    setLastStatus(message);
  }

  const liveMessage = quietStatus ? lastStatus : message;

  const firstEnabled: RowKey | null =
    all !== undefined
      ? ALL
      : (visible.find((option) => reasonOf(option) === undefined)?.value ??
        visible[0]?.value ??
        (useQuery !== undefined ? USE_QUERY : remove ? REMOVE : null));
  const [highlight, setHighlight] = useState<RowKey | null>(() =>
    chosen.size > 0
      ? (visible.find((option) => chosen.has(option.value))?.value ?? firstEnabled)
      : firstEnabled,
  );
  const [highlightQuery, setHighlightQuery] = useState(query);
  const optionIndex =
    typeof highlight === 'string' ? visible.findIndex((option) => option.value === highlight) : -1;
  const current =
    highlight === ALL
      ? all === undefined
        ? -1
        : 0
      : highlight === USE_QUERY
        ? useQuery === undefined
          ? -1
          : useIndex
        : highlight === REMOVE
          ? remove
            ? removeIndex
            : -1
          : optionIndex < 0
            ? -1
            : optionIndex + offset;
  if (highlightQuery !== query) {
    setHighlightQuery(query);
    // Async results can arrive after a keystroke. Require an explicit highlight rather than accepting a new suggestion on Enter.
    setHighlight(controlled && selection.kind === 'multiple' ? null : firstEnabled);
  } else if (current < 0 && highlight !== null && !(pending && typeof highlight === 'string')) {
    // A pending scan can temporarily omit a watched choice. Only a settled result proves it left.
    setHighlight(null);
  }

  // Into the top layer first, before the hooks below read the size of the list and of a row: a popup that is not shown has no box to measure.
  useLayoutEffect(() => {
    const element = popup.current;
    if (
      element !== null &&
      element.isConnected &&
      element.hasAttribute('popover') &&
      !element.matches(':popover-open')
    ) {
      element.showPopover();
    }
  }, []);

  const rowHeight = useMeasure(probe, heightOf, lines === 2 ? TWO_LINES : ONE_LINE);
  const windowed = useVirtualRows({
    count,
    getScrollElement: () => list.current,
    rowHeight,
    overscan: OVERSCAN,
  });
  const { totalSize, scrollToIndex } = windowed;
  // Until the list has a size (the first moment of an open popup, or an engine that lays nothing out) the first screenful stands for the window.
  const items =
    windowed.items.length > 0 || count === 0
      ? windowed.items
      : Array.from({ length: Math.min(count, FIRST_SCREEN) }, (_, index): VirtualRow => ({
          index,
          start: index * rowHeight,
        }));
  const first = items[0];
  const last = items.at(-1);
  const above = first === undefined ? 0 : first.start;
  const below = last === undefined ? 0 : Math.max(0, totalSize - last.start - rowHeight);
  // The field names a row that is mounted: one that was scrolled out of the window is not there to be named.
  const activeId =
    first !== undefined && last !== undefined && current >= first.index && current <= last.index
      ? `${listId}-${current}`
      : undefined;

  // Height changes can move the panel above its anchor. A filter also follows its trigger as the pane shrinks or moves.
  useLayoutEffect(() => {
    const element = popup.current;
    const trigger = anchor();
    const box = list.current;
    if (element === null || trigger === null || box === null) {
      return;
    }

    const doc = element.ownerDocument;
    const win = doc.defaultView;
    const viewport = doc.documentElement;
    const lane = withinLane ? trigger.parentElement : null;
    const place = () => {
      const rect = trigger.getBoundingClientRect();
      const bounds = lane?.getBoundingClientRect();
      const left = Math.max(0, Math.ceil(bounds?.left ?? 0));
      const viewportWidth = viewport.clientWidth;
      const right = Math.min(viewportWidth, Math.floor(bounds?.right ?? viewportWidth));
      const available = Math.max(0, right - left);
      const width = Math.min(
        Math.max(MIN_WIDTH, Math.round(rect.width)),
        Math.max(0, available - 2 * MARGIN),
      );
      // Use lane-local horizontal coordinates; vertically the panel still has the viewport's room.
      const anchorRect =
        left === 0
          ? rect
          : {
              left: rect.left - left,
              right: rect.right - left,
              top: rect.top,
              bottom: rect.bottom,
            };
      // Substitute the list's natural height for its current (possibly clipped) height.
      const listMax = Number.parseFloat(win?.getComputedStyle(box).maxHeight ?? '');
      const natural =
        element.getBoundingClientRect().height -
        box.clientHeight +
        (Number.isNaN(listMax) ? totalSize : Math.min(totalSize, listMax));
      const placed = placeMenu(
        { kind: 'trigger', rect: anchorRect, align: 'start' },
        { width, height: natural },
        { width: available, height: viewport.clientHeight },
        win?.getComputedStyle(element).direction === 'rtl',
      );
      const next: Placed = { ...placed, left: placed.left + left, width };
      setPlacement((previous) =>
        previous?.side === next.side &&
        previous.left === next.left &&
        previous.top === next.top &&
        previous.maxHeight === next.maxHeight &&
        previous.width === next.width
          ? previous
          : next,
      );
    };

    place();
    if (lane === null || win === null) {
      return;
    }

    const onScroll = (event: Event) => {
      if (
        event.target === doc ||
        (event.target instanceof Node && event.target.contains(trigger))
      ) {
        place();
      }
    };

    const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(place);
    observer?.observe(trigger);
    observer?.observe(lane);
    win.addEventListener('resize', place);
    win.addEventListener('scroll', onScroll, true);
    return () => {
      observer?.disconnect();
      win.removeEventListener('resize', place);
      win.removeEventListener('scroll', onScroll, true);
    };
  }, [anchor, totalSize, message, searchable, withinLane]);

  // The focus goes in once the popup is placed: a box that is not drawn yet takes no focus.
  const placed = placement !== undefined;
  useLayoutEffect(() => {
    if (placed) {
      (searchable ? input.current : list.current)?.focus({ preventScroll: true });
    }
  }, [placed, searchable]);

  useLayoutEffect(() => {
    if (current >= 0) {
      scrollToIndex(current);
    }
  }, [current, scrollToIndex]);

  const dismiss = useCallback(
    (reason: PickerDismissal) => {
      if (!dismissed.current) {
        dismissed.current = true;
        onClose(reason);
      }
    },
    [onClose],
  );

  // Do not steal focus from a press or focus elsewhere. Legacy pickers also dismiss when their anchor moves.
  // Remove the previous editor's listeners before a new editor takes focus in a layout effect.
  useLayoutEffect(() => {
    const element = popup.current;
    const doc = element?.ownerDocument;
    const win = doc?.defaultView;
    if (element == null || doc == null || win == null) {
      return;
    }

    const away = (event: Event) => {
      const { target } = event;
      if (!(target instanceof Node && (element.contains(target) || anchor()?.contains(target)))) {
        dismiss('outside');
      }
    };

    const scroll = (event: Event) => {
      const trigger = anchor();
      if (
        event.target === doc ||
        (trigger !== null && event.target instanceof Node && event.target.contains(trigger))
      ) {
        dismiss('anchor-moved');
      }
    };

    const resize = () => {
      dismiss('anchor-moved');
    };

    win.addEventListener('pointerdown', away, true);
    if (!withinLane) {
      win.addEventListener('scroll', scroll, true);
      win.addEventListener('resize', resize);
    }

    doc.addEventListener('focusin', away);
    return () => {
      win.removeEventListener('pointerdown', away, true);
      win.removeEventListener('scroll', scroll, true);
      win.removeEventListener('resize', resize);
      doc.removeEventListener('focusin', away);
    };
  }, [anchor, withinLane, dismiss]);

  const keyAt = (index: number): RowKey | undefined => {
    if (all !== undefined && index === 0) {
      return ALL;
    }

    if (useQuery !== undefined && index === useIndex) {
      return USE_QUERY;
    }

    if (remove && index === removeIndex) {
      return REMOVE;
    }

    return visible[index - offset]?.value;
  };

  const choose = (index: number) => {
    const key = keyAt(index);
    const option = visible[index - offset];
    if (key === undefined || reasonOf(option) !== undefined) {
      return;
    }

    if (selection.kind === 'single') {
      if (typeof key === 'string') {
        selection.onChoose(key);
      }
    } else if (key === USE_QUERY) {
      setAnnouncement({ value: [...value, query], text: `${query} selected` });
      selection.onUseQuery?.(query);
    } else if (key === ALL || key === REMOVE) {
      if (value.length > 0) {
        setAnnouncement({
          value: NO_VALUES,
          text: key === ALL ? `${all} selected` : `${name} filter removed`,
        });
        selection.onValueChange(NO_VALUES);
      }
    } else if (option !== undefined) {
      const on = chosen.has(option.value);
      const next = on ? value.filter((entry) => entry !== option.value) : [...value, option.value];
      setAnnouncement({ value: next, text: `${option.label} ${on ? 'removed' : 'selected'}` });
      selection.onValueChange(next);
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    // A key that confirms a composition is the input method's.
    if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) {
      return;
    }

    const { key } = event;
    if (key === 'Escape') {
      // The popup's own key: the dialog or the page around it must not take it as well.
      event.preventDefault();
      event.stopPropagation();
      dismiss('escape');
      return;
    }

    if (key === 'Tab') {
      // The focus goes back to the trigger first, so that Tab moves on from there and not into the popup. The key is not stopped.
      dismiss('tab');
      return;
    }

    // Typing in a list of one choice moves to the option that starts with it, as a select does, and chooses nothing: Enter or Space chooses. Shift only makes a capital.
    if (selection.kind === 'single' && !searchable) {
      const now = Date.now();
      if (isTyping(event, typed.current, now)) {
        event.preventDefault();
        const found = typeahead(
          typed.current,
          key,
          now,
          visible.map((option) => option.label),
          (index) => reasonOf(visible[index]) !== undefined,
          current,
        );
        typed.current = found.typed;
        const next = visible[found.index];
        if (next !== undefined) {
          setHighlight(next.value);
        }

        return;
      }
    }

    if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) {
      return;
    }

    // In a list of one choice with a search a Space is always the field's: it would choose, and close the list, where the person meant to type.
    // Space always belongs to controlled text; the legacy input keeps its empty-field shortcuts.
    const typing = searchable && (controlled || query !== '');
    if (key === 'ArrowDown' || key === 'ArrowUp') {
      event.preventDefault();
      // A key that moves the active row ends what was typed, as the typing of a select starts again after an arrow: a Space after it chooses the row, and does not go on with the words.
      typed.current = undefined;
      if (count > 0) {
        const next =
          key === 'ArrowDown'
            ? (current + 1) % count
            : current < 0
              ? count - 1
              : (current - 1 + count) % count;
        setHighlight(keyAt(next) ?? null);
      }
    } else if ((key === 'Home' || key === 'End') && !typing) {
      event.preventDefault();
      typed.current = undefined;
      if (count > 0) {
        setHighlight(keyAt(key === 'Home' ? 0 : count - 1) ?? null);
      }
    } else if (
      key === 'Enter' ||
      (key === ' ' && !typing && !(selection.kind === 'single' && searchable))
    ) {
      // Enter is never the form's: the popup is a part of the page's form, and the key chooses.
      event.preventDefault();
      if (!event.repeat && current >= 0) {
        choose(current);
      }
    }
  };

  const onListClick = (event: MouseEvent<HTMLDivElement>) => {
    const index = rowAt(event.target);
    if (index !== undefined && reasonOf(visible[index - offset]) === undefined) {
      setHighlight(keyAt(index) ?? null);
      choose(index);
    }
  };

  const onListPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    const index = rowAt(event.target);
    const before = seen.current;
    seen.current = { x: event.clientX, y: event.clientY };
    // A list that scrolls under a resting pointer (End, Home or an arrow reached a row outside the window) makes WebKit send a move the pointer did not make: to the place it
    // was already seen at, and the row under it must not take the active row from the keys.
    if (before !== null && before.x === event.clientX && before.y === event.clientY) {
      return;
    }

    // The row under the pointer is the active one, unless it cannot be chosen.
    if (
      index !== undefined &&
      index !== current &&
      event.pointerType !== 'touch' &&
      reasonOf(visible[index - offset]) === undefined
    ) {
      setHighlight(keyAt(index) ?? null);
    }
  };

  const rows = items.map(({ index }) => {
    const key = keyAt(index);
    const option = visible[index - offset];
    const label =
      key === ALL
        ? all
        : key === USE_QUERY
          ? useQuery
          : key === REMOVE
            ? 'Remove this filter'
            : option?.label;
    if (key === undefined || label === undefined) {
      return null;
    }

    return (
      <OptionRow
        key={typeof key === 'string' ? `value:${key}` : String(key)}
        id={`${listId}-${index}`}
        index={index}
        size={count}
        label={label}
        description={option?.description}
        mono={option?.mono}
        visual={option?.visual}
        identity={option?.identity}
        reason={reasonOf(option)}
        countLabel={
          key === ALL && selection.kind === 'multiple' ? selection.allCount : option?.countLabel
        }
        checkable={selection.kind === 'multiple' && key !== USE_QUERY && key !== REMOVE}
        single={selection.kind === 'single'}
        meta={selection.kind === 'single'}
        selected={key === ALL ? value.length === 0 : typeof key === 'string' && chosen.has(key)}
        active={index === current}
        clip={withinLane}
      />
    );
  });
  const inputLabel = search?.label ?? searchName ?? `Search ${name}`;
  const committed =
    announcement?.value.length === value.length &&
    announcement.value.every((entry, index) => entry === value[index])
      ? announcement.text
      : undefined;

  return (
    <div
      ref={popup}
      className={styles.popup}
      // The popover API puts the popup in the top layer, above a dialog that holds the picker. An engine without it draws a fixed box.
      popover={
        typeof HTMLElement !== 'undefined' &&
        typeof HTMLElement.prototype.showPopover === 'function'
          ? 'manual'
          : undefined
      }
      data-ov-part="popup"
      data-ov-side={placement?.side}
      data-ov-lines={lines}
      style={{
        '--_x': placement === undefined ? undefined : `${placement.left}px`,
        '--_y': placement === undefined ? undefined : `${placement.top}px`,
        '--_width': placement === undefined ? undefined : `${placement.width}px`,
        '--_max-height':
          placement?.maxHeight === undefined ? undefined : `${placement.maxHeight}px`,
      }}
      onKeyDown={onKeyDown}
      onMouseDown={(event) => {
        // A press on the list, the padding or the glyph must not take the focus out of the popup; one on the field puts the caret.
        if (!(event.target instanceof Element) || event.target.closest('input') === null) {
          event.preventDefault();
        }
      }}
    >
      {searchable ? (
        <div className={styles.search}>
          <Icon name="search" />
          <input
            ref={input}
            className={styles.input}
            type="search"
            role="combobox"
            aria-label={inputLabel}
            aria-autocomplete="list"
            aria-expanded="true"
            aria-controls={listId}
            aria-activedescendant={activeId}
            placeholder={inputLabel}
            autoComplete="off"
            spellCheck={false}
            readOnly={search?.readOnly}
            value={query}
            onChange={(event) => {
              if (search === undefined) {
                setLocalQuery(event.target.value);
              } else {
                search.onChange(event.target.value);
              }

              scrollToIndex(0);
            }}
          />
        </div>
      ) : null}
      <div
        ref={list}
        id={listId}
        className={styles.list}
        role="listbox"
        aria-label={name}
        aria-multiselectable={selection.kind === 'multiple' ? 'true' : undefined}
        aria-busy={pending === true ? 'true' : undefined}
        aria-activedescendant={searchable ? undefined : activeId}
        tabIndex={searchable ? undefined : -1}
        onClick={onListClick}
        onPointerEnter={(event) => {
          seen.current = { x: event.clientX, y: event.clientY };
        }}
        onPointerMove={onListPointerMove}
      >
        {above > 0 ? (
          <div className={styles.spacer} aria-hidden="true" style={{ '--_height': `${above}px` }} />
        ) : null}
        {rows}
        {below > 0 ? (
          <div className={styles.spacer} aria-hidden="true" style={{ '--_height': `${below}px` }} />
        ) : null}
      </div>
      <div
        className={
          quietStatus !== undefined && (quietStatus || message === undefined)
            ? styles.live
            : styles.empty
        }
        role="status"
      >
        {liveMessage}
      </div>
      {quietStatus && message !== undefined ? <div className={styles.empty}>{message}</div> : null}
      <div className={styles.live} role="status">
        {committed}
      </div>
      <span ref={probe} className={styles.probe} aria-hidden="true" />
    </div>
  );
}
