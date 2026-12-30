// The toasts of runs (../activity/notice) in the real shell, over invented runs: the toast layer, the status bar, the panel and the models are the product's. Each scene is one state: its runs ended, or ask, once the page is there.
//   ?scene=<name>   a key of SCENES      &panel=1   the bottom panel is open
import '@omniviewdev/kit/styles.css';
import '../../global.css';
import { DataTable, ThemeProvider, TooltipHost, type DataTableColumn } from '@omniviewdev/kit';
import { createRoot } from 'react-dom/client';
import {
  createCentre,
  createNoticesAnnouncer,
  createNoticesStore,
  type ShellRegistration,
} from '..';
import { createRunTeller } from '../activity/notice/source';
import { createActivityFeed, type ActivityRecordLike, type TaskState } from '../panel/activity';
import { createOperations, OPERATIONS_TOOL } from '../panel/operations';
import { OperationsBody } from '../panel/operations/OperationsBody';
import { staticPanel } from '../panel/testing';
import { STATIC_RAIL, StaticShell, staticTabs } from '../testing';

const params = new URLSearchParams(window.location.search);
const now = Date.now();
const ago = (seconds: number): string => new Date(now - seconds * 1000).toISOString();

type Shape = {
  readonly took?: number;
  readonly on?: string;
  readonly message?: string;
  readonly by?: 'you' | 'agent';
  readonly more?: Partial<ActivityRecordLike>;
};

function run(
  id: string,
  title: string,
  state: TaskState,
  { took = 74, on = 'c-1', message, by = 'you', more }: Shape = {},
): ActivityRecordLike {
  const ended = state !== 'running' && state !== 'starting';
  return {
    id,
    kind: 'task',
    severity: 'info',
    createdAt: ago(took + (ended ? 3 : 0)),
    ...(ended ? { finishedAt: ago(3) } : {}),
    actor: { kind: by },
    source: { pluginID: 'acme', connectionID: on },
    presentation: { title, message },
    task: { state, cancellation: 'unsupported' },
    visibility: { read: false },
    ...more,
  };
}

const CAUSE = 'registry.example/checkout:4.12.0 was not found';
const failed = run('a', 'Upgrade checkout', 'failed', { message: CAUSE });
const batch = [
  run('b', 'Restart 40 services', 'failed', { more: { batchSize: 40 } }),
  ...Array.from({ length: 40 }, (_, index) =>
    run(`b${String(index)}`, 'Restart', index < 3 ? 'failed' : 'succeeded', {
      more: { parentId: 'b', batchChild: true },
    }),
  ),
];
const asks = run('q', 'Upgrade billing', 'starting', { by: 'agent', more: { asking: true } });
const goes = run('g', 'Copy archive', 'running', { on: 'c-2', took: 40 });

const SCENES: Readonly<Record<string, readonly ActivityRecordLike[]>> = {
  failed: [failed, goes],
  long: [
    run(
      'a',
      'Upgrade payments-reconciliation-worker-europe-west-4-primary-canary-blue-group-b',
      'failed',
      {
        on: 'c-3',
        more: {
          source: {
            pluginID: 'acme',
            connectionID: 'c-3',
            resource: {
              route: { connection: 'c-3' },
              reference: {
                address: {
                  provider: 'acme',
                  authority: '',
                  type: 'service',
                  id: 'orders-api',
                  scope: [],
                },
              },
            },
          },
        },
        message:
          'timed out after 5 minutes: 2 of 6 instances of payments-reconciliation-worker-europe-west are not ready',
      },
    ),
  ],
  sentence: [
    run('a', 'Upgrade checkout', 'failed', {
      message:
        'Not ready: service checkout has 1 of 3 instances. The new version did not start in 5 minutes: exit status 1. Rolled back to version 4.11.0, which is ready.',
    }),
  ],
  unknown: [run('a', 'Upgrade checkout', 'unknown', { message: 'Contact lost' })],
  batch,
  asks: [asks, goes],
  several: [
    failed,
    run('c', 'Upgrade search', 'failed', { on: 'c-2', message: 'exit status 1' }),
    run('d', 'Drain node-7', 'failed', { message: 'exit status 1' }),
    asks,
  ],
  success: [run('s', 'Upgrade checkout', 'succeeded', { took: 412 })],
  quiet: [run('s', 'Upgrade checkout', 'succeeded', { took: 41 })],
  update: [failed],
  none: [],
};
const scene = params.get('scene') ?? 'failed';
const records = SCENES[scene];
if (records === undefined) {
  throw new Error(`scene=${scene}: the scenes are ${Object.keys(SCENES).join(', ')}`);
}

const nothing = async () => undefined;
const control = createActivityFeed({
  cancel: nothing,
  markRead: nothing,
  clear: nothing,
  restore: nothing,
});
const NAMES: Readonly<Record<string, string>> = {
  'c-1': 'prod-us',
  'c-2': 'prod-eu',
  'c-3': 'production-europe-west-4-primary',
};
const operations = createOperations({
  feed: control.feed,
  resolve: { plugin: () => ({ id: 'acme', name: 'Acme' }), connection: (_plugin, id) => NAMES[id] },
});
operations.attach();

const announcer = createNoticesAnnouncer();
const centre = createCentre();
const store = createNoticesStore({
  announce: announcer.announce,
  openCenter: centre.open,
  onError: () => undefined,
  platform: 'mac',
});
if (scene === 'update') {
  store.notify({
    title: 'Omniview 0.38.1 is ready',
    severity: 'info',
    initiator: 'system',
    actions: [{ id: 'restart', label: 'Restart', run: () => undefined }],
  });
}

const runs = createRunTeller({
  operations,
  notices: store,
  take: async (ids) => ({ mine: ids, later: [] }),
  refused: () => undefined,
  inSight: () => false,
});
// Each run was going on when the window came, and has ended since.
control.push(
  records.map((record) =>
    record.finishedAt === undefined
      ? record
      : {
          ...record,
          finishedAt: undefined,
          task: { state: 'running', cancellation: 'unsupported' },
        },
  ),
);
runs.attach();
control.push(records);
const notices = { store, announcer, centre, runs };
const tabs = staticTabs([
  { title: 'Services', icon: 'box', path: ['Acme', 'prod-us', 'Services'], scope: 'prod-us' },
]);
const registration: ShellRegistration = {
  plugin: { name: 'Acme' },
  rail: STATIC_RAIL,
  sidebar: {
    label: 'Acme resources',
    title: 'Resources',
    open: ['group'],
    current: 'services',
    nodes: [
      {
        id: 'group',
        label: 'Workloads',
        icon: 'layers',
        children: [
          { id: 'services', label: 'Services', icon: 'box', count: 60 },
          { id: 'jobs', label: 'Jobs', icon: 'box', count: 12 },
        ],
      },
    ],
  },
  scope: [{ label: 'Connection', icon: 'server', text: 'prod-us' }],
};

type Service = { readonly name: string; readonly version: string; readonly ready: string };
const WORDS = ['checkout', 'billing', 'search', 'orders', 'catalog', 'gateway'] as const;
const services: readonly Service[] = Array.from({ length: 60 }, (_, index) => ({
  name: `${WORDS[index % 6] ?? ''}-${String(index + 1)}`,
  version: `4.${String(index % 13)}.0`,
  ready: '3 of 3',
}));
const columns: ReadonlyArray<DataTableColumn<Service>> = [
  { id: 'name', header: 'Name', fit: 'id', cell: (row) => row.name },
  { id: 'version', header: 'Version', fit: 'fixed', width: 160, cell: (row) => row.version },
  { id: 'ready', header: 'Ready', fit: 'fixed', width: 160, cell: (row) => row.ready },
];
const panel = staticPanel({
  tools: [OPERATIONS_TOOL],
  open: params.get('panel') === '1',
  renderTool: () => (
    <OperationsBody finding={() => null} operations={operations} open={() => undefined} />
  ),
});

createRoot(document.getElementById('root')!).render(
  <ThemeProvider themeId="void">
    <StaticShell
      registration={registration}
      tabs={tabs}
      panel={panel}
      notices={notices}
      activity={{ operations, open: () => undefined, clearFailed: () => undefined }}
    >
      <DataTable
        label="Services"
        rows={services}
        columns={columns}
        getRowKey={(row: Service) => row.name}
      />
    </StaticShell>
    <TooltipHost />
  </ThemeProvider>,
);
