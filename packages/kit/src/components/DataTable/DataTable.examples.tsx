import {
  Button,
  Chip,
  DataTable,
  FieldPath,
  Icon,
  IconButton,
  Link,
  LinkProvider,
  MiddleEllipsis,
  Stack,
  Status,
  useMenu,
  type DataTableColumn,
  type DataTableHandle,
  type DataTableHeading,
  type DataTableLayout,
  type DataTableRowButtons,
  type DataTableSort,
} from '@omniviewdev/kit';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import styles from './DataTable.examples.module.css';

type Job = {
  readonly key: string;
  readonly name: string;
  readonly group: string;
  readonly state: string;
  readonly attempts: number;
  readonly created: number;
};

const STATES = ['Running', 'Pending', 'Running', 'Running', 'Failed'];
const jobs = (count: number): Job[] =>
  Array.from({ length: count }, (_, index) => ({
    key: `job-${index}`,
    name: `render-${(index * 7919) % 100_000}-x${(index % 36).toString(36)}q2z`,
    group: `team-${index % 9}`,
    state: STATES[index % STATES.length] ?? 'Running',
    attempts: index % 5 === 0 ? 0 : index % 4,
    created: 1_700_000_000_000 - index * 3_600_000,
  }));

const SMALL = jobs(12);
const LARGE = jobs(5000);
const getRowKey = (row: Job) => row.key;

// A column list keeps its identity: it is built once, outside the component.
const stateColumn: DataTableColumn<Job> = {
  id: 'state',
  header: 'State',
  fit: 'fixed',
  width: 120,
  sortKey: (row) => row.state,
  cell: (row) => (
    <>
      <Icon
        name={
          row.state === 'Running'
            ? 'status-success'
            : row.state === 'Pending'
              ? 'status-warning'
              : 'status-error'
        }
      />
      {` ${row.state}`}
    </>
  ),
};
const attemptsColumn: DataTableColumn<Job> = {
  id: 'attempts',
  header: 'Attempts',
  fit: 'fixed',
  width: 86,
  align: 'end',
  sortKey: (row) => row.attempts,
  sortKind: 'number',
  cell: (row) => String(row.attempts),
};
const columns: ReadonlyArray<DataTableColumn<Job>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    sortKey: (row) => row.name,
    text: (row) => row.name,
    cell: (row) => row.name,
  },
  {
    id: 'group',
    header: 'Group',
    fit: 'flex',
    sortKey: (row) => row.group,
    text: (row) => row.group,
    cell: (row) => row.group,
  },
  stateColumn,
  attemptsColumn,
];

const day = (time: number) => new Date(time).toISOString().slice(0, 10);

// `created` is not drawn until the person asks for it (`defaultHidden`); the identity is first and never hidden, whatever the layout says.
const layoutColumns: ReadonlyArray<DataTableColumn<Job>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    sortKey: (row) => row.name,
    text: (row) => row.name,
    cell: (row) => row.name,
  },
  {
    id: 'group',
    header: 'Group',
    fit: 'flex',
    sortKey: (row) => row.group,
    text: (row) => row.group,
    cell: (row) => row.group,
  },
  {
    id: 'created',
    header: 'Created',
    fit: 'flex',
    defaultHidden: true,
    sortKey: (row) => row.created,
    sortKind: 'number',
    text: (row) => day(row.created),
    cell: (row) => day(row.created),
  },
  stateColumn,
  attemptsColumn,
];

const twoLine: ReadonlyArray<DataTableColumn<Job>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    sortKey: (row) => row.name,
    text: (row) => [{ text: row.name }, { text: row.group, font: 'small' }],
    keepEnd: () => 6,
    cell: (row) => (
      <>
        <div>{row.name}</div>
        <div>{row.group}</div>
      </>
    ),
  },
  stateColumn,
  attemptsColumn,
];

/** One-line rows (24 px) sorted by name, with the sort in the header: the default list. */
export const Default = () => {
  const [sort, setSort] = useState<DataTableSort | undefined>({
    column: 'name',
    direction: 'ascending',
  });
  return (
    <DataTable
      label="Jobs"
      rows={SMALL}
      getRowKey={getRowKey}
      columns={columns}
      sort={sort}
      onSortChange={setSort}
      maxHeight={320}
    />
  );
};

/**
 * The columns the person chose are the page's: it keeps the `layout`, and the table draws it. The buttons stand in for what edits it. A column that is hidden is not
 * a column of the table (its cells are never made); showing one renders each row in view once, and a width renders none. The sort is the page's too: the table keeps
 * sorting by a column it does not draw.
 */
export const ColumnLayout = () => {
  const [sort, setSort] = useState<DataTableSort | undefined>({
    column: 'name',
    direction: 'ascending',
  });
  // The person has seen every column of the list: `order` names them all, and what they hid is in `hidden`.
  const [layout, setLayout] = useState<DataTableLayout>({
    order: ['name', 'group', 'created', 'state', 'attempts'],
    hidden: ['created'],
    widths: {},
  });
  const hidden = layout.hidden ?? [];
  const toggle = (id: string) => {
    setLayout({
      ...layout,
      hidden: hidden.includes(id) ? hidden.filter((entry) => entry !== id) : [...hidden, id],
    });
  };

  const widths = layout.widths ?? {};
  const wide = widths.group !== undefined;
  return (
    <Stack gap={8}>
      <Stack direction="row" gap={8} align="center">
        <Button
          variant="secondary"
          pressed={!hidden.includes('created')}
          onClick={() => {
            toggle('created');
          }}
        >
          Created column
        </Button>
        <Button
          variant="secondary"
          pressed={!hidden.includes('state')}
          onClick={() => {
            toggle('state');
          }}
        >
          State column
        </Button>
        <Button
          variant="secondary"
          pressed={wide}
          onClick={() => {
            setLayout({ ...layout, widths: wide ? {} : { group: 260 } });
          }}
        >
          Wide group column
        </Button>
      </Stack>
      <DataTable
        label="Jobs"
        rows={SMALL}
        getRowKey={getRowKey}
        columns={layoutColumns}
        layout={layout}
        onLayoutChange={setLayout}
        sort={sort}
        onSortChange={setSort}
        maxHeight={320}
      />
    </Stack>
  );
};

/** Two-line rows (40 px): an identity with a second line under it. */
export const TwoLines = () => {
  const [sort, setSort] = useState<DataTableSort | undefined>({
    column: 'name',
    direction: 'descending',
  });
  return (
    <DataTable
      label="Jobs"
      rows={SMALL}
      getRowKey={getRowKey}
      columns={twoLine}
      lines={2}
      sort={sort}
      onSortChange={setSort}
      maxHeight={360}
    />
  );
};

/** A leading column of named checkboxes, with a select-all that reads mixed while some rows are selected. */
export const Selection = () => {
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set(['job-1', 'job-2']));
  const all = selected.size === 0 ? false : selected.size === SMALL.length ? true : 'mixed';
  return (
    <DataTable
      label="Jobs"
      rows={SMALL}
      getRowKey={getRowKey}
      columns={columns}
      maxHeight={320}
      selection={{
        selected,
        label: (row) => `Select ${row.name}`,
        onToggle: (row) => {
          setSelected((current) => {
            const next = new Set(current);
            if (!next.delete(row.key)) {
              next.add(row.key);
            }

            return next;
          });
        },
        all: {
          state: all,
          label: `Select all ${SMALL.length} rows`,
          onToggle: () => {
            setSelected(all === true ? new Set() : new Set(SMALL.map(getRowKey)));
          },
        },
      }}
    />
  );
};

/**
 * The same column while the rows may be out of date: it stays, with every checkbox where it was and what was selected still marked, unavailable for the reason (its tip and its description), so that nothing moves when selecting goes and comes back. Pressing one changes nothing.
 */
export const SelectionUnavailable = () => (
  <DataTable
    label="Jobs"
    rows={SMALL}
    getRowKey={getRowKey}
    columns={columns}
    maxHeight={320}
    selection={{
      selected: new Set(['job-1', 'job-2']),
      label: (row) => `Select ${row.name}`,
      onToggle: () => undefined,
      all: { state: 'mixed', label: `Select all ${SMALL.length} rows`, onToggle: () => undefined },
      disabledReason: 'Jobs may be out of date. Refresh before acting on rows.',
    }}
  />
);

/** A click on a row is the pointer's convenience: the row paints under the pointer only because a click does something. */
export const Activatable = () => {
  const [opened, setOpened] = useState('nothing');
  return (
    <>
      <DataTable
        label="Jobs"
        rows={SMALL}
        getRowKey={getRowKey}
        columns={columns}
        maxHeight={320}
        onRowActivate={(row) => {
          setOpened(row.name);
        }}
      />
      <p>{`Opened ${opened}`}</p>
    </>
  );
};

/** 5,000 rows: only the rows in view are in the document, and sorting a column does not remount them. */
export const Large = () => {
  const [sort, setSort] = useState<DataTableSort | undefined>({
    column: 'name',
    direction: 'ascending',
  });
  const rows = useMemo(() => LARGE, []);
  return (
    <DataTable
      label="Jobs"
      rows={rows}
      getRowKey={getRowKey}
      columns={columns}
      sort={sort}
      onSortChange={setSort}
      rowsAreImmutable
      maxHeight={360}
    />
  );
};

/** No rows: the header stays; what to say about an empty list is the collection state's job. */
export const Empty = () => (
  <DataTable label="Jobs" rows={[]} getRowKey={getRowKey} columns={columns} maxHeight={200} />
);

/**
 * `rowMenu` makes every row a context trigger for the view's one menu: right click, Shift+F10 or the Menu key from the focused link or the
 * "..." button that `rowMenuLabel` ends each row in, one registration however many rows. The resolver runs when a menu opens and returns nothing for a key that names no row.
 */
export const RowMenu = () => {
  const [rows, setRows] = useState<readonly Job[]>(SMALL);
  const [last, setLast] = useState('nothing');
  const menu = useMenu((key) => {
    const row = key === undefined ? undefined : rows.find((candidate) => candidate.key === key);
    if (row === undefined) {
      return null;
    }

    return [
      {
        kind: 'action',
        id: 'open',
        label: 'Open',
        icon: 'external-link',
        onSelect: () => {
          setLast(`Opened ${row.name}`);
        },
      },
      {
        kind: 'action',
        id: 'copy',
        label: 'Copy name',
        icon: 'copy',
        onSelect: () => {
          setLast(`Copied ${row.name}`);
        },
      },
      { kind: 'separator', id: 'before-remove' },
      {
        kind: 'action',
        id: 'remove',
        label: 'Remove\u2026',
        icon: 'trash',
        destructive: true,
        disabled: row.state === 'Running' ? 'A running job cannot be removed' : false,
        onSelect: () => {
          setRows((current) => current.filter((candidate) => candidate.key !== row.key));
          setLast(`Removed ${row.name}`);
        },
      },
    ];
  });
  const menuColumns = useMemo<ReadonlyArray<DataTableColumn<Job>>>(
    () => [
      {
        id: 'name',
        header: 'Name',
        fit: 'id',
        text: (row) => row.name,
        cell: (row) => (
          <Button
            variant="ghost"
            size="row"
            onClick={() => {
              setLast(`Opened ${row.name}`);
            }}
          >
            {row.name}
          </Button>
        ),
      },
      stateColumn,
    ],
    [],
  );
  return (
    <>
      <DataTable
        label="Jobs"
        rows={rows}
        getRowKey={getRowKey}
        columns={menuColumns}
        rowMenu={menu}
        rowMenuLabel={(row) => `Actions for ${row.name}`}
        maxHeight={320}
      />
      <p>{`Last: ${last}`}</p>
    </>
  );
};

const JOB_BUTTONS: DataTableRowButtons<Job>['items'] = [
  { id: 'logs', label: 'Logs', icon: 'scroll-text' },
  { id: 'shell', label: 'Shell', icon: 'square-terminal' },
  { id: 'runbook', label: 'Open runbook' },
  { id: 'remove', label: 'Remove', icon: 'trash', destructive: true },
];

/** `rowButtons` ends every row in the same buttons before the menu's: nothing is asked of a row to draw them, and a press tells the row and the button. */
export const RowButtons = () => {
  const [last, setLast] = useState('nothing');
  const menu = useMenu((key) => [
    {
      kind: 'action',
      id: 'open',
      label: 'Open',
      onSelect: () => {
        setLast(`Opened ${key ?? ''}`);
      },
    },
  ]);
  const buttons = useMemo(
    (): DataTableRowButtons<Job> => ({
      items: JOB_BUTTONS,
      rowName: (row) => row.name,
      onPress: (row, id) => {
        setLast(`${id} on ${row.name}`);
      },
    }),
    [],
  );
  const names = useMemo<ReadonlyArray<DataTableColumn<Job>>>(
    () => [
      { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => row.name },
      stateColumn,
    ],
    [],
  );
  return (
    <Stack gap={8}>
      <DataTable
        label="Jobs"
        rows={SMALL}
        getRowKey={getRowKey}
        columns={names}
        rowMenu={menu}
        rowMenuLabel={(row) => `Actions for ${row.name}`}
        rowButtons={buttons}
        maxHeight={320}
      />
      <p>{`Last: ${last}`}</p>
    </Stack>
  );
};

const inReach: ReadonlyArray<DataTableColumn<Job>> = [
  { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => row.name },
  { id: 'state', header: 'State', fit: 'fixed', width: 160, cell: (row) => row.state },
  {
    id: 'group',
    header: 'Group',
    fit: 'fixed',
    width: 160,
    cell: (row) => (
      <Button variant="ghost" size="row">
        {row.group}
      </Button>
    ),
  },
  {
    id: 'actions',
    header: 'Actions',
    hideHeader: true,
    fit: 'fixed',
    width: 96,
    align: 'end',
    cell: (row) => (
      <span className={styles.commands}>
        <Button size="row" variant="secondary">
          Open
        </Button>
        <IconButton icon="ellipsis" label={`Actions for ${row.name}`} variant="ghost" size="row" />
      </span>
    ),
  },
];

/** A table wider than its room, as a page with the quick view beside it is: the identity pinned at the start, and the last column, fixed and with no header word (the row's commands), at the end, with the others passing under them. */
export const CommandsInReach = () => (
  <DataTable label="Jobs" rows={SMALL} getRowKey={getRowKey} columns={inReach} maxHeight={320} />
);

// A column that another than the page adds. Its owner's mark is drawn before the header's word, and its values are cut where they do not fit the width the owner gave.
const marked: ReadonlyArray<DataTableColumn<Job>> = [
  layoutColumns[0]!,
  {
    id: 'pool',
    header: 'Pool',
    mark: { icon: 'circle-dot' },
    fit: 'fixed',
    width: 144,
    cell: (row) => row.group,
  },
  {
    id: 'claim',
    header: 'Claim',
    mark: { icon: 'box' },
    fit: 'fixed',
    width: 88,
    cell: (row) => (
      <Status role="progress">{row.state === 'Running' ? 'Being disrupted' : row.state}</Status>
    ),
  },
];
/** `mark` says whose a column is: the owner's mark before the word. A value that is wider than the column is cut with an ellipsis, and whole in the tip. */
export const MarkedColumns = () => (
  <DataTable label="Jobs" rows={SMALL} getRowKey={getRowKey} columns={marked} maxHeight={240} />
);

const noted: ReadonlyArray<DataTableColumn<Job>> = [
  layoutColumns[0]!,
  {
    id: 'pool',
    header: 'Pool',
    note: 'from Acme',
    mark: { icon: 'circle-dot' },
    fit: 'fixed',
    width: 144,
    sortKey: (row) => row.group,
    cell: (row) => row.group,
  },
];
/** `note` says what the header does not: it is in the tip of the header cell and in its name, and describes its sort button ("Pool, from Acme"). */
export const ColumnNote = () => (
  <DataTable label="Jobs" rows={SMALL} getRowKey={getRowKey} columns={noted} maxHeight={240} />
);

/** The rows are on their way: the header stays as it will be, and eight placeholder rows as tall as rows stand where they will be (after 250 ms). Nothing around the table moves when the rows arrive. */
export const Pending = () => (
  <DataTable
    label="Jobs"
    rows={[]}
    getRowKey={getRowKey}
    columns={columns}
    maxHeight={320}
    pending
    selection={{
      selected: new Set(),
      label: (row) => `Select ${row.name}`,
      onToggle: () => undefined,
      disabledReason: 'Wait for the list to finish loading.',
    }}
  />
);

/** The rows are read again and stay on screen: the selection column is held. It shows what is selected, says it is unavailable, and keeps its width. */
export const SelectionHeld = () => (
  <DataTable
    label="Jobs"
    rows={SMALL}
    getRowKey={getRowKey}
    columns={columns}
    maxHeight={320}
    selection={{
      selected: new Set(['job-1', 'job-2']),
      label: (row) => `Select ${row.name}`,
      onToggle: () => undefined,
      disabledReason: 'Wait for the list to finish loading.',
      all: { state: 'mixed', label: 'Select all rows', onToggle: () => undefined },
    }}
  />
);

type Step = {
  readonly key: string;
  readonly name: string;
  readonly state?: string | undefined;
  /** Only a job has one: the column draws nothing for the levels above. */
  readonly seconds?: number | undefined;
  readonly steps?: readonly Step[] | 'loading' | undefined;
};

const stepColumns: ReadonlyArray<DataTableColumn<Step>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    sortKey: (row) => row.name,
    text: (row) => row.name,
    cell: (row) => row.name,
  },
  {
    id: 'state',
    header: 'State',
    fit: 'fixed',
    width: 120,
    sortKey: (row) => row.state,
    cell: (row) => row.state ?? null,
  },
  {
    id: 'seconds',
    header: 'Seconds',
    fit: 'fixed',
    width: 86,
    align: 'end',
    sortKey: (row) => row.seconds,
    sortKind: 'number',
    cell: (row) => row.seconds ?? null,
  },
];
const stepKey = (row: Step) => row.key;
const stepsOf = (row: Step) => row.steps;

const job = (flow: string, name: string, index: number): Step => ({
  key: `${flow}/${name}`,
  name,
  state: STATES[index % STATES.length],
  seconds: 20 + ((index * 37) % 240),
});
const workflow = (repo: string, name: string, jobNames: readonly string[]): Step => ({
  key: `${repo}/${name}`,
  name,
  state: 'Running',
  steps: jobNames.map((entry, index) => job(`${repo}/${name}`, entry, index)),
});
const REPOSITORIES: readonly Step[] = [
  {
    key: 'gateway',
    name: 'gateway',
    steps: [
      workflow('gateway', 'release', ['build', 'sign', 'publish']),
      workflow('gateway', 'checks', ['lint', 'test', 'build']),
    ],
  },
  // Its workflows are read when it is first opened.
  { key: 'console', name: 'console', steps: 'loading' },
  { key: 'docs', name: 'docs' },
];
const CONSOLE_WORKFLOWS: readonly Step[] = [workflow('console', 'preview', ['build', 'deploy'])];

/**
 * `nest` gives rows rows of their own: repository, workflow, job. The identity column draws the chevron, the indent and the guides; a column with nothing to say for a level draws nothing.
 * Opening `console` shows one placeholder line until its workflows arrive. Selecting a row selects that row alone.
 */
export const Nested = () => {
  const [rows, setRows] = useState(REPOSITORIES);
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set(['gateway', 'gateway/release']));
  const [sort, setSort] = useState<DataTableSort | undefined>();
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  return (
    <DataTable
      label="Workflows"
      rows={rows}
      getRowKey={stepKey}
      columns={stepColumns}
      sort={sort}
      onSortChange={setSort}
      maxHeight={320}
      selection={{
        selected,
        label: (row) => `Select ${row.name}`,
        onToggle: (row) => {
          setSelected((current) => {
            const next = new Set(current);
            if (!next.delete(row.key)) {
              next.add(row.key);
            }

            return next;
          });
        },
      }}
      nest={{
        children: stepsOf,
        open,
        onOpenChange: (next) => {
          setOpen(next);
          if (next.has('console') && !open.has('console')) {
            setTimeout(() => {
              setRows((current) =>
                current.map((row) =>
                  row.key === 'console' && row.steps === 'loading'
                    ? { ...row, steps: CONSOLE_WORKFLOWS }
                    : row,
                ),
              );
            }, 1200);
          }
        },
      }}
    />
  );
};

/** 50 repositories of 10 workflows of 100 jobs. */
function manyRepositories(): readonly Step[] {
  return Array.from({ length: 50 }, (_, repo) => {
    const name = `repository-${String(repo).padStart(2, '0')}`;
    return {
      key: name,
      name,
      steps: Array.from({ length: 10 }, (_, flow) =>
        workflow(
          name,
          `workflow-${flow}`,
          Array.from({ length: 100 }, (_, index) => `job-${String(index).padStart(2, '0')}`),
        ),
      ),
    };
  });
}

/** The rows with one job a second older: the job, its workflow and its repository are new objects in new arrays, and nothing else is. */
function tick(rows: readonly Step[], count: number): readonly Step[] {
  const at = (count * 7919) % 50_000;
  const repo = Math.floor(at / 1000);
  const flow = Math.floor(at / 100) % 10;
  return rows.map((row, position) =>
    position !== repo
      ? row
      : {
          ...row,
          steps: (row.steps as readonly Step[]).map((entry, inner) =>
            inner !== flow
              ? entry
              : {
                  ...entry,
                  steps: (entry.steps as readonly Step[]).map((leaf, last) =>
                    last !== at % 100 ? leaf : { ...leaf, seconds: (leaf.seconds ?? 0) + 1 },
                  ),
                },
          ),
        },
  );
}

function allOpen(rows: readonly Step[]): ReadonlySet<string> {
  return new Set(rows.flatMap((row) => [row.key, ...(row.steps as readonly Step[]).map(stepKey)]));
}

/** 50,000 jobs, all open, sorted by name; "Live updates" changes one job every 100 ms. */
export const NestedLarge = () => {
  const [rows, setRows] = useState(manyRepositories);
  const [open, setOpen] = useState(() => allOpen(rows));
  const [sort, setSort] = useState<DataTableSort | undefined>({
    column: 'name',
    direction: 'ascending',
  });
  const [live, setLive] = useState(false);
  useEffect(() => {
    if (!live) {
      return undefined;
    }

    let count = 0;
    const timer = setInterval(() => {
      count += 1;
      setRows((current) => tick(current, count));
    }, 100);
    return () => {
      clearInterval(timer);
    };
  }, [live]);
  return (
    <Stack gap={8}>
      <Stack direction="row" gap={8} align="center">
        <Button
          variant="secondary"
          pressed={live}
          onClick={() => {
            setLive(!live);
          }}
        >
          Live updates
        </Button>
      </Stack>
      <DataTable
        label="Jobs"
        rows={rows}
        getRowKey={stepKey}
        columns={stepColumns}
        sort={sort}
        onSortChange={setSort}
        rowsAreImmutable
        maxHeight={360}
        nest={{ children: stepsOf, open, onOpenChange: setOpen }}
      />
    </Stack>
  );
};

type Repository = { readonly name: string; readonly staging: string; readonly production: string };

const BOARD: readonly Repository[] = [
  { name: 'payments-api', staging: 'Expire stale intents', production: '4 changes wait' },
  { name: 'checkout', staging: 'Add refund endpoint', production: 'Add refund endpoint' },
  { name: 'storefront', staging: 'Same as production', production: 'Show coupon banner' },
];
const repositoryKey = (row: Repository) => row.name;

/**
 * A board of repositories by environments, with a panel that shows one cell's deployment: `chosen` marks that cell. It selects no row, and the link in
 * each cell is what chooses. The columns are a new list only when what is chosen changes.
 */
export const Chosen = () => {
  const [chosen, setChosen] = useState('payments-api production');
  const columns = useMemo<ReadonlyArray<DataTableColumn<Repository>>>(
    () => [
      {
        id: 'name',
        header: 'Repository',
        fit: 'id',
        cell: (row) => row.name,
        text: (row) => row.name,
      },
      ...(['staging', 'production'] as const).map((environment): DataTableColumn<Repository> => ({
        id: environment,
        header: environment,
        fit: 'flex',
        cell: (row) => <Link to={{ page: `${row.name} ${environment}` }}>{row[environment]}</Link>,
        text: (row) => row[environment],
        chosen: (row) => `${row.name} ${environment}` === chosen,
      })),
    ],
    [chosen],
  );
  // The application's handler opens a page; here the link's page is the deployment the panel shows.
  const handler = useMemo(
    () => ({
      hrefOf: () => '#',
      onOpen: (target: { readonly page: string }) => {
        setChosen(target.page);
      },
    }),
    [],
  );
  return (
    <LinkProvider handler={handler}>
      <Stack gap={8}>
        <DataTable
          label="Environments"
          rows={BOARD}
          getRowKey={repositoryKey}
          columns={columns}
          maxHeight={240}
        />
        <span>Shown: {chosen}</span>
      </Stack>
    </LinkProvider>
  );
};

type Change = { readonly id: string; readonly name: string; readonly path: string };

const CHANGES: readonly Change[] = [
  {
    id: '1',
    name: 'omniview-metrics-prometheus-node-exporter',
    path: 'metadata.annotations[deprecated.daemonset.template.generation]',
  },
  {
    id: '2',
    name: 'omniview-metrics-grafana',
    path: 'spec.template.metadata.annotations[tools.example.io/restartedAt]',
  },
  { id: '3', name: 'omniview-metrics-admission', path: 'spec.replicas' },
];

const changeColumns: ReadonlyArray<DataTableColumn<Change>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'fixed',
    width: 200,
    stem: 'omniview-metrics-',
    cell: (row) => <MiddleEllipsis>{row.name}</MiddleEllipsis>,
  },
  { id: 'change', header: 'Change', fit: 'flex', cell: (row) => <FieldPath path={row.path} /> },
];

function Changes({ pending }: { readonly pending?: boolean }) {
  return (
    <DataTable
      label="Changes"
      rows={pending === true ? [] : CHANGES}
      getRowKey={(row) => row.id}
      columns={changeColumns}
      pending={pending}
      pendingRows={CHANGES.length}
    />
  );
}

/** A column of names with a stem they share, and a column of field paths: each gives way by its own rule. */
export const StemAndPaths = () => <Changes />;

/** The same table while it is read, as high as the one that replaces it. */
export const PendingWithRowCount = () => <Changes pending />;

/** The row whose details are shown beside the table is marked whole, with no selection column. The name is a control, so that the keyboard can name another row. */
export const CurrentRow = () => {
  const [current, setCurrent] = useState('2');
  const named = useMemo<ReadonlyArray<DataTableColumn<Change>>>(
    () => [
      {
        id: 'name',
        header: 'Name',
        fit: 'fixed',
        width: 320,
        cell: (row) => (
          <Button
            variant="ghost"
            size="row"
            onClick={() => {
              setCurrent(row.id);
            }}
          >
            {row.name}
          </Button>
        ),
      },
      ...changeColumns.slice(1),
    ],
    [],
  );
  return (
    <DataTable
      label="Changes"
      rows={CHANGES}
      getRowKey={(row) => row.id}
      columns={named}
      current={current}
    />
  );
};

/** The current row beside checked ones: the bar at its start tells it from them. */
export const CurrentRowWithSelection = () => (
  <DataTable
    label="Changes"
    rows={CHANGES}
    getRowKey={(row) => row.id}
    columns={changeColumns}
    current="2"
    selection={{
      selected: new Set(['2', '3']),
      label: (row) => `Select ${row.name}`,
      onToggle: () => undefined,
    }}
  />
);

type Place = {
  readonly key: string;
  readonly name: string;
  readonly app?: string;
  readonly region?: string;
  readonly opened?: string;
  /** Kept by someone else: it cannot be ticked. */
  readonly kept?: true;
  /** A folder, with what is in it. */
  readonly places?: readonly Place[];
};

const place = (name: string, app: string, region: string, opened: string): Place => ({
  key: name,
  name,
  app,
  region,
  opened,
});
const EVERY: Place = place('checkout-eu', 'Compute', 'eu-central-1', 'Today');
const FOLDERS: readonly Place[] = [
  {
    key: 'folder/payments',
    name: 'Payments',
    places: [
      EVERY,
      place('ledger-eu', 'Compute', 'eu-central-1', 'Today'),
      place('payments-account', 'Accounts', 'eu-central-1', 'Yesterday'),
    ],
  },
  {
    key: 'folder/lab',
    name: 'Lab',
    places: [
      place('sandbox-1', 'Compute', 'us-east-1', '3 days ago'),
      EVERY,
      { ...place('shared-registry', 'Images', 'us-east-1', '12 days ago'), kept: true },
    ],
  },
  {
    key: 'folder/archive',
    name: 'Archive of everything that was moved out of the old region last year',
    places: [place('old-eu', 'Compute', 'eu-west-1', '8 months ago')],
  },
];
const placeKey = (row: Place) => row.key;
const placesOf = (row: Place) => row.places;
const canTick = (row: Place) => row.kept !== true;
const placeColumns: ReadonlyArray<DataTableColumn<Place>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    text: (row) => (row.places === undefined ? row.name : ''),
    cell: (row) => <Link to={{ page: row.key }}>{row.name}</Link>,
  },
  { id: 'app', header: 'App', fit: 'fixed', width: 110, cell: (row) => row.app },
  {
    id: 'region',
    header: 'Region',
    fit: 'flex',
    givesWay: true,
    text: (row) => row.region ?? '',
    cell: (row) => row.region,
  },
  { id: 'opened', header: 'Last opened', fit: 'fixed', width: 120, cell: (row) => row.opened },
];

/**
 * `nest.heading` draws a parent row as a heading over all columns: its chevron folds it, its name is a link here, and its box takes what is in it. `checkout-eu` stands in two folders and is ticked in both.
 * `boxes`, `keys` and `press` make it a list for choosing many: boxes and menus come under the pointer, Space ticks, and once something is ticked a press on a row ticks too. "Rename Lab" puts a name field in a heading.
 */
export const GroupedList = () => {
  const handle = useRef<DataTableHandle>(null);
  const [folders, setFolders] = useState(FOLDERS);
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set(['folder/payments', 'folder/lab']));
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set(['sandbox-1']));
  const [draft, setDraft] = useState<string | undefined>();
  const [last, setLast] = useState('Nothing opened');
  const put = (rows: readonly Place[], on: boolean) => {
    setSelected((current) => {
      const next = new Set(current);
      for (const row of rows) {
        next[on ? 'add' : 'delete'](row.key);
      }

      return next;
    });
  };

  const rename = () => {
    setDraft('Lab');
  };

  const menu = useMenu((key) => [
    {
      kind: 'action',
      id: 'open',
      label: 'Open',
      onSelect: () => {
        setLast(`Opened ${key ?? ''}`);
      },
    },
  ]);
  const heading = useCallback(
    (row: Place): DataTableHeading | undefined => {
      if (row.places === undefined) {
        return undefined;
      }

      const taken =
        draft !== undefined &&
        folders.some((folder) => folder.key !== row.key && folder.name === draft.trim());
      return {
        name: row.name,
        picture: <Icon name="folder" />,
        to: { page: row.key },
        count: row.places.length,
        countLabel: `${row.places.length} ${row.places.length === 1 ? 'place' : 'places'}`,
        text: row.key === 'folder/payments' ? '2 of 3 connected' : undefined,
        commands: row.key === 'folder/archive' ? <Chip>Rule</Chip> : undefined,
        field:
          draft === undefined || row.key !== 'folder/lab'
            ? undefined
            : {
                label: 'Folder name',
                value: draft,
                onChange: setDraft,
                error: taken ? `There is already a folder "${draft.trim()}".` : undefined,
                onConfirm: () => {
                  if (!taken) {
                    setFolders((current) =>
                      current.map((folder) =>
                        folder.key === row.key
                          ? { ...folder, name: draft.trim() || folder.name }
                          : folder,
                      ),
                    );
                    setDraft(undefined);
                  }
                },
                onCancel: () => {
                  setDraft(undefined);
                },
              },
      };
    },
    [draft, folders],
  );
  const links = useMemo(
    () => ({
      hrefOf: () => '#',
      onOpen: (target: { readonly page: string }) => {
        setLast(`Opened ${target.page}`);
      },
    }),
    [],
  );
  return (
    <LinkProvider handler={links}>
      <Stack gap={8}>
        <Stack direction="row" gap={8} align="center">
          <Button variant="secondary" onClick={rename}>
            Rename Lab
          </Button>
          <Button
            variant="secondary"
            onClick={() => {
              setLast(handle.current?.reveal('old-eu', { focus: true }) ? 'Shown' : 'Not shown');
            }}
          >
            Show old-eu
          </Button>
        </Stack>
        <DataTable
          label="Places"
          handle={handle}
          rows={folders}
          getRowKey={placeKey}
          columns={placeColumns}
          rowGlyph={20}
          maxHeight={320}
          onRowActivate={(row) => {
            setLast(`Opened ${row.name}`);
          }}
          nest={{ children: placesOf, open, onOpenChange: setOpen, heading }}
          selection={{
            selected,
            label: (row) =>
              row.places === undefined ? `Select ${row.name}` : `Select all in ${row.name}`,
            onToggle: (row) => {
              put([row], !selected.has(row.key));
            },
            onRange: put,
            selectable: canTick,
            boxes: 'near',
            keys: 'space',
            press: 'row',
          }}
          rowMenu={menu}
          rowMenuKey={(row, folder) =>
            folder === undefined ? row.key : `${row.key} in ${folder.key}`
          }
          rowMenuLabel={(row, folder) =>
            folder === undefined
              ? `Actions for ${row.name}`
              : `Actions for ${row.name} in ${folder.name}`
          }
          rowMenuShown="near"
        />
        <span data-example-wide="">
          {last}. {selected.size} selected.
        </span>
      </Stack>
    </LinkProvider>
  );
};

/** Rows that open something elsewhere take the focus themselves (`rowKeys`): arrows move between them and Enter does what a click does. */
export const RowKeys = () => {
  const [opened, setOpened] = useState<string>();
  return (
    <div data-example-wide="">
      <DataTable
        label="Jobs to open"
        rows={SMALL}
        getRowKey={getRowKey}
        columns={columns}
        maxHeight={240}
        rowKeys
        current={opened}
        onRowActivate={(row) => {
          setOpened(row.key);
        }}
      />
    </div>
  );
};
