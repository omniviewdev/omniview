import { NavList, TabPanel, Text, type NavListGroup } from '@omniviewdev/kit';
import { useId, useState } from 'react';
import styles from './NavList.examples.module.css';

type FrameProps = {
  readonly groups: readonly NavListGroup[];
  readonly initial: string;
  readonly width?: 'list' | 'narrow';
};

/** A list beside the panel it switches: the selection is the example's own state. */
function Frame({ groups, initial, width = 'list' }: FrameProps) {
  const [selected, setSelected] = useState(initial);
  const id = useId();
  const current = groups.flatMap((group) => group.items).find((item) => item.id === selected);
  return (
    <div className={styles.pane}>
      <div className={styles[width]}>
        <NavList
          label="Sections"
          groups={groups}
          selected={selected}
          onSelect={setSelected}
          id={id}
        />
      </div>
      <TabPanel id={id} selected={selected}>
        <Text variant="heading">{current?.label ?? ''}</Text>
      </TabPanel>
    </div>
  );
}

const WORKERS: NavListGroup = {
  id: 'workers',
  label: 'Workers',
  items: [
    {
      id: 'api',
      label: 'api',
      visual: { fallback: 'server' },
      status: { role: 'running', label: 'Running' },
    },
    {
      id: 'queue',
      label: 'queue',
      visual: { fallback: 'server' },
      status: { role: 'running', label: 'Running' },
    },
    {
      id: 'cache',
      label: 'cache',
      visual: { fallback: 'server' },
      status: { role: 'stopped', label: 'Stopped' },
    },
  ],
};

/** A lead entry with no heading, then a group under a heading: each entry with its glyph and its state at the end. */
export const Default = () => (
  <Frame
    initial="overview"
    groups={[
      {
        id: 'lead',
        items: [{ id: 'overview', label: 'Overview', visual: { fallback: 'layers' } }],
      },
      WORKERS,
    ]}
  />
);

/** A sequence: the entries are numbered steps in the order they run, joined by a line, each with its state. */
export const Sequence = () => (
  <Frame
    initial="build"
    groups={[
      {
        id: 'steps',
        label: 'Setup steps',
        order: 'sequence',
        items: [
          { id: 'fetch', label: 'fetch', status: { role: 'healthy', label: 'Done' } },
          { id: 'build', label: 'build', status: { role: 'error', label: 'Failed' } },
          {
            id: 'test',
            label: 'test',
            status: { role: 'progress', label: 'Pending', queued: true },
          },
        ],
      },
      WORKERS,
    ]}
  />
);

/** A second line that says what the entry points at, a state that waits to start (the clock), and marks after the label: two at most, each named by its word. */
export const DetailAndMarks = () => (
  <Frame
    initial="api"
    groups={[
      {
        id: 'workers',
        label: 'Workers',
        items: [
          {
            id: 'api',
            label: 'api',
            status: { role: 'running', label: 'Running' },
            marks: [{ icon: 'pin', label: 'Pinned' }],
          },
          {
            id: 'helper',
            label: 'helper',
            marks: [
              { icon: 'repeat', label: 'Repeats' },
              { icon: 'lock', label: 'Read only' },
            ],
            status: { role: 'running', label: 'Running' },
          },
          {
            id: 'debugger',
            label: 'debugger',
            detail: '→ api',
            visual: { fallback: 'beaker' },
            status: { role: 'progress', label: 'Pending', queued: true },
          },
        ],
      },
    ]}
  />
);

/** A label longer than its row gives way in the middle, so that its end still tells it from its siblings; the glyphs at either end stay whole. */
export const LongLabels = () => (
  <Frame
    width="narrow"
    initial="a"
    groups={[
      {
        id: 'workers',
        label: 'Workers',
        items: [
          {
            id: 'a',
            label: 'nightly-report-renderer-7d9f8b-x2k4p',
            detail: '→ nightly-report-primary',
            status: { role: 'running', label: 'Running' },
            marks: [{ icon: 'pin', label: 'Pinned' }],
          },
          {
            id: 'b',
            label: 'nightly-report-renderer-7d9f8b-q9m1z',
            status: { role: 'error', label: 'Failed' },
          },
        ],
      },
    ]}
  />
);

/** The same list at the compact density: rows 22 px high. */
export const Compact = () => (
  <div data-ov-density="compact">
    <Frame initial="api" groups={[WORKERS]} />
  </div>
);

/** Entries that say how many they hold, some with a switch beside them. */
export const WithSwitches = () => {
  const [on, setOn] = useState(true);
  return (
    <Frame
      initial="all"
      groups={[
        {
          id: 'lead',
          items: [{ id: 'all', label: 'All', count: 128, visual: { fallback: 'layers' } }],
        },
        {
          id: 'sets',
          label: 'Sets',
          items: [
            {
              id: 'one',
              label: 'First set',
              count: 96,
              visual: { fallback: 'package' },
              toggle: { checked: on, label: 'Use First set', onCheckedChange: setOn },
            },
          ],
        },
      ]}
    />
  );
};
