import { LinkProvider, type LinkHandler } from '@omniviewdev/kit';
import { useEffect, useState } from 'react';
import { flushSync } from 'react-dom';
import type {
  DetailPageDefinition,
  DetailSource,
  DetailState,
  DetailTableColumn,
  DetailTableSection,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import { DetailPage } from '..';
import type { ShellRegistration } from '../../shell';
import { StaticShell, STATIC_RAIL, staticTabs } from '../../shell/testing';

// The detail page with invented data, for the probe (detail-probe.mjs): the real `Shell` in its pane layout around the real `DetailPage`, with the structure and the counts of the
// design mock's page-kit detail composition (the header with its four commands and four facts, five in-page tabs one with a count, the status line, a Details list of eight pairs in
// two columns, two tables, a section with a count and an action, and an aside of labels). The words are neutral; the case is chosen by the URL: `?case=detail&state=loading|ready`.

type Part = {
  readonly name: string;
  readonly source: string;
  readonly ports: string;
  readonly needs: string;
  readonly limits: string;
};
type Member = {
  readonly name: string;
  readonly state: string;
  readonly ready: string;
  readonly restarts: number;
  readonly place: string;
  readonly age: string;
};

const PARTS: readonly Part[] = [
  {
    name: 'orders-api',
    source: 'registry.example.io/orders/orders-api:2.4.1',
    ports: '8080',
    needs: '250m · 256 MiB',
    limits: '1 · 512 MiB',
  },
  {
    name: 'proxy',
    source: 'example/proxy:v1.29.2',
    ports: '9901',
    needs: '100m · 128 MiB',
    limits: '500m · 256 MiB',
  },
];
const MEMBERS: readonly Member[] = [
  {
    name: 'orders-api-7d8c6f49b-f8q4m',
    state: 'Running',
    ready: '2/2',
    restarts: 0,
    place: 'node-10-0-32-55',
    age: '3d',
  },
  {
    name: 'orders-api-7d8c6f49b-hx2tz',
    state: 'Running',
    ready: '2/2',
    restarts: 0,
    place: 'node-10-0-32-55',
    age: '3d',
  },
  {
    name: 'orders-api-7d8c6f49b-w9k5d',
    state: 'Running',
    ready: '2/2',
    restarts: 1,
    place: 'node-10-0-41-17',
    age: '3d',
  },
];
type Condition = readonly [string, string, string, string];
const CONDITIONS: readonly Condition[] = [
  ['Available', 'True', 'MinimumReplicasAvailable', '3d ago'],
  ['Progressing', 'True', 'NewReplicaSetAvailable', '3d ago'],
];

const partColumns: ReadonlyArray<DetailTableColumn<Part>> = [
  { id: 'name', header: 'Part', cell: (row) => ({ kind: 'text', text: row.name }) },
  { id: 'source', header: 'Source', cell: (row) => ({ kind: 'text', text: row.source }) },
  {
    id: 'ports',
    header: 'Ports',
    width: 60,
    align: 'end',
    cell: (row) => ({ kind: 'text', text: row.ports }),
  },
  { id: 'needs', header: 'Needs', width: 128, cell: (row) => ({ kind: 'text', text: row.needs }) },
  {
    id: 'limits',
    header: 'Limits',
    width: 128,
    cell: (row) => ({ kind: 'text', text: row.limits }),
  },
];
const memberColumns: ReadonlyArray<DetailTableColumn<Member>> = [
  {
    id: 'name',
    header: 'Name',
    cell: (row) => ({
      kind: 'ref',
      text: row.name,
      to: { page: 'item', params: { name: row.name } },
    }),
  },
  { id: 'state', header: 'State', width: 120, cell: (row) => ({ kind: 'text', text: row.state }) },
  {
    id: 'ready',
    header: 'Ready',
    width: 64,
    align: 'end',
    cell: (row) => ({ kind: 'text', text: row.ready }),
  },
  {
    id: 'restarts',
    header: 'Restarts',
    width: 72,
    align: 'end',
    cell: (row) => ({ kind: 'text', text: String(row.restarts) }),
  },
  { id: 'place', header: 'Place', cell: (row) => ({ kind: 'text', text: row.place }) },
  {
    id: 'age',
    header: 'Age',
    width: 56,
    align: 'end',
    cell: (row) => ({ kind: 'text', text: row.age }),
  },
];
const conditionColumns: ReadonlyArray<DetailTableColumn<Condition>> = [
  { id: 'type', header: 'Type', cell: (row) => ({ kind: 'text', text: row[0] }) },
  { id: 'status', header: 'Status', width: 96, cell: (row) => ({ kind: 'text', text: row[1] }) },
  { id: 'reason', header: 'Reason', cell: (row) => ({ kind: 'text', text: row[2] }) },
  {
    id: 'updated',
    header: 'Updated',
    width: 80,
    align: 'end',
    cell: (row) => ({ kind: 'text', text: row[3] }),
  },
];

const definition: DetailPageDefinition = {
  kind: 'Item',
  tile: { icon: 'layers', tone: 'blue' },
  identity: { name: 'name' },
  list: { page: 'items', label: 'Items' },
  tabs: [
    { id: 'overview', label: 'Overview' },
    { id: 'members', label: 'Members' },
    { id: 'events', label: 'Events' },
    { id: 'usage', label: 'Usage' },
    { id: 'source', label: 'Source' },
  ],
};

const noop = () => undefined;

const view: DetailView = {
  state: { role: 'healthy', label: 'Available' },
  facts: [
    { text: 'Item' },
    { text: 'north-yard' },
    { text: '3d' },
    { text: '8f2a1c9e', mono: true, copy: { label: 'identifier', onCopy: noop } },
  ],
  commands: {
    primary: { id: 'scale', label: 'Scale', icon: 'layers', onSelect: noop },
    secondary: [
      { id: 'restart', label: 'Restart', icon: 'refresh', onSelect: noop },
      { id: 'edit', label: 'Edit source', onSelect: noop },
    ],
    danger: { id: 'delete', label: 'Delete', onSelect: noop },
    menu: [
      { id: 'pause', label: 'Pause', onSelect: noop },
      { id: 'copy', label: 'Copy name', onSelect: noop },
    ],
  },
  counts: { members: 3 },
  tabs: {
    overview: {
      kind: 'overview',
      sections: [
        {
          id: 'details',
          kind: 'kv',
          title: 'Details',
          priority: 10,
          columns: 2,
          rows: [
            { label: 'Group', cell: { kind: 'ref', text: 'north-yard', to: { page: 'items' } } },
            { label: 'Created', cell: { kind: 'text', text: '2026-11-13 09:41 UTC · 3 days ago' } },
            {
              label: 'Strategy',
              cell: { kind: 'text', text: 'RollingUpdate · surge 25% · unavailable 25%' },
            },
            { label: 'Revision', cell: { kind: 'text', text: '14' } },
            {
              label: 'Replicas',
              cell: { kind: 'text', text: '3 desired · 3 ready · 3 up to date' },
            },
            { label: 'History limit', cell: { kind: 'text', text: '10 revisions' } },
            {
              label: 'Selector',
              cell: { kind: 'text', text: 'app=orders-api,tier=backend', mono: true },
            },
            { label: 'Owner', cell: { kind: 'none' } },
          ],
        },
        {
          id: 'parts',
          kind: 'table',
          title: 'Parts',
          priority: 20,
          columns: partColumns,
          rows: PARTS,
          getRowKey: (row) => row.name,
        } satisfies DetailTableSection<Part>,
        {
          id: 'members',
          kind: 'table',
          title: 'Members',
          count: 3,
          priority: 30,
          action: { label: 'View all', onSelect: noop },
          columns: memberColumns,
          rows: MEMBERS,
          getRowKey: (row) => row.name,
        } satisfies DetailTableSection<Member>,
        {
          id: 'conditions',
          kind: 'table',
          title: 'Conditions',
          priority: 40,
          columns: conditionColumns,
          rows: CONDITIONS,
          getRowKey: (row) => row[0],
        } satisfies DetailTableSection<Condition>,
        {
          id: 'labels',
          kind: 'tags',
          title: 'Labels',
          placement: 'aside',
          items: [
            { key: 'app', value: 'orders-api' },
            { key: 'tier', value: 'backend' },
            { key: 'example.io/managed-by', value: 'helm' },
          ],
        },
      ],
    },
  },
};

const handler: LinkHandler = { hrefOf: () => '#', onOpen: noop };
const tabs = staticTabs([
  { title: 'orders-api · Item', icon: 'layers', path: ['Acme', 'north', 'Items', 'orders-api'] },
]);
const registration: ShellRegistration = {
  plugin: { name: 'Acme' },
  rail: STATIC_RAIL,
  layout: 'frame',
  sidebar: {
    label: 'Acme resources',
    title: 'Resources',
    nodes: [
      {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [{ id: 'entry', label: 'Items', icon: 'box' }],
      },
    ],
    open: ['group'],
    current: 'entry',
    accent: 'blue',
  },
  scope: [
    { label: 'Connection', icon: 'server', text: 'north' },
    { label: 'Scope', icon: 'folder-tree', text: 'Everything' },
  ],
};

/** The two states of an object that is not there (K2c-2), as the design mock words them: a plugin that knows the object was deleted titles it, and one that gives no title has the page's own. */
const NOT_THERE = {
  deleted: {
    kind: 'not-found',
    title: 'orders-api was deleted',
    message: 'It no longer exists in north.',
  },
  'not-found': {
    kind: 'not-found',
    message: "Item orders-api doesn't exist in north. It may have been deleted.",
  },
} as const satisfies Record<string, DetailState>;

export type DetailStart = 'ready' | 'loading' | keyof typeof NOT_THERE;

/** The same object whose Overview leads with its figures (pages-summary): a stats section first in the main column, and the placement of its members in a bar with its key in the aside. */
const figures: DetailView = {
  ...view,
  tabs: {
    overview: {
      kind: 'overview',
      sections: [
        {
          id: 'figures',
          kind: 'stats',
          title: 'At a glance',
          priority: 0,
          columns: 4,
          items: [
            { label: 'Members', value: 18, note: 'min 10 · max 30' },
            { label: 'Load', value: '61%', note: 'average of the members' },
            { label: 'Memory', value: '68%', note: 'working set' },
            { label: 'Restarts', value: 1, tone: 'warning', note: 'in the last 3 days' },
          ],
        },
        {
          id: 'details',
          kind: 'kv',
          title: 'Details',
          priority: 10,
          rows: [
            { label: 'Group', cell: { kind: 'ref', text: 'north-yard', to: { page: 'items' } } },
            { label: 'Created', cell: { kind: 'text', text: '2026-11-13 09:41 UTC · 3 days ago' } },
            {
              label: 'Strategy',
              cell: { kind: 'text', text: 'RollingUpdate · surge 25% · unavailable 25%' },
            },
            {
              label: 'Selector',
              cell: { kind: 'text', text: 'app=orders-api,tier=backend', mono: true },
            },
          ],
        },
        {
          id: 'placement',
          kind: 'bar',
          title: 'Placement',
          label: 'Members by site',
          placement: 'aside',
          priority: 10,
          parts: [
            { label: 'site-a', value: 7, tone: 'blue' },
            { label: 'site-b', value: 6, tone: 'purple' },
            { label: 'site-c', value: 5, tone: 'cyan' },
          ],
        },
        {
          id: 'labels',
          kind: 'tags',
          title: 'Labels',
          placement: 'aside',
          priority: 20,
          items: [
            { key: 'app', value: 'orders-api' },
            { key: 'tier', value: 'backend' },
          ],
        },
      ],
    },
  },
};

/** `?case=figures`: the object, read, with the Overview of `figures`. */
export function DetailFiguresCase() {
  const source: DetailSource = {
    state: { kind: 'ready' },
    view: figures,
    refreshing: false,
    refresh: async () => undefined,
  };
  return (
    <LinkProvider handler={handler}>
      <StaticShell registration={registration} tabs={tabs}>
        <DetailPage definition={definition} params={{ name: 'orders-api' }} source={source} />
      </StaticShell>
    </LinkProvider>
  );
}

/** `?case=detail&state=ready` (default) or `loading` until the probe lets the object arrive (`window.__fixture.ready()`); `deleted` and `not-found` are the two states of an object that is not there. */
export function DetailCase({
  start,
  expose,
}: {
  readonly start: DetailStart;
  readonly expose: (ready: () => void) => void;
}) {
  const [loaded, setLoaded] = useState(start === 'ready');
  useEffect(() => {
    expose(() => {
      flushSync(() => {
        setLoaded(true);
      });
    });
  }, [expose]);

  const state: DetailState = loaded
    ? { kind: 'ready' }
    : start === 'deleted' || start === 'not-found'
      ? NOT_THERE[start]
      : { kind: 'loading' };
  const source: DetailSource = {
    state,
    view: loaded ? view : undefined,
    refreshing: false,
    refresh: async () => undefined,
  };
  return (
    <LinkProvider handler={handler}>
      <StaticShell registration={registration} tabs={tabs}>
        <DetailPage definition={definition} params={{ name: 'orders-api' }} source={source} />
      </StaticShell>
    </LinkProvider>
  );
}
