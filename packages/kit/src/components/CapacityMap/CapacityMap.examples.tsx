import {
  CapacityMap,
  KeyValue,
  Legend,
  LinkProvider,
  Meter,
  SectionCard,
  Stack,
  type CapacityMapGroup,
  type CapacityMapUnit,
  type PageLinkTarget,
} from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './CapacityMap.examples.module.css';

const HUES = { media: 'blue', backup: 'purple', mail: 'green', logs: 'amber' } as const;
type Owner = keyof typeof HUES;
const volumes = (...of: ReadonlyArray<readonly [owner: Owner, size: number]>) =>
  of.map(([owner, value], index) => ({
    id: String(index),
    label: `${owner}, ${String(value)} TB`,
    value,
    hue: HUES[owner],
    faint: owner === 'logs',
  }));
const disk = (id: string, size: number, over: Partial<CapacityMapUnit>): CapacityMapUnit => {
  const taken = over.parts?.reduce((sum, part) => sum + part.value, 0);
  return {
    id,
    label: id,
    size,
    valueText:
      taken === undefined
        ? `use not known, ${String(size)} TB`
        : `${String(Math.round(taken * 10) / 10)} of ${String(size)} TB`,
    ...over,
  };
};

const SHELVES: readonly CapacityMapGroup[] = [
  {
    id: 'a',
    label: 'Shelf A',
    hue: 'blue',
    aside: '21 TB free',
    units: [
      disk('disk-01', 16, {
        parts: volumes(
          ['media', 5],
          ['media', 3],
          ['mail', 2],
          ['mail', 1.5],
          ['backup', 1],
          ['logs', 0.5],
          ['logs', 0.3],
        ),
      }),
      disk('disk-02', 16, {
        parts: volumes(['media', 3], ['logs', 0.5]),
        state: { label: 'Out of date', tone: 'warning', icon: 'git-compare' },
      }),
      disk('disk-03', 8, {
        parts: volumes(['mail', 4], ['mail', 3], ['logs', 1]),
        state: { label: 'Full', tone: 'error', icon: 'status-error' },
      }),
      disk('disk-04', 8, {}),
      disk('disk-05', 4, { parts: volumes(['backup', 1.5], ['logs', 0.3]) }),
      disk('disk-06', 4, {
        parts: volumes(['media', 1]),
        state: { label: 'Joining', tone: 'info', icon: 'loader-circle', passing: true },
      }),
    ],
  },
  {
    id: 'b',
    label: 'Shelf B, for backups',
    hue: 'purple',
    aside: '6 TB free',
    units: [
      disk('disk-07', 16, { parts: volumes(['backup', 9], ['backup', 4], ['logs', 0.5]) }),
      disk('disk-08', 8, { parts: volumes(['backup', 3], ['mail', 2]) }),
      disk('disk-09', 2, {
        parts: volumes(['backup', 1.5]),
        state: { label: 'Leaving', tone: 'muted', icon: 'arrow-right', passing: true },
      }),
    ],
  },
];

const DISKS = new Map(
  SHELVES.flatMap(({ units }) => units.map((unit) => [unit.id, unit] as const)),
);
const cardOf = (id: string) => {
  const unit = DISKS.get(id);
  return unit === undefined ? null : (
    <KeyValue
      rows={[
        { label: 'Disk', value: unit.label },
        { label: 'Taken', value: unit.valueText },
        { label: 'State', value: unit.state?.label ?? 'As usual' },
      ]}
    />
  );
};

/** Disks by shelf: as wide as what they hold, each volume its share of it, what is free empty. The disk nobody could read is hatched. A press marks one, and a card says more of the one the pointer rests on. */
export function Shelves() {
  const [selected, select] = useState('disk-05');
  return (
    <div className={styles.frame}>
      <SectionCard title="Disks" pad>
        <Stack gap={12}>
          <CapacityMap
            label="Disks by shelf"
            step={2}
            groups={SHELVES}
            selectedId={selected}
            onSelect={select}
            cardOf={cardOf}
          />
          <Legend items={Object.entries(HUES).map(([label, tone]) => ({ label, tone }))} />
        </Stack>
      </SectionCard>
    </div>
  );
}

const moved = SHELVES.map((group) => ({
  ...group,
  units: group.units.map((unit) =>
    unit.id === 'disk-07'
      ? { ...unit, parts: unit.parts?.map((part, index) => ({ ...part, marked: index === 1 })) }
      : { ...unit, dim: true },
  ),
}));

/** One disk is meant: the others stand back, and the volume that moved to it has an edge. To look at only. */
export const Found = () => (
  <div className={styles.frame}>
    <CapacityMap label="Where the backup of May is" step={2} groups={moved} />
  </div>
);

const SIZES = [2, 4, 4, 8, 16] as const;
const HOSTS: readonly CapacityMapGroup[] = (['east', 'west', 'north'] as const).map((zone, at) => ({
  id: zone,
  label: zone,
  hue: (['blue', 'purple', 'cyan'] as const)[at],
  note: at === 0 ? '1,088 cores' : undefined,
  aside: (
    <Meter
      size="micro"
      label={`${zone}: cores in use`}
      max={100}
      parts={[{ value: 70 - at * 12, label: 'In use' }]}
    />
  ),
  units: Array.from({ length: 240 - at * 70 }, (_, index) => {
    const size = SIZES[(index * 7 + at) % SIZES.length] ?? 4;
    const used = (size * ((index * 37) % 100)) / 100;
    return {
      id: `${zone}-${String(index)}`,
      label: `${zone}-${String(index)}`,
      size,
      used,
      hue: (['blue', 'purple', 'cyan'] as const)[at],
      valueText: `${used.toFixed(1)} of ${String(size)} cores`,
      ...(index % 41 === 40 && { state: { label: 'Failed', tone: 'error' as const } }),
    };
  }),
}));

/** Some hundred hosts as strips. */
export function Hosts() {
  const [selected, select] = useState<string>();
  return (
    <div className={styles.wide}>
      <CapacityMap
        label="Hosts by zone"
        form="strip"
        step={2}
        groups={HOSTS}
        selectedId={selected}
        onSelect={select}
      />
    </div>
  );
}

// A link that goes nowhere: the example is about where it stands.
const handler = { hrefOf: (target: PageLinkTarget) => `#/${target.page}`, onOpen: () => undefined };

/** Each group is a thing with a page of its own: its name opens it. */
export function Named() {
  return (
    <div className={styles.wide}>
      <LinkProvider handler={handler}>
        <CapacityMap
          label="Hosts by zone"
          form="strip"
          step={2}
          groups={HOSTS.map((group) => ({
            ...group,
            to: { page: 'zone', params: { name: group.id } },
            units: group.units.slice(0, 40),
          }))}
        />
      </LinkProvider>
    </div>
  );
}

const ODD: readonly CapacityMapGroup[] = [
  {
    id: 'c',
    label: 'Shelf C',
    units: [
      disk('disk-20', 128, { parts: volumes(['media', 40], ['mail', 20], ['logs', 6]) }),
      disk('disk-21', 16, {
        used: 12,
        valueText: '12 of 16 TB',
        parts: volumes(['media', 4], ['mail', 3]),
      }),
      disk('disk-22', 8, {
        used: 9,
        valueText: '9 of 8 TB',
        state: { label: 'Over its size', tone: 'error', icon: 'status-error' },
      }),
      disk('disk-23', 2, {
        used: 1,
        valueText: '1 of 2 TB',
        state: { label: 'Out of date', tone: 'warning', icon: 'git-compare' },
      }),
    ],
  },
];

/** What does not fit the usual: a disk too large for the map is cut and says its amounts, one is only in part accounted for, and one holds more than it should. */
export function Uneven() {
  const [selected, select] = useState<string>();
  return (
    <div className={styles.frame}>
      <CapacityMap
        label="Disks of shelf C"
        step={2}
        groups={ODD}
        selectedId={selected}
        onSelect={select}
      />
    </div>
  );
}
