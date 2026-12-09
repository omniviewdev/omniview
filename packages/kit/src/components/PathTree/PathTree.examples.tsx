import { AccessChip, Chip, Icon, PathTree, Stack, type AccessMode, type PathTreeRow } from '@omniviewdev/kit';
import styles from './PathTree.examples.module.css';

/** What is at the end of a line: the source of the path, and how it is opened. */
const Source = ({ name, mode }: { readonly name: string; readonly mode: AccessMode }) => (
  <Stack direction="row" gap={4} align="center">
    <Chip size="small" mono>
      {name}
    </Chip>
    <AccessChip mode={mode} />
  </Stack>
);

const LOCATIONS: readonly PathTreeRow[] = [
  { path: '/etc/app', lead: <Icon name="file-cog" />, trail: <Source name="settings" mode="read-only" /> },
  { path: '/etc/app/tls.crt', lead: <Icon name="key-round" />, trail: <Source name="certificate" mode="read-only" />, tip: 'Not updated while running' },
  { path: '/var/lib/data', lead: <Icon name="hard-drive" />, trail: <Source name="data-0" mode="read-write" /> },
  { path: '/tmp', lead: <Icon name="folder" />, trail: <Source name="memory" mode="read-write" /> },
];

/** Paths as a tree: a path under another is nested under it and written from it, a guide runs down each level, and each row has a slot before its path and one at the end of the line. The whole path of a nested row is its tip, and a row may add a reason under it. */
export const Default = () => (
  <div className={styles.frame}>
    <PathTree label="Locations" rows={LOCATIONS} />
  </div>
);

/** A run of directories that lead one way is one label, and a directory that leads two ways is a line of its own, with no slots, because no row names it. */
export const Folded = () => (
  <div className={styles.frame}>
    <PathTree
      label="Tools"
      rows={[
        { path: '/opt/tools/bin/run', lead: <Icon name="box" />, trail: <Source name="toolbox" mode="read-only" /> },
        { path: '/var/lib/data', lead: <Icon name="hard-drive" />, trail: <Source name="data-0" mode="read-write" /> },
        { path: '/var/lib/cache', lead: <Icon name="hard-drive" />, trail: <Source name="data-1" mode="read-write" /> },
      ]}
    />
  </div>
);

/** A row may name the root: the tree is then under it, and the paths under it are written from it. */
export const Root = () => (
  <div className={styles.frame}>
    <PathTree
      label="Locations"
      rows={[
        { path: '/', lead: <Icon name="box" />, trail: <Source name="image" mode="read-only" /> },
        { path: '/etc/app', lead: <Icon name="file-cog" />, trail: <Source name="settings" mode="read-only" /> },
        { path: '/etc/app/tls.crt', lead: <Icon name="key-round" />, trail: <Source name="certificate" mode="read-only" /> },
        { path: '/tmp', lead: <Icon name="folder" />, trail: <Source name="memory" mode="read-write" /> },
      ]}
    />
  </div>
);

/** A path longer than its line gives way in the middle, so that its end tells it from the others; it is read whole, and its tip is the whole path. */
export const LongPaths = () => (
  <div className={styles.narrow}>
    <PathTree
      label="Locations"
      rows={[
        { path: '/var/lib/containers/storage/overlay-layers/layer-7d8c6f49b-x7k2m', trail: <AccessChip mode="read-write" /> },
        { path: '/var/lib/containers/storage/overlay-layers/layer-7d8c6f49b-x7k2m/diff', trail: <AccessChip mode="read-only" /> },
        { path: '/srv/exports/reports/quarterly/2026/summary-of-everything.csv' },
      ]}
    />
  </div>
);

/** Rows that have only a path: a tree of names, with no slots. */
export const PathsOnly = () => (
  <div className={styles.frame}>
    <PathTree label="Files" rows={[{ path: '/srv/app/index.html' }, { path: '/srv/app/static/site.css' }, { path: '/srv/app/static/site.js' }, { path: '/srv/logs' }]} />
  </div>
);
