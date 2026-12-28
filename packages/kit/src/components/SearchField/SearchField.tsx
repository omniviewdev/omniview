import {
  use,
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { chordKeys, keyboardPlatform } from '../../shared/keys';
import { usePending } from '../../shared/pending';
import { createMatcher, type MatchMode } from '../Highlight';
import { Icon } from '../Icon';
import { KeyHint } from '../KeyHint';
import styles from './SearchField.module.css';
import { SearchShortcutContext } from './searchShortcut';

/** One of the ways a query can be read. */
export type SearchFieldMode = keyof MatchMode;

const MODE_LABELS: Readonly<Record<SearchFieldMode, readonly [name: string, face: string]>> = {
  caseSensitive: ['Match case', 'Aa'],
  wholeWord: ['Whole words', 'ab'],
  regex: ['Regex', '.*'],
};
const ALL_MODES: readonly SearchFieldMode[] = ['caseSensitive', 'wholeWord', 'regex'];
const NO_MODES: MatchMode = { caseSensitive: false, wholeWord: false, regex: false };
const subscribeNothing = () => () => undefined;
const notTargeted = () => false;

export type SearchFieldProps = {
  /** What it searches, as its accessible name ("Search items"). Required: a glyph names nothing (design 14 P4). */
  readonly label: string;
  /** The hint shown while the field is empty. It is the label unless the field has something more useful to say. */
  readonly placeholder?: string | undefined;
  /** The draft: what the field shows. The caller owns it, and so owns the delay (500 ms in the list page) before the draft does any work. */
  readonly value: string;
  /** Called at once with the whole text after every change, the clear button and Escape included. */
  readonly onValueChange: (value: string) => void;
  /** Called on Enter, for a caller that waits before it searches: the work it was waiting for starts now. */
  readonly onSubmit?: (() => void) | undefined;
  /**
   * The count lane (design PN-07): a lane of fixed width inside the field, at its trailing end, for the result of a search in the content
   * ("3 of 12"). Its text may change or go and nothing moves, because the lane stays while its text is empty. A list's count is not
   * here: the toolbar carries no count text (13 N3), the footer does. Absent: no lane.
   */
  readonly count?: string | undefined;
  /** The text cannot be searched for (a malformed pattern): the field and its count take the error colour. */
  readonly invalid?: boolean | undefined;
  /**
   * The collection has nothing to search yet (it is loading): the field keeps its place and stays editable, with the edge and the glyph drawn as unavailable and the field marked busy. What is typed is a draft: the caller
   * applies it when the collection can be searched. Absent, the field takes it from the `DataView` it sits in.
   */
  readonly pending?: boolean | undefined;
  /** `standard` is the field of a toolbar, the control height. `row` is the field of a dense lane, such as the heading of a section beside its filter: the row target high (24 px, 22 px in compact density), a narrower start, never under 140 px. */
  readonly size?: 'standard' | 'row' | undefined;
  /** How the query is read: the modes that are on. Missing modes are off. The caller owns them and applies them (`createMatcher(value, modes)`). */
  readonly modes?: Partial<MatchMode> | undefined;
  /**
   * Called with every mode, whole, when one is toggled in the menu of the mode button. Giving it is what draws the toggle buttons inside the end of the field. Absent: no buttons, and `modes` only decides `invalid`.
   */
  readonly onModesChange?: ((modes: MatchMode) => void) | undefined;
  /** Which toggles the field offers, in this order. Absent: case, whole word and regex. */
  readonly modeOptions?: readonly SearchFieldMode[] | undefined;
} & DataAttributes;

/**
 * The field of a toolbar that searches (design 12 TB1, 13 N3, 14 P4): a native search input with the search glyph inside its start,
 * a clear button inside its end while it holds text, and, when it is given a count, the count lane. Escape clears the text and Enter
 * submits it. It is one tab stop: the clear button is for the pointer, Escape is the keyboard's way. With `onModesChange` it also draws, inside its end, toggle buttons (Aa, ab, .*; each a tab stop)
 * for case, whole word and regex; a regular expression that does not compile marks the field invalid. In a `SearchShortcutProvider`, the surface's search field shows the key that reaches it while it is empty and not focused. Props are closed: no `className`,
 * no `style`, no `title`; `data-*` passes through to the input.
 * @category Inputs
 * @icon search
 */
export function SearchField({
  label,
  placeholder,
  value,
  onValueChange,
  onSubmit,
  count,
  invalid: ownInvalid,
  pending: ownPending,
  size = 'standard',
  modes,
  onModesChange,
  modeOptions = ALL_MODES,
  ...rest
}: SearchFieldProps) {
  const pending = usePending(ownPending);
  const input = useRef<HTMLInputElement>(null);
  const laneId = useId();
  const scope = use(SearchShortcutContext);
  const store = scope?.store;
  // An effect, not a layout effect: the scope's root is an ancestor, and its ref is attached after the layout effects inside it.
  useEffect(() => store?.register(), [store]);
  // Before the first commit there is no input and the store may hold no target: two nulls are not a match.
  const targeted = useSyncExternalStore(
    store?.subscribe ?? subscribeNothing,
    () => input.current !== null && store?.get() === input.current,
    notTargeted,
  );
  const shortcut = targeted ? scope?.keys : undefined;
  // How wide the keycap is, so the text stops before any chord. A hidden keycap (the field has the focus) has no width and keeps the last one.
  const [hintWidth, setHintWidth] = useState(0);
  // An undefined value writes no `style` at all.
  const reserved = shortcut === undefined || hintWidth === 0 ? undefined : `${hintWidth}px`;
  const measureHint = useCallback((hint: HTMLSpanElement | null) => {
    if (hint === null) {
      return undefined;
    }

    const measure = () => {
      if (hint.offsetWidth > 0) {
        setHintWidth(hint.offsetWidth);
      }
    };

    measure();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(measure);
    observer.observe(hint);
    return () => {
      observer.disconnect();
    };
  }, []);
  const counted = count !== undefined;
  const mode: MatchMode = { ...NO_MODES, ...modes };
  const { caseSensitive, wholeWord, regex } = mode;
  // A pattern that does not compile is the field's to say: the caller states `invalid` only to overrule it.
  const malformed = regex && 'error' in createMatcher(value, { caseSensitive, wholeWord, regex });
  const invalid = ownInvalid ?? malformed;
  const switched = onModesChange !== undefined;

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    // WebKit can send the composition-ending key with isComposing already false.
    if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) {
      return;
    }

    if (
      event.key === 'Escape' &&
      value !== '' &&
      !event.ctrlKey &&
      !event.altKey &&
      !event.metaKey &&
      !event.shiftKey
    ) {
      // The text is the caller's, so the clear is a change like any other; and the key stops here, because the page takes an Escape with nothing to clear.
      event.preventDefault();
      event.stopPropagation();
      onValueChange('');
    } else if (event.key === 'Enter' && onSubmit !== undefined) {
      onSubmit();
    }
  };

  return (
    <div
      className={styles.root}
      style={{ '--_hint': reserved }}
      data-ov-size={size === 'row' ? 'row' : undefined}
      data-ov-counted={counted ? 'true' : undefined}
      data-ov-pending={pending ? '' : undefined}
      data-ov-modes={switched ? '' : undefined}
    >
      <Icon name="search" />
      <input
        {...dataAttributes(rest)}
        ref={input}
        className={styles.input}
        type="search"
        data-ov-search=""
        aria-label={label}
        aria-invalid={invalid ? 'true' : undefined}
        aria-busy={pending ? 'true' : undefined}
        aria-describedby={counted ? laneId : undefined}
        aria-keyshortcuts={
          shortcut === undefined ? undefined : chordKeys(shortcut, keyboardPlatform())
        }
        placeholder={placeholder ?? label}
        autoComplete="off"
        spellCheck={false}
        enterKeyHint="search"
        value={value}
        onChange={(event) => {
          onValueChange(event.target.value);
        }}
        onKeyDown={onKeyDown}
      />
      {shortcut === undefined || value !== '' ? null : (
        // For the eye and the pointer only: assistive technology reads the key from the input's `aria-keyshortcuts`.
        <span
          ref={measureHint}
          className={styles.hint}
          aria-hidden="true"
          data-ov-search-hint=""
          onMouseDown={(event) => {
            event.preventDefault();
            input.current?.focus();
          }}
        >
          <KeyHint keys={shortcut} variant="caps" />
        </span>
      )}
      {counted ? (
        <span className={styles.lane} id={laneId} data-ov-lane="" aria-live="polite">
          {count}
        </span>
      ) : null}
      {value === '' ? null : (
        <button
          type="button"
          className={styles.clear}
          tabIndex={-1}
          aria-label="Clear search"
          onMouseDown={(event) => {
            // The press must not take the focus from the field: the next key is still typed into it.
            event.preventDefault();
          }}
          onClick={() => {
            onValueChange('');
            input.current?.focus();
          }}
        >
          <Icon name="close" />
        </button>
      )}
      {switched ? (
        <span className={styles.modes} role="group" aria-label="Match options">
          {modeOptions.map((key) => (
            <button
              key={key}
              type="button"
              tabIndex={0}
              className={styles.mode}
              aria-pressed={mode[key]}
              aria-label={MODE_LABELS[key][0]}
              onClick={() => {
                onModesChange({ ...mode, [key]: !mode[key] });
              }}
            >
              {MODE_LABELS[key][1]}
            </button>
          ))}
        </span>
      ) : null}
    </div>
  );
}
