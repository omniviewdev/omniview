import {
  useCallback,
  useId,
  useLayoutEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from 'react';
import commandStyles from '../../shared/command.module.css';
import { usePending } from '../../shared/pending';
import { focusSearch } from '../../shared/entry';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { FacetVisual } from '../FacetLabel';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import { GAP, MARGIN } from '../Menu/placement';
import { SearchField } from '../SearchField';
import { FieldFace, useFieldSummary, type RefreshSelections } from './FieldSummary';
import { fadeOut } from '../../shared/fadeOut';
import styles from './ListFilterBar.module.css';

export type ListFilterBarRule =
  | {
      readonly key?: string | undefined;
      readonly op: 'anyOf';
      readonly values: ReadonlyArray<{
        readonly label: string;
        readonly visual?: FacetVisual | undefined;
      }>;
    }
  | { readonly key: string; readonly op: 'present' | 'missing' };

export type ListFilterBarField = {
  readonly id: string;
  readonly label: string;
  readonly aliases?: readonly string[] | undefined;
  readonly visual?: FacetVisual | undefined;
  readonly description?: string | undefined;
  /** Omit when unapplied. The trigger and its preview read current policy independently. Report a rejection after commit, not during the read. */
  readonly readSelection?:
    | (() =>
        | { readonly rules: readonly ListFilterBarRule[] }
        | { readonly withheld: number; readonly onWithheld?: (() => void) | undefined })
    | undefined;
};

export type ListFilterBarProps = {
  readonly label: string;
  /** The separate literal search control (a SearchField). Clear returns focus to its native search input. */
  readonly search: ReactNode;
  readonly fields: readonly ListFilterBarField[];
  /** Preferred discovery field when the field search is empty. Does not change pins. */
  readonly primary?: string | undefined;
  /** Ordered field IDs offered directly in the toolbar, even when no condition is applied. */
  readonly pinned: readonly string[];
  readonly onPinnedChange: (ids: readonly string[]) => void;
  /** Applied field IDs in commit order. Other applied fields follow in catalog order. */
  readonly appliedOrder?: readonly string[] | undefined;
  /** Called for each expanded field. Return an editor component to own that field's draft and work while mounted. */
  readonly renderEditor: (id: string) => ReactNode;
  readonly onRemoveField: (id: string) => void;
  /** Clears literal search and applied fields together. Does not change pins. */
  readonly onClear: () => void;
  /** A refused toolbar action, displayed only in the open panel. */
  readonly panelMessage?: string | undefined;
  /**
   * The fields cannot be filtered on yet (the collection is loading): the bar keeps its lane, its Filter command and its pinned fields where they will be, and none of them opens a panel or changes a filter.
   * They say they are unavailable (`aria-disabled`) and stay Tab stops. Absent, the bar takes it from the `DataView` it sits in.
   */
  readonly pending?: boolean | undefined;
  /**
   * The controls at the end of the lane, after Clear: the Columns chooser. The bar draws them in every state, the pending one included, and leaves them as they are: they are the view's, and what the collection is doing is no business of the
   * bar's. The pinned fields give way to them when the lane is short.
   */
  readonly end?: ReactNode;
} & DataAttributes;

export const ADD = 'Add filter';
export const CLEAR = 'Clear search and filters';
export const CLOSE = 'Close filter fields';
export const SEARCH = 'Search filter fields';
const PANEL_MAX_WIDTH = 1248;
const PANEL_BELOW_FLOOR = 200;
export const SECTION = 'button[data-ov-filter-section]';

export type ElementRef<T extends HTMLElement> = RefObject<T | null>;
type PanelState = {
  readonly query: string;
  readonly expanded: ReadonlySet<string>;
  readonly focus: { readonly id: string | null };
};
type Placement = {
  readonly x: number;
  readonly edge: number;
  readonly width: number;
  readonly height: number;
  readonly above: boolean;
};

export function plainKey(event: KeyboardEvent): boolean {
  return (
    !event.defaultPrevented &&
    !event.nativeEvent.isComposing &&
    event.nativeEvent.keyCode !== 229 &&
    !event.altKey &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.shiftKey
  );
}

// The lane and the unit measure independent of the number and text of the triggers.
function useCapacity(lane: ElementRef<HTMLDivElement>, unit: ElementRef<HTMLSpanElement>): number {
  const [capacity, setCapacity] = useState(Number.POSITIVE_INFINITY);
  useLayoutEffect(() => {
    const slots = lane.current!;
    const measure = unit.current!;
    const update = () => {
      const width = measure.getBoundingClientRect().width;
      if (width > 0) {
        const gap = Number.parseFloat(getComputedStyle(slots).columnGap) || 0;
        // The probe measures one stride, but the last facet needs no trailing gap.
        setCapacity(Math.floor((slots.getBoundingClientRect().width + gap) / width));
      }
    };

    update();
    const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(update);
    observer?.observe(slots);
    observer?.observe(measure);
    return () => observer?.disconnect();
  }, [lane, unit]);
  return capacity;
}

function rank(text: string, query: string): number {
  const folded = text.toLowerCase();
  return folded === query ? 0 : folded.startsWith(query) ? 1 : folded.includes(query) ? 2 : 3;
}

export function matchingFields(
  fields: readonly ListFilterBarField[],
  query: string,
  primary: ListFilterBarField | undefined,
): readonly ListFilterBarField[] {
  if (query === '') {
    if (primary === undefined || fields[0] === primary) {
      return fields;
    }

    const choices = fields.filter((field) => field !== primary);
    choices.unshift(primary);
    return choices;
  }

  const exact: ListFilterBarField[] = [];
  const prefixes: ListFilterBarField[] = [];
  const others: ListFilterBarField[] = [];
  for (const field of fields) {
    let match = rank(field.label, query);
    if (field.aliases !== undefined) {
      for (const alias of field.aliases) {
        if (match === 0) {
          break;
        }

        match = Math.min(match, rank(alias, query));
      }
    }

    if (match < 3) {
      (match === 0 ? exact : match === 1 ? prefixes : others).push(field);
    }
  }

  return exact.concat(prefixes, others);
}

export function expansion(
  current: ReadonlySet<string>,
  id: string,
  toggle: boolean,
): ReadonlySet<string> {
  const open = current.has(id);
  if (open && !toggle) {
    return current;
  }

  const next = new Set(current);
  if (open) {
    next.delete(id);
  } else {
    next.add(id);
  }

  return next;
}

export function headingFor(catalog: HTMLDivElement, id: string): HTMLButtonElement | undefined {
  for (const heading of catalog.querySelectorAll<HTMLButtonElement>(SECTION)) {
    if (heading.dataset.ovFilterSection === id) {
      return heading;
    }
  }

  return undefined;
}

export function focusHeading(catalog: HTMLDivElement, heading: HTMLButtonElement) {
  heading.focus({ preventScroll: true });
  const bounds = catalog.getBoundingClientRect();
  const target = heading.getBoundingClientRect();
  if (target.top < bounds.top) {
    catalog.scrollTop += target.top - bounds.top;
  } else if (target.bottom > bounds.bottom) {
    catalog.scrollTop += target.bottom - bounds.bottom;
  }
}

function usePanelPlacement(
  panel: ElementRef<HTMLDivElement>,
  add: ElementRef<HTMLButtonElement>,
): Placement | undefined {
  const [placement, setPlacement] = useState<Placement>();
  useLayoutEffect(() => {
    const element = panel.current!;
    const row = element.parentElement!;
    const trigger = add.current!;
    const doc = row.ownerDocument;
    const win = doc.defaultView!;
    const viewport = doc.documentElement;
    const visual = win.visualViewport;
    const pane = row.closest<HTMLElement>('[data-ov-view]');
    if (
      element.isConnected &&
      element.hasAttribute('popover') &&
      !element.matches(':popover-open')
    ) {
      element.showPopover();
    }

    // Measure only the trigger and its bounds. Editor size never flips or reanchors the panel.
    const place = () => {
      const viewportHeight = viewport.clientHeight || win.innerHeight;
      const viewportWidth = viewport.clientWidth || win.innerWidth;
      const viewportX = visual?.offsetLeft ?? 0;
      const viewportY = visual?.offsetTop ?? 0;
      const viewportRight = Math.min(viewportWidth, viewportX + (visual?.width ?? viewportWidth));
      const viewportBottom = Math.min(
        viewportHeight,
        viewportY + (visual?.height ?? viewportHeight),
      );
      const rowRect = row.getBoundingClientRect();
      const anchor = trigger.getBoundingClientRect();
      const paneRect = pane?.getBoundingClientRect();
      const left = Math.ceil(Math.max(0, viewportX, rowRect.left, paneRect?.left ?? 0));
      const right = Math.floor(
        Math.min(viewportRight, rowRect.right, paneRect?.right ?? viewportRight),
      );
      const topLimit = Math.max(0, viewportY, paneRect?.top ?? 0);
      const bottomLimit = Math.min(viewportBottom, paneRect?.bottom ?? viewportBottom);
      if (visual && (right <= left || bottomLimit <= topLimit)) {
        setPlacement(undefined);
        return;
      }

      const width = Math.max(0, Math.min(PANEL_MAX_WIDTH, right - left - 2 * MARGIN));
      const start =
        win.getComputedStyle(row).direction === 'rtl' ? anchor.right - width : anchor.left;
      const x = Math.max(left + MARGIN, Math.min(start, right - MARGIN - width));
      const top = topLimit + MARGIN;
      const bottom = Math.max(top, bottomLimit - MARGIN);
      const belowStart = Math.max(top, Math.min(anchor.bottom + GAP, bottom));
      const aboveEnd = Math.max(top, Math.min(anchor.top - GAP, bottom));
      const below = bottom - belowStart;
      const aboveRoom = aboveEnd - top;
      const above = below < PANEL_BELOW_FLOOR && aboveRoom > below;
      const edge = above ? viewportHeight - aboveEnd : belowStart;
      const height = above ? aboveRoom : below;
      setPlacement((previous) =>
        previous?.x === x &&
        previous.edge === edge &&
        previous.width === width &&
        previous.height === height &&
        previous.above === above
          ? previous
          : { x, edge, width, height, above },
      );
    };

    place();
    const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(place);
    observer?.observe(row);
    observer?.observe(trigger);
    if (pane !== null) {
      observer?.observe(pane);
    }

    const scroll = (event: Event) => {
      if (
        event.target === doc ||
        (event.target instanceof Node && event.target.contains(trigger))
      ) {
        place();
      }
    };

    win.addEventListener('resize', place);
    win.addEventListener('scroll', scroll, true);
    visual?.addEventListener('resize', place);
    visual?.addEventListener('scroll', place);
    return () => {
      fadeOut(element);
      observer?.disconnect();
      win.removeEventListener('resize', place);
      win.removeEventListener('scroll', scroll, true);
      visual?.removeEventListener('resize', place);
      visual?.removeEventListener('scroll', place);
    };
  }, [panel, add]);
  return placement;
}

/** Re-renders the summaries so each guarded selection read sees the current policy, and reports a rejection once it is committed. */
export function useSelectionRefresh(): RefreshSelections {
  'use no memo';
  const [, redrawSelections] = useReducer((revision: number) => revision + 1, 0);
  const pendingWithheld = useRef<Set<() => void> | undefined>(undefined);
  const refreshSelections = useCallback<RefreshSelections>((onWithheld) => {
    if (onWithheld !== undefined) {
      // An entry event can observe a rejection that the ensuing render doesn't repeat.
      (pendingWithheld.current ??= new Set()).add(onWithheld);
    }

    redrawSelections();
  }, []);
  useLayoutEffect(() => {
    const pending = pendingWithheld.current;
    pendingWithheld.current = undefined;
    if (pending !== undefined) {
      for (const onWithheld of pending) {
        onWithheld();
      }
    }
  });
  return refreshSelections;
}

/** The catalog by ID, the pinned set, the toolbar order (pins, then active fields) and the active fields alone. */
export function useFilterModel(
  fields: readonly ListFilterBarField[],
  pinned: readonly string[],
  appliedOrder: readonly string[] | undefined,
) {
  return useMemo(() => {
    const byId = new Map(fields.map((field) => [field.id, field]));
    const pins = new Set(pinned.filter((id) => byId.has(id)));
    // Use the same pinned prefix and active-only suffix live and after remount.
    const slots = new Set(pins);
    const active = new Set<string>();
    if (appliedOrder !== undefined) {
      for (const id of appliedOrder) {
        if (byId.get(id)?.readSelection !== undefined) {
          slots.add(id);
          active.add(id);
        }
      }
    }

    for (const field of fields) {
      if (field.readSelection !== undefined) {
        slots.add(field.id);
        active.add(field.id);
      }
    }

    return {
      byId,
      pins,
      order: Array.from(slots),
      applied: active.size,
      active: Array.from(active),
    };
  }, [fields, pinned, appliedOrder]);
}

function FacetTrigger({
  field,
  panelId,
  expanded,
  pending,
  refreshSelections,
  onOpen,
  onRemove,
}: {
  readonly pending: boolean;
  readonly field: ListFilterBarField;
  readonly panelId: string | undefined;
  readonly expanded: boolean;
  readonly refreshSelections: RefreshSelections;
  readonly onOpen: (trigger: HTMLButtonElement, id: string, toggle?: boolean) => void;
  readonly onRemove: (id: string) => void;
}) {
  const { id } = field;
  const { selection, description, descriptionId, card, recheck } = useFieldSummary(
    field,
    true,
    refreshSelections,
    panelId,
  );
  return (
    <button
      data-ov-card-binding={card['data-ov-card-binding']}
      type="button"
      tabIndex={0}
      className={`${commandStyles.root} ${styles.facet}`}
      data-ov-size="compact"
      data-ov-filter-field={id}
      data-ov-applied={selection !== undefined ? '' : undefined}
      aria-describedby={descriptionId}
      aria-haspopup="dialog"
      aria-expanded={expanded}
      aria-controls={panelId}
      aria-disabled={pending ? 'true' : undefined}
      onFocusCapture={recheck}
      onPointerEnter={recheck}
      onClick={(event) => {
        onOpen(event.currentTarget, id, true);
      }}
      onKeyDown={(event) => {
        if (!plainKey(event)) {
          return;
        }

        if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
          event.preventDefault();
          onOpen(event.currentTarget, id);
        } else if (event.key === 'Delete' && selection !== undefined && !pending) {
          event.preventDefault();
          event.stopPropagation();
          if (!event.repeat) {
            onRemove(id);
          }
        }
      }}
    >
      <FieldFace field={field} selection={selection} />
      <Icon name="chevron-down" size={12} />
      {descriptionId === undefined ? null : (
        <span id={descriptionId} hidden>
          {description}
        </span>
      )}
    </button>
  );
}

export function FilterSection({
  pinTarget = 'toolbar',
  field,
  panelId,
  pinned,
  expanded,
  refreshSelections,
  onToggle,
  onPin,
  onRemove,
  renderEditor,
}: {
  readonly pinTarget?: 'toolbar' | 'quick';
  readonly field: ListFilterBarField;
  readonly panelId: string;
  readonly pinned: boolean;
  readonly expanded: boolean;
  readonly refreshSelections: RefreshSelections;
  readonly onToggle: () => void;
  readonly onPin: () => void;
  readonly onRemove: (id: string) => void;
  readonly renderEditor: ListFilterBarProps['renderEditor'];
}) {
  const heading = useRef<HTMLButtonElement>(null);
  const bodyId = useId();
  const { id, label } = field;
  const { selection, description, descriptionId, card, recheck } = useFieldSummary(
    field,
    !expanded,
    refreshSelections,
    panelId,
  );
  const target = pinTarget === 'quick' ? 'quick filters' : 'toolbar';
  const pin = pinned ? `Unpin ${label} from ${target}` : `Pin ${label} to ${target}`;
  const remove = `Remove ${label} filter`;
  return (
    <div className={styles.section} data-ov-expanded={expanded ? '' : undefined}>
      <div className={styles.sectionHead}>
        <button
          data-ov-card-binding={card['data-ov-card-binding']}
          ref={heading}
          type="button"
          tabIndex={0}
          className={`${commandStyles.root} ${styles.sectionToggle}`}
          data-ov-variant="ghost"
          data-ov-size="row"
          data-ov-filter-section={id}
          aria-describedby={descriptionId}
          aria-expanded={expanded}
          aria-controls={expanded ? bodyId : undefined}
          onFocusCapture={recheck}
          onPointerEnter={recheck}
          onClick={onToggle}
        >
          <Icon name={expanded ? 'chevron-down' : 'chevron-right'} size={12} />
          <FieldFace field={field} selection={selection} />
          {descriptionId === undefined ? null : (
            <span id={descriptionId} hidden>
              {description}
            </span>
          )}
        </button>
        <IconButton
          data-ov-tip={pin}
          data-ov-section-pin=""
          data-ov-pinned={pinned ? '' : undefined}
          icon="pin"
          label={pin}
          size="row"
          variant="ghost"
          onClick={onPin}
        />
        {selection === undefined ? null : (
          <IconButton
            data-ov-tip={remove}
            icon="close"
            label={remove}
            size="row"
            variant="ghost"
            onClick={() => {
              heading.current?.focus({ preventScroll: true });
              onRemove(id);
            }}
          />
        )}
      </div>
      {expanded ? (
        <div id={bodyId} className={styles.editor}>
          {field.description === undefined ? null : (
            <p className={styles.editorDescription}>{field.description}</p>
          )}
          {renderEditor(id)}
        </div>
      ) : null}
    </div>
  );
}

function FilterPanel({
  id,
  add,
  facets,
  state,
  fields,
  byId,
  primary,
  pinned,
  message,
  refreshSelections,
  onQuery,
  onToggle,
  onPin,
  onRemove,
  onDismiss,
  renderEditor,
}: {
  readonly id: string;
  readonly add: ElementRef<HTMLButtonElement>;
  readonly facets: ElementRef<HTMLDivElement>;
  readonly state: PanelState;
  readonly fields: readonly ListFilterBarField[];
  readonly byId: ReadonlyMap<string, ListFilterBarField>;
  readonly primary: string | undefined;
  readonly pinned: ReadonlySet<string>;
  readonly message: string | undefined;
  readonly refreshSelections: RefreshSelections;
  readonly onQuery: (query: string) => void;
  readonly onToggle: (id: string, focus: string | null) => void;
  readonly onPin: (id: string) => void;
  readonly onRemove: (id: string) => void;
  readonly onDismiss: (restore: boolean) => void;
  readonly renderEditor: ListFilterBarProps['renderEditor'];
}) {
  'use no memo';
  // Section summaries read policy on each panel render, even when field props are unchanged.
  const panel = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLDivElement>(null);
  const catalog = useRef<HTMLDivElement>(null);
  const { query, expanded, focus } = state;
  const needle = query.trim().toLowerCase();
  const preferred = primary === undefined ? undefined : byId.get(primary);
  const matches = useMemo(
    () => matchingFields(fields, needle, preferred),
    [fields, needle, preferred],
  );
  const choices = useMemo(() => {
    if (expanded.size === 0) {
      return matches;
    }

    const ordered: ListFilterBarField[] = [];
    // Open editors occupy neighboring cells while the finder retains its own ranking.
    for (const id of expanded) {
      const field = byId.get(id);
      if (field !== undefined) {
        ordered.push(field);
      }
    }

    for (const field of matches) {
      if (!expanded.has(field.id)) {
        ordered.push(field);
      }
    }

    return ordered;
  }, [matches, byId, expanded]);

  const placement = usePanelPlacement(panel, add);
  const placed = placement !== undefined;
  useLayoutEffect(() => {
    if (placed) {
      const list = catalog.current!;
      const heading = focus.id === null ? undefined : headingFor(list, focus.id);
      if (heading === undefined) {
        if (search.current) {
          focusSearch(search.current);
        }
      } else {
        focusHeading(list, heading);
      }
    }
  }, [placed, focus]);

  useLayoutEffect(() => {
    const element = panel.current!;
    const doc = element.ownerDocument;
    const away = ({ target }: Event) => {
      if (
        target instanceof Node &&
        (element.contains(target) || add.current?.contains(target) === true)
      ) {
        return;
      }

      if (target instanceof Element) {
        if (
          facets.current?.contains(target) === true &&
          target.closest('button[data-ov-filter-field]') !== null
        ) {
          return;
        }

        const card = target.closest('[data-ov-part="hover-card"]');
        if (
          card
            ?.querySelector('[data-ov-filter-preview]')
            ?.getAttribute('data-ov-filter-preview') === id
        ) {
          return;
        }
      }

      onDismiss(false);
    };

    doc.addEventListener('pointerdown', away, true);
    doc.addEventListener('focusin', away);
    return () => {
      doc.removeEventListener('pointerdown', away, true);
      doc.removeEventListener('focusin', away);
    };
  }, [add, facets, id, onDismiss]);

  const navigate = (event: KeyboardEvent<HTMLDivElement>) => {
    if (!plainKey(event)) {
      return;
    }

    const { key, target } = event;
    const arrow = key === 'ArrowDown' || key === 'ArrowUp';
    if (!arrow && key !== 'Enter' && key !== 'Home' && key !== 'End') {
      return;
    }

    const fromSearch = target === search.current?.querySelector('input');
    const list = catalog.current!;
    if (fromSearch && (arrow || key === 'Enter')) {
      event.preventDefault();
      if (matches.length > 0 && (arrow || !event.repeat)) {
        const index = key === 'ArrowUp' ? matches.length - 1 : 0;
        const { id } = matches.at(index)!;
        if (key === 'Enter' && !expanded.has(id)) {
          onToggle(id, id);
        } else {
          focusHeading(list, headingFor(list, id)!);
        }
      }
    } else if (
      target instanceof HTMLButtonElement &&
      target.matches(SECTION) &&
      (arrow || key === 'Home' || key === 'End')
    ) {
      event.preventDefault();
      const headings = Array.from(list.querySelectorAll<HTMLButtonElement>(SECTION));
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
      ref={panel}
      id={id}
      role="dialog"
      tabIndex={-1}
      aria-label="Filter fields"
      className={styles.panel}
      data-ov-area="floating"
      popover={
        typeof HTMLElement !== 'undefined' &&
        typeof HTMLElement.prototype.showPopover === 'function'
          ? 'manual'
          : undefined
      }
      data-ov-part="filter-panel"
      data-ov-side={placement === undefined ? undefined : placement.above ? 'top' : 'bottom'}
      style={{
        '--_x': placement === undefined ? undefined : `${placement.x}px`,
        '--_edge': placement === undefined ? undefined : `${placement.edge}px`,
        '--_width': placement === undefined ? undefined : `${placement.width}px`,
        '--_height': placement === undefined ? undefined : `${placement.height}px`,
      }}
      onKeyDown={navigate}
      onKeyDownCapture={(event) => {
        if (event.key === 'Escape' && plainKey(event)) {
          event.preventDefault();
          event.stopPropagation();
          onDismiss(true);
        }
      }}
    >
      <div className={styles.panelHead}>
        <div ref={search} className={styles.panelSearch}>
          <SearchField
            label={SEARCH}
            value={query}
            onValueChange={(next) => {
              onQuery(next);
              catalog.current!.scrollTop = 0;
            }}
          />
        </div>
        <IconButton
          data-ov-tip={CLOSE}
          icon="close"
          label={CLOSE}
          variant="ghost"
          onClick={() => {
            onDismiss(true);
          }}
        />
      </div>
      {message === undefined ? null : (
        <p className={styles.panelMessage} role="alert">
          {message}
        </p>
      )}
      <div ref={catalog} className={styles.catalog}>
        {matches.length === 0 ? (
          <p className={styles.empty} role="status">
            No matching filter fields
          </p>
        ) : null}
        {choices.map((field) => (
          <FilterSection
            key={field.id}
            field={field}
            panelId={id}
            pinned={pinned.has(field.id)}
            expanded={expanded.has(field.id)}
            refreshSelections={refreshSelections}
            onToggle={() => {
              onToggle(field.id, matches.includes(field) ? field.id : null);
            }}
            onPin={() => {
              onPin(field.id);
            }}
            onRemove={onRemove}
            renderEditor={renderEditor}
          />
        ))}
      </div>
    </div>
  );
}

/**
 * One search lane and one nonmodal panel for any number of independently expanded filters.
 * @category Filters
 */
export function ListFilterBar(props: ListFilterBarProps) {
  'use no memo';
  // Re-render the triggers so each guarded selection read sees the current policy.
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
    panelMessage,
    pending: ownPending,
    end,
  } = props;
  const unavailable = usePending(ownPending);
  const root = useRef<HTMLDivElement>(null);
  const literal = useRef<HTMLDivElement>(null);
  const facets = useRef<HTMLDivElement>(null);
  const unit = useRef<HTMLSpanElement>(null);
  const add = useRef<HTMLButtonElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  const focusedFacet = useRef<string | null>(null);
  const panelId = useId();
  const statusId = useId();
  const [panel, setPanel] = useState<PanelState | null>(null);
  const refreshSelections = useSelectionRefresh();
  const capacity = useCapacity(facets, unit);
  const { byId, pins, order, applied } = useFilterModel(fields, pinned, appliedOrder);
  const visible = useMemo(
    () => (order.length <= capacity ? order : order.slice(0, capacity)),
    [order, capacity],
  );
  useLayoutEffect(() => {
    const focused = focusedFacet.current;
    const doc = root.current!.ownerDocument;
    if (focused !== null && !visible.includes(focused) && doc.activeElement === doc.body) {
      add.current?.focus({ preventScroll: true });
    }
  }, [visible]);

  const dismiss = useCallback((restore: boolean) => {
    const target = opener.current;
    opener.current = null;
    setPanel(null);
    if (restore) {
      (target?.isConnected ? target : add.current)?.focus({ preventScroll: true });
    }
  }, []);
  // A panel that is open when the collection starts loading goes with it: its editors and removal controls are not available. State adjusted while rendering, as React documents for state that follows what it is given.
  if (unavailable && panel !== null) {
    setPanel(null);
  }

  const openFrom = (trigger: HTMLButtonElement, id: string | null, toggle = false) => {
    if (unavailable) {
      return;
    }

    opener.current = trigger;
    setPanel((previous) => {
      const expanded = previous?.expanded ?? new Set<string>();
      return {
        query: id === null ? (previous?.query ?? '') : '',
        expanded: id === null ? expanded : expansion(expanded, id, toggle),
        focus: { id },
      };
    });
  };

  return (
    <div
      {...dataAttributes(props)}
      ref={root}
      className={styles.root}
      role="group"
      aria-label={label}
      data-ov-part="list-filter-bar"
      onFocusCapture={(event) => {
        focusedFacet.current = event.target.getAttribute('data-ov-filter-field');
      }}
      onBlurCapture={(event) => {
        if (event.relatedTarget !== null && !event.currentTarget.contains(event.relatedTarget)) {
          focusedFacet.current = null;
        }
      }}
      onKeyDown={(event) => {
        if (panel !== null && event.key === 'Escape' && plainKey(event)) {
          event.preventDefault();
          event.stopPropagation();
          dismiss(true);
        }
      }}
    >
      <div ref={literal} className={styles.search} data-ov-search-lane="">
        {search}
      </div>
      <button
        data-ov-tip={ADD}
        ref={add}
        type="button"
        tabIndex={0}
        className={`${commandStyles.root} ${styles.add}`}
        data-ov-part="add-filter"
        data-ov-variant="ghost"
        data-ov-size="compact"
        data-ov-applied={applied > 0 ? '' : undefined}
        aria-label={ADD}
        aria-describedby={applied > 0 ? statusId : undefined}
        aria-haspopup="dialog"
        aria-expanded={panel !== null}
        aria-controls={panel !== null ? panelId : undefined}
        aria-disabled={unavailable ? 'true' : undefined}
        onClick={(event) => {
          if (unavailable) {
            return;
          }

          if (panel === null) {
            openFrom(event.currentTarget, null);
          } else {
            dismiss(false);
            event.currentTarget.focus({ preventScroll: true });
          }
        }}
        onKeyDown={(event) => {
          if (plainKey(event) && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
            event.preventDefault();
            openFrom(event.currentTarget, null);
          }
        }}
      >
        <Icon name="list-filter" />
        <span className={styles.addText}>Filter</span>
      </button>
      {end === undefined || end === null ? null : (
        <div className={styles.end} data-ov-end="">
          {end}
        </div>
      )}
      <div ref={facets} className={styles.facets}>
        {visible.map((id) => (
          <FacetTrigger
            key={id}
            field={byId.get(id)!}
            panelId={panel !== null ? panelId : undefined}
            expanded={panel?.expanded.has(id) === true}
            pending={unavailable}
            refreshSelections={refreshSelections}
            onOpen={openFrom}
            onRemove={(id) => {
              if (!unavailable) {
                onRemoveField(id);
              }
            }}
          />
        ))}
        <span ref={unit} className={styles.unit} aria-hidden="true" />
      </div>
      <div className={styles.clearSlot}>
        {applied === 0 ? null : (
          <IconButton
            data-ov-tip={CLEAR}
            icon="filter-x"
            label={CLEAR}
            variant="ghost"
            onClick={() => {
              if (unavailable) {
                return;
              }

              dismiss(false);
              onClear();
              if (literal.current) {
                focusSearch(literal.current);
              }
            }}
          />
        )}
      </div>
      {applied === 0 ? null : (
        <span
          id={statusId}
          hidden
        >{`${applied} active ${applied === 1 ? 'filter' : 'filters'}`}</span>
      )}
      {panel === null ? null : (
        <FilterPanel
          id={panelId}
          add={add}
          facets={facets}
          state={panel}
          fields={fields}
          byId={byId}
          primary={primary}
          pinned={pins}
          message={panelMessage}
          refreshSelections={refreshSelections}
          onQuery={(query) => {
            setPanel((previous) => (previous === null ? previous : { ...previous, query }));
          }}
          onToggle={(id, focus) => {
            setPanel((previous) =>
              previous === null
                ? previous
                : {
                    ...previous,
                    expanded: expansion(previous.expanded, id, true),
                    focus: { id: focus },
                  },
            );
          }}
          onPin={(id) => {
            onPinnedChange(pins.has(id) ? pinned.filter((entry) => entry !== id) : [...pinned, id]);
          }}
          onRemove={onRemoveField}
          onDismiss={dismiss}
          renderEditor={renderEditor}
        />
      )}
    </div>
  );
}
