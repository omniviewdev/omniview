import {
  AccessChip,
  Chip,
  KeyValue,
  PathTree,
  type PathTreeColumn,
  type PathTreeRow,
} from '@omniviewdev/kit';
import styles from './PathTree.examples.module.css';

const COLUMNS: readonly PathTreeColumn[] = [
  { id: 'source', label: 'Source' },
  { id: 'subpath', label: 'Part' },
  { id: 'object', label: 'Object' },
  { id: 'access', label: 'Access', align: 'end' },
];

const Kind = ({
  icon,
  children,
}: {
  readonly icon: 'file-cog' | 'hard-drive' | 'folder' | 'key-round' | 'box';
  readonly children: string;
}) => (
  <Chip size="small" icon={icon}>
    {children}
  </Chip>
);

const LOCATIONS: readonly PathTreeRow[] = [
  {
    path: '/',
    icon: 'box',
    type: 'Image',
    cells: { source: 'image', access: <AccessChip mode="read-only" /> },
  },
  {
    path: '/etc/app/app.ini',
    icon: 'file-cog',
    type: 'Settings',
    cells: {
      source: 'app-settings',
      subpath: 'app.ini',
      object: 'app-settings',
      access: <AccessChip mode="read-only" />,
    },
  },
  {
    path: '/etc/app/provisioning/providers.yaml',
    icon: 'file-cog',
    type: 'Settings',
    cells: {
      source: 'app-providers',
      subpath: 'provider.yaml',
      object: 'app-provisioning-providers',
      access: <AccessChip mode="read-only" />,
    },
  },
  {
    path: '/etc/app/provisioning/datasources',
    icon: 'folder',
    type: 'Scratch',
    cells: { source: 'node disk', access: <AccessChip mode="read-write" /> },
  },
  {
    path: '/tmp',
    icon: 'folder',
    type: 'Scratch',
    cells: { source: 'node disk', access: <AccessChip mode="read-write" /> },
  },
  {
    path: '/var/lib/data',
    icon: 'hard-drive',
    cells: { source: 'data-0', access: <AccessChip mode="read-write" /> },
  },
];

/** A line for each segment of each path, nested and indented a level for each, with a guide for each level: the name first and the type after it, then the facts in columns that line up whatever the depth of their lines. A directory that no row names is muted and has no type and no cells. */
export const Default = () => (
  <div className={styles.wide}>
    <PathTree label="Locations" columns={COLUMNS} rows={LOCATIONS} />
  </div>
);

const KEYS: readonly PathTreeRow[] = [
  {
    path: '/etc/app',
    type: <Kind icon="file-cog">Settings</Kind>,
    cells: { source: 'app-settings', access: <AccessChip mode="read-only" /> },
    details: (
      <KeyValue
        columns={2}
        rows={[
          { label: 'app.ini', value: '2.1 KiB', mono: true },
          { label: 'tls.crt', value: '1.4 KiB', mono: true },
          { label: 'providers.yaml', value: '312 B', mono: true },
          { label: 'datasources.yaml', value: '840 B', mono: true },
        ]}
      />
    ),
  },
  {
    path: '/etc/app/tls.crt',
    type: <Kind icon="key-round">Secret</Kind>,
    cells: { source: 'app-tls', access: <AccessChip mode="read-only" /> },
  },
  {
    path: '/tmp',
    type: <Kind icon="folder">Scratch</Kind>,
    cells: { source: 'node disk', access: <AccessChip mode="read-write" /> },
  },
];

/** A line with lines under it opens and closes them with a toggle before its name, open to begin with; a row that has details opens and closes what is under it the same way, closed to begin with. The toggles are Tab stops. */
export const Expandable = () => (
  <div className={styles.wide}>
    <PathTree
      label="Locations"
      columns={COLUMNS.filter((column) => column.id === 'source' || column.id === 'access')}
      rows={KEYS}
    />
  </div>
);

/** A run of directories that lead one way is a line for each of them: nothing is folded into one label. */
export const Nested = () => (
  <div className={styles.frame}>
    <PathTree
      label="Tools"
      rows={[
        { path: '/opt/tools/bin/run', type: <Kind icon="box">Image</Kind> },
        { path: '/var/lib/data', type: <Kind icon="hard-drive">Disk</Kind> },
        { path: '/var/lib/cache', type: <Kind icon="hard-drive">Disk</Kind> },
      ]}
    />
  </div>
);

/** A row may name the root: the tree is then under it. */
export const Root = () => (
  <div className={styles.frame}>
    <PathTree
      label="Locations"
      rows={[
        { path: '/', type: <Kind icon="box">Image</Kind> },
        { path: '/etc/app', type: <Kind icon="file-cog">Settings</Kind> },
        { path: '/tmp', type: <Kind icon="folder">Scratch</Kind> },
      ]}
    />
  </div>
);

/** A name longer than its line gives way in the middle, so that its end tells it from the others; it is read whole, and its tip is the whole path. */
export const LongNames = () => (
  <div className={styles.narrow}>
    <PathTree
      label="Locations"
      columns={[{ id: 'access', label: 'Access', align: 'end' }]}
      rows={[
        {
          path: '/var/lib/containers/storage/layer-7d8c6f49b-x7k2m',
          type: <Kind icon="hard-drive">Disk</Kind>,
          cells: { access: <AccessChip mode="read-write" /> },
        },
        {
          path: '/srv/exports/reports/quarterly-summary-of-everything.csv',
          cells: { access: <AccessChip mode="read-only" /> },
        },
      ]}
    />
  </div>
);

/** Rows that have only a path: a tree of names, with no type and no cells. */
export const PathsOnly = () => (
  <div className={styles.frame}>
    <PathTree
      label="Files"
      rows={[
        { path: '/srv/app/index.html' },
        { path: '/srv/app/static/site.css' },
        { path: '/srv/app/static/site.js' },
        { path: '/srv/logs' },
      ]}
    />
  </div>
);

/** In a narrow pane, the last end-aligned cell stays beside the path. Other facts stack under the path with their labels. */
export const Narrow = () => (
  <div className={styles.compact}>
    <PathTree label="Locations" columns={COLUMNS} rows={LOCATIONS.slice(0, 4)} />
  </div>
);
