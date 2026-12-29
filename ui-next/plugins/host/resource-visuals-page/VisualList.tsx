import {
  Chip,
  DataTable,
  EmptyState,
  KindTile,
  SearchField,
  type DataTableColumn,
  type DataTableNest,
} from '@omniviewdev/kit';
import {
  useContext,
  useLayoutEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type RefObject,
} from 'react';
import { DraftsContext } from './drafts';
import { FRAMES, useFocusPlace } from './focus';
import { foldable, isOn, isOverridden, tileOf, type Item, type OwnItem, type Row } from './items';
import { Marked } from './Marked';
import styles from './ResourceVisualsPage.module.css';

// The visuals of what the navigation chose, by kind of rule and by family.

/** A registry's host, which every path of it has. */
const HOST = /^[\w-]+(?:\.[\w-]+)+(?::\d+)?\//u;

/** A path that gives way at its start: its end tells it from its siblings. */
function Path({ text }: { readonly text: string }) {
  return (
    <span className={styles.path} data-ov-clip="" data-ov-tip={text}>
      <bdi dir="ltr">
        <Marked text={text} />
      </bdi>
    </span>
  );
}

const nameOf = (row: Row): string => (row.kind === 'item' ? row.item.name : row.name);
const ruleOf = (row: Row): string =>
  row.kind === 'item' ? (row.item.what[0] ?? '').replace(HOST, '') : '';

/** What the draft of an entry would draw. Only the cells of that entry are drawn again for it. */
function useDrafted(item: Item): Item['shown'] {
  const drafts = useContext(DraftsContext);
  return useSyncExternalStore(drafts.subscribe, () => drafts.tileOf(item.key));
}

function Name({ item }: { readonly item: Item }) {
  const drafted = useDrafted(item);
  const drafts = useContext(DraftsContext);
  const name = useSyncExternalStore(drafts.subscribe, () => drafts.nameOf(item.key));
  return (
    <span className={styles.name} data-off={isOn(item) ? undefined : ''}>
      <KindTile icon="box" size={20} visual={drafted ?? item.shown} />
      <span className={styles.clip} data-ov-clip="">
        <Marked text={name === undefined || name === '' ? item.name : name} />
      </span>
      {drafted === undefined ? null : (
        <span className={styles.dot} role="img" aria-label="Not saved" data-ov-tip="Not saved" />
      )}
    </span>
  );
}

/** The pack's own visual, where the person's stands over it. */
function Replaced({ item }: { readonly item: Exclude<Item, OwnItem> }) {
  const drafted = useDrafted(item);
  return drafted === undefined && !isOverridden(item) ? null : (
    <span className={styles.replaces} data-ov-tip={item.pack.name}>
      <KindTile
        icon="box"
        size={20}
        visual={tileOf(item.base)}
        visualLabel={`Visual of ${item.pack.name}`}
      />
    </span>
  );
}

const COLUMNS: ReadonlyArray<DataTableColumn<Row>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    lead: 28,
    trail: 14,
    text: nameOf,
    cell: (row) =>
      row.kind === 'item' ? (
        <Name item={row.item} />
      ) : (
        <span className={styles.name} data-heading={row.kind === 'group' ? '' : undefined}>
          <span className={styles.clip} data-ov-clip="">
            {row.name}
          </span>
          <span className={styles.count}>{row.count.toLocaleString('en-US')}</span>
        </span>
      ),
  },
  {
    id: 'rule',
    header: 'Rule',
    // The name takes its width first, and this what is left.
    fit: 'flex',
    trail: 28,
    text: (row) => [{ text: ruleOf(row), font: 'mono' }],
    keepEnd: () => 7,
    cell: (row) =>
      row.kind === 'item' && row.item.what.length > 0 ? (
        <span className={styles.what}>
          <Path text={ruleOf(row)} />
          {row.item.what.length > 1 ? <span>{`+${String(row.item.what.length - 1)}`}</span> : null}
        </span>
      ) : null,
  },
  {
    id: 'matches',
    header: 'Matches',
    fit: 'fixed',
    width: 72,
    align: 'end',
    cell: (row) =>
      row.kind === 'item' ? (
        <span className={styles.number} data-none={(row.item.matches ?? 0) === 0 ? '' : undefined}>
          {row.item.matches ?? '\u2014'}
        </span>
      ) : null,
  },
  {
    id: 'replaces',
    header: 'Replaces',
    fit: 'fixed',
    width: 80,
    cell: (row) =>
      row.kind === 'item' && row.item.kind !== 'own' ? <Replaced item={row.item} /> : null,
  },
];

const keyOf = (row: Row): string => row.id;
const childrenOf = (row: Row): readonly Row[] | undefined => row.children;

export type Filters = { readonly used: boolean; readonly overridden: boolean };

export function VisualList({
  rows,
  selected,
  query,
  shown,
  counts,
  filters,
  offset,
  onQuery,
  onFilters,
  onSelect,
  onOpen,
}: {
  readonly rows: readonly Row[];
  readonly selected: string | undefined;
  readonly query: string;
  /** How many entries are listed. */
  readonly shown: number;
  readonly counts: { readonly used: number; readonly overridden: number };
  readonly filters: Filters;
  /** How far it was scrolled when an entry took its place, for when it comes back. */
  readonly offset: RefObject<number>;
  readonly onQuery: (query: string) => void;
  readonly onFilters: (filters: Filters) => void;
  /** The focus or a press came to an entry. */
  readonly onSelect: (key: string) => void;
  /** An entry was pressed: where there is no room beside the list it is shown in its place. */
  readonly onOpen: (key: string) => void;
}) {
  const [shut, setShut] = useState<ReadonlySet<string>>(new Set());
  const nest = useMemo((): DataTableNest<Row> => {
    const all = foldable(rows);
    return {
      children: childrenOf,
      open: new Set(all.filter((key) => !shut.has(key))),
      onOpenChange: (open) => {
        setShut((before) => {
          const next = new Set(before);
          for (const key of all) {
            if (open.has(key)) {
              next.delete(key);
            } else {
              next.add(key);
            }
          }

          return next;
        });
      },
    };
  }, [rows, shut]);
  const table = useFocusPlace<HTMLDivElement>('list', '[aria-current="true"]');
  useLayoutEffect(() => {
    const scroller = table.current?.querySelector('[role="region"]');
    if (scroller == null) {
      return undefined;
    }

    // The rows are drawn once the table knows its height, and there is nothing to scroll before.
    const { current: wanted } = offset;
    let [frame, left] = [0, FRAMES];
    const restore = (): void => {
      scroller.scrollTop = wanted;
      if (scroller.scrollTop < wanted && left > 0) {
        left -= 1;
        frame = requestAnimationFrame(restore);
      }
    };
    restore();
    return () => {
      cancelAnimationFrame(frame);
      offset.current = scroller.scrollTop;
    };
  }, [table, offset]);
  return (
    <>
      <div className={styles.bar}>
        <div className={styles.search}>
          <SearchField
            label="Search"
            value={query}
            count={query === '' ? undefined : String(shown)}
            onValueChange={onQuery}
          />
        </div>
        <Chip
          pressed={filters.used}
          count={counts.used}
          onClick={() => {
            onFilters({ ...filters, used: !filters.used });
          }}
        >
          In use
        </Chip>
        <Chip
          pressed={filters.overridden}
          count={counts.overridden}
          onClick={() => {
            onFilters({ ...filters, overridden: !filters.overridden });
          }}
        >
          Overridden
        </Chip>
      </div>
      <div ref={table} className={styles.table} tabIndex={-1}>
        {rows.length === 0 ? (
          <EmptyState icon="search" title="No visuals" />
        ) : (
          <DataTable
            label="Visuals"
            rows={rows}
            nest={nest}
            getRowKey={keyOf}
            columns={COLUMNS}
            rowGlyph={20}
            rowsAreImmutable
            current={selected}
            onRowFocus={(row) => {
              if (row?.kind === 'item') {
                onSelect(row.id);
              }
            }}
            onRowActivate={(row) => {
              if (row.kind === 'item') {
                onOpen(row.id);
              }
            }}
          />
        )}
      </div>
    </>
  );
}
