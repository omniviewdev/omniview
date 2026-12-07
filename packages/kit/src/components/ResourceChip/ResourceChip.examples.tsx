import {
  AccessChip,
  DataTable,
  KindLabel,
  LinkProvider,
  ResourceChip,
  Stack,
  type AccessMode,
  type DataTableColumn,
  type IconName,
  type LinkHandler,
  type LinkTarget,
} from '@omniviewdev/kit';
import styles from './ResourceChip.examples.module.css';

const hrefOf = (target: LinkTarget) => {
  const params = Object.entries<string>(target.params ?? {}).map(([key, value]) => `${key}=${value}`);
  return `#/${target.page}${params.length === 0 ? '' : `?${params.join('&')}`}`;
};

// A handler that goes nowhere: the examples are about the look of the chip.
const QUIET: LinkHandler = { hrefOf, onOpen: () => undefined };

/** A reference to a thing that has no page of its own: its kind's glyph and its name, as text. */
export const Static = () => <ResourceChip icon="key-round">orders-credentials</ResourceChip>;

/** A reference to a thing that has a page: the name in the link colour, a link with the address and the clicks of a `Link`. Hover, Tab to it, or click it. */
export const Linked = () => (
  <LinkProvider handler={QUIET}>
    <ResourceChip icon="key-round" to={{ page: 'secrets', params: { name: 'orders-credentials' } }}>
      orders-credentials
    </ResourceChip>
  </LinkProvider>
);

/** No glyph: a chip that only names. */
export const WithoutGlyph = () => <ResourceChip>orders-credentials</ResourceChip>;

/** A path or an identifier in the code face. */
export const Mono = () => (
  <ResourceChip icon="folder" mono>
    /var/lib/orders/data
  </ResourceChip>
);

/** A tip for what the chip is, from `tip()`: the glyph alone does not say it. Hover it. */
export const WithTip = () => (
  <LinkProvider handler={QUIET}>
    <ResourceChip icon="database" to={{ page: 'claims', params: { name: 'orders-data' } }} data-ov-tip="Claim orders-data">
      orders-data
    </ResourceChip>
  </LinkProvider>
);

/** A box narrower than the name: the start gives way with an ellipsis and the end stays whole, in a link as in text. */
export const Narrow = () => (
  <div className={styles.narrow}>
    <LinkProvider handler={QUIET}>
      <Stack gap={4} align="start">
        <ResourceChip icon="key-round" tail={8} to={{ page: 'secrets', params: { name: 'orders-credentials-for-the-reconciliation-worker-7x5nx' } }}>
          orders-credentials-for-the-reconciliation-worker-7x5nx
        </ResourceChip>
        <ResourceChip icon="folder" mono tail={12}>
          /var/lib/orders/plugins/shared/mounts/data
        </ResourceChip>
      </Stack>
    </LinkProvider>
  </div>
);

type Row = {
  readonly key: string;
  readonly name: string;
  readonly kind: { readonly icon: IconName; readonly word: string; readonly name: string };
  readonly source: ReadonlyArray<{ readonly icon: IconName; readonly name: string; readonly to?: LinkTarget; readonly mono?: boolean }>;
  readonly path: string;
  readonly access: AccessMode;
};

const ROWS: readonly Row[] = [
  {
    key: 'config',
    name: 'config',
    kind: { icon: 'file-cog', word: 'ConfigMap', name: 'Configuration map' },
    source: [{ icon: 'file-cog', name: 'orders-config', to: { page: 'configs', params: { name: 'orders-config' } } }],
    path: '/etc/orders',
    access: 'read-only',
  },
  {
    key: 'data',
    name: 'data',
    kind: { icon: 'database', word: 'Claim', name: 'Storage claim' },
    source: [{ icon: 'database', name: 'orders-data', to: { page: 'claims', params: { name: 'orders-data' } } }],
    path: '/var/lib/orders',
    access: 'read-write',
  },
  {
    key: 'scratch',
    name: 'scratch',
    kind: { icon: 'folder', word: 'Scratch', name: 'Scratch space' },
    source: [
      { icon: 'hard-drive', name: 'Node disk' },
      { icon: 'ruler', name: '64 MiB limit' },
    ],
    path: '/tmp/scratch',
    access: 'read-write',
  },
];

const COLUMNS: ReadonlyArray<DataTableColumn<Row>> = [
  { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => row.name },
  {
    id: 'kind',
    header: 'Type',
    fit: 'fixed',
    width: 128,
    cell: (row) => (
      <KindLabel icon={row.kind.icon} name={row.kind.name}>
        {row.kind.word}
      </KindLabel>
    ),
  },
  {
    id: 'source',
    header: 'Source',
    fit: 'flex',
    text: (row) => row.source.map((chip) => chip.name).join(' '),
    cell: (row) => (
      <Stack direction="row" gap={4}>
        {row.source.map((chip) => (
          <ResourceChip key={chip.name} icon={chip.icon} to={chip.to} mono={chip.mono}>
            {chip.name}
          </ResourceChip>
        ))}
      </Stack>
    ),
  },
  { id: 'path', header: 'Mounted at', fit: 'flex', text: (row) => [{ text: row.path, font: 'mono' }], cell: (row) => <code>{row.path}</code> },
  { id: 'access', header: 'Access', fit: 'fixed', width: 72, cell: (row) => <AccessChip mode={row.access} /> },
];

/** The three chips in the cells of a table: each is as tall as a line of text, so the rows stay 24 px, and a link and a plain chip sit in one cell. */
export const InTable = () => (
  <LinkProvider handler={QUIET}>
    <DataTable label="Volumes" rows={ROWS} getRowKey={(row) => row.key} columns={COLUMNS} rowsAreImmutable />
  </LinkProvider>
);
