import {
  useEffect,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type MouseEvent,
  type RefObject,
} from 'react';
import commandStyles from '../../shared/command.module.css';
import { Button } from '../Button';
import { Icon } from '../Icon';
import { SearchField } from '../SearchField';
import { PagedReader } from './reader';
import { FacetRow, TailRow } from './rows';
import type {
  PagedPickerDimension,
  PagedPickerFacet,
  PagedPickerFacetPage,
  PagedPickerFacetRequest,
  PagedPickerFacetValue,
} from './types';
import { useListbox } from './useListbox';
import { usePopup } from './usePopup';
import styles from './PagedPicker.module.css';

/** The popup of a dimension is at least this wide, in px. */
const WIDTH = 260;
/** How long a pause in typing is before the values are asked for, in ms. */
const DEBOUNCE = 150;
/** The most values a list of them holds: a dimension with more than this has to be searched. */
const CAP = 1000;

type FacetQuery = { readonly text: string };

type FacetFilterProps = {
  readonly dimension: PagedPickerDimension;
  /** The values of the dimension that came with the rows, with their counts: at most twenty, the most frequent first. Absent while the catalog has not said. */
  readonly facet: PagedPickerFacet | undefined;
  /** The values the search is narrowed to. */
  readonly chosen: readonly string[];
  readonly onChange: (values: readonly string[]) => void;
  /** Pages through every value of the dimension. Without it a dimension with more values than listed offers no more. */
  readonly loadFacetValues:
    | ((request: PagedPickerFacetRequest, signal: AbortSignal) => Promise<PagedPickerFacetPage>)
    | undefined;
};

/** What the button of a dimension says: its name, and what is chosen of it. */
function say(dimension: PagedPickerDimension, chosen: readonly string[]): string {
  if (chosen.length === 0) {
    return dimension.label;
  }

  return `${dimension.label}: ${chosen.length === 1 ? chosen[0] : chosen.length}`;
}

/** One dimension the search can be narrowed by: a button that says what is chosen, and opens a list of the values with their counts. */
export function FacetFilter({
  dimension,
  facet,
  chosen,
  onChange,
  loadFacetValues,
}: FacetFilterProps) {
  const anchor = useRef<HTMLButtonElement>(null);
  const popupId = useId();
  const [open, setOpen] = useState(false);

  const close = (restoreFocus: boolean) => {
    if (restoreFocus) {
      anchor.current?.focus({ preventScroll: true });
    }

    setOpen(false);
  };

  return (
    <span className={styles.facet}>
      <button
        ref={anchor}
        type="button"
        tabIndex={0}
        className={`${commandStyles.root} ${styles.facetButton}`}
        data-ov-variant="secondary"
        data-ov-tone="neutral"
        data-ov-size="standard"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? popupId : undefined}
        onClick={() => {
          if (open) {
            close(true);
          } else {
            setOpen(true);
          }
        }}
      >
        <span className={styles.facetText}>{say(dimension, chosen)}</span>
        <span className={styles.chevron} aria-hidden="true">
          <Icon name="chevron-down" />
        </span>
      </button>
      {open ? (
        <FacetPopup
          anchor={anchor}
          popupId={popupId}
          dimension={dimension}
          facet={facet}
          chosen={chosen}
          onChange={onChange}
          loadFacetValues={loadFacetValues}
          onClose={close}
        />
      ) : null}
    </span>
  );
}

type FacetPopupProps = FacetFilterProps & {
  readonly anchor: RefObject<HTMLButtonElement | null>;
  readonly popupId: string;
  readonly onClose: (restoreFocus: boolean) => void;
};

/**
 * The open list of a dimension's values. It starts with the values that came with the rows (at most twenty, with their counts) and, when the dimension has more, offers them: pressing "More values" asks the catalog
 * for all of them, page by page, in the order of the values, and the search field narrows what is asked for. The focus is in the search field, or in the list when there is no field; the active value is the list's
 * `aria-activedescendant`, and Space or Enter chooses it. A choice applies at once and the list stays open.
 */
function FacetPopup({
  anchor,
  popupId,
  dimension,
  facet,
  chosen,
  onChange,
  loadFacetValues,
  onClose,
}: FacetPopupProps) {
  const [text, setText] = useState('');
  const [settled, setSettled] = useState('');
  const [all, setAll] = useState(false);
  const listId = useId();
  const canMore = loadFacetValues !== undefined && facet?.more === true;

  const [reader] = useState(
    () =>
      new PagedReader<PagedPickerFacetValue, FacetQuery, undefined>({
        load: async () => ({ items: [], next: undefined }),
        id: (value) => value.value,
        same: (a, b) => a.value === b.value && a.count === b.count,
        cap: CAP,
      }),
  );
  useLayoutEffect(() => {
    reader.setLoad(async (asked, cursor, signal) => {
      const page = await loadFacetValues?.(
        { key: dimension.key, text: asked.text, cursor },
        signal,
      );
      return { items: page?.values ?? [], next: page?.next };
    });
  }, [reader, loadFacetValues, dimension.key]);
  useEffect(
    () => () => {
      reader.dispose();
    },
    [reader],
  );
  const snapshot = useSyncExternalStore(reader.subscribe, reader.getSnapshot);

  // A pause in typing settles the text; text in the field is a search of the dimension's values, which are all asked for.
  useEffect(() => {
    const timer = setTimeout(() => {
      setSettled(text);
      if (text !== '') {
        setAll(true);
      }
    }, DEBOUNCE);
    return () => {
      clearTimeout(timer);
    };
  }, [text]);

  const query = useEffectEvent(() => {
    reader.query({ text: settled });
  });
  useEffect(() => {
    if (all) {
      query();
    }
  }, [all, settled]);

  const values: readonly PagedPickerFacetValue[] = all ? snapshot.items : (facet?.values ?? []);
  const keys = values.map((entry) => entry.value);
  const tail = !all
    ? undefined
    : snapshot.phase === 'loading'
      ? 'loading'
      : snapshot.phase === 'failed'
        ? 'failed'
        : values.length === 0
          ? 'empty'
          : snapshot.failure !== undefined
            ? 'failed-more'
            : snapshot.loadingMore
              ? 'loading'
              : snapshot.capped
                ? 'capped'
                : undefined;

  const toggle = (index: number) => {
    const value = keys[index];
    if (value !== undefined) {
      onChange(
        chosen.includes(value) ? chosen.filter((entry) => entry !== value) : [...chosen, value],
      );
    }
  };

  const list = useRef<HTMLDivElement>(null);
  const probe = useRef<HTMLDivElement>(null);
  const view = useListbox(list, probe, { keys, rowFallback: 24, onToggle: toggle });
  const { popup, placement } = usePopup({
    anchor,
    list,
    width: WIDTH,
    onAway: () => {
      onClose(false);
    },
    layoutKey: `${keys.length}:${tail ?? ''}`,
  });

  // The next page is asked for when the list is scrolled to the end of what it has.
  useEffect(() => {
    if (
      all &&
      view.window.end >= keys.length &&
      snapshot.hasMore &&
      snapshot.failure === undefined
    ) {
      reader.more();
    }
  }, [all, reader, view.window.end, keys.length, snapshot.hasMore, snapshot.failure]);

  const searchable = canMore || all;
  const size = all && (snapshot.hasMore || snapshot.capped) ? -1 : values.length;
  const rows = [];
  for (let index = view.window.start; index < view.window.end; index += 1) {
    const value = values[index];
    if (value !== undefined) {
      rows.push(
        <FacetRow
          key={value.value}
          id={`${listId}-${index}`}
          index={index}
          size={size}
          checked={chosen.includes(value.value)}
          active={index === view.active}
          value={value.value}
          count={value.count}
        />,
      );
    }
  }

  const onClick = (event: MouseEvent<HTMLDivElement>) => {
    const row = event.target instanceof Element ? event.target.closest('[role="option"]') : null;
    const index = Number(row?.getAttribute('data-ov-index'));
    if (Number.isInteger(index)) {
      view.setActive(index);
      toggle(index);
    }
  };

  return (
    <div
      ref={popup}
      id={popupId}
      role="dialog"
      aria-label={dimension.label}
      className={styles.popup}
      data-ov-area="floating"
      // The popover API puts the popup in the top layer, above the picker that holds it. An engine without it draws a fixed box.
      popover={
        typeof HTMLElement !== 'undefined' &&
        typeof HTMLElement.prototype.showPopover === 'function'
          ? 'manual'
          : undefined
      }
      data-ov-part="facet-popup"
      data-ov-side={placement?.side}
      style={{
        '--_x': placement === undefined ? undefined : `${placement.left}px`,
        '--_y': placement === undefined ? undefined : `${placement.top}px`,
        '--_width': placement === undefined ? undefined : `${placement.width}px`,
        '--_max': placement?.maxHeight === undefined ? undefined : `${placement.maxHeight}px`,
      }}
      onKeyDown={(event) => {
        // The popup's own key: the picker that holds it, and the page, must not take it as well.
        if (event.key === 'Escape' && !event.defaultPrevented && !event.nativeEvent.isComposing) {
          event.preventDefault();
          event.stopPropagation();
          onClose(true);
        }
      }}
    >
      {searchable ? (
        <div className={styles.search}>
          <SearchField label={`Search ${dimension.label}`} value={text} onValueChange={setText} />
        </div>
      ) : null}
      <div className={styles.frame}>
        <div
          ref={list}
          id={`${listId}-list`}
          className={styles.list}
          data-ov-chooser="always"
          role="listbox"
          aria-label={dimension.label}
          aria-multiselectable="true"
          aria-busy={
            all && (snapshot.phase === 'loading' || snapshot.loadingMore) ? true : undefined
          }
          aria-activedescendant={
            view.active >= view.window.start && view.active < view.window.end
              ? `${listId}-${view.active}`
              : undefined
          }
          tabIndex={0}
          onClick={onClick}
          onScroll={view.onScroll}
          onKeyDown={view.onKeyDown}
        >
          <div className={styles.sizer} style={{ '--_count': keys.length }}>
            <div className={styles.window} style={{ '--_start': view.window.start }}>
              {rows}
            </div>
          </div>
        </div>
        {tail === undefined ? null : (
          <TailRow
            kind={tail}
            failure={snapshot.failure}
            shown={keys.length}
            matching={undefined}
            onRetry={() => {
              // The button goes with the failure: the focus goes to the list first, or it falls to the page, and Escape is not heard.
              list.current?.focus({ preventScroll: true });
              reader.retry();
            }}
          />
        )}
      </div>
      {canMore && !all ? (
        <Button
          size="compact"
          onClick={() => {
            // The button goes with the press: the focus goes to the list first, or it falls to the page, and Escape is not heard.
            list.current?.focus({ preventScroll: true });
            setAll(true);
          }}
        >
          More values
        </Button>
      ) : null}
      {chosen.length === 0 ? null : (
        <Button
          size="compact"
          onClick={() => {
            list.current?.focus({ preventScroll: true });
            onChange([]);
          }}
        >
          {`Clear ${dimension.label}`}
        </Button>
      )}
      <div ref={probe} className={styles.probe} aria-hidden="true" data-ov-part="probe" />
    </div>
  );
}
