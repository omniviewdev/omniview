import { Icon, Tabs, searchDomId as domId } from '@omniviewdev/kit';
import {
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
  type MouseEvent,
  type PointerEvent,
} from 'react';
import { platformOf, type Platform } from '../core/chords';
import { KINDS, type Focus, type KeyInput, type PaletteKind, type Section } from '../core/palette';
import { navigationOrigin, staleOrigin } from '../core/tabs';
import { useMaybePanel } from '../panel/context';
import { useTabs } from '../tabs/context';
import { enterPage, inPage } from '../tabs/pageFocus';
import { useModalFocus } from '../useModalFocus';
import { Band } from './Band';
import { Chips } from './Chips';
import { usePalette } from './context';
import { restoreFocus } from './focus';
import { Foot } from './Foot';
import { LiveRegion } from './LiveRegion';
import styles from './Palette.module.css';
import { PaletteRow, trailingOf, type Trailing } from './Row';
import { inputLabel, noteText } from './words';

// The command palette's surface (ch16 S66 to S73, ch05 "Keyboard shortcuts and command palette"): one modal dialog per window, drawn from the store's snapshot and nothing else. The model decides
// ranking, order, what the active row is and what a key does; this draws it and turns the platform's events into the model's calls. The focus stays in the input and names the active row
// (`aria-activedescendant`), and the dialog is the browser's own modal (`showModal`): the top layer, the rest of the window inert, Escape and a press outside close it and give the focus back.

/** The keys that move the active row: it is brought into view after they have. */
const MOVING: Readonly<Record<string, true>> = {
  ArrowDown: true,
  ArrowUp: true,
  PageDown: true,
  PageUp: true,
  Home: true,
  End: true,
};

const isPrintable = (event: KeyboardEvent): boolean =>
  event.key.length === 1 && !event.metaKey && !event.ctrlKey && !event.altKey;

/** The row an event happened on, by the id the row carries. */
function rowIdOf(target: EventTarget): string | undefined {
  return target instanceof Element
    ? target.closest<HTMLElement>('[data-palette-row]')?.dataset.paletteRow
    : undefined;
}

/** The model's `KeyInput` for a key pressed in the input or on a chip. */
function keyInputOf(
  event: KeyboardEvent,
  target: 'input' | 'chip',
  index: number | undefined,
  frameRevision: number,
): KeyInput {
  const { currentTarget } = event;
  const field = currentTarget instanceof HTMLInputElement ? currentTarget : undefined;
  const collapsed = field !== undefined && field.selectionStart === field.selectionEnd;
  return {
    key: event.key,
    metaKey: event.metaKey,
    ctrlKey: event.ctrlKey,
    altKey: event.altKey,
    shiftKey: event.shiftKey,
    isComposing: event.nativeEvent.isComposing || event.keyCode === 229,
    repeat: event.repeat,
    target,
    index,
    frameRevision,
    caret:
      field === undefined
        ? undefined
        : {
            atStart: collapsed && field.selectionStart === 0,
            atEnd: collapsed && field.selectionEnd === field.value.length,
          },
  };
}

type GroupProps = {
  readonly rows: Section['rows'];
  readonly section?: Section;
  readonly active: string;
  readonly selected: string;
  readonly current: boolean;
  readonly prefix: string;
  readonly platform: Platform;
};

/** Rows in shared columns, with a named group when they belong to one section. */
function Group({ rows, section, active, selected, current, prefix, platform }: GroupProps) {
  const trailing = rows.map((row): Trailing | undefined => trailingOf(row, platform));
  const headingId =
    section === undefined || section.title === ''
      ? undefined
      : domId(prefix, `heading|${section.id}`);
  return (
    <div
      className={styles.group}
      role={section === undefined ? undefined : 'group'}
      aria-labelledby={headingId}
      aria-label={section?.title === '' ? 'Actions' : undefined}
      data-below={section?.below === true ? '' : undefined}
      data-palette-part="group"
    >
      {headingId !== undefined ? (
        <div id={headingId} className={styles.label} aria-hidden="true" data-palette-part="label">
          <span className={styles.labelText} dir="auto">
            {section?.title}
          </span>
        </div>
      ) : null}
      <div
        className={styles.rows}
        data-icon={rows.some((row) => row.tile !== undefined) ? '' : undefined}
        data-body={rows.some((row) => row.context.text !== '') ? '' : undefined}
        data-meta={trailing.some((one) => one !== undefined) ? '' : undefined}
      >
        {rows.map((row, index) => (
          <PaletteRow
            key={row.id}
            row={row}
            id={domId(prefix, row.id)}
            active={row.id === active}
            selected={row.id === selected}
            current={current}
            trailing={trailing[index]}
          />
        ))}
      </div>
    </div>
  );
}

export function PaletteSurface() {
  const { store } = usePalette();
  const state = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const { picker } = state;
  const [platform] = useState(() => platformOf(navigator));
  const ids = useId();
  const tabs = useTabs();
  const panel = useMaybePanel()?.store;
  // A row the person chose that changed the page on screen takes the keyboard to that page. A search that was dismissed, and a page that arrived by itself meanwhile, give it back to where it was.
  const [origin] = useState(() => navigationOrigin(tabs.getSnapshot()));
  const chosen = useRef(false);
  const dialog = useModalFocus('[data-palette-part="input"]', (_dialog, opener) => {
    const went =
      chosen.current && !inPage(opener.element) && staleOrigin(tabs.getSnapshot(), origin);
    return () => {
      if (went && document.activeElement === document.body) {
        enterPage(panel);
      } else {
        restoreFocus(opener);
      }
    };
  });
  const input = useRef<HTMLInputElement>(null);
  /** The keyboard moved the active row: it is brought into view once it has been drawn. A move by the pointer is not (the row is already under it). */
  const reveal = useRef(false);
  const results = useRef<HTMLDivElement>(null);
  const shownPicker = useRef<typeof picker>(undefined);
  /** Where the caret goes once the input has the text the model gave it. */
  const caret = useRef<'start' | 'end' | null>(null);
  /** Where the pointer was last seen: a move to a row counts only when the pointer really moved (the mock: a list that scrolls under a still pointer must not steal the keyboard's row). */
  const pointer = useRef({ x: -1, y: -1 });
  // A pointer can press one frame and release after another one reuses the same row.
  const press = useRef<{ readonly id: string; readonly revision: number } | undefined>(undefined);

  useLayoutEffect(() => {
    const field = input.current;
    field?.setSelectionRange(field.value.length, field.value.length);
  }, []);

  // The row of the results that was drawn as active last. A commit, not a publish, is what drew it.
  const drawnActive = useRef('');
  useLayoutEffect(() => {
    if (state.view === 'results') {
      drawnActive.current = state.active;
    }
  }, [state.view, state.active]);

  // What the store asks about the list as drawn. Its rows on screen, from its first, are read only when a group that comes late could stand above one that is there.
  useLayoutEffect(
    () =>
      store.setShown({
        rows: () => {
          const box = results.current;
          if (box === null) {
            return Number.POSITIVE_INFINITY;
          }

          const { bottom } = box.getBoundingClientRect();
          return [...box.querySelectorAll('[data-palette-row]')].filter(
            (row) => row.getBoundingClientRect().top < bottom,
          ).length;
        },
        active: () => drawnActive.current,
      }),
    [store],
  );

  // The list of another search starts at its top, where its first row is.
  useLayoutEffect(() => {
    if (results.current !== null) {
      results.current.scrollTop = 0;
    }
  }, [state.frameQuery]);

  // After every draw: a control that held the focus and left with its markup (the `+N` link, a Retry that was answered) gives the keyboard back to the input, and a row the keyboard moved to is
  // brought into view. A focus that is on the document's own body is lost; one in the browser's own chrome is not (the document keeps its active element there).
  useLayoutEffect(() => {
    const element = dialog.current;
    const field = input.current;
    if (element === null || field === null) {
      return;
    }

    const { activeElement } = document;
    if (activeElement === null || activeElement === document.body || activeElement === element) {
      field.focus({ preventScroll: true });
    }

    if (caret.current !== null) {
      const at = caret.current === 'start' ? 0 : field.value.length;
      field.setSelectionRange(at, at);
      caret.current = null;
    }

    const openedPicker = picker !== undefined && picker !== shownPicker.current;
    shownPicker.current = picker;
    if (reveal.current || openedPicker) {
      reveal.current = false;
      if (state.frameCurrent) {
        document.getElementById(domId(ids, state.active))?.scrollIntoView({ block: 'nearest' });
      }
    }
  });

  const focusOn = (focus: Focus): void => {
    if (focus.target === 'chip') {
      dialog.current
        ?.querySelector<HTMLElement>(`[data-palette-chip-label="${String(focus.index)}"]`)
        ?.focus({ preventScroll: true });
      return;
    }

    const field = input.current;
    if (field !== null) {
      field.focus({ preventScroll: true });
      caret.current = focus.caret;
      field.setSelectionRange(
        focus.caret === 'start' ? 0 : field.value.length,
        focus.caret === 'start' ? 0 : field.value.length,
      );
    }
  };

  const onInputKeyDown = (event: KeyboardEvent<HTMLInputElement>): void => {
    const keyed = keyInputOf(event, 'input', undefined, state.frameRevision);
    if (event.key === 'Enter' || event.key === 'Escape') {
      chosen.current = event.key === 'Enter';
    }

    const plain = !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey;
    // Home and End are the caret's while there is somewhere for it to go; where it has none (an empty input, or the caret already at that end) they go on to the first and the last row.
    if (plain && keyed.isComposing !== true && (event.key === 'Home' || event.key === 'End')) {
      const there = event.key === 'Home' ? keyed.caret?.atStart : keyed.caret?.atEnd;
      if (there === true && state.frameCurrent && state.rows.length > 0) {
        event.preventDefault();
        reveal.current = store.move(event.key === 'Home' ? -state.rows.length : state.rows.length, {
          wrap: false,
          frameRevision: state.frameRevision,
        });
      }

      return;
    }

    const outcome = store.key(keyed);
    if (outcome.handled) {
      event.preventDefault();
      reveal.current =
        state.frameCurrent &&
        Object.hasOwn(MOVING, event.key) &&
        store.getSnapshot().active !== state.active;
    }

    if (outcome.focus !== undefined) {
      focusOn(outcome.focus);
    }
  };

  const onChipKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number): void => {
    const outcome = store.key(keyInputOf(event, 'chip', index, state.frameRevision));
    if (outcome.handled) {
      event.preventDefault();
    } else if (isPrintable(event)) {
      // A character typed on a chip is typed into the input: the focus moves there before the character is made.
      input.current?.focus({ preventScroll: true });
    }

    if (outcome.focus !== undefined) {
      focusOn(outcome.focus);
    }
  };

  const onPointerMove = (event: PointerEvent<HTMLDivElement>): void => {
    if (event.pointerType === 'touch') {
      return;
    }

    const moved = event.clientX !== pointer.current.x || event.clientY !== pointer.current.y;
    pointer.current = { x: event.clientX, y: event.clientY };
    const id = moved ? rowIdOf(event.target) : undefined;
    if (id !== undefined) {
      store.focus(id, state.frameRevision);
    }
  };

  const clickedRow = (event: MouseEvent<HTMLDivElement>): string | undefined => {
    const id = rowIdOf(event.target);
    const pressed = press.current;
    press.current = undefined;
    // Keyboard and assistive technology can click without a preceding pointer press.
    return event.detail === 0 || (pressed?.id === id && pressed?.revision === state.frameRevision)
      ? id
      : undefined;
  };

  const onListClick = (event: MouseEvent<HTMLDivElement>): void => {
    const id = clickedRow(event);
    if (id === undefined) {
      return;
    }

    if (event.target instanceof Element && event.target.closest('[data-palette-drill]') !== null) {
      store.enter(id, state.frameRevision);
      return;
    }

    if (event.target instanceof Element && event.target.closest('[data-palette-accept]') !== null) {
      store.accept(id, state.frameRevision);
      return;
    }

    chosen.current = true;
    store.activate(id, event.nativeEvent, state.frameRevision);
  };

  const onListAuxClick = (event: MouseEvent<HTMLDivElement>): void => {
    if (event.button === 1) {
      const id = clickedRow(event);
      if (id !== undefined) {
        event.preventDefault();
        chosen.current = true;
        store.activate(id, 'background', state.frameRevision);
      }
    }
  };

  const listId = domId(ids, 'list');
  const panelId = domId(ids, 'kinds-panel');
  const kindBase = domId(ids, 'kinds');
  const sources = state.view === 'sources';
  const ranked = state.total > 0 && state.kind === 'all' && state.frameQuery.trim() !== '';
  // What is in memory is ranked as one list; the groups of the sources that answer after it stand below, each under its source's name.
  const below = ranked ? state.sections.filter((section) => section.below) : [];
  const first =
    below.length === 0
      ? state.rows
      : state.rows.slice(
          0,
          state.rows.length - below.reduce((sum, section) => sum + section.rows.length, 0),
        );
  // Where rows may be added below, the columns do not follow what is added: nothing that comes moves a cell that is shown.
  const fixedColumns = picker === undefined && !sources && state.later;
  const observed = (rows: typeof state.rows): boolean =>
    rows.some((row) => row.resourceContext !== undefined);
  const aligned = observed(
    state.sections.filter((section) => section.below !== true).flatMap((section) => section.rows),
  )
    ? 'memory'
    : observed(state.rows)
      ? ''
      : undefined;
  const active = state.rows[state.activeIndex];
  // A pending open keeps its selected option named, but never makes a retained search frame interactive.
  const selected =
    active !== undefined &&
    (state.frameCurrent || (active.action.type === 'resolve' && active.id === state.running))
      ? active.id
      : '';
  const note = noteText(state.note);
  return (
    <dialog
      ref={dialog}
      className={styles.scrim}
      aria-labelledby={domId(ids, 'title')}
      data-palette-part="scrim"
      onPointerDown={(event) => {
        // A press on the scrim, outside the frame, closes (the mock's dismissOnBackdrop); a press inside never does.
        if (event.target === event.currentTarget) {
          chosen.current = false;
          store.close();
        }
      }}
      onClose={() => {
        store.close();
      }}
      onCancel={(event) => {
        // The browser's own close request (Escape with the focus on a control that is not the input, a platform's back gesture) is what the model takes Escape for: the Sources list goes back to the results with
        // the search kept, the results close, and what the model keeps is kept. The browser does not close the dialog behind it.
        event.preventDefault();
        chosen.current = false;
        const outcome = store.key({ key: 'Escape' });
        if (outcome.focus !== undefined) {
          focusOn(outcome.focus);
        } else if (!outcome.handled) {
          store.close();
        }
      }}
    >
      <div
        className={styles.frame}
        data-ov-area="floating"
        data-palette-part="frame"
        data-picker={picker === undefined ? undefined : ''}
      >
        <h2 className={styles.hidden} id={domId(ids, 'title')}>
          {picker?.title ?? 'Search'}
        </h2>
        <span className={styles.glyph} aria-hidden="true" data-palette-part="glyph">
          <Icon name="search" />
        </span>
        {state.chips.length === 0 ? null : (
          <Chips
            chips={state.chips}
            selected={state.chip}
            onSelect={(index) => {
              store.selectChip(index);
              dialog.current
                ?.querySelector<HTMLElement>(`[data-palette-chip-label="${String(index)}"]`)
                ?.focus({ preventScroll: true });
            }}
            onRemove={(index) => {
              store.removeChip(index);
              focusOn({ target: 'input', caret: 'end' });
            }}
            onKeyDown={onChipKeyDown}
          />
        )}
        <input
          ref={input}
          id={domId(ids, 'input')}
          className={styles.input}
          type="text"
          role="combobox"
          aria-label={picker?.placeholder ?? inputLabel(state.chips)}
          aria-autocomplete="list"
          aria-haspopup="listbox"
          aria-expanded="true"
          aria-controls={listId}
          aria-activedescendant={selected === '' ? undefined : domId(ids, selected)}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          enterKeyHint={picker === undefined ? 'go' : 'done'}
          maxLength={256}
          placeholder={
            picker?.placeholder ?? KINDS.find((kind) => kind.id === state.kind)?.placeholder
          }
          value={state.query}
          data-palette-part="input"
          onChange={(event) => {
            store.setQuery(event.target.value);
          }}
          onCompositionStart={() => {
            store.compositionStart();
          }}
          onCompositionEnd={(event) => {
            store.compositionEnd(event.currentTarget.value);
          }}
          onKeyDown={onInputKeyDown}
        />
        {picker === undefined ? (
          <div className={styles.kinds} data-palette-part="kinds">
            <Tabs
              id={kindBase}
              label="Result kinds"
              tabs={KINDS.map((kind) => ({ id: kind.id, label: kind.label }))}
              selected={state.kind}
              onSelect={(id) => {
                const kind = KINDS.find((candidate) => candidate.id === id);
                if (kind !== undefined) {
                  store.setKind(kind.id satisfies PaletteKind);
                }
              }}
            />
          </div>
        ) : null}
        <div
          ref={results}
          className={styles.results}
          id={panelId}
          role={picker === undefined ? 'tabpanel' : undefined}
          aria-labelledby={picker === undefined ? `${kindBase}-tab-${state.kind}` : undefined}
          data-palette-part="results"
        >
          {note === '' ? null : (
            <p
              className={styles.note}
              aria-hidden={!state.frameCurrent || undefined}
              data-palette-part="note"
            >
              {note}
            </p>
          )}
          <div
            className={styles.list}
            data-aligned-columns={aligned}
            data-fixed-columns={fixedColumns ? '' : undefined}
            id={listId}
            role="listbox"
            data-ov-chooser="always"
            aria-label={sources ? 'Sources' : 'Results'}
            aria-busy={!state.frameCurrent}
            onClick={onListClick}
            onAuxClick={onListAuxClick}
            onPointerDown={(event) => {
              const id = rowIdOf(event.target);
              press.current =
                id === undefined || !state.frameCurrent
                  ? undefined
                  : { id, revision: state.frameRevision };
            }}
            onPointerCancel={() => {
              press.current = undefined;
            }}
            onMouseDown={(event) => {
              // A press on a row must not take the focus from the input.
              event.preventDefault();
            }}
            onPointerMove={onPointerMove}
          >
            {(picker !== undefined || ranked) && first.length > 0 ? (
              <Group
                rows={first}
                active={state.active}
                selected={selected}
                current={state.frameCurrent}
                prefix={ids}
                platform={platform}
              />
            ) : null}
            {(picker !== undefined ? [] : ranked ? below : state.sections).map((section) => (
              <Group
                key={section.id}
                rows={section.rows}
                section={section}
                active={state.active}
                selected={selected}
                current={state.frameCurrent}
                prefix={ids}
                platform={platform}
              />
            ))}
          </div>
        </div>
        {picker === undefined ? (
          <Band
            state={state}
            onRetry={(source) => {
              store.retry(source, state.frameRevision);
            }}
            onSources={() => {
              store.showSources(state.frameRevision);
            }}
            onResults={() => {
              store.showResults();
            }}
          />
        ) : null}
        <Foot state={state} />
        <LiveRegion />
      </div>
    </dialog>
  );
}
