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
  type PageLinkTarget,
  VisualSourceProvider,
} from '@omniviewdev/kit';
import styles from './ResourceChip.examples.module.css';

const hrefOf = (target: PageLinkTarget) => {
  const params = Object.entries<string>(target.params ?? {}).map(
    ([key, value]) => `${key}=${value}`,
  );
  return `#/${target.page}${params.length === 0 ? '' : `?${params.join('&')}`}`;
};

// A handler that goes nowhere: the examples are about the look of the chip.
const QUIET: LinkHandler = { hrefOf, onOpen: () => undefined };

/** A reference to a thing that has no page of its own: its kind's glyph and its name, as text. The kind is said to a screen reader and in the tip: hover it. */
export const Static = () => (
  <ResourceChip kind="Document" icon="scroll-text">
    quarterly-report
  </ResourceChip>
);

/** A reference to a thing that has a page: the name in the link colour, a link with the address and the clicks of a `Link`, and the name underlined while the pointer is on it. Hover, Tab to it, or click it. */
export const Linked = () => (
  <LinkProvider handler={QUIET}>
    <ResourceChip
      kind="Document"
      icon="scroll-text"
      to={{ page: 'documents', params: { name: 'quarterly-report' } }}
    >
      quarterly-report
    </ResourceChip>
  </LinkProvider>
);

/** No glyph: a chip that only names, where the column beside it already says the kind. */
export const WithoutGlyph = () => <ResourceChip kind="Document">quarterly-report</ResourceChip>;

/** A path or an identifier in the code face. */
export const Mono = () => (
  <ResourceChip icon="folder" mono>
    /var/lib/reports/data
  </ResourceChip>
);

/** A short name with the words of the tip: the chip says "Token" and the tip says what it is. The tip always starts with the whole name. */
export const WithTip = () => (
  <ResourceChip kind="Account" icon="shield-check" tip="Expires in 3 days">
    Token
  </ResourceChip>
);

/** A box narrower than the name: the start gives way with an ellipsis and the end stays whole, in a link as in text. */
export const Narrow = () => (
  <div className={styles.narrow}>
    <LinkProvider handler={QUIET}>
      <Stack gap={4} align="start">
        <ResourceChip
          kind="Document"
          icon="scroll-text"
          tail={8}
          to={{
            page: 'documents',
            params: { name: 'quarterly-report-for-the-reconciliation-team-7x5nx' },
          }}
        >
          quarterly-report-for-the-reconciliation-team-7x5nx
        </ResourceChip>
        <ResourceChip icon="folder" mono tail={12}>
          /var/lib/reports/plugins/shared/mounts/data
        </ResourceChip>
      </Stack>
    </LinkProvider>
  </div>
);

type Row = {
  readonly key: string;
  readonly name: string;
  /** The first row of a file says the file; the rows of its other handles say only the handle. */
  readonly first: boolean;
  readonly kind: { readonly icon: IconName; readonly word: string; readonly name: string };
  readonly owners: readonly ChipRowItem[];
  readonly path: string;
  readonly access: AccessMode;
};

const process = (name: string): ChipRowItem => ({
  key: name,
  label: name,
  chrome: 30,
  node: (
    <ResourceChip kind="Process" icon="activity" to={{ page: 'processes', params: { name } }}>
      {name}
    </ResourceChip>
  ),
});
const memory: ChipRowItem = {
  key: 'memory',
  label: 'Shared memory · 64 MiB',
  node: <span className={styles.fact}>Shared memory · 64 MiB</span>,
};

const FILE = { icon: 'scroll-text', word: 'File', name: 'Regular file' } as const;
const ROWS: readonly Row[] = [
  {
    key: 'report',
    name: 'report.csv',
    first: true,
    kind: FILE,
    owners: [process('indexer')],
    path: '/home/user/data/report.csv',
    access: 'read-only',
  },
  {
    key: 'log#1',
    name: 'app.log',
    first: true,
    kind: FILE,
    owners: [process('exporter'), process('indexer')],
    path: '/var/log/app.log',
    access: 'read-write',
  },
  {
    key: 'log#2',
    name: 'app.log',
    first: false,
    kind: FILE,
    owners: [],
    path: '/var/log/app.log.1',
    access: 'read-only',
  },
  {
    key: 'queue',
    name: 'queue',
    first: true,
    kind: { icon: 'split', word: 'Pipe', name: 'Pipe' },
    owners: [memory],
    path: '/run/queue',
    access: 'read-write',
  },
];

const COLUMNS: ReadonlyArray<DataTableColumn<Row>> = [
  { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => row.name },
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
  {
    id: 'owners',
    header: 'Opened by',
    fit: 'flex',
    text: (row) => row.owners.map((item) => item.label).join(' '),
    cell: (row) => (row.first ? <ChipRow items={row.owners} /> : null),
  },
  {
    id: 'path',
    header: 'Path',
    fit: 'flex',
    text: (row) => [{ text: row.path, font: 'mono' }],
    cell: (row) => <code>{row.path}</code>,
  },
  {
    id: 'access',
    header: 'Access',
    fit: 'fixed',
    width: 72,
    cell: (row) => <AccessChip mode={row.access} />,
  },
];

/** The parts in the cells of a table: each is as tall as a line of text, so the rows stay 24 px; a file with two handles is two rows with a rule above its first; a link and a plain chip sit in one cell. */
export const InTable = () => (
  <LinkProvider handler={QUIET}>
    <DataTable
      label="Open files"
      rows={ROWS}
      getRowKey={(row) => row.key}
      columns={COLUMNS}
      groupStart={(row) => row.first}
      rowsAreImmutable
    />
  </LinkProvider>
);

// The image travels with the example: a page that shows it serves no file of its own.
const IMAGE_VISUAL = {
  src: `data:image/svg+xml,${encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="7" fill="#f46800"/><path d="M4 10.5 7 7l2 2 3-3.5" fill="none" stroke="#fff" stroke-width="1.6"/></svg>')}`,
};
const IMAGE = { get: () => IMAGE_VISUAL, subscribe: () => () => undefined };

/** A visual that is an image (a product's mark) is drawn as one, in the glyph's box; the glyph stands in if it fails. */
export const WithImage = () => (
  <VisualSourceProvider source={IMAGE}>
    <ResourceChip kind="Deployment" icon="box" visual="res:grafana">
      omniview-metrics-grafana
    </ResourceChip>
  </VisualSourceProvider>
);
