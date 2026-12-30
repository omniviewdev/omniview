import {
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import { createPortal, flushSync } from 'react-dom';
import commandStyles from '../../shared/command.module.css';
import { usePending } from '../../shared/pending';
import { focusSearch } from '../../shared/entry';
import { dataAttributes } from '../../shared/dataAttributes';
import { Checkbox } from '../Checkbox';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import { SearchField } from '../SearchField';
import { FieldFace, useFieldSummary, type RefreshSelections } from './FieldSummary';
import {
  ADD,
  CLEAR,
  CLOSE,
  SEARCH,
  SECTION,
  FilterSection,
  expansion,
  focusHeading,
  headingFor,
  matchingFields,
  plainKey,
  useFilterModel,
  useSelectionRefresh,
  type ElementRef,
  type ListFilterBarField,
  type ListFilterBarProps,
} from './ListFilterBar';
import barStyles from './ListFilterBar.module.css';
import styles from './ListFilterInspector.module.css';

export type ListFilterInspectorProps = ListFilterBarProps & {
  /** Where the open inspector is drawn (a pane the shell lays out beside the list). The inspector fills it and owns no position. Absent, nothing opens. */
  readonly container: HTMLElement | null;
  /** Whether the inspector is open. The caller owns it: `onOpen` and `onClose` ask for the change. */
  readonly open: boolean;
  readonly onOpen: () => void;
  readonly onClose: () => void;
  /** A line at the foot of the inspector, such as the number of matching items. */
  readonly summary?: ReactNode;
  /** Clears the applied fields without the literal search. The inspector's Clear all calls it; absent, Clear all calls `onClear`. */
  readonly onClearFields?: (() => void) | undefined;
};

type InspectorState = {
  readonly query: string;
  readonly expanded: ReadonlySet<string>;
  readonly focus: { readonly id: string | null };
  readonly customizing: boolean;
  /** The catalog of a long field list is open. */
  readonly adding: boolean;
};

const CATALOG_FOLD = 8;

const CLEAR_ALL = 'Clear all';
const NO_EXPANDED: ReadonlySet<string> = new Set();

/**
 * How many of `count` chips the lane names: all, when each gets at least the width of `least`; otherwise those that leave room for `more` ("+n" at its widest), and `atLeast` however narrow, which then shrink.
 * The lane and both measures are as wide as they are whatever is drawn from the answer, so it cannot feed back.
 */
function useNamed(
  lane: ElementRef<HTMLDivElement>,
  least: ElementRef<HTMLSpanElement>,
  more: ElementRef<HTMLSpanElement>,
  count: number,
  atLeast: number,
): number {
  const [named, setNamed] = useState(Number.POSITIVE_INFINITY);
  useLayoutEffect(() => {
    const slots = lane.current!;
    const chip = least.current!;
    const overflow = more.current!;
    const update = () => {
      // The chip's measure is one stride: a chip and the gap after it.
      const stride = chip.getBoundingClientRect().width;
      if (stride > 0) {
        const gap = Number.parseFloat(getComputedStyle(slots).columnGap) || 0;
        const width = slots.getBoundingClientRect().width;
        setNamed(
          count * stride <= width + gap
            ? count
            : Math.max(
                atLeast,
                Math.floor((width - overflow.getBoundingClientRect().width) / stride),
              ),
        );
      }
    };

    update();
    // An observation comes after layout and before paint: the lane is redrawn in that same frame.
    const observer =
      typeof ResizeObserver === 'undefined'
        ? undefined
        : new ResizeObserver(() => {
            flushSync(update);
          });
    observer?.observe(slots);
    observer?.observe(chip);
    observer?.observe(overflow);
    return () => observer?.disconnect();
  }, [lane, least, more, count, atLeast]);
  return named;
}

function ActiveChip({
  field,
  inspectorId,
  refreshSelections,
  pending,
  onEdit,
  onRemove,
}: {
  readonly field: ListFilterBarField;
  readonly inspectorId: string | undefined;
  readonly refreshSelections: RefreshSelections;
  readonly pending: boolean;
  readonly onEdit: (id: string) => void;
  readonly onRemove: (id: string) => void;
}) {
  const { id, label } = field;
  const { selection, description, descriptionId, card, recheck } = useFieldSummary(
    field,
    true,
    refreshSelections,
    inspectorId,
  );
  const remove = `Remove ${label} filter`;
  return (
    <span className={barStyles.chip} data-ov-chip={id}>
      <button
        data-ov-card-binding={card['data-ov-card-binding']}
        type="button"
        tabIndex={0}
        className={`${commandStyles.root} ${barStyles.chipButton}`}
        data-ov-variant="ghost"
        data-ov-size="compact"
        data-ov-filter-field={id}
        data-ov-applied=""
        aria-describedby={descriptionId}
        aria-controls={inspectorId}
        aria-disabled={pending ? 'true' : undefined}
        onFocusCapture={recheck}
        onPointerEnter={recheck}
        onClick={() => {
          if (!pending) {
            onEdit(id);
          }
        }}
        onKeyDown={(event) => {
          if (event.key === 'Delete' && plainKey(event) && !pending) {
            event.preventDefault();
            event.stopPropagation();
            if (!event.repeat) {
              onRemove(id);
            }
          }
        }}
      >
        <FieldFace field={field} selection={selection} />
        {descriptionId === undefined ? null : (
          <span id={descriptionId} hidden>
            {description}
          </span>
        )}
      </button>
      <IconButton
        data-ov-tip={remove}
        icon="close"
        label={remove}
        disabledReason={pending ? 'Filters are loading' : undefined}
        size="row"
        variant="ghost"
        onClick={() => {
          if (!pending) {
            onRemove(id);
          }
        }}
      />
    </span>
  );
}

function Inspector({
  id,
  state,
  fields,
  byId,
  primary,
  pinned,
  pinOrder,
  active,
  summary,
  message,
  refreshSelections,
  onQuery,
  onToggle,
  onPin,
  onCustomize,
  onAdding,
  onRemove,
  onClearAll,
  onClose,
  renderEditor,
}: {
  readonly id: string;
  readonly state: InspectorState;
  readonly fields: readonly ListFilterBarField[];
  readonly byId: ReadonlyMap<string, ListFilterBarField>;
  readonly primary: string | undefined;
  readonly pinned: ReadonlySet<string>;
  readonly pinOrder: readonly string[];
  readonly active: readonly string[];
  readonly summary: ReactNode;
  readonly message: string | undefined;
  readonly refreshSelections: RefreshSelections;
  readonly onQuery: (query: string) => void;
  readonly onToggle: (id: string) => void;
  readonly onPin: (id: string) => void;
  readonly onCustomize: () => void;
  readonly onAdding: (first: string) => void;
  readonly onRemove: (id: string) => void;
  readonly onClearAll: () => void;
  readonly onClose: () => void;
  readonly renderEditor: ListFilterBarProps['renderEditor'];
}) {
  'use no memo';
  // Section summaries read policy on each render, even when field props are unchanged.
  const search = useRef<HTMLDivElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const { query, expanded, focus, customizing, adding } = state;
  const needle = query.trim().toLowerCase();
  const preferred = primary === undefined ? undefined : byId.get(primary);

  const rows = useMemo(() => {
    const list: Array<
      | {
          readonly kind: 'group';
          readonly key: string;
          readonly title: string;
          readonly count?: number;
          readonly customize?: boolean;
        }
      | { readonly kind: 'field'; readonly field: ListFilterBarField }
      | { readonly kind: 'pins'; readonly matches: readonly ListFilterBarField[] }
      | { readonly kind: 'add'; readonly count: number; readonly first: string }
    > = [];
    if (customizing) {
      list.push({ kind: 'group', key: 'quick', title: 'Quick filters', customize: true });
      list.push({ kind: 'pins', matches: matchingFields(fields, needle, undefined) });
      return list;
    }

    if (needle !== '') {
      const matches = matchingFields(fields, needle, undefined);
      if (matches.length > 0) {
        list.push({
          kind: 'group',
          key: 'matches',
          title: 'Matching fields',
          count: matches.length,
        });
      }

      for (const field of matches) {
        list.push({ kind: 'field', field });
      }

      return list;
    }

    const conditions = active.filter((entry) => !pinned.has(entry));
    const taken = new Set([...pinOrder, ...conditions]);
    const rest = matchingFields(
      fields.filter((field) => !taken.has(field.id)),
      '',
      preferred !== undefined && !taken.has(preferred.id) ? preferred : undefined,
    );
    list.push({ kind: 'group', key: 'quick', title: 'Quick filters', customize: true });
    for (const entry of pinOrder) {
      list.push({ kind: 'field', field: byId.get(entry)! });
    }

    if (conditions.length > 0) {
      list.push({
        kind: 'group',
        key: 'conditions',
        title: 'Conditions',
        count: conditions.length,
      });
      for (const entry of conditions) {
        list.push({ kind: 'field', field: byId.get(entry)! });
      }
    }

    if (rest.length > CATALOG_FOLD && !adding && !rest.some((field) => expanded.has(field.id))) {
      list.push({ kind: 'add', count: rest.length, first: rest[0]!.id });
      return list;
    }

    if (rest.length > 0) {
      list.push({ kind: 'group', key: 'add', title: 'Add condition', count: rest.length });
    }

    for (const field of rest) {
      list.push({ kind: 'field', field });
    }

    return list;
  }, [needle, fields, byId, active, pinned, pinOrder, preferred, customizing, adding, expanded]);
  const empty = needle !== '' && rows.length === 0;
  const noPins = !customizing && needle === '' && pinOrder.length === 0;

  useLayoutEffect(() => {
    const list = body.current!;
    const heading = focus.id === null ? undefined : headingFor(list, focus.id);
    if (heading === undefined) {
      if (search.current) {
        focusSearch(search.current);
      }
    } else {
      focusHeading(list, heading);
    }
  }, [focus]);

  const navigate = (event: KeyboardEvent<HTMLDivElement>) => {
    if (!plainKey(event)) {
      return;
    }

    const { key, target } = event;
    const list = body.current!;
    const headings = Array.from(list.querySelectorAll<HTMLButtonElement>(SECTION));
    if (
      target === search.current?.querySelector('input') &&
      (key === 'ArrowDown' || key === 'ArrowUp' || key === 'Enter')
    ) {
      event.preventDefault();
      const first = key === 'ArrowUp' ? headings.at(-1) : headings.at(0);
      if (first !== undefined && (key !== 'Enter' || !event.repeat)) {
        if (key === 'Enter' && first.getAttribute('aria-expanded') === 'false') {
          onToggle(first.dataset.ovFilterSection!);
        } else {
          focusHeading(list, first);
        }
      }
    } else if (
      target instanceof HTMLButtonElement &&
      target.matches(SECTION) &&
      ['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(key)
    ) {
      event.preventDefault();
      const index = headings.indexOf(target);
      const next =
        key === 'Home'
          ? 0
          : key === 'End'
            ? headings.length - 1
            : (index + (key === 'ArrowUp' ? -1 : 1) + headings.length) % headings.length;
      focusHeading(list, headings.at(next)!);
    }
  };

  return (
    <div
      id={id}
      role="dialog"
      tabIndex={-1}
      aria-label="Filter fields"
      className={styles.inspector}
      data-ov-part="filter-inspector"
      onKeyDown={(event) => {
        if (event.key === 'Escape' && plainKey(event)) {
          event.preventDefault();
          event.stopPropagation();
          if (customizing) {
            onCustomize();
          } else {
            onClose();
          }

          return;
        }

        navigate(event);
      }}
    >
      <div className={styles.head}>
        <div ref={search} className={styles.find}>
          <SearchField
            label={SEARCH}
            value={query}
            onValueChange={(next) => {
              onQuery(next);
              body.current!.scrollTop = 0;
            }}
          />
        </div>
        <button
          type="button"
          tabIndex={0}
          className={commandStyles.root}
          data-ov-variant="ghost"
          data-ov-size="compact"
          data-ov-tip={CLOSE}
          aria-label={CLOSE}
          onClick={onClose}
        >
          <Icon name="close" size={12} />
        </button>
      </div>
      {message === undefined ? null : (
        <p className={styles.message} role="alert">
          {message}
        </p>
      )}
      <div ref={body} className={styles.body}>
        {empty ? (
          <p className={barStyles.empty} role="status">
            No matching filter fields
          </p>
        ) : null}
        {rows.map((row) =>
          row.kind === 'add' ? (
            <button
              key="add"
              type="button"
              tabIndex={0}
              className={commandStyles.root}
              data-ov-variant="ghost"
              data-ov-size="compact"
              data-ov-add-condition=""
              onClick={() => {
                onAdding(row.first);
              }}
            >
              <Icon name="plus" size={12} />
              {`Add condition · ${row.count} fields`}
            </button>
          ) : row.kind === 'pins' ? (
            <div key="pins" className={styles.pins} role="group" aria-label="Quick filters">
              {row.matches.length === 0 ? (
                <p className={barStyles.empty} role="status">
                  No matching filter fields
                </p>
              ) : null}
              {row.matches.map((field) => (
                <Checkbox
                  key={field.id}
                  label={field.label}
                  checked={pinned.has(field.id)}
                  onCheckedChange={() => {
                    onPin(field.id);
                  }}
                />
              ))}
            </div>
          ) : row.kind === 'group' ? (
            <h2 key={`group:${row.key}`} className={styles.group}>
              <span>
                {row.title}
                {row.count === undefined ? '' : ` · ${row.count}`}
              </span>
              {row.customize === true ? (
                <button
                  type="button"
                  tabIndex={0}
                  className={commandStyles.root}
                  data-ov-variant="ghost"
                  data-ov-size="compact"
                  aria-pressed={customizing}
                  onClick={onCustomize}
                >
                  {customizing ? 'Done' : 'Customize'}
                </button>
              ) : null}
            </h2>
          ) : (
            <FilterSection
              key={`field:${row.field.id}`}
              field={row.field}
              panelId={id}
              pinTarget="quick"
              pinned={pinned.has(row.field.id)}
              expanded={expanded.has(row.field.id)}
              refreshSelections={refreshSelections}
              onToggle={() => {
                onToggle(row.field.id);
              }}
              onPin={() => {
                onPin(row.field.id);
              }}
              onRemove={onRemove}
              renderEditor={renderEditor}
            />
          ),
        )}
        {noPins ? <p className={styles.note}>Use Customize to pin quick filters.</p> : null}
      </div>
      {summary != null || active.length > 0 ? (
        <div className={styles.foot}>
          <span role="status">{summary}</span>
          {active.length > 0 ? (
            <button
              type="button"
              tabIndex={0}
              className={commandStyles.root}
              data-ov-variant="ghost"
              data-ov-size="compact"
              onClick={onClearAll}
            >
              {CLEAR_ALL}
            </button>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

/**
 * The toolbar of ListFilterBar with a docked inspector in place of its popover panel. The lane shows only the active filters, each to edit or remove, and a Filter command that opens the inspector in `container`: quick editors for the pinned fields, the other applied conditions, and a searchable catalog of every field. Any number of editors are open at once, and each is created only when opened.
 * @category Filters
 */
export function ListFilterInspector(props: ListFilterInspectorProps) {
  'use no memo';
  const {
    label,
    search,
    fields,
    primary,
    pinned,
    onPinnedChange,
    appliedOrder,
    renderEditor,
    onRemoveField,
    onClear,
    onClearFields,
    panelMessage,
    pending: ownPending,
    end,
    container,
    summary,
    open,
    onOpen,
    onClose,
  } = props;
  const unavailable = usePending(ownPending);
  const literal = useRef<HTMLDivElement>(null);
  const facets = useRef<HTMLDivElement>(null);
  const least = useRef<HTMLSpanElement>(null);
  const more = useRef<HTMLSpanElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const inspectorId = useId();
  const statusId = useId();
  const [state, setState] = useState<InspectorState>({
    query: '',
    expanded: NO_EXPANDED,
    focus: { id: null },
    customizing: false,
    adding: false,
  });
  const refreshSelections = useSelectionRefresh();
  const { byId, pins, applied, active } = useFilterModel(fields, pinned, appliedOrder);
  const pinOrder = useMemo(() => Array.from(pins), [pins]);
  const visible = open && !unavailable && container !== null;
  // Closed, one filter in force is always named; the open inspector names them all, and the lane only what fits.
  const named = useNamed(facets, least, more, active.length, visible ? 0 : 1);
  const shown = named < active.length ? active.slice(0, named) : active;
  const hidden = shown.length === 0 ? 0 : active.length - shown.length;

  // What has the focus in the lane. A chip or "+n" that folds away leaves it on Filter.
  const held = useRef<Element | null>(null);
  useLayoutEffect(() => {
    const focused = held.current;
    if (focused !== null && !focused.isConnected) {
      held.current = null;
      if (focused.ownerDocument.activeElement === focused.ownerDocument.body) {
        toggle.current?.focus({ preventScroll: true });
      }
    }
  });

  // The collection started loading: its editors and removal controls are not available.
  useLayoutEffect(() => {
    if (open && unavailable) {
      onClose();
    }
  }, [open, unavailable, onClose]);

  const openFresh = () => {
    if (unavailable) {
      return;
    }

    setState({
      query: '',
      expanded: NO_EXPANDED,
      focus: { id: null },
      customizing: false,
      adding: false,
    });
    onOpen();
  };

  const openField = (id: string | null) => {
    if (unavailable) {
      return;
    }

    setState((previous) => ({
      ...previous,
      query: '',
      customizing: false,
      expanded:
        id === null ? NO_EXPANDED : expansion(open ? previous.expanded : NO_EXPANDED, id, false),
      focus: { id },
    }));
    onOpen();
  };

  const close = () => {
    onClose();
    toggle.current?.focus({ preventScroll: true });
  };

  const removeFrom = (id: string) => {
    const chips = Array.from(
      facets.current!.querySelectorAll<HTMLElement>('[data-ov-filter-field]'),
    );
    const index = chips.findIndex((chip) => chip.dataset.ovFilterField === id);
    const target = chips.at(index + 1) ?? (index > 0 ? chips.at(index - 1) : undefined);
    (target ?? toggle.current)?.focus({ preventScroll: true });
    onRemoveField(id);
  };

  return (
    <>
      <div
        {...dataAttributes(props)}
        className={`${barStyles.root} ${styles.lane}`}
        role="group"
        aria-label={label}
        data-ov-part="list-filter-bar"
        data-ov-open={visible ? '' : undefined}
      >
        <div ref={literal} className={barStyles.search} data-ov-search-lane="">
          {search}
        </div>
        <button
          data-ov-tip={ADD}
          ref={toggle}
          type="button"
          tabIndex={0}
          className={`${commandStyles.root} ${barStyles.add}`}
          data-ov-part="add-filter"
          data-ov-size="compact"
          data-ov-applied={applied > 0 ? '' : undefined}
          aria-label={ADD}
          aria-describedby={applied > 0 ? statusId : undefined}
          aria-expanded={visible}
          aria-controls={visible ? inspectorId : undefined}
          aria-disabled={unavailable ? 'true' : undefined}
          onClick={() => {
            if (unavailable) {
              return;
            }

            if (open) {
              close();
            } else {
              openFresh();
            }
          }}
        >
          <Icon name="sliders-horizontal" size={12} />
          <span className={barStyles.addText}>Filter</span>
          {/* While the inspector is open the count keeps its place at none, so that the first tick moves nothing. */}
          {applied > 0 || visible ? (
            <span
              className={styles.count}
              data-ov-none={applied === 0 ? '' : undefined}
              aria-hidden="true"
            >
              {applied}
            </span>
          ) : null}
        </button>
        <div
          ref={facets}
          className={`${barStyles.facets} ${styles.activeLane}`}
          data-ov-floor={visible || applied === 0 ? undefined : applied === 1 ? 'chip' : 'more'}
          onFocus={(event) => {
            held.current = event.target;
          }}
          onBlur={() => {
            held.current = null;
          }}
        >
          {shown.map((id) => (
            <ActiveChip
              key={id}
              field={byId.get(id)!}
              inspectorId={visible ? inspectorId : undefined}
              refreshSelections={refreshSelections}
              pending={unavailable}
              onEdit={openField}
              onRemove={removeFrom}
            />
          ))}
          {hidden > 0 ? (
            <button
              type="button"
              tabIndex={0}
              className={`${commandStyles.root} ${barStyles.overflow}`}
              data-ov-size="compact"
              data-ov-overflow=""
              aria-label={`Show ${hidden} more active ${hidden === 1 ? 'filter' : 'filters'}`}
              aria-disabled={unavailable ? 'true' : undefined}
              onClick={() => {
                openField(null);
              }}
            >
              {`+${hidden}`}
            </button>
          ) : null}
          <span ref={least} className={`${barStyles.unit} ${styles.least}`} aria-hidden="true" />
          <span
            ref={more}
            className={`${commandStyles.root} ${barStyles.overflow} ${styles.more}`}
            data-ov-size="compact"
            data-count={`+${active.length}`}
            aria-hidden="true"
          />
        </div>
        <div className={barStyles.clearSlot}>
          {applied === 0 ? null : (
            <IconButton
              data-ov-tip={CLEAR}
              icon="filter-x"
              label={CLEAR}
              disabledReason={unavailable ? 'Filters are loading' : undefined}
              variant="ghost"
              onClick={() => {
                if (unavailable) {
                  return;
                }

                onClear();
                if (literal.current) {
                  focusSearch(literal.current);
                }
              }}
            />
          )}
        </div>
        {end === undefined || end === null ? null : (
          <div className={barStyles.end} data-ov-end="">
            {end}
          </div>
        )}
        {applied === 0 ? null : (
          <span
            id={statusId}
            hidden
          >{`${applied} active ${applied === 1 ? 'filter' : 'filters'}`}</span>
        )}
      </div>
      {visible
        ? createPortal(
            <Inspector
              id={inspectorId}
              state={state}
              fields={fields}
              byId={byId}
              primary={primary}
              pinned={pins}
              pinOrder={pinOrder}
              active={active}
              summary={summary}
              message={panelMessage}
              refreshSelections={refreshSelections}
              onQuery={(query) => {
                setState((previous) => ({ ...previous, query }));
              }}
              onToggle={(id) => {
                setState((previous) => ({
                  ...previous,
                  expanded: expansion(previous.expanded, id, true),
                  focus: { id },
                }));
              }}
              onPin={(id) => {
                if (!state.customizing) {
                  setState((previous) => ({
                    ...previous,
                    adding: previous.adding || pins.has(id),
                    focus: { id },
                  }));
                }

                onPinnedChange(
                  pins.has(id) ? pinned.filter((entry) => entry !== id) : [...pinned, id],
                );
              }}
              onCustomize={() => {
                setState((previous) => ({
                  ...previous,
                  query: '',
                  customizing: !previous.customizing,
                  focus: { id: null },
                }));
              }}
              onAdding={(first) => {
                setState((previous) => ({ ...previous, adding: true, focus: { id: first } }));
              }}
              onRemove={(id) => {
                setState((previous) => ({
                  ...previous,
                  adding: previous.adding || !pins.has(id),
                  focus: { id },
                }));
                onRemoveField(id);
              }}
              onClearAll={() => {
                (onClearFields ?? onClear)();
                setState((previous) => ({ ...previous, focus: { id: null } }));
              }}
              onClose={close}
              renderEditor={renderEditor}
            />,
            container,
          )
        : null}
    </>
  );
}
