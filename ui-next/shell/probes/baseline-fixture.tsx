// The parts that put words of more than one size, or a glyph and words, on one line, each as a person meets it, for the baseline probe (baseline-probe.mjs): the kit's inline parts in a 13/16 line and a 12/16 line, a table row, a
// key-value list, a section's heading lane, a disclosure, a page header, and two of the window's own pages over invented data (Home with a plugin that did not start, and the Dev plugins page with a broken and a ready plugin). Every
// part is the product's own; what is invented is the data. A second HTML entry that the probe builds on its own; `vite build` of the channel never reaches it.
//
//   [data-bl-line]    a line of running text: the words of `[data-bl-ref]` are the line's own, and each `[data-bl-part]` in it must stand on their baseline, centre its glyph on their capitals, and leave the line as tall as it was
//   [data-bl-case]    a part or a page whose own markup the probe reads (baseline-probe.mjs names what it compares in each)
//
// `?theme=<id>` sets the theme the window starts in.
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import '@omniviewdev/kit/styles.css';
import '../../global.css';
import {
  AccessChip,
  Badge,
  Chip,
  DataTable,
  Disclosure,
  FacetLabel,
  Icon,
  KeyValue,
  KindLabel,
  KindTile,
  MenuHost,
  MiddleEllipsis,
  PageHeader,
  ResourceChip,
  SectionCard,
  Status,
  Text,
  ThemeProvider,
  TooltipHost,
  type DataTableColumn,
  type KeyValueRow,
} from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import type { HostPageProps } from '../hostPages';
import {
  Home,
  type HomeConnectionGroup,
  type HomeEntry,
  type HomeProps,
} from '../../plugins/host/home/Home';
import { createDevPluginsPage } from '../dev-plugins-page/DevPluginsPage';
import { createDevPluginsStore } from '../dev-plugins-page/store';
import { createMemoryHost, devPlugin } from '../dev-plugins-page/testing';
import styles from './baseline-fixture.module.css';

const params = new URLSearchParams(window.location.search);

/**
 * The inline parts of the kit, each as a caller writes it, by the name the probe reports it under, with the height it is drawn at (a chip is 18 px, the rest are a line high) and whether it sets a glyph in the line's own flow
 * (a glyph alone, a tile, a facet's decoration), which the probe lets the line grow by a fraction of a pixel in an engine that rounds a face's ascent (baseline-probe.mjs, TOLERANCE).
 */
const PARTS: ReadonlyArray<readonly [string, ReactNode, number, boolean]> = [
  [
    'status',
    <Status role="healthy" data-bl-part="">
      Ready
    </Status>,
    16,
    false,
  ],
  [
    'status-queued',
    <Status role="progress" queued data-bl-part="">
      Pending
    </Status>,
    16,
    false,
  ],
  [
    'kind-label',
    <KindLabel icon="folder" data-bl-part="">
      Dir
    </KindLabel>,
    16,
    false,
  ],
  ['chip', <Chip data-bl-part="">Official</Chip>, 18, false],
  [
    'chip-icon',
    <Chip icon="lock" data-bl-part="">
      Locked
    </Chip>,
    18,
    false,
  ],
  [
    'chip-small',
    <Chip size="small" tone="neutral" data-bl-part="">
      v1.2.0
    </Chip>,
    16,
    false,
  ],
  [
    'chip-mono',
    <Chip mono data-bl-part="">
      0.1.0
    </Chip>,
    18,
    false,
  ],
  [
    'chip-count',
    <Chip count={3} data-bl-part="">
      Failed
    </Chip>,
    18,
    false,
  ],
  [
    'badge-count',
    <Badge count={3} label="Restarts" focusable={false} data-bl-part="" />,
    16,
    false,
  ],
  [
    'badge-glyph-count',
    <Badge icon="eye-off" count={3} label="Not observed" focusable={false} data-bl-part="" />,
    16,
    false,
  ],
  [
    'badge-glyph',
    <Badge icon="lock" label="Recorded by name only" focusable={false} data-bl-part="" />,
    16,
    false,
  ],
  [
    'badge-status',
    <Badge status="error" label="Errors" focusable={false} data-bl-part="" />,
    16,
    false,
  ],
  [
    'badge-status-count',
    <Badge status="error" count={3} label="Errors" focusable={false} data-bl-part="" />,
    16,
    false,
  ],
  ['access-chip', <AccessChip mode="read-only" data-bl-part="" />, 16, false],
  [
    'resource-chip',
    <ResourceChip kind="Document" icon="scroll-text" data-bl-part="">
      quarterly-report
    </ResourceChip>,
    16,
    false,
  ],
  [
    'facet-state',
    <FacetLabel visual={{ role: 'healthy' }} data-bl-part="">
      Running
    </FacetLabel>,
    16,
    true,
  ],
  [
    'facet-kind',
    <FacetLabel visual={{ icon: 'box', tone: 'blue' }} data-bl-part="">
      Orders
    </FacetLabel>,
    16,
    true,
  ],
  ['icon', <Icon name="clock" data-bl-part="" />, 16, true],
  ['kind-tile', <KindTile icon="box" size={16} data-bl-part="" />, 16, true],
];

function Lines() {
  return (
    <div className={styles.case} data-bl-case="lines">
      {PARTS.map(([name, part, height, flowGlyph]) => (
        <div key={name}>
          {(['body', 'caption'] as const).map((variant) => (
            <Text
              key={variant}
              as="p"
              variant={variant}
              data-bl-line={`${name}@${variant === 'body' ? 13 : 12}`}
              data-bl-height={String(height)}
              data-bl-flow-glyph={flowGlyph ? '' : undefined}
            >
              <span data-bl-ref="">Build</span> {part} <span>after</span>
            </Text>
          ))}
        </div>
      ))}
    </div>
  );
}

type Item = { readonly key: string; readonly name: string };
const ROWS: readonly Item[] = [{ key: 'orders-api', name: 'orders-api' }];
const COLUMNS: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    text: (row) => row.name,
    cell: (row) => <span data-bl-cell="name">{row.name}</span>,
  },
  {
    id: 'state',
    header: 'State',
    fit: 'fixed',
    width: 110,
    cell: () => (
      <Status role="running" data-bl-cell="state">
        Running
      </Status>
    ),
  },
  {
    id: 'glyph',
    header: 'Phase',
    fit: 'fixed',
    width: 110,
    cell: () => (
      <>
        <Icon name="clock" data-bl-glyph="" /> <span data-bl-cell="glyph">Waiting</span>
      </>
    ),
  },
  {
    id: 'kind',
    header: 'Kind',
    fit: 'fixed',
    width: 90,
    cell: () => (
      <KindLabel icon="folder" data-bl-cell="kind">
        Dir
      </KindLabel>
    ),
  },
  {
    id: 'access',
    header: 'Access',
    fit: 'fixed',
    width: 80,
    cell: () => <AccessChip mode="read-write" data-bl-cell="access" />,
  },
  {
    id: 'ref',
    header: 'Owner',
    fit: 'fixed',
    width: 150,
    cell: () => (
      <ResourceChip kind="Document" icon="scroll-text" data-bl-cell="ref">
        quarterly-report
      </ResourceChip>
    ),
  },
  {
    id: 'tag',
    header: 'Tag',
    fit: 'fixed',
    width: 90,
    cell: () => (
      <Chip size="small" tone="neutral" data-bl-cell="tag">
        stable
      </Chip>
    ),
  },
  {
    id: 'path',
    header: 'Path',
    fit: 'flex',
    text: () => [{ text: '/etc/ssl/chain.pem', font: 'mono' }],
    cell: () => <code data-bl-cell="path">/etc/ssl/chain.pem</code>,
  },
];

function Table() {
  return (
    <div className={styles.case} data-bl-case="table">
      <DataTable
        label="Items"
        rows={ROWS}
        getRowKey={(row) => row.key}
        columns={COLUMNS}
        maxHeight={120}
      />
    </div>
  );
}

const FACTS: readonly KeyValueRow[] = [
  { id: 'text', label: 'Owner', value: 'payments' },
  { id: 'status', label: 'State', value: <Status role="error">Failed</Status> },
  { id: 'mono', label: 'Image', value: 'registry.example/orders:1.4.2', mono: true },
  {
    id: 'path',
    label: 'Source',
    value: <MiddleEllipsis path>/private/tmp/workspace/plugins/orders-broken</MiddleEllipsis>,
    mono: true,
  },
];

function Facts() {
  return (
    <div className={styles.case} data-bl-case="key-value">
      <KeyValue rows={FACTS} labelWidth={96} />
    </div>
  );
}

function Sections() {
  return (
    <div className={styles.case} data-bl-case="sections">
      <SectionCard
        title="Vault (broken)"
        meta="0.1.0"
        pad
        actions={<Status role="error">Failed</Status>}
        data-bl-section=""
      >
        <Text>Body</Text>
      </SectionCard>
      <Disclosure title="Problems" meta="3 errors" defaultOpen={false} data-bl-disclosure="">
        <Text>Body</Text>
      </Disclosure>
      <PageHeader
        title="Dev plugins"
        subtitle="Plugins linked for development"
        tile={{ icon: 'wrench' }}
        state={{ label: 'Failed', role: 'error' }}
        data-bl-header=""
      />
    </div>
  );
}

const ENTRIES: readonly HomeEntry[] = [
  { id: 'orders', label: 'Orders', icon: 'box', tone: 'blue', state: 'Did not start' },
  { id: 'billing', label: 'Billing', icon: 'package', tone: 'teal', state: undefined },
];
const GROUPS: readonly HomeConnectionGroup[] = [
  {
    plugin: 'orders',
    label: 'Orders',
    named: false,
    waiting: 0,
    unlisted: 0,
    rows: [
      {
        id: 'orders/north',
        plugin: 'orders',
        key: 'north',
        app: 'Orders',
        name: 'north',
        detail: 'north-2',
        identity: connectionIdentity({ plugin: 'orders', key: 'north', name: 'north' }),
        role: 'healthy',
        word: 'Connected',
      },
      {
        id: 'orders/south',
        plugin: 'orders',
        key: 'south',
        app: 'Orders',
        name: 'south',
        identity: connectionIdentity({ plugin: 'orders', key: 'south', name: 'south' }),
        role: 'error',
        word: 'Failed',
        reason: 'The service did not answer.',
      },
    ],
  },
];
const NONE = { rows: [], waiting: 0, unlisted: 0 };
const MODEL: HomeProps['model'] = {
  by: 'none',
  loose: NONE,
  sorted: [],
  untold: new Set(),
  offers: [],
  favourites: {
    ...NONE,
    rows: GROUPS[0].rows.map((row) => ({
      ...row,
      environment: { word: 'Production', production: true },
    })),
  },
  folders: [],
  recent: [],
  groups: GROUPS,
  notes: [],
};
const nothing = (): void => undefined;

function HomeCase() {
  return (
    <div className={styles.frame} data-bl-case="home">
      <Home
        entries={ENTRIES}
        model={MODEL}
        connections="absent"
        empty
        onOpenPlugin={nothing}
        onOpenConnection={nothing}
        onRetry={nothing}
        onLook={nothing}
      />
    </div>
  );
}

const host = createMemoryHost([
  devPlugin({
    id: 'broken',
    name: 'Orders (broken)',
    source: '/private/tmp/ws4/broken',
    phase: 'failed',
    ui: false,
    devServer: undefined,
    stages: [
      { name: 'build', state: 'failed' },
      { name: 'backend', state: 'pending' },
      { name: 'controllers', state: 'pending' },
    ],
    lastBuild: { at: '2026-12-08T10:30:00Z', durationMs: 195 },
    error: 'Plugin build failed: pkg/zz_broken.go:3:8: "os" imported and not used',
    problems: [
      {
        source: 'Go build',
        severity: 'error',
        file: 'pkg/zz_broken.go',
        line: 3,
        column: 8,
        message: '"os" imported and not used',
      },
    ],
    errors: 1,
    actions: [{ action: 'rebuild' }, { action: 'stop' }],
  }),
  devPlugin({
    id: 'ready',
    name: 'Orders (ready)',
    source: '/private/tmp/ws4/ready',
    ui: false,
    devServer: undefined,
    stages: [
      { name: 'build', state: 'ready' },
      { name: 'backend', state: 'ready' },
      { name: 'controllers', state: 'ready' },
    ],
  }),
]);
const DevPlugins = createDevPluginsPage(createDevPluginsStore({ client: host.client })).Page;
// The page draws the store it was made over and reads nothing of what a window gives a host page.
const NO_WINDOW = {} as unknown as HostPageProps;

function DevPluginsCase() {
  return (
    <div className={styles.wide} data-bl-case="dev-plugins">
      <DevPlugins {...NO_WINDOW} />
    </div>
  );
}

createRoot(document.getElementById('root')!).render(
  <ThemeProvider themeId={params.get('theme') ?? undefined}>
    <MenuHost>
      <div className={styles.page}>
        <Lines />
        <Table />
        <Facts />
        <Sections />
        <HomeCase />
        <DevPluginsCase />
      </div>
    </MenuHost>
    <TooltipHost />
  </ThemeProvider>,
);
