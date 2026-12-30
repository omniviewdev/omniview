import { useId, useMemo, useState } from 'react';
import { THEME_TOKEN_PREFIX } from '../../generated/themePalettes';
import { tokenVar } from '../../theme/tokenVar';
import { Chip } from '../Chip';
import { DataTable, type DataTableColumn } from '../DataTable';
import { Icon } from '../Icon';
import { KeyValue } from '../KeyValue';
import { PluginIcon } from '../PluginIcon';
import { ProgressBar } from '../ProgressBar';
import { ResourceGlyph } from '../ResourceGlyph';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { STATUS_ROLES, type StatusRole } from '../Status/roles';
import { TabPanel, Tabs, type TabsItem } from '../Tabs';
import styles from './ThemeGallery.module.css';

const tabs = [
  { id: 'services', label: 'Services', icon: 'layers' },
  { id: 'jobs', label: 'Jobs', icon: 'clock' },
] as const satisfies readonly TabsItem[];

const specimens = {
  healthy: { label: 'Healthy', service: 'Gateway', job: 'Verify backup' },
  running: { label: 'Running', service: 'Worker', job: 'Build assets' },
  progress: { label: 'Pending', service: 'Scheduler', job: 'Index files' },
  attention: { label: 'Degraded', service: 'Cache', job: 'Pack artifacts' },
  error: { label: 'Failed', service: 'Search', job: 'Check links' },
  stopped: { label: 'Stopped', service: 'Archive', job: 'Prune history' },
  info: { label: 'Update available', service: 'Reporter', job: 'Check versions' },
} as const satisfies Record<
  StatusRole,
  { readonly label: string; readonly service: string; readonly job: string }
>;

type Resource = { readonly role: StatusRole; readonly name: string };
const services = STATUS_ROLES.map((role): Resource => ({ role, name: specimens[role].service }));
const jobs = STATUS_ROLES.map((role): Resource => ({ role, name: specimens[role].job }));
const resourceKey = ({ role }: Resource) => role;
const columns: ReadonlyArray<DataTableColumn<Resource>> = [
  {
    id: 'resource',
    header: 'Resource',
    fit: 'flex',
    lead: 20,
    text: ({ name }) => name,
    cell: ({ name }) => (
      <span className={styles.resource}>
        <ResourceGlyph fallback="box" size={16} />
        {name}
      </span>
    ),
  },
  {
    id: 'status',
    header: 'Status',
    fit: 'flex',
    lead: 28,
    text: ({ role }) => specimens[role].label,
    cell: ({ role }) => (
      <span className={statusPaintClass(styles.status, role, true)} data-ov-role={role}>
        <StatusGlyph role={role} queued={role === 'progress'} size={12} />
        {specimens[role].label}
      </span>
    ),
  },
];

// Provider identity and resource state are independent: a provider keeps its hue whichever checks run.
const sources = [
  ['Network', 'network', 'orange'],
  ['Storage', 'database', 'green'],
  ['Runtime', 'server', 'blue'],
  ['Build', 'wrench', 'purple'],
  ['Events', 'bell', 'pink'],
  ['Policy', 'shield', 'red'],
  ['Metrics', 'activity', 'teal'],
] as const;

const checks = [
  ['Inventory', 'Recorded', 'info', 'info'],
  ['Configuration', 'Passed', 'success', 'check'],
  ['Capacity', 'Near limit', 'warning', 'triangle-alert'],
  ['Backup', 'Failed', 'error', 'close'],
] as const;

export function WorkspaceSample() {
  const id = useId();
  const [tab, setTab] = useState<string>(tabs[0].id);
  const [selectedRole, setSelectedRole] = useState<StatusRole | undefined>('healthy');
  const selected = useMemo(
    () => new Set(selectedRole === undefined ? [] : [selectedRole]),
    [selectedRole],
  );
  const resources = tab === 'services' ? services : jobs;
  const detail = resources.find((resource) => resource.role === selectedRole);
  return (
    <div className={styles.workspace} data-ov-area="content">
      <header className={styles.chrome} data-ov-area="window">
        <span className={styles.identity}>
          <Icon name="layers" size={16} />
          Workspace <Icon name="chevron-right" size={12} /> Inventory
        </span>
        <Tabs id={id} label="Workspace views" tabs={tabs} selected={tab} onSelect={setTab} />
      </header>
      <TabPanel id={id} selected={tab}>
        <div className={styles.workspaceGrid}>
          <section className={styles.tile} data-ov-area="content" aria-label="Resource table">
            <h3 className={styles.heading}>Resource table</h3>
            <DataTable
              label="Example resources"
              rows={resources}
              getRowKey={resourceKey}
              columns={columns}
              onRowFocus={(row) => {
                if (row !== undefined) {
                  setSelectedRole(row.role);
                }
              }}
              selection={{
                selected,
                label: ({ name }) => `Select ${name}`,
                onToggle: ({ role }) => {
                  setSelectedRole((current) => (current === role ? undefined : role));
                },
              }}
            />
          </section>
          <section className={styles.tile} data-ov-area="content" aria-label="Detail panel">
            <h3 className={styles.heading}>Detail panel</h3>
            <div className={styles.detail}>
              {detail ? (
                <>
                  <strong className={styles.identity}>
                    <ResourceGlyph fallback="box" size={20} />
                    {detail.name}
                  </strong>
                  <KeyValue
                    labelWidth={96}
                    rows={[
                      { label: 'State', value: specimens[detail.role].label },
                      { label: 'Revision', value: 'r104' },
                      { label: 'Owner', value: 'Core services' },
                    ]}
                  />
                </>
              ) : (
                <span>Select a resource to inspect it.</span>
              )}
              <strong>Connected sources</strong>
              <ul className={styles.sources} role="list" aria-label="Connected sources">
                {sources.map(([name, glyph, tone]) => (
                  <li key={name}>
                    <PluginIcon fallback={glyph} tone={tone} size={16} />
                    {name}
                  </li>
                ))}
              </ul>
            </div>
          </section>
          <section className={styles.tile} data-ov-area="content" aria-label="Activity">
            <h3 className={styles.heading}>Activity</h3>
            <div className={styles.detail}>
              <ul className={styles.checks} role="list" aria-label="Check results">
                {checks.map(([check, message, tone, glyph]) => (
                  <li key={check}>
                    <span
                      className={styles.ink}
                      style={{ '--_ink': tokenVar(`${THEME_TOKEN_PREFIX}icon-${tone}`) }}
                    >
                      <Icon name={glyph} size={16} />
                    </span>
                    {check}
                    <Chip tone={tone}>{message}</Chip>
                  </li>
                ))}
              </ul>
              <span className={styles.progressLabel}>Synchronizing · 4 of 7 sources</span>
              <ProgressBar label="Source synchronization" value={57} valueText="4 of 7 sources" />
            </div>
          </section>
        </div>
      </TabPanel>
    </div>
  );
}
