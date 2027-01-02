import { useRef, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { PendingContext } from '../../shared/pending';
import { CardGrid, type CardGridContent } from '../CardGrid';
import { CollectionFooter, type CollectionFooterProps } from '../CollectionFooter';
import { useSelectionHold } from '../CollectionFooter/selectionHold';
import { DataTable, type DataTableProps } from '../DataTable';
import type { FormAction } from '../FormActions';
import { BeforeList, Seat, Seated, useFrameSeats } from '../PageHeader/line';
import { QuickFilters, type QuickFiltersProps } from '../QuickFilters';
import { AppliedFilters, useHandOn, type DataViewApplied } from './applied';
import line from '../PageHeader/line.module.css';
import styles from './DataView.module.css';
import { CardsLoadingBody, EmptyBody, ErrorBody } from './states';

/**
 * What the body of the view shows (plan 1.4). The header, the strip, the toolbar and the footer stay in every state but one: a state changes the result
 * body, not the input frame around it (design 12 section 5). The exception is the failure that leaves no rows, which has no count to carry and draws no footer.
 *
 * - `ready`: the rows, or the cards.
 * - `loading`: the first load: the table's own header and eight placeholder rows as tall as real rows (eight blocks for cards), after 250 ms. The table is the region in this state as in every other, so nothing moves when the rows arrive.
 * - `empty`: nothing to list: the table's header (cards have none) and one line, "No <label>", with its hint and the one action that leads out of it, when there is one.
 * - `no-match`: a search or a filter hid every item: the header, one line, "No <label> match", and the count says how many there were.
 * - `error`: a failure that left nothing to show: one notice in place of the body, with one Retry when `onRetry` is given. No footer: the mock draws none, and the pane keeps the 12 px a footer-less pane keeps at its bottom, unless the caller holds a selection, which keeps its footer (and so its count and Clear selection).
 *
 * The full family of collection states (refreshing, stale, partial, failure beside rows) is step 1a.8.
 */
export type DataViewState =
  | { readonly kind: 'ready' }
  | { readonly kind: 'loading' }
  | {
      readonly kind: 'empty';
      readonly title?: string | undefined;
      readonly hint?: string | undefined;
      readonly action?: FormAction | undefined;
      readonly busy?: boolean | undefined;
    }
  | { readonly kind: 'no-match'; readonly title?: string | undefined }
  | {
      readonly kind: 'error';
      readonly title?: string | undefined;
      readonly message?: string | undefined;
      readonly onRetry?: (() => void) | undefined;
      readonly action?: FormAction | undefined;
    };

export type DataViewProps<TRow> = {
  /** The plural name of the items ("Items"). It names the view's one scroll region, and words the states: "No Items", "No Items match", "Couldn't load Items". */
  readonly label: string;
  /** The page's header, fixed above the collection: a `PageHeader`. */
  readonly header?: ReactNode;
  /**
   * A strip of counted filters before the toolbar, on its line when there is room. Their `data-*` reach the strip.
   * @deprecated Goes with 0.40. Put a `ListFilterInspector` or `ListFilterBar` in `toolbar`, or a `Select` in a `WorkspaceToolbar` there.
   */
  readonly quickFilters?: QuickFiltersProps | undefined;
  /**
   * A `WorkspaceToolbar` for search and commands. It shares the quick filters' line while there is room and goes under them when there is not. A lane that holds a search alone,
   * with at most a command, is as wide as the search (280 px). A lane with an end group (a view switch, the columns) takes the rest of the line: its controls flow from the start,
   * the end group sits at the end, and they wrap only when the pane itself is too narrow for them.
   */
  readonly toolbar?: ReactNode;
  /** `compact` gives a single responsive lane the full pane width without the default search cap. */
  readonly toolbarLayout?: 'compact' | undefined;
  /** The filters in force, as removable chips with a clear command, on a line of their own under the strip and the toolbar. */
  readonly applied?: DataViewApplied | undefined;
  /** The footer: the collection's one count, and nothing else unless it has something ambient to say (the width note, the state of the data). Not drawn while `state` is a failure with no rows, nor while `hideFooter` is set, unless `footer.selection` holds rows. */
  readonly footer: CollectionFooterProps;
  /** Withhold the footer while the collection cannot report a count. While it loads the footer is an empty lane, so the pane keeps its height. */
  readonly hideFooter?: boolean | undefined;
  /** What the body shows. Ready when absent. */
  readonly state?: DataViewState | undefined;
} & DataAttributes &
  (
    | {
        /** The table: everything `DataTable` takes but its name, which is `label`. */
        readonly table: Omit<DataTableProps<TRow>, 'label'>;
        readonly cards?: undefined;
      }
    | {
        /**
         * The cards, under the same header, strip, toolbar and footer: the items (or the groups) and the one function that draws a card from an item, as
         * `CardGrid` takes them. Switching a view from `table` to `cards` replaces the body and nothing else.
         */
        readonly cards: CardGridContent<TRow>;
        readonly table?: undefined;
      }
  );

const NO_ROWS: readonly never[] = [];

type TableOfProps<TRow> = {
  readonly label: string;
  readonly table: Omit<DataTableProps<TRow>, 'label'>;
  readonly rows: readonly TRow[];
};

/** The table with the view's name, taking each prop of the caller's explicitly (a part's props are closed: only its `data-*` pass on, to the table's region). */
function TableOf<TRow>({
  label,
  table,
  rows,
  pending = table.pending,
}: TableOfProps<TRow> & { readonly pending?: boolean | undefined }) {
  return (
    <DataTable<TRow>
      {...dataAttributes(table)}
      data-ov-collection-body={pending ? undefined : ''}
      label={label}
      rows={rows}
      nest={table.nest}
      rowKeys={table.rowKeys}
      getRowKey={table.getRowKey}
      columns={table.columns}
      layout={table.layout}
      onLayoutChange={table.onLayoutChange}
      lines={table.lines}
      sort={table.sort}
      onSortChange={table.onSortChange}
      selection={table.selection}
      onRowActivate={table.onRowActivate}
      onRowFocus={table.onRowFocus}
      rowsAreImmutable={table.rowsAreImmutable}
      initialFit={table.initialFit}
      maxHeight={table.maxHeight}
      rowMenu={table.rowMenu}
      rowMenuKey={table.rowMenuKey}
      rowMenuLabel={table.rowMenuLabel}
      rowMenuShown={table.rowMenuShown}
      rowButtons={table.rowButtons}
      pending={pending}
      pendingRows={table.pendingRows}
      current={table.current}
      rowGlyph={table.rowGlyph}
      groupStart={table.groupStart}
      onDrawnRows={table.onDrawnRows}
      handle={table.handle}
    />
  );
}

/** The card grid with the view's name, taking each prop of the caller's explicitly (see `TableOf`). */
function CardsOf<TRow>({
  label,
  cards,
}: {
  readonly label: string;
  readonly cards: CardGridContent<TRow>;
}) {
  return cards.groups === undefined ? (
    <CardGrid<TRow>
      label={label}
      getKey={cards.getKey}
      renderCard={cards.renderCard}
      level={cards.level}
      nearOnly={cards.nearOnly}
      size={cards.size}
      onDrawnItems={cards.onDrawnItems}
      items={cards.items}
    />
  ) : (
    <CardGrid<TRow>
      label={label}
      getKey={cards.getKey}
      renderCard={cards.renderCard}
      level={cards.level}
      nearOnly={cards.nearOnly}
      size={cards.size}
      onDrawnItems={cards.onDrawnItems}
      groups={cards.groups}
    />
  );
}

function CollectionEmpty<TRow>({
  label,
  state,
  table,
}: {
  readonly label: string;
  readonly state: Extract<DataViewState, { kind: 'empty' | 'no-match' }>;
  readonly table: TableOfProps<TRow>['table'] | undefined;
}) {
  const title = state.title ?? (state.kind === 'empty' ? `No ${label}` : `No ${label} match`);
  const body = (
    <EmptyBody
      title={title}
      hint={state.kind === 'empty' ? state.hint : undefined}
      action={state.kind === 'empty' ? state.action : undefined}
      busy={state.kind === 'empty' ? state.busy : undefined}
    />
  );
  return table === undefined ? (
    body
  ) : (
    <div className={styles.tableState}>
      <TableOf label={label} table={table} rows={NO_ROWS} />
      {body}
    </div>
  );
}

/**
 * One collection workspace (design 12 section 5; the mock's `H.dataView`): the page's header, the quick filters, the toolbar, the filters in force, the body (a table or cards) and the
 * footer in one pane. The header and the footer are as tall as they are, the body takes what is left and holds the one named scroll region (the table's, or
 * the body itself for cards), so the footer stays at the bottom edge of the pane whatever the rows and the state. The states are props: the frame around the
 * body never changes with them, save that a failure with no rows draws no footer and leaves the pane 12 px short of its parent's bottom. Showing cards instead
 * of the table is one prop (`cards` for `table`): the frame stays, and only the body is drawn again. Props are closed: no `className`, no `style`; `data-*`
 * passes through.
 * @category Tables & lists
 * @icon layout-dashboard
 */
export function DataView<TRow>({
  label,
  header,
  quickFilters,
  toolbar,
  toolbarLayout,
  applied,
  table,
  cards,
  footer,
  hideFooter,
  state = { kind: 'ready' },
  ...rest
}: DataViewProps<TRow>) {
  const root = useRef<HTMLDivElement>(null);
  const leave = useHandOn(root);
  const inForce = applied !== undefined && applied.items.length > 0 ? applied : undefined;
  const hasHeader =
    header != null || quickFilters !== undefined || toolbar != null || inForce !== undefined;
  // The notice has no table to be the region, and the cards are no table: the body is the region and scrolls. A table is the region in every other state, loading included.
  const region = table === undefined || state.kind === 'error';
  // A selection the caller still holds keeps the footer, in any state: it is where the selection is counted and cleared, and the failure notice is not a reason to leave it holding rows nobody can see.
  const holding = footer.selection !== undefined && footer.selection.count > 0;
  // A footer withheld because the collection cannot count yet is still a lane (without its count) while it loads, so the pane does not change height when the count arrives.
  const pendingFooter = hideFooter === true && state.kind === 'loading';
  const footless = (state.kind === 'error' || (hideFooter === true && !pendingFooter)) && !holding;
  // The footer leaves with the selection when the pane draws none, and takes its focused control with it, before it could hand the focus on: the pane does.
  const hold = useSelectionHold(root, holding, footer.selection?.onFocusLost, footless);

  // With nothing in the lane but the header, the line says the name itself.
  const alone = toolbar == null && quickFilters === undefined;
  const { seats, held } = useFrameSeats(alone);
  const lanes = (
    <>
      {quickFilters === undefined ? null : (
        <div className={styles.filters} data-ov-block="filters">
          <QuickFilters
            {...dataAttributes(quickFilters)}
            label={quickFilters.label}
            total={quickFilters.total}
            filters={quickFilters.filters}
            selected={quickFilters.selected}
            narrowed={quickFilters.narrowed}
            onSelect={quickFilters.onSelect}
          />
        </div>
      )}
      {toolbar === undefined || toolbar === null ? null : (
        <div
          className={toolbarLayout === 'compact' ? styles.compactToolbar : styles.toolbar}
          data-ov-block="toolbar"
        >
          <PendingContext value={state.kind === 'loading'}>{toolbar}</PendingContext>
        </div>
      )}
    </>
  );
  const frame = (
    <div
      {...dataAttributes(rest)}
      ref={root}
      className={styles.root}
      data-ov-state={state.kind}
      data-ov-view={table === undefined ? 'cards' : 'table'}
      data-ov-footless={footless ? '' : undefined}
      onFocus={hold.onFocus}
      onBlur={hold.onBlur}
    >
      {hasHeader ? (
        <div className={styles.header} data-ov-part="header" data-ov-line={held ? '' : undefined}>
          {header == null ? null : (
            <div className={styles.top} data-ov-block="top">
              {header}
            </div>
          )}
          {seats === null ? (
            lanes
          ) : (
            <>
              <div
                className={
                  held ? (alone ? `${line.line} ${styles.across}` : styles.lane) : styles.free
                }
                data-ov-part={held ? 'page-line' : undefined}
              >
                {held && !alone ? <BeforeList /> : null}
                <Seat seats={seats} name="start" />
                {lanes}
                <Seat seats={seats} name="facts" />
                <Seat seats={seats} name="end" />
              </div>
              <Seat seats={seats} name="lead" />
            </>
          )}
          {inForce === undefined ? null : (
            <AppliedFilters
              items={inForce.items}
              onClear={inForce.onClear}
              clearLabel={inForce.clearLabel}
              leave={leave}
            />
          )}
        </div>
      ) : null}
      <div
        className={styles.body}
        data-ov-part="body"
        data-ov-collection-body={region && state.kind !== 'loading' ? '' : undefined}
        role={region ? 'region' : undefined}
        aria-label={region ? label : undefined}
        data-ov-scroll-region={region ? '' : undefined}
        tabIndex={region ? 0 : undefined}
      >
        {/* The loading and the ready table are one element in one place, so the region, its focus and a sort button survive the arrival of the rows. */}
        {table !== undefined && (state.kind === 'ready' || state.kind === 'loading') ? (
          <TableOf
            label={label}
            table={table}
            rows={state.kind === 'loading' ? NO_ROWS : table.rows}
            pending={state.kind === 'loading' ? true : undefined}
          />
        ) : null}
        {table === undefined && state.kind === 'ready' ? (
          <CardsOf label={label} cards={cards} />
        ) : null}
        {table === undefined && state.kind === 'loading' ? (
          <CardsLoadingBody label={label} />
        ) : null}
        {state.kind === 'error' ? (
          <ErrorBody
            title={state.title ?? `Couldn't load ${label}`}
            message={state.message}
            onRetry={state.onRetry}
            action={state.action}
          />
        ) : null}
        {state.kind === 'empty' || state.kind === 'no-match' ? (
          <CollectionEmpty label={label} state={state} table={table} />
        ) : null}
      </div>
      {footless ? null : (
        <CollectionFooter
          data-ov-part="footer"
          shown={footer.shown}
          total={footer.total}
          noun={footer.noun}
          plural={footer.plural}
          withoutCount={pendingFooter ? true : footer.withoutCount}
          selection={footer.selection}
          hiddenColumns={footer.hiddenColumns}
          status={footer.status}
        />
      )}
    </div>
  );
  return seats === null ? (
    frame
  ) : (
    <Seated seats={seats} offered={header != null}>
      {frame}
    </Seated>
  );
}
