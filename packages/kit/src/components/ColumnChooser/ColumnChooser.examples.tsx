import {
  ColumnChooser,
  DataTable,
  IconButton,
  RovingGroup,
  Stack,
  type ColumnChooserColumn,
  type DataTableColumn,
  type DataTableLayout,
} from '@omniviewdev/kit';
import { useMemo, useState } from 'react';
import styles from './ColumnChooser.examples.module.css';

type Job = {
  readonly key: string;
  readonly name: string;
  readonly group: string;
  readonly state: string;
  readonly attempts: number;
  readonly created: number;
};

const STATES = ['Running', 'Pending', 'Running', 'Running', 'Failed'];
const JOBS: readonly Job[] = Array.from({ length: 10 }, (_, index) => ({
  key: `job-${String(index)}`,
  name: `render-${String((index * 7919) % 100_000)}`,
  group: `team-${String(index % 4)}`,
  state: STATES[index % STATES.length] ?? 'Running',
  attempts: index % 5 === 0 ? 0 : index % 4,
  created: 1_700_000_000_000 - index * 3_600_000,
}));
const getJobKey = (row: Job) => row.key;
const day = (time: number) => new Date(time).toISOString().slice(0, 10);

// Column lists keep their identity: they are built once, outside the component.
const name: DataTableColumn<Job> = {
  id: 'name',
  header: 'Name',
  fit: 'id',
  sortKey: (row) => row.name,
  text: (row) => row.name,
  cell: (row) => row.name,
};
const group: DataTableColumn<Job> = {
  id: 'group',
  header: 'Group',
  fit: 'flex',
  sortKey: (row) => row.group,
  text: (row) => row.group,
  cell: (row) => row.group,
};
const created: DataTableColumn<Job> = {
  id: 'created',
  header: 'Created',
  fit: 'flex',
  defaultHidden: true,
  sortKey: (row) => row.created,
  sortKind: 'number',
  text: (row) => day(row.created),
  cell: (row) => day(row.created),
};
const state: DataTableColumn<Job> = {
  id: 'state',
  header: 'State',
  fit: 'fixed',
  width: 110,
  sortKey: (row) => row.state,
  cell: (row) => row.state,
};
const attempts: DataTableColumn<Job> = {
  id: 'attempts',
  header: 'Attempts',
  fit: 'fixed',
  width: 86,
  align: 'end',
  sortKey: (row) => row.attempts,
  sortKind: 'number',
  cell: (row) => String(row.attempts),
};
// The row's commands: the last column, fixed and with no word to show. The chooser does not list it, and the table keeps it at the end whatever the person chooses.
const actions: DataTableColumn<Job> = {
  id: 'actions',
  header: 'Actions',
  hideHeader: true,
  fit: 'fixed',
  width: 40,
  cell: (row) => (
    <IconButton icon="ellipsis" label={`Actions for ${row.name}`} variant="ghost" size="row" />
  ),
};

const JOB_COLUMNS: ReadonlyArray<DataTableColumn<Job>> = [
  name,
  group,
  created,
  state,
  attempts,
  actions,
];
// A column the page marks required is always drawn, wherever the person puts it.
const REQUIRED_COLUMNS: ReadonlyArray<DataTableColumn<Job>> = [
  name,
  group,
  created,
  { ...state, required: true },
  attempts,
  actions,
];

type JobsProps = {
  readonly columns: ReadonlyArray<DataTableColumn<Job>>;
  readonly start?: DataTableLayout;
};

/**
 * What a page writes: it keeps one layout, the table draws it and the chooser changes it. The chooser sits at the end of the lane over the table, as the Columns command of a list page does. It is controlled, so the page is the one place the
 * choice is kept, and the one place it would be saved.
 */
function Jobs({ columns, start = {} }: JobsProps) {
  const [layout, setLayout] = useState<DataTableLayout>(start);
  return (
    <Stack gap={8}>
      <Stack direction="row" justify="end">
        <ColumnChooser
          label="Columns"
          columns={columns}
          layout={layout}
          onLayoutChange={setLayout}
        />
      </Stack>
      <DataTable
        label="Jobs"
        rows={JOBS}
        getRowKey={getJobKey}
        columns={columns}
        layout={layout}
        onLayoutChange={setLayout}
        maxHeight={260}
      />
    </Stack>
  );
}

/**
 * Every column the table declares, in the order the table keeps them, each with a box that shows or hides it. The identity column (Name) is first and says it is required; Created is not drawn until it is chosen, and the row's commands are not
 * listed. The arrows move between the rows and Space shows or hides a column; Alt with Up or Down, or a drag, moves one; Reset forgets the choice.
 */
export const Default = () => <Jobs columns={JOB_COLUMNS} />;

/** A column the page requires has no box and says so, and is drawn wherever it is put. It can still be moved: its row takes the focus itself, so that the keys that move it reach it. */
export const Required = () => <Jobs columns={REQUIRED_COLUMNS} />;

/** A choice the person made earlier, with a width: Reset forgets what is drawn and in which order, and keeps the width. It is unavailable, with its reason, while there is nothing to reset. */
export const Customised = () => (
  <Jobs
    columns={JOB_COLUMNS}
    start={{
      order: ['name', 'attempts', 'state', 'group', 'created'],
      hidden: ['group'],
      widths: { state: 150 },
    }}
  />
);

/** An id the person chose that the table does not declare now (it is not offered any more) is listed as unavailable: it can be hidden, it cannot be shown again, and it comes back where it was when the table declares it again. */
export const Unavailable = () => (
  <Jobs
    columns={JOB_COLUMNS}
    start={{
      order: ['name', 'retired', 'group', 'created', 'state', 'attempts'],
      hidden: ['created'],
    }}
  />
);

const LABEL_KEYS = ['team', 'tier', 'region'];
const labelColumn = (key: string): DataTableColumn<Job> => ({
  id: `label:${key}`,
  header: key,
  fit: 'flex',
  defaultHidden: true,
  sortKey: (row) => `${key}-${String(row.attempts)}`,
  text: (row) => `${key}-${String(row.attempts)}`,
  cell: (row) => `${key}-${String(row.attempts)}`,
});
// The page makes a column for a label only when the person shows it, and keeps it for as long as it is the same label: the table keeps what it measured for the same object.
const LABEL_COLUMNS: ReadonlyArray<DataTableColumn<Job>> = LABEL_KEYS.map(labelColumn);
// The chooser asks for these when it opens: a page whose columns come from its rows lists them then, and not for every render.
const offeredLabels = (): readonly ColumnChooserColumn[] =>
  LABEL_COLUMNS.map((column) => ({ id: column.id, header: column.header, group: 'Labels' }));

/**
 * Columns the table does not declare yet, found when the panel opens (`available`): the labels the rows hold are listed under their group, hidden, and showing one says a layout that names it, which the page answers by declaring the column.
 * The ones the table draws already are listed once, with the others of their group.
 */
export const Offered = () => {
  const [layout, setLayout] = useState<DataTableLayout>({});
  const named = layout.order;
  const columns = useMemo<ReadonlyArray<DataTableColumn<Job>>>(
    () => [
      name,
      group,
      state,
      ...LABEL_COLUMNS.filter((column) => named?.includes(column.id) === true),
      actions,
    ],
    [named],
  );
  return (
    <Stack gap={8}>
      <Stack direction="row" justify="end">
        <ColumnChooser
          label="Columns"
          columns={columns}
          available={offeredLabels}
          layout={layout}
          onLayoutChange={setLayout}
        />
      </Stack>
      <DataTable
        label="Jobs"
        rows={JOBS}
        getRowKey={getJobKey}
        columns={columns}
        layout={layout}
        onLayoutChange={setLayout}
        maxHeight={260}
      />
    </Stack>
  );
};

/**
 * Where the page cannot keep a choice (its store has not answered, or cannot be read): the button is still a Tab stop and opens, the columns are listed as the table draws them, and every box, move and Reset is unavailable with the reason as its
 * description. The panel prints the reason, and nothing reaches the page.
 */
export const Locked = () => (
  <Stack gap={8}>
    <Stack direction="row" justify="end">
      <ColumnChooser
        label="Columns"
        columns={JOB_COLUMNS}
        disabledReason="Column choices are loading"
        layout={{}}
        onLayoutChange={() => undefined}
      />
    </Stack>
    <DataTable
      label="Jobs"
      rows={JOBS}
      getRowKey={getJobKey}
      columns={JOB_COLUMNS}
      maxHeight={260}
    />
  </Stack>
);

/**
 * In a column of tools, the vertical toolbar of a panel: one glyph in the square command of the column, named by its label (the tooltip says it too), and the same panel when it opens. The panel is placed against the trigger and kept inside the window.
 */
export const InToolColumn = () => {
  const [layout, setLayout] = useState<DataTableLayout>({});
  return (
    <div className={styles.beside}>
      <Stack direction="row" gap={8} align="start">
        <RovingGroup label="Jobs tools" kind="column" role="toolbar" gap={4}>
          <ColumnChooser
            label="Columns"
            iconOnly
            columns={JOB_COLUMNS}
            layout={layout}
            onLayoutChange={setLayout}
            data-ov-tip="Columns"
          />
        </RovingGroup>
        <DataTable
          label="Jobs"
          rows={JOBS}
          getRowKey={getJobKey}
          columns={JOB_COLUMNS}
          layout={layout}
          onLayoutChange={setLayout}
          maxHeight={260}
        />
      </Stack>
    </div>
  );
};

type Item = {
  readonly key: string;
  readonly name: string;
  readonly values: Readonly<Record<string, string>>;
};

const FIELDS = ['owner', 'region', 'tier', 'phase', 'queue', 'runtime', 'build'];
const TAGS = ['team', 'env', 'cost-centre', 'release', 'canary', 'priority', 'tracker', 'on-call'];
const ITEMS: readonly Item[] = Array.from({ length: 8 }, (_, index) => ({
  key: `item-${String(index)}`,
  name: `item-${String(index)}`,
  values: Object.fromEntries(
    [...FIELDS, ...TAGS].map((key) => [key, `${key}-${String((index * 3) % 5)}`]),
  ),
}));
const getItemKey = (row: Item) => row.key;

const valueColumn = (id: string, key: string, hidden: boolean): DataTableColumn<Item> => ({
  id,
  header: key,
  fit: 'flex',
  defaultHidden: hidden ? true : undefined,
  sortKey: (row) => row.values[key],
  text: (row) => row.values[key] ?? '',
  cell: (row) => row.values[key] ?? '',
});

const ITEM_COLUMNS: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    sortKey: (row) => row.name,
    text: (row) => row.name,
    cell: (row) => row.name,
  },
  ...FIELDS.map((key, index) => valueColumn(`field:${key}`, key, index > 2)),
  ...TAGS.map((key) => valueColumn(`tag:${key}`, key, true)),
];
// The kit names no group: the caller does, and the columns of one group are listed together under its name.
const GROUPED: readonly ColumnChooserColumn[] = ITEM_COLUMNS.map((column) => ({
  ...column,
  group: column.id.startsWith('tag:') ? 'Tags' : 'Fields',
}));

/**
 * More than 12 columns: the panel has a search field, and the columns the caller gave a group are listed under its name (Fields, Tags), in the order the columns declare the groups. Typing narrows the list by name or by group and says how many
 * are left; a column moves among the columns of its group.
 */
export const Searchable = () => {
  const [layout, setLayout] = useState<DataTableLayout>({});
  return (
    <Stack gap={8}>
      <Stack direction="row" justify="end">
        <ColumnChooser
          label="Columns"
          columns={GROUPED}
          layout={layout}
          onLayoutChange={setLayout}
        />
      </Stack>
      <DataTable
        label="Items"
        rows={ITEMS}
        getRowKey={getItemKey}
        columns={ITEM_COLUMNS}
        layout={layout}
        onLayoutChange={setLayout}
        maxHeight={220}
      />
    </Stack>
  );
};
