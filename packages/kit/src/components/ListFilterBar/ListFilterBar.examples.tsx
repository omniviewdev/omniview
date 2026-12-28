import {
  Button,
  Checkbox,
  DataView,
  ListFilterBar,
  ListFilterInspector,
  SearchField,
  type DataTableColumn,
  type FacetVisual,
  type ListFilterBarField,
  type ListFilterBarProps,
} from '@omniviewdev/kit';
import { useState, type ReactNode } from 'react';
import styles from './ListFilterBar.examples.module.css';

const ITEMS = [
  { key: 'core-api', state: 'running', node: 'worker-01', zone: 'east' },
  { key: 'core-cache', state: 'failed', node: 'worker-01', zone: 'east' },
  { key: 'jobs-api', state: 'running', node: 'worker-02', zone: 'west' },
  { key: 'jobs-index', state: 'failed', node: 'worker-02', zone: 'west' },
];
type Item = (typeof ITEMS)[number];
const COLUMNS: ReadonlyArray<DataTableColumn<Item>> = [
  { id: 'key', header: 'Name', fit: 'id', cell: (item) => item.key },
  { id: 'node', header: 'Node', fit: 'fixed', width: 104, cell: (item) => item.node },
  { id: 'zone', header: 'Zone', fit: 'fixed', width: 80, cell: (item) => item.zone },
];
const STATES: Readonly<
  Partial<Record<string, { readonly label: string; readonly visual: FacetVisual }>>
> = {
  running: { label: 'Running', visual: { role: 'running' } },
  failed: { label: 'Failed', visual: { role: 'error' } },
  pending: { label: 'Pending', visual: { role: 'progress', queued: true } },
};
const STATE_VALUES = Object.keys(STATES);
const NO_VALUES: readonly string[] = [];
const CATALOG = [
  {
    id: 'state',
    label: 'State',
    aliases: ['status'],
    description: 'The current state of each item.',
  },
  {
    id: 'node',
    label: 'Node',
    aliases: ['worker'],
    visual: { icon: 'server', tone: 'blue' },
    description: 'The node that runs each item. You can enter an exact name.',
  },
  { id: 'zone', label: 'Zone', aliases: ['location'] },
] as const satisfies readonly ListFilterBarField[];
type Field = (typeof CATALOG)[number];
type Applied = Readonly<Partial<Record<Field['id'], readonly string[]>>>;

function includesItem(item: Item, text: string, applied: Applied, except?: Field['id']): boolean {
  return (
    item.key.includes(text) &&
    CATALOG.every(({ id }) => {
      const selected = applied[id];
      return (
        id === except ||
        selected === undefined ||
        selected.length === 0 ||
        selected.includes(item[id])
      );
    })
  );
}

function Editor({
  field,
  text,
  applied,
  partial,
  onChange,
}: {
  readonly field: Field;
  readonly text: string;
  readonly applied: Applied;
  readonly partial: boolean;
  readonly onChange: (values: readonly string[]) => void;
}) {
  const [draft, setDraft] = useState('');
  const { id, label } = field;
  const selected = applied[id] ?? NO_VALUES;
  const labels = id === 'state' ? STATES : undefined;
  const values = new Set(id === 'state' ? STATE_VALUES : selected);
  const counts = new Map<string, number>();
  const needle = draft.trim().toLowerCase();
  for (const item of ITEMS) {
    if (!includesItem(item, text, applied, id)) {
      continue;
    }

    const value = item[id];
    counts.set(value, (counts.get(value) ?? 0) + 1);
    if (value.includes(needle)) {
      values.add(value);
    }
  }

  const exact = id === 'node' && needle !== '' && !values.has(draft);
  const useExact = () => {
    if (exact) {
      onChange([...selected, draft]);
      setDraft('');
    }
  };

  return (
    <div className={styles.choices}>
      {id === 'node' ? (
        <SearchField
          label={`Search ${label.toLowerCase()} values`}
          value={draft}
          onValueChange={setDraft}
          onSubmit={useExact}
        />
      ) : null}
      {Array.from(values, (value) => (
        <div key={value} className={styles.choice}>
          <Checkbox
            label={labels?.[value]?.label ?? value}
            checked={selected.includes(value)}
            onCheckedChange={(checked) => {
              onChange(
                checked ? [...selected, value] : selected.filter((entry) => entry !== value),
              );
            }}
          />
          <span className={styles.choiceCount}>
            {counts.get(value) ?? 0}
            {partial ? ' loaded' : ''}
          </span>
        </div>
      ))}
      {values.size === 0 ? <span role="status">No suggested values</span> : null}
      {exact ? <Button size="compact" onClick={useExact}>{`Use “${draft}”`}</Button> : null}
    </div>
  );
}

function Collection({
  initial = {},
  narrow = false,
  partial = false,
  loading = false,
  end,
  docked = false,
  startOpen = false,
}: {
  readonly docked?: boolean;
  readonly startOpen?: boolean;
  readonly end?: ReactNode;
  readonly loading?: boolean;
  readonly initial?: Applied;
  readonly narrow?: boolean;
  readonly partial?: boolean;
}) {
  const [search, setSearch] = useState('');
  const [applied, setApplied] = useState<Applied>(initial);
  const [container, setContainer] = useState<HTMLElement | null>(null);
  const [open, setOpen] = useState(startOpen);
  const [pinned, setPinned] = useState<readonly string[]>(['state', 'node']);
  const text = search.trim().toLowerCase();
  const rows = ITEMS.filter((item) => includesItem(item, text, applied));

  const shared = {
    label: 'Search and filter items',
    search: <SearchField label="Search items" value={search} onValueChange={setSearch} />,
    fields: CATALOG.map((field): ListFilterBarField => {
      const labels = field.id === 'state' ? STATES : undefined;
      const values = applied[field.id];
      if (values === undefined || values.length === 0) {
        return field;
      }

      const operands = values.map((value) => labels?.[value] ?? { label: value });
      return { ...field, readSelection: () => ({ rules: [{ op: 'anyOf', values: operands }] }) };
    }),
    pinned,
    onPinnedChange: setPinned,
    renderEditor: (id: string) => {
      const field = CATALOG.find((entry) => entry.id === id)!;
      return (
        <Editor
          field={field}
          text={text}
          applied={applied}
          partial={partial}
          onChange={(values) => {
            setApplied((previous) => ({ ...previous, [id]: values }));
          }}
        />
      );
    },
    onRemoveField: (id: string) => {
      setApplied((previous) => ({ ...previous, [id]: NO_VALUES }));
    },
    onClear: () => {
      setApplied({});
      setSearch('');
    },
    end,
  } satisfies ListFilterBarProps;

  const view = (
    <div className={styles.pane} data-narrow={narrow ? '' : undefined}>
      <DataView
        label="Items"
        toolbarLayout="compact"
        toolbar={
          docked ? (
            <ListFilterInspector
              label={shared.label}
              search={shared.search}
              fields={shared.fields}
              pinned={shared.pinned}
              onPinnedChange={shared.onPinnedChange}
              renderEditor={shared.renderEditor}
              onRemoveField={shared.onRemoveField}
              onClear={shared.onClear}
              end={shared.end}
              container={container}
              open={open}
              onOpen={() => {
                setOpen(true);
              }}
              onClose={() => {
                setOpen(false);
              }}
              summary={`${rows.length} of ${ITEMS.length} items`}
            />
          ) : (
            <ListFilterBar
              label={shared.label}
              search={shared.search}
              fields={shared.fields}
              pinned={shared.pinned}
              onPinnedChange={shared.onPinnedChange}
              renderEditor={shared.renderEditor}
              onRemoveField={shared.onRemoveField}
              onClear={shared.onClear}
              end={shared.end}
            />
          )
        }
        table={{ rows, columns: COLUMNS, getRowKey: (item) => item.key }}
        state={
          loading
            ? { kind: 'loading' }
            : rows.length !== 0
              ? { kind: 'ready' }
              : { kind: 'no-match', title: partial ? 'No matches among loaded items' : undefined }
        }
        footer={{
          shown: rows.length,
          total: partial
            ? { kind: 'unknown', loaded: ITEMS.length }
            : { kind: 'exact', value: ITEMS.length },
          noun: 'item',
          plural: 'items',
        }}
      />
    </div>
  );
  return docked ? (
    <div className={styles.split}>
      {view}
      <aside
        ref={setContainer}
        className={styles.dock}
        aria-label="Filters"
        data-open={open && container !== null ? '' : undefined}
      />
    </div>
  ) : (
    view
  );
}

/** Open State and Node together, or use Filter to find Zone and pin it without applying a condition. */
export const Default = () => <Collection />;

/** Both conditions fold into Filter. Expand them there without changing the literal search. */
export const NarrowApplied = () => (
  <Collection initial={{ state: ['failed'], node: ['worker-01'] }} narrow />
);

/** Preview both selected states. Open State for loaded counts or Node to enter an exact value. */
export const LoadedOnly = () => <Collection initial={{ state: ['running', 'failed'] }} partial />;

/** The view's own controls at the end of the lane, here the Columns chooser's seat: after Filter, the pinned fields and Clear, drawn as they are in every state, and the pinned fields give way to them when the lane is short. */
export const WithEnd = () => (
  <Collection
    end={
      <Button variant="ghost" size="compact" icon="columns">
        Columns
      </Button>
    }
  />
);

/** The collection is loading: the DataView tells the bar so. Filter and the pinned fields keep their place, unavailable and still Tab stops, and open nothing; the search beside it stays editable. */
export const Pending = () => <Collection loading />;

/** The inspector docks in a pane the shell lays out. Open Filter: State and Node are quick editors, Zone is in the catalog, and several editors can stay open at once. */
export const Inspector = () => <Collection docked initial={{ state: ['failed'] }} startOpen />;

/** Closed, the lane shows only what is applied, each to edit or remove; the rest fold into +N. */
export const InspectorCollapsed = () => (
  <Collection docked initial={{ state: ['failed'], node: ['worker-01'], zone: ['east'] }} narrow />
);

/** Loading: Filter stays in place, unavailable, and the inspector does not open. */
export const InspectorPending = () => <Collection docked loading />;
