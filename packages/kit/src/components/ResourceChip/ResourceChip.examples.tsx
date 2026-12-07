import {
  AccessChip,
  ChipRow,
  DataTable,
  KindLabel,
  LinkProvider,
  ResourceChip,
  Stack,
  type AccessMode,
  type ChipRowItem,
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

/** A reference to a thing that has no page of its own: its kind's glyph and its name, as text. The kind is said to a screen reader and in the tip: hover it. */
export const Static = () => (
  <ResourceChip kind="Secret" icon="key-round">
    orders-credentials
  </ResourceChip>
);

/** A reference to a thing that has a page: the name in the link colour, a link with the address and the clicks of a `Link`, and the name underlined while the pointer is on it. Hover, Tab to it, or click it. */
export const Linked = () => (
  <LinkProvider handler={QUIET}>
    <ResourceChip kind="Secret" icon="key-round" to={{ page: 'secrets', params: { name: 'orders-credentials' } }}>
      orders-credentials
    </ResourceChip>
  </LinkProvider>
);

/** No glyph: a chip that only names, where the column beside it already says the kind. */
export const WithoutGlyph = () => <ResourceChip kind="Secret">orders-credentials</ResourceChip>;

/** A path or an identifier in the code face. */
export const Mono = () => (
  <ResourceChip icon="folder" mono>
    /var/lib/orders/data
  </ResourceChip>
);

/** A short name with the words of the tip: the chip says "Token" and the tip says what it is. The tip always starts with the whole name. */
export const WithTip = () => (
  <ResourceChip kind="Service account" icon="shield-check" tip="Audience vault">
    Token
  </ResourceChip>
);

/** A box narrower than the name: the start gives way with an ellipsis and the end stays whole, in a link as in text. */
export const Narrow = () => (
  <div className={styles.narrow}>
    <LinkProvider handler={QUIET}>
      <Stack gap={4} align="start">
        <ResourceChip kind="Secret" icon="key-round" tail={8} to={{ page: 'secrets', params: { name: 'orders-credentials-for-the-reconciliation-worker-7x5nx' } }}>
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
  readonly volume: string;
  /** The first row of a volume says the volume; the rows of its other mounts say only the mount. */
  readonly first: boolean;
  readonly kind: { readonly icon: IconName; readonly word: string; readonly name: string };
  readonly source: readonly ChipRowItem[];
  readonly path: string;
  readonly access: AccessMode;
};

const config: ChipRowItem = {
  key: 'orders-config',
  label: 'orders-config',
  node: (
    <ResourceChip kind="ConfigMap" to={{ page: 'configs', params: { name: 'orders-config' } }}>
      orders-config
    </ResourceChip>
  ),
};
const claim: ChipRowItem = { key: 'orders-data', label: 'orders-data', node: <ResourceChip kind="PersistentVolumeClaim">orders-data</ResourceChip> };
const medium: ChipRowItem = { key: 'medium', label: 'Memory · 64 MiB limit', node: <span className={styles.fact}>Memory · 64 MiB limit</span> };

const ROWS: readonly Row[] = [
  { key: 'config', volume: 'config', first: true, kind: { icon: 'file-cog', word: 'ConfigMap', name: 'Configuration map' }, source: [config], path: '/etc/orders', access: 'read-only' },
  { key: 'data#1', volume: 'data', first: true, kind: { icon: 'hard-drive-download', word: 'Claim', name: 'Storage claim' }, source: [claim], path: '/var/lib/orders', access: 'read-write' },
  { key: 'data#2', volume: 'data', first: false, kind: { icon: 'hard-drive-download', word: 'Claim', name: 'Storage claim' }, source: [], path: '/shared/orders', access: 'read-only' },
  { key: 'scratch', volume: 'scratch', first: true, kind: { icon: 'folder', word: 'EmptyDir', name: 'Scratch space' }, source: [medium], path: '/tmp/scratch', access: 'read-write' },
];

const COLUMNS: ReadonlyArray<DataTableColumn<Row>> = [
  { id: 'name', header: 'Name', fit: 'id', text: (row) => row.volume, cell: (row) => row.volume },
  {
    id: 'kind',
    header: 'Type',
    fit: 'fixed',
    width: 120,
    cell: (row) =>
      row.first ? (
        <KindLabel icon={row.kind.icon} name={row.kind.name}>
          {row.kind.word}
        </KindLabel>
      ) : null,
  },
  { id: 'source', header: 'Source', fit: 'flex', text: (row) => row.source.map((item) => item.label).join(' '), cell: (row) => (row.first ? <ChipRow items={row.source} /> : null) },
  { id: 'path', header: 'Mounted at', fit: 'flex', text: (row) => [{ text: row.path, font: 'mono' }], cell: (row) => <code>{row.path}</code> },
  { id: 'access', header: 'Access', fit: 'fixed', width: 72, cell: (row) => <AccessChip mode={row.access} /> },
];

/** The parts in the cells of a table: each is as tall as a line of text, so the rows stay 24 px; a volume mounted twice is two rows with a rule above its first; a link and a plain chip sit in one cell. */
export const InTable = () => (
  <LinkProvider handler={QUIET}>
    <DataTable label="Volumes" rows={ROWS} getRowKey={(row) => row.key} columns={COLUMNS} groupStart={(row) => row.first} rowsAreImmutable />
  </LinkProvider>
);
