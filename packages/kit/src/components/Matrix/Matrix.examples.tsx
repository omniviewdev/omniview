import {
  Checkbox,
  Field,
  LinkProvider,
  Matrix,
  SegmentedControl,
  Select,
  Stack,
  Text,
  type LinkHandler,
  type PageLinkTarget,
  type MatrixHeader,
  type MatrixMark,
} from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './Matrix.examples.module.css';

const hrefOf = (target: PageLinkTarget) => `#/${target.page}/${target.params?.name ?? ''}`;

// A handler that goes nowhere: the examples are about the look of the matrix.
const QUIET: LinkHandler = { hrefOf, onOpen: () => undefined };

const UNITS: readonly MatrixHeader[] = [
  { id: 'api', label: 'api', visual: { fallback: 'server' } },
  { id: 'worker', label: 'worker', visual: { fallback: 'server' } },
  { id: 'cache', label: 'cache', visual: { fallback: 'server' } },
];

const SOURCES: readonly MatrixHeader[] = [
  { id: 'settings', label: 'settings' },
  { id: 'tls', label: 'tls' },
  { id: 'queue', label: 'queue' },
];

const TABLES: readonly MatrixHeader[] = [
  { id: 'prod', label: 'prod-rt', hue: 'blue' },
  { id: 'nonprod', label: 'nonprod-rt', hue: 'amber' },
  { id: 'shared', label: 'shared-rt', hue: 'purple' },
  { id: 'egress', label: 'egress-rt', hue: 'green' },
];
const ASSOCIATED: MatrixMark = { label: 'Associated', text: 'A', tone: 'info' };
const PROPAGATES: MatrixMark = {
  label: 'Propagates its routes',
  icon: 'arrow-right',
  tone: 'muted',
};
const ROUTING: Readonly<Record<string, Readonly<Record<string, MatrixMark>>>> = {
  'prod-main': { prod: ASSOCIATED, shared: PROPAGATES },
  'data-platform': { prod: ASSOCIATED, shared: PROPAGATES },
  'staging-main': { nonprod: ASSOCIATED },
  'shared-services': { prod: PROPAGATES, shared: ASSOCIATED },
  'corp-hq-vpn': { prod: PROPAGATES, nonprod: PROPAGATES, shared: ASSOCIATED },
};

/** Which table each member is associated with and which it propagates its routes to: each column carries the hue its table has on the map beside it. */
export const Propagation = () => (
  <Matrix
    label="Association and propagation"
    corner="Attachments"
    rows={Object.keys(ROUTING).map((id) => ({ id, label: id }))}
    columns={TABLES}
    cell={(row, column) => ROUTING[row]?.[column] ?? null}
  />
);

const VARIABLE: MatrixMark = { label: 'Read as a variable', icon: 'code' };
const FILE: MatrixMark = { label: 'Read as a file', icon: 'file-cog' };
const PULL: MatrixMark = { label: 'Used to pull an image', icon: 'download' };

const RELATIONS: Readonly<Record<string, MatrixMark | readonly MatrixMark[]>> = {
  'api/settings': [VARIABLE, FILE],
  'api/tls': FILE,
  'worker/settings': VARIABLE,
  'worker/queue': { label: 'Read as a variable, 4 times', icon: 'code', text: '4' },
  'cache/tls': PULL,
};

const relation = (row: string, column: string) => RELATIONS[`${row}/${column}`] ?? null;

/** Rows and columns are things, and a cell is one mark of how a row relates to a column: a glyph with a short text, or several marks in one cell, or a dash for none. Every mark has its words as its tip. */
export const Default = () => (
  <div className={styles.frame}>
    <Matrix
      label="Sources used by each unit"
      corner="Units"
      rows={UNITS}
      columns={SOURCES}
      cell={relation}
    />
  </div>
);

const CHECKS: readonly MatrixHeader[] = [
  { id: 'escalation', label: 'Escalation' },
  { id: 'root', label: 'Root' },
  { id: 'caps', label: 'Capabilities' },
  { id: 'profile', label: 'Profile' },
];

const PASS = (what: string): MatrixMark => ({
  label: `${what} passes`,
  icon: 'check',
  tone: 'success',
});
const WARN = (what: string): MatrixMark => ({
  label: `${what} needs attention`,
  icon: 'triangle-alert',
  tone: 'warning',
});
const FAIL = (what: string): MatrixMark => ({
  label: `${what} fails`,
  icon: 'status-error',
  tone: 'error',
});

const RESULTS: Readonly<Record<string, MatrixMark>> = {
  'api/escalation': PASS('Escalation'),
  'api/root': PASS('Root'),
  'api/caps': PASS('Capabilities'),
  'worker/escalation': WARN('Escalation'),
  'worker/root': PASS('Root'),
  'worker/caps': WARN('Capabilities'),
  'cache/escalation': FAIL('Escalation'),
  'cache/root': FAIL('Root'),
};

/** A mark in a state: the glyph is the state's, and its colour is the role's, so that the state is never colour alone; the words are the tip. */
export const States = () => (
  <div className={styles.frame}>
    <Matrix
      label="Checks by unit"
      corner="Units"
      rows={UNITS}
      columns={CHECKS}
      cell={(row, column) => RESULTS[`${row}/${column}`] ?? null}
    />
  </div>
);

const MANY: readonly MatrixMark[] = ['One', 'Two', 'Three', 'Four', 'Five'].map((name) => ({
  label: `Used by ${name}`,
  text: name.slice(0, 1),
}));

/** A cell with more than three marks draws three and counts the rest, whose words are the tip of the count. */
export const ManyMarks = () => (
  <div className={styles.frame}>
    <Matrix
      label="Uses"
      corner="Units"
      rows={UNITS.slice(0, 2)}
      columns={SOURCES.slice(0, 2)}
      cell={(row, column) => (row === 'api' && column === 'settings' ? MANY : null)}
    />
  </div>
);

const LONG: readonly MatrixHeader[] = [
  { id: 'settings', label: 'database-settings', visual: { fallback: 'database' } },
  { id: 'tls', label: 'certificate-bundle', visual: { fallback: 'key-round' } },
  { id: 'queue', label: 'queue' },
];

/** A column name longer than twelve characters turns every column name upright, so that the columns are as narrow as their marks; a glyph stays upright over its name, a name that does not fit its 160 px is cut in the middle, and the whole name is the tip. */
export const UprightNames = () => (
  <div className={styles.frame}>
    <Matrix
      label="Sources used by each unit"
      corner="Units"
      rows={UNITS}
      columns={LONG}
      cell={relation}
    />
  </div>
);

const GROUPED: readonly MatrixHeader[] = [
  {
    id: 'api',
    label: 'api',
    visual: { fallback: 'server' },
    group: { id: 'run', label: 'Runtime' },
  },
  {
    id: 'worker',
    label: 'worker',
    visual: { fallback: 'server' },
    group: { id: 'run', label: 'Runtime' },
  },
  {
    id: 'cache',
    label: 'cache',
    visual: { fallback: 'database' },
    group: { id: 'store', label: 'Storage' },
  },
];

const NAMED_SOURCES: readonly MatrixHeader[] = [
  { id: 'queue', label: 'Queue' },
  { id: 'settings', label: 'Settings' },
  { id: 'tls', label: 'Credential bundle' },
];

const PROFILE_READ: MatrixMark = {
  label: 'Read for two profiles',
  icon: 'key-round',
  text: '2',
  tone: 'info',
  details: { label: 'Profiles', values: ['nightly-reporting', 'on-demand'] },
};
const RUNNING = GROUPED.slice(0, 2);
const SCOPES = [
  { value: 'declared', label: 'Declared' },
  { value: 'discovered', label: 'Discovered' },
] as const;

function profileUsage(row: string, column: string) {
  if (row === 'api' && column === 'settings') {
    return PROFILE_READ;
  }

  return row === 'worker' && column === 'tls' ? Matrix.notApplicable : relation(row, column);
}

/** Change the scope right in the corner. An unavailable source is shaded; a source that could be used but isn't has a dash. */
export function Expanded() {
  const [scope, setScope] = useState<'declared' | 'discovered'>('discovered');
  return (
    <div className={styles.frame}>
      <Matrix
        layout="expanded"
        label="Sources used by profile"
        corner=""
        cornerControl={
          <SegmentedControl
            label="Unit scope"
            options={SCOPES}
            value={scope}
            onValueChange={setScope}
          />
        }
        rows={scope === 'discovered' ? GROUPED : RUNNING}
        columns={NAMED_SOURCES}
        cell={profileUsage}
      />
    </div>
  );
}

// The report supplies the ranges and counts. Only authorized regions include inspection details.
const RANGES = [
  { id: 'early', label: '08:00–10:00' },
  { id: 'mid', label: '10:00–14:00' },
  { id: 'late', label: '14:00–16:00' },
] as const;
type Reading = MatrixMark | typeof Matrix.notApplicable | null;
type Region = MatrixHeader & {
  readonly detail?: string;
  readonly cells: Readonly<Record<string, Reading>>;
};
const ZERO: MatrixMark = { label: 'Zero failures', icon: 'check', text: '0', tone: 'success' };
const UNKNOWN: MatrixMark = { label: 'No observation', text: 'Unknown', tone: 'muted' };
const DENIED: MatrixMark = { label: 'Access denied', text: 'Denied', tone: 'warning' };
const REGIONS: readonly Region[] = [
  {
    id: 'east',
    label: 'us-east-1',
    detail: 'Virginia · Gateway failed at 14:12 and Checkout at 15:08 UTC.',
    cells: {
      early: ZERO,
      mid: UNKNOWN,
      late: {
        label: 'Two failures',
        icon: 'status-error',
        text: '2',
        tone: 'error',
        details: { label: 'Affected services', values: ['Gateway', 'Checkout'] },
      },
    },
  },
  {
    id: 'west',
    label: 'eu-west-1',
    detail: 'Ireland · Monitoring started at 10:00 UTC. All checks passed.',
    cells: { early: Matrix.notApplicable, mid: ZERO, late: ZERO },
  },
  {
    id: 'central',
    label: 'eu-central-1',
    detail: 'Frankfurt · Checks paused for maintenance from 14:00 to 16:00 UTC.',
    cells: {
      early: ZERO,
      mid: { label: 'One failure', icon: 'triangle-alert', text: '1', tone: 'warning' },
      late: null,
    },
  },
  { id: 'south', label: 'ap-south-1', cells: { early: DENIED, mid: DENIED, late: DENIED } },
];
const BY_REGION = new Map(REGIONS.map((region) => [region.id, region]));
const INSPECTION_OPTIONS = [
  { value: '', label: 'All regions' },
  ...REGIONS.flatMap((region) =>
    region.detail === undefined ? [] : [{ value: region.id, label: region.label }],
  ),
];
const reading = (row: string, column: string) => {
  const value = BY_REGION.get(row)?.cells[column];
  return value === undefined ? UNKNOWN : value;
};

/** Compare failed checks across UTC ranges. Inspect a region or choose All regions to clear its detail. */
export function Comparison() {
  const [region, setRegion] = useState('');
  const selected = BY_REGION.get(region);
  return (
    <div className={styles.fluid}>
      <Stack gap={8}>
        <Field label="Inspect region" layout="stacked">
          <Select options={INSPECTION_OPTIONS} value={region} onValueChange={setRegion} />
        </Field>
        <Matrix
          label="Failed checks by region (UTC)"
          corner="Region · UTC"
          layout="expanded"
          columns={RANGES}
          rows={
            selected
              ? REGIONS.map((row) =>
                  row === selected ? { ...row, label: `${row.label} · Selected` } : row,
                )
              : REGIONS
          }
          cell={reading}
        />
        <Text variant="caption">
          Failed checks · Zero means all passed. A dash means no checks ran. Shaded cells fall
          outside monitoring.
        </Text>
        <div role="status">
          {selected && (
            <Text selectable>
              {selected.label} · {selected.detail}
            </Text>
          )}
        </div>
      </Stack>
    </div>
  );
}

const ACTIONS: readonly MatrixHeader[] = [
  'get',
  'list',
  'open',
  'add',
  'copy',
  'move',
  'rename',
  'archive',
  'restore',
  'delete',
  'deletecollection',
].map((label) => ({ id: label, label }));
const SUPPORTED: MatrixMark = { label: 'Supported', icon: 'check', tone: 'success' };
const INVENTORY: readonly MatrixHeader[] = Array.from({ length: 180 }, (_, i) => {
  const section = String(Math.floor(i / 30) + 1);
  const label =
    i === 65
      ? 'Archive-aware telemetry source with a deliberately long display name'
      : `Source ${String(i + 1)}`;
  return {
    id: String(i),
    label,
    group: {
      id: section,
      label:
        section === '3' ? 'Collection with retained diagnostic sources' : `Collection ${section}`,
    },
  };
});
const ACTIVE_SOURCES = INVENTORY.slice(0, 90);
const SOURCE_SCOPES = [
  { value: 'all', label: 'All' },
  { value: 'active', label: 'Active' },
] as const;
const ACTIVITY_CHOICES = [
  { value: 'none', label: 'None' },
  { value: 'header', label: 'Header' },
  { value: 'tail', label: 'Tail' },
] as const;
const WINDOW_COLUMNS: readonly MatrixHeader[] = [
  { id: 'queue', label: 'Queue', markSample: [{ icon: true, text: '999' }, { icon: true }] },
  ...NAMED_SOURCES.slice(1),
];
const BUSY_MARKS: readonly MatrixMark[] = [
  { label: '256 deliveries', icon: 'key-round', text: '256' },
  SUPPORTED,
];
const UNHINTED_MARKS: readonly MatrixMark[] = [
  SUPPORTED,
  { label: 'Archived deliveries', text: '10240' },
  { label: 'Retryable', icon: 'check' },
];
function sourceUse(row: string, column: string) {
  const index = Number(row);
  if (index >= 60 && index < 90) {
    if (column === 'queue') {
      return BUSY_MARKS;
    }

    if (column === 'settings') {
      return UNHINTED_MARKS;
    }
  }

  return SUPPORTED;
}

/** A bounded scrolling inventory. Fold a collection with its name; the retained group id also survives a new set of rows. */
export function ScrollableGroups() {
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set());
  const [scope, setScope] = useState<'all' | 'active'>('all');
  const [cue, setCue] = useState<'none' | 'header' | 'tail'>('none');
  const toggle = (id: string) => {
    setCollapsed((previous) => {
      const next = new Set(previous);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }

      return next;
    });
  };

  return (
    <div className={styles.fluid}>
      <SegmentedControl
        label="Activity preview"
        options={ACTIVITY_CHOICES}
        value={cue}
        onValueChange={setCue}
      />
      <Matrix
        layout="expanded"
        columnSizing="content"
        label="Operations by source"
        corner="Source"
        rows={scope === 'all' ? INVENTORY : ACTIVE_SOURCES}
        columns={WINDOW_COLUMNS}
        activity={
          cue === 'none'
            ? undefined
            : {
                placement: cue,
                label: cue === 'header' ? 'Updating sources' : 'Loading more sources',
              }
        }
        cornerControl={
          <SegmentedControl
            label="Source scope"
            options={SOURCE_SCOPES}
            value={scope}
            onValueChange={setScope}
          />
        }
        viewport={{ maxRows: 8, resetKey: scope }}
        groupDisclosure={{ collapsed, onToggle: toggle }}
        cell={sourceUse}
      />
      <Matrix
        label="Recent source usage"
        corner="Units"
        rows={UNITS}
        columns={SOURCES}
        cell={relation}
      />
    </div>
  );
}

const FEW_SOURCES = INVENTORY.slice(0, 2);
const WINDOW_CHOICES = [
  { value: 'all', label: 'All sources' },
  { value: 'few', label: 'Two sources' },
] as const;

/** An allocated pane, not a row-count limit. Resize the window: more rows become visible. Short data stays aligned to the header. */
export function FillViewport() {
  const [scope, setScope] = useState<'all' | 'few'>('all');
  return (
    <div className={styles.pane}>
      <div className={styles.paneTools}>
        <SegmentedControl
          label="Fill inventory"
          options={WINDOW_CHOICES}
          value={scope}
          onValueChange={setScope}
        />
      </div>
      <Matrix
        label="Inventory in the available space"
        corner="Source"
        rows={scope === 'all' ? INVENTORY : FEW_SOURCES}
        columns={ACTIONS}
        layout="expanded"
        columnSizing="content"
        viewport={{ height: 'fill', resetKey: scope }}
        cell={() => SUPPORTED}
      />
    </div>
  );
}

const PLACES: ReadonlyArray<readonly [group: string, names: readonly string[]]> = [
  ['Development', ['dev']],
  ['Acceptance and load tests', ['qa']],
  ['Staging', ['stg-eu', 'stg-us']],
  ['Production', ['prod-eu', 'prod-us', 'prod-ap', 'prod-ca']],
];
const placed = (places: typeof PLACES): readonly MatrixHeader[] =>
  places.flatMap(([label, names]) =>
    names.map((name) => ({
      id: name,
      label: name,
      group: { id: label, label: `${label} ${String(names.length)}` },
      markSample: [{}, { icon: true, text: '2.4.0' }],
    })),
  );
const CLUSTERS = placed(PLACES);
const FORTY = placed(
  ['Development', 'Testing', 'Staging', 'Production'].map((label, i) => [
    label,
    Array.from(
      { length: [4, 6, 10, 20][i]! },
      (_, n) => `${label.slice(0, 4).toLowerCase()}-${String(n + 1)}`,
    ),
  ]),
);
const APPS: readonly MatrixHeader[] = Array.from({ length: 60 }, (_, i) => ({
  id: String(i),
  label: `team-${String(i % 7)}/service-${String(i + 1)}`,
}));
const WELL: MatrixMark = { label: 'Ready', icon: 'dot', tone: 'muted' };
const BROKEN: MatrixMark = { label: 'Degraded', icon: 'status-error', tone: 'error' };
function running(row: string, column: string): readonly MatrixMark[] | null {
  const n = Number(row) + column.length;
  if (n % 11 === 0) {
    return null;
  }

  const details = { label: 'Installed in', values: [column] };
  const behind = column.startsWith('prod') && Number(row) % 3 === 0;
  return [
    n % 13 === 0 ? BROKEN : WELL,
    behind
      ? {
          label: 'Version 2.3.1, behind 2.4.0',
          icon: 'arrow-down',
          text: '2.3.1',
          tone: 'warning',
          details,
        }
      : { label: 'Version 2.4.0', text: '2.4.0', details },
  ];
}

/** Columns that belong together share a heading. With the marks at the start, health, sign and version each keep one line. */
export const ColumnGroups = () => (
  <div className={styles.fluid}>
    <Matrix
      layout="expanded"
      columnSizing="content"
      markAlign="start"
      label="Versions by cluster"
      corner="App"
      rows={APPS}
      columns={CLUSTERS}
      viewport={{ maxRows: 10 }}
      cell={running}
    />
  </div>
);

/** The name of a group stays beside the pinned names until the last of its columns has passed. The marks are one Tab stop, and the arrows move between them. */
export const ManyColumnGroups = () => (
  <div className={styles.fluid}>
    <Matrix
      layout="expanded"
      columnSizing="content"
      markAlign="start"
      label="Versions in forty clusters"
      corner="App"
      rows={APPS}
      columns={FORTY}
      viewport={{ maxRows: 10 }}
      cell={running}
    />
  </div>
);

/** Without a viewport every row is there, and the pinned names are as wide as the longest of them. */
export const ColumnGroupsWholeTable = () => (
  <div className={styles.fluid}>
    <Matrix
      label="Versions of six apps"
      corner="App"
      markAlign="start"
      rows={APPS.slice(0, 6)}
      columns={FORTY}
      cell={running}
    />
  </div>
);

/** Controls in the corner make the pinned names wider. The headings stop beside them. */
export function ColumnGroupsWithControls() {
  const [behind, setBehind] = useState(false);
  const [health, setHealth] = useState(true);
  return (
    <div className={styles.fluid}>
      <Matrix
        layout="expanded"
        columnSizing="content"
        markAlign="start"
        label="Versions of the apps that are behind"
        corner="App"
        cornerControl={
          <>
            <Checkbox label="Only what is behind" checked={behind} onCheckedChange={setBehind} />
            <Checkbox
              label="With what is not healthy"
              checked={health}
              onCheckedChange={setHealth}
            />
          </>
        }
        rows={behind ? APPS.filter(({ id }) => Number(id) % 3 === 0) : APPS}
        columns={FORTY}
        viewport={{ maxRows: 10 }}
        cell={(row, column) => running(row, column)?.slice(health ? 0 : 1) ?? null}
      />
    </div>
  );
}

/** The quiet first-load state keeps the actual headings in place, without inventing rows or marks. */
export const Pending = () => (
  <div className={styles.frame}>
    <Matrix
      layout="expanded"
      columnSizing="content"
      label="Sources used by profile"
      corner="Units"
      rows={[]}
      columns={NAMED_SOURCES}
      pending
      cell={profileUsage}
    />
  </div>
);

/** Operations gain a little room as the pane grows, up to a cap. The group and unit names share the remaining width. */
export function ContentColumns() {
  const [grouped, setGrouped] = useState(true);
  return (
    <div className={styles.fluid}>
      <Matrix
        layout="expanded"
        columnSizing="content"
        label="Supported operations by unit"
        corner="Units"
        cornerControl={
          <Checkbox label="Group units" checked={grouped} onCheckedChange={setGrouped} />
        }
        rows={grouped ? GROUPED : UNITS}
        columns={ACTIONS}
        cell={(row, column) =>
          row === 'cache' && column !== 'get' && column !== 'list' ? null : SUPPORTED
        }
      />
    </div>
  );
}

const SIBLINGS: readonly MatrixHeader[] = [
  {
    id: 'templates',
    label: 'nightly-compliance-report-templates',
    visual: { fallback: 'file-cog' },
  },
  { id: 'datasets', label: 'nightly-compliance-report-datasets', visual: { fallback: 'database' } },
  {
    id: 'schedule',
    label: 'nightly-compliance-report-schedule',
    visual: { fallback: 'key-round' },
  },
];

const SIBLING_RELATIONS: Readonly<Record<string, MatrixMark>> = {
  'api/templates': FILE,
  'worker/datasets': VARIABLE,
  'cache/schedule': PULL,
};

/** Names that begin alike are cut in their middle, so that the end that tells them apart stays whole: a name cut at its end would draw the same start for all three. */
export const UprightSiblings = () => (
  <div className={styles.frame}>
    <Matrix
      label="Sources used by each unit"
      corner="Units"
      rows={UNITS}
      columns={SIBLINGS}
      cell={(row, column) => SIBLING_RELATIONS[`${row}/${column}`] ?? null}
    />
  </div>
);

/** Upright names that go somewhere are links, cut in the middle inside the link; the glyph is no part of it. */
export const UprightLinks = () => (
  <LinkProvider handler={QUIET}>
    <div className={styles.frame}>
      <Matrix
        label="Sources used by each unit"
        corner="Units"
        rows={UNITS}
        columns={SIBLINGS.map((source) => ({
          ...source,
          to: { page: 'sources', params: { name: source.id } },
        }))}
        cell={(row, column) => SIBLING_RELATIONS[`${row}/${column}`] ?? null}
      />
    </div>
  </LinkProvider>
);

/** Row and column names that go somewhere are links, through the window's link handler. */
export const Links = () => (
  <LinkProvider handler={QUIET}>
    <div className={styles.frame}>
      <Matrix
        label="Sources used by each unit"
        corner="Units"
        rows={UNITS.map((unit) => ({ ...unit, to: { page: 'units', params: { name: unit.id } } }))}
        columns={SOURCES.map((source) => ({
          ...source,
          to: { page: 'sources', params: { name: source.id } },
        }))}
        cell={relation}
      />
    </div>
  </LinkProvider>
);

const WIDE: readonly MatrixHeader[] = Array.from({ length: 14 }, (_, index) => ({
  id: `s${String(index)}`,
  label: `source ${String(index + 1)}`,
}));

/** A matrix wider than its place is as wide as its content and scrolls, with the row names kept at the start edge; its region is a Tab stop, so that a keyboard can scroll it. */
export const Wide = () => (
  <div className={styles.narrow}>
    <Matrix
      label="Sources used by each unit"
      corner="Units"
      rows={UNITS}
      columns={WIDE}
      cell={(row, column) => ((row.length + column.length) % 3 === 0 ? VARIABLE : null)}
    />
  </div>
);

/** In a narrow pane the expanded matrix scrolls its columns, not its row names. */
export const ExpandedWide = () => (
  <div className={styles.narrow}>
    <Matrix
      layout="expanded"
      label="Sources used by each unit"
      corner="Units"
      rows={UNITS}
      columns={WIDE}
      cell={(row, column) => ((row.length + column.length) % 3 === 0 ? VARIABLE : null)}
    />
  </div>
);
