import {
  useEffect,
  useEffectEvent,
  useId,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type MouseEvent,
  type Ref,
  type RefObject,
} from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import { menuTrigger, useMenu } from '../Menu';
import { NumberInput } from '../NumberInput';
import { SearchField } from '../SearchField';
import { ValuePicker } from '../ValuePicker';
import { FacetFilter } from './FacetFilter';
import { PagedReader } from './reader';
import { OptionRow, TailRow } from './rows';
import {
  NAMED_MAX,
  NO_SELECTION,
  selectionMatchesRow,
  namedCount,
  sameSelection,
  selectAllMatching,
  selectRows,
  setChecked,
} from './selection';
import type {
  PagedPickerDimension,
  PagedPickerFacet,
  PagedPickerFilter,
  PagedPickerPage,
  PagedPickerProps,
  PagedPickerQuery,
  PagedPickerResult,
  PagedPickerRow,
  PagedPickerSelection,
  PagedPickerState,
} from './types';
import { useListbox } from './useListbox';
import { usePopup } from './usePopup';
import styles from './PagedPicker.module.css';

/** The picker is this wide, in px, when the window allows. */
const WIDTH = 560;
/** How long a pause in typing is before the catalog is asked, in ms. */
const DEBOUNCE = 150;
/** The most rows the list holds. A catalog with more is searched, not scrolled: the last row says so. */
const ROW_CAP = 2000;
/** The most rows that "Select the rows shown" names one by one. */
const SHOWN_MAX = 1000;
/** What a row is, in px, before the stylesheet's height is read: one line and two. */
const ONE_LINE = 24;
const TWO_LINES = 40;

const NUMBER = new Intl.NumberFormat('en-US');
const NO_DIMENSIONS: readonly PagedPickerDimension[] = [];
const NO_STATES: readonly PagedPickerState[] = [];
const ANY_STATE = 'Any state';
const STATE_REASON =
  'A state filter is set: a rule cannot match by state. Select the rows shown instead.';
const UNSETTLED_REASON =
  'The search has not caught up with the text in the field: wait for the list, or press Enter.';
const NAMED_REASON = `Not changed: a selection names at most ${NUMBER.format(NAMED_MAX)} rows one by one (rows ticked and rows left out). Select all matching, or clear the selection.`;
const SHOWN_REASON = `Refine the search: at most ${NUMBER.format(SHOWN_MAX)} rows can be selected one by one.`;

/** What the catalog says of itself with a first page. */
type PageMeta = {
  readonly total: number | undefined;
  readonly matching: number | undefined;
  readonly facets: readonly PagedPickerFacet[] | undefined;
};

function metaOf(page: PagedPickerPage): PageMeta | undefined {
  return page.total === undefined && page.matching === undefined && page.facets === undefined
    ? undefined
    : { total: page.total, matching: page.matching, facets: page.facets };
}

/** Whether a row that was read again is the row it was. */
function sameRow(a: PagedPickerRow, b: PagedPickerRow): boolean {
  const left = a.values ?? {};
  const right = b.values ?? {};
  const keys = Object.keys(left);
  return (
    a.id === b.id &&
    a.label === b.label &&
    a.default === b.default &&
    a.state === b.state &&
    a.note === b.note &&
    a.figure === b.figure &&
    a.visual?.visual === b.visual?.visual &&
    a.visual?.type === b.visual?.type &&
    a.visual?.fallback === b.visual?.fallback &&
    keys.length === Object.keys(right).length &&
    keys.every((key) => left[key] === right[key])
  );
}

/** What a screen reader is told when a query has settled: how many rows match. */
function sentence(items: number, meta: PageMeta | undefined, more: boolean): string {
  const count = meta?.matching ?? items;
  if (count === 0) {
    return 'No match';
  }

  return `${NUMBER.format(count)}${meta?.matching === undefined && more ? '+' : ''} match`;
}

/** The whole number a field says, or nothing. */
function wholeNumber(text: string): number | undefined {
  const trimmed = text.trim();
  return /^\d+$/.test(trimmed) ? Number(trimmed) : undefined;
}

export type PagedPickerHandle = {
  /** Closes the picker the way a press outside it does: the draft is applied, when it is not what it was. */
  readonly applyAndClose: () => void;
};

type PopupProps = {
  readonly ref: Ref<PagedPickerHandle>;
  readonly anchor: RefObject<HTMLButtonElement | null>;
  readonly popupId: string;
  readonly settings: PagedPickerProps;
  /** Asks the picker to close. With `true` the focus goes back to the trigger first. */
  readonly onClose: (restoreFocus: boolean) => void;
};

/**
 * The open dialog of a paged picker, mounted only while it is open: a search field, a button for each dimension and the state filter, the list of rows, and a footer with the selection's actions, the limit and Apply and
 * Cancel. The selection is a draft that starts from the caller's and is reported only when it is applied. The catalog is asked through a reader (`reader.ts`), which decides which answer is still wanted; the list
 * mounts a window of its rows (`useListbox.ts`); the focus is in the search field and moves by Tab through every control, the list being one of them.
 */
export function PagedPickerPopup({ ref, anchor, popupId, settings, onClose }: PopupProps) {
  const {
    label,
    selection,
    onApply,
    loadPage,
    loadFacetValues,
    dimensions = NO_DIMENSIONS,
    states = NO_STATES,
    revision,
    footer,
    limit,
    raiseLimit,
    rowActions,
    onDraftChange,
  } = settings;
  const listId = useId();
  const [initial] = useState<PagedPickerResult>(() => ({ selection, limit: limit?.value }));
  const [draft, setDraft] = useState<PagedPickerResult>(initial);
  const [limitText, setLimitText] = useState(limit === undefined ? '' : String(limit.value));
  const [text, setText] = useState('');
  const [settled, setSettled] = useState('');
  const [chosen, setChosen] = useState<Readonly<Record<string, readonly string[]>>>({});
  const [stateIds, setStateIds] = useState<readonly string[]>([]);

  // The query: what the search field says once typing has paused, the values chosen of each dimension, and the states.
  const where = dimensions.flatMap((dimension): PagedPickerFilter[] => {
    const values = chosen[dimension.key];
    return values === undefined || values.length === 0 ? [] : [{ key: dimension.key, values }];
  });
  const query: PagedPickerQuery = { text: settled.trim(), where, states: stateIds };
  const queryKey = JSON.stringify(query);

  const [reader] = useState(
    () =>
      new PagedReader<PagedPickerRow, PagedPickerQuery, PageMeta>({
        load: async () => ({ items: [], next: undefined }),
        id: (row) => row.id,
        same: sameRow,
        cap: ROW_CAP,
      }),
  );
  // The caller's loader may be a new function on every render: the reader asks the newest, from its first request on (the layout effect runs before the effect that starts the query).
  useLayoutEffect(() => {
    reader.setLoad(async (asked, cursor, signal) => {
      const page = await loadPage({ ...asked, cursor }, signal);
      return { items: page.rows, next: page.next, meta: metaOf(page) };
    });
  }, [reader, loadPage]);
  useEffect(
    () => () => {
      reader.dispose();
    },
    [reader],
  );
  const snapshot = useSyncExternalStore(reader.subscribe, reader.getSnapshot);
  const rows = snapshot.items;
  const keys = rows.map((row) => row.id);
  // The menu of a row: the entries the caller gives for the row the menu is asked for, by its id. One definition serves every row; a row the caller gives no entry for has no menu.
  const menu = useMenu((key) => {
    const asked = rowActions === undefined ? undefined : rows.find((row) => row.id === key);
    const entries = asked === undefined ? undefined : rowActions?.(asked);
    return entries === undefined || entries.length === 0 ? null : entries;
  });
  const rowMenu = rowActions === undefined ? undefined : menu;

  // What the picker says of the rows, and what stands after them: it is loading, it did not load, there are none, or there are more than it holds.
  const tail =
    snapshot.phase === 'loading'
      ? 'loading'
      : snapshot.phase === 'failed'
        ? 'failed'
        : rows.length === 0
          ? 'empty'
          : snapshot.failure !== undefined
            ? 'failed-more'
            : snapshot.loadingMore
              ? 'loading'
              : snapshot.capped
                ? 'capped'
                : undefined;
  const lines = dimensions.length > 0 ? 2 : 1;
  const matching = snapshot.meta?.matching;

  const edit = (next: PagedPickerResult) => {
    if (next.selection !== draft.selection || next.limit !== draft.limit) {
      setDraft(next);
      onDraftChange?.(next);
    }
  };

  // A selection names at most 5,000 rows: a change of the selection that would name more than that is refused, and the reason is said where it can be read. A change that names no more (or fewer) is always allowed.
  const [refused, setRefused] = useState(false);
  const change = (selection: PagedPickerSelection) => {
    if (namedCount(selection) > NAMED_MAX && namedCount(selection) > namedCount(draft.selection)) {
      setRefused(true);
      return;
    }

    setRefused(false);
    edit({ ...draft, selection });
  };

  const toggle = (index: number) => {
    const row = rows[index];
    if (row !== undefined) {
      change(setChecked(draft.selection, row, !selectionMatchesRow(draft.selection, row)));
    }
  };

  const list = useRef<HTMLDivElement>(null);
  const probe = useRef<HTMLDivElement>(null);
  const view = useListbox(list, probe, {
    keys,
    rowFallback: lines === 2 ? TWO_LINES : ONE_LINE,
    onToggle: toggle,
  });

  /** The limit the text of the limit field says: a whole number from the minimum to the maximum, and else nothing. */
  const typedLimit = (text: string): number | undefined => {
    const number = wholeNumber(text);
    return limit !== undefined && number !== undefined && number >= limit.min && number <= limit.max
      ? number
      : undefined;
  };

  // The draft is applied when it is not what it was. A number that was typed in the limit field and not committed yet is part of it: a press outside the dialog closes it before the field is left, so the field's own
  // commit never comes, and a press on Apply is the commit of the number as much as the field's blur is.
  const finish = (restoreFocus: boolean) => {
    const typed = typedLimit(limitText);
    const result = typed === undefined ? draft : { ...draft, limit: typed };
    if (!sameSelection(result.selection, initial.selection) || result.limit !== initial.limit) {
      onApply(result);
    }

    onClose(restoreFocus);
  };

  useImperativeHandle(ref, () => ({
    applyAndClose: () => {
      finish(true);
    },
  }));

  const { popup, placement } = usePopup({
    anchor,
    width: WIDTH,
    onAway: () => {
      finish(false);
    },
    layoutKey: `${keys.length}:${tail ?? ''}:${footer ?? ''}`,
  });

  // A pause in typing settles the text, and Enter settles it now.
  useEffect(() => {
    const timer = setTimeout(() => {
      setSettled(text);
    }, DEBOUNCE);
    return () => {
      clearTimeout(timer);
    };
  }, [text]);

  // A new query forgets the rows of the one before it and starts at the top.
  const anchored = useRef<{ readonly key: string | undefined; readonly offset: number }>(undefined);
  const start = useEffectEvent(() => {
    anchored.current = undefined;
    reader.query(query);
    view.reset();
  });
  useEffect(() => {
    start();
  }, [queryKey]);

  // The next page is asked for when the list is scrolled to the end of what it has, and while the rows do not fill it.
  useEffect(() => {
    if (view.window.end >= keys.length && snapshot.hasMore && snapshot.failure === undefined) {
      reader.more();
    }
  }, [reader, view.window.end, keys.length, snapshot.hasMore, snapshot.failure]);

  // The catalog changed under the list: the rows in view are read again, from the page that holds the first of them to the page that holds the last, unless the pointer is over the list (rows that move under it are clicked by
  // mistake); then when it leaves.
  const hovered = useRef(false);
  const waiting = useRef(false);
  const seen = useRef(revision);
  const refresh = () => {
    const { first, last, offset } = view.look();
    anchored.current = { key: keys[first], offset };
    reader.refresh(first, last);
  };

  const changing = useEffectEvent(() => {
    if (hovered.current) {
      waiting.current = true;
    } else {
      refresh();
    }
  });
  useEffect(() => {
    if (revision !== seen.current) {
      seen.current = revision;
      changing();
    }
  }, [revision]);

  // The first row that was in view stays where it was when the read came: rows that came in above it moved it.
  const restore = useEffectEvent(() => {
    const held = anchored.current;
    anchored.current = undefined;
    const index = held?.key === undefined ? -1 : keys.indexOf(held.key);
    if (held !== undefined && index >= 0) {
      view.keep(index, held.offset);
    }
  });
  useLayoutEffect(() => {
    if (snapshot.refreshed > 0) {
      restore();
    }
  }, [snapshot.refreshed]);

  // The counts of the dimensions are the last the catalog said: the lists that are open keep them while the next query is on its way.
  const said = snapshot.meta?.facets;
  const [facets, setFacets] = useState(said);
  if (said !== undefined && said !== facets) {
    setFacets(said);
  }

  // One sentence for a query that settled, said once: the lane of the search field is a polite live region, empty while the next query is on its way.
  const [announcement, setAnnouncement] = useState({ settled: 0, text: '' });
  if (snapshot.phase === 'ready' && announcement.settled !== snapshot.settled) {
    setAnnouncement({
      settled: snapshot.settled,
      text: sentence(rows.length, snapshot.meta, snapshot.hasMore || snapshot.capped),
    });
  } else if (snapshot.phase !== 'ready' && announcement.text !== '') {
    setAnnouncement({ settled: announcement.settled, text: '' });
  }

  const limitValue = draft.limit;
  const commitLimit = (value: string) => {
    const number = typedLimit(value);
    if (number === undefined) {
      setLimitText(limitValue === undefined ? '' : String(limitValue));
    } else {
      setLimitText(String(number));
      edit({ ...draft, limit: number });
    }
  };

  const statesById = new Map(states.map((state) => [state.id, state]));
  const size = matching ?? (snapshot.hasMore || snapshot.capped ? -1 : rows.length);
  const items = [];
  for (let index = view.window.start; index < view.window.end; index += 1) {
    const row = rows[index];
    if (row !== undefined) {
      const state = row.state === undefined ? undefined : statesById.get(row.state);
      items.push(
        <OptionRow
          key={row.id}
          id={`${listId}-${index}`}
          index={index}
          size={size}
          checked={selectionMatchesRow(draft.selection, row)}
          active={index === view.active}
          label={row.label}
          values={dimensions.flatMap((dimension) => row.values?.[dimension.key] ?? []).join(' · ')}
          stateLabel={state?.label}
          stateRole={state?.role}
          stateQueued={state?.queued === true}
          stateRefinement={state?.refinement}
          note={row.note}
          figure={row.figure}
          visual={row.visual}
          rowId={row.id}
          menu={rowMenu}
        />,
      );
    }
  }

  const onListClick = (event: MouseEvent<HTMLDivElement>) => {
    const row = event.target instanceof Element ? event.target.closest('[role="option"]') : null;
    const index = Number(row?.getAttribute('data-ov-index'));
    if (Number.isInteger(index)) {
      view.setActive(index);
      toggle(index);
    }
  };

  const activeId =
    view.active >= view.window.start && view.active < view.window.end
      ? `${listId}-${view.active}`
      : undefined;
  const activeRow = rows[view.active];
  const shown = rows.length;
  const stateful = stateIds.length > 0;

  return (
    <div
      ref={popup}
      id={popupId}
      role="dialog"
      aria-label={label}
      className={styles.popup}
      data-ov-area="floating"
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
        '--_max': placement?.maxHeight === undefined ? undefined : `${placement.maxHeight}px`,
      }}
      onKeyDown={(event) => {
        // The popup's own key: a dialog or the page around it must not take it as well. A key that something inside it took (the search field clears its text, a field puts its number back) is not the popup's.
        if (event.key === 'Escape' && !event.defaultPrevented && !event.nativeEvent.isComposing) {
          event.preventDefault();
          event.stopPropagation();
          onClose(true);
        }
      }}
      onMouseDown={(event) => {
        // A press on the padding, the footer or a button must not take the focus out of the dialog (the dialog of a dimension is inside this one, and its presses come here too); one on a field puts the caret, and one on a
        // list puts the focus on it.
        if (
          !(event.target instanceof Element) ||
          event.target.closest('input, [role="listbox"]') === null
        ) {
          event.preventDefault();
        }
      }}
    >
      <div
        className={styles.search}
        onKeyDown={(event) => {
          if (
            event.key === 'ArrowDown' &&
            event.target instanceof HTMLInputElement &&
            !event.nativeEvent.isComposing
          ) {
            event.preventDefault();
            list.current?.focus({ preventScroll: true });
          }
        }}
      >
        <SearchField
          label={`Search ${label}`}
          value={text}
          onValueChange={setText}
          onSubmit={() => {
            setSettled(text);
          }}
          count={announcement.text}
        />
      </div>
      {dimensions.length === 0 && states.length === 0 ? null : (
        <div className={styles.filters} role="group" aria-label="Filters">
          {dimensions.map((dimension) => (
            <FacetFilter
              key={dimension.key}
              dimension={dimension}
              facet={facets?.find((facet) => facet.key === dimension.key)}
              chosen={chosen[dimension.key] ?? []}
              loadFacetValues={loadFacetValues}
              onChange={(values) => {
                setChosen((previous) => {
                  const { [dimension.key]: _left, ...others } = previous;
                  return values.length === 0 ? others : { ...others, [dimension.key]: values };
                });
              }}
            />
          ))}
          {states.length === 0 ? null : (
            <ValuePicker
              label="State"
              options={states.map((state) => ({ value: state.id, label: state.label }))}
              value={stateIds}
              onValueChange={setStateIds}
              allOption={ANY_STATE}
              searchable={states.length > 8}
            />
          )}
        </div>
      )}
      <div className={styles.frame}>
        <div
          ref={list}
          id={`${listId}-list`}
          className={styles.list}
          data-ov-chooser="always"
          role="listbox"
          aria-label={label}
          aria-multiselectable="true"
          aria-busy={snapshot.phase === 'loading' || snapshot.loadingMore ? true : undefined}
          aria-activedescendant={activeId}
          {...dataAttributes(
            rowMenu === undefined || activeRow === undefined
              ? {}
              : menuTrigger(rowMenu, activeRow.id, 'context'),
          )}
          tabIndex={0}
          onClick={onListClick}
          onScroll={view.onScroll}
          onKeyDown={view.onKeyDown}
          onPointerEnter={() => {
            hovered.current = true;
          }}
          onPointerLeave={() => {
            hovered.current = false;
            if (waiting.current) {
              waiting.current = false;
              refresh();
            }
          }}
        >
          <div className={styles.sizer} style={{ '--_count': rows.length }}>
            <div className={styles.window} style={{ '--_start': view.window.start }}>
              {items}
            </div>
          </div>
        </div>
        {tail === undefined ? null : (
          <TailRow
            kind={tail}
            failure={snapshot.failure}
            shown={rows.length}
            matching={matching}
            onRetry={() => {
              // The button goes with the failure: the focus goes to the list first, or it falls to the page, and Escape is not heard.
              list.current?.focus({ preventScroll: true });
              reader.retry();
            }}
          />
        )}
      </div>
      <div className={styles.footer}>
        {refused ? (
          <div className={styles.notice} role="status">
            {NAMED_REASON}
          </div>
        ) : null}
        <div className={styles.line}>
          {footer === undefined ? (
            <span className={styles.summary} />
          ) : (
            <span className={styles.summary}>{footer}</span>
          )}
          <span className={styles.group}>
            <Button
              size="compact"
              disabledReason={
                stateful
                  ? STATE_REASON
                  : text.trim() === settled.trim()
                    ? undefined
                    : UNSETTLED_REASON
              }
              onClick={() => {
                change(selectAllMatching(draft.selection, query.text, query.where));
              }}
            >
              {matching === undefined
                ? 'Select all matching'
                : `Select all ${NUMBER.format(matching)} matching`}
            </Button>
            {stateful ? (
              <Button
                size="compact"
                disabledReason={shown > SHOWN_MAX ? SHOWN_REASON : undefined}
                onClick={() => {
                  change(selectRows(draft.selection, rows));
                }}
              >
                {`Select the ${NUMBER.format(shown)} shown`}
              </Button>
            ) : null}
            <Button
              size="compact"
              onClick={() => {
                change(NO_SELECTION);
              }}
            >
              Clear
            </Button>
          </span>
        </div>
        <div className={styles.line}>
          {limit === undefined ? (
            <span className={styles.summary} />
          ) : (
            <span className={styles.limit}>
              <span className={styles.limitLabel}>{limit.label}</span>
              <NumberInput
                label={limit.label}
                value={limitText}
                min={limit.min}
                max={limit.max}
                invalid={limitText !== '' && wholeNumber(limitText) === undefined}
                dirty={limitText !== String(limitValue)}
                onValueChange={setLimitText}
                onCommit={commitLimit}
                onBlur={() => {
                  commitLimit(limitText);
                }}
                onRevert={() => {
                  setLimitText(limitValue === undefined ? '' : String(limitValue));
                }}
              />
              {raiseLimit === undefined ? null : (
                <Button
                  size="compact"
                  onClick={() => {
                    setLimitText(String(raiseLimit.value));
                    edit({ ...draft, limit: raiseLimit.value });
                  }}
                >
                  {raiseLimit.label}
                </Button>
              )}
            </span>
          )}
          <span className={styles.group}>
            <Button
              size="compact"
              onClick={() => {
                onClose(true);
              }}
            >
              Cancel
            </Button>
            <Button
              size="compact"
              variant="primary"
              onClick={() => {
                finish(true);
              }}
            >
              Apply
            </Button>
          </span>
        </div>
      </div>
      <div ref={probe} className={styles.probe} aria-hidden="true" data-ov-part="probe" />
    </div>
  );
}
