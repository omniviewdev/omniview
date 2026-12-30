import {
  SegmentedControl,
  Stack,
  TabPanel,
  Tabs,
  Text,
  type TabsItem,
  type TabsVariant,
} from '@omniviewdev/kit';
import { useState, type ReactNode } from 'react';
import styles from './Tabs.examples.module.css';

type SectionsProps = {
  readonly id: string;
  readonly label: string;
  readonly tabs: readonly TabsItem[];
  readonly initial: string;
  readonly variant?: TabsVariant;
  /** Controls in the same row as the strip, after it. */
  readonly beside?: ReactNode;
};

// A strip and its panel, written the way a consumer writes them: the caller owns which tab is selected and draws its section.
function Sections({ id, label, tabs, initial, variant, beside }: SectionsProps) {
  const [selected, setSelected] = useState(initial);
  const current = tabs.find((tab) => tab.id === selected);
  const strip = (
    <Tabs
      id={id}
      label={label}
      tabs={tabs}
      selected={selected}
      onSelect={setSelected}
      variant={variant}
    />
  );
  return (
    <>
      {beside === undefined ? (
        strip
      ) : (
        <Stack direction="row" gap={8} align="center">
          {strip}
          {beside}
        </Stack>
      )}
      <TabPanel id={id} selected={selected}>
        <Text tone="muted">{current === undefined ? '' : `${current.label} section`}</Text>
      </TabPanel>
    </>
  );
}

const PLAIN: readonly TabsItem[] = [
  { id: 'overview', label: 'Overview' },
  { id: 'events', label: 'Events' },
  { id: 'metrics', label: 'Metrics' },
  { id: 'yaml', label: 'YAML' },
];

const COUNTED: readonly TabsItem[] = [
  { id: 'overview', label: 'Overview' },
  { id: 'items', label: 'Items', count: 3 },
  { id: 'events', label: 'Events', count: 12 },
  { id: 'metrics', label: 'Metrics' },
  { id: 'yaml', label: 'YAML' },
];

const ICONS: readonly TabsItem[] = [
  { id: 'overview', label: 'Overview', icon: 'layers' },
  { id: 'items', label: 'Items', icon: 'box', count: 3 },
  { id: 'events', label: 'Events', icon: 'clock' },
  { id: 'servers', label: 'Servers', icon: 'server' },
];

/** The first tab is selected: its face is filled with the tab colour and edged. Hover another face for the toolbar hover; Tab enters the strip once. */
export const Plain = () => (
  <Sections id="tabs-plain" label="Item sections" tabs={PLAIN} initial="overview" />
);

/** A count after the label, muted, in tabular figures. Zero is a value: it is shown. */
export const WithCounts = () => (
  <Sections
    id="tabs-counts"
    label="Item sections"
    tabs={[...COUNTED.slice(0, 3), { id: 'alerts', label: 'Alerts', count: 0 }]}
    initial="items"
  />
);

/** A 16 px glyph before the label. The glyph of a face that is not selected takes the icon colour. */
export const WithIcons = () => (
  <Sections id="tabs-icons" label="Item sections" tabs={ICONS} initial="overview" />
);

/** Tabs that are another owner's than the page's carry that owner's mark, 16 px, before the label: its image, else its glyph. The note says the name. */
export const WithMarks = () => (
  <Sections
    id="tabs-marks"
    label="Item sections"
    tabs={[
      { id: 'overview', label: 'Overview' },
      {
        id: 'capacity',
        label: 'Capacity',
        mark: { icon: 'server', tone: 'blue' },
        note: 'From Fleet',
      },
    ]}
    initial="overview"
  />
);

/** A selected tab in the middle: the arrows move from it both ways and wrap at the ends; Home and End jump. A tab that gets the focus is selected. */
export const SelectedMiddleTab = () => (
  <Sections id="tabs-middle" label="Item sections" tabs={COUNTED} initial="events" />
);

/** Tabs that do not fit their box: the strip does not wrap, it scrolls sideways, and a tab that takes the focus scrolls into view. */
export const ManyTabsInNarrowBox = () => (
  <div className={styles.narrow}>
    <Sections
      id="tabs-narrow"
      label="Item sections"
      tabs={[
        ...ICONS,
        { id: 'metrics', label: 'Metrics' },
        { id: 'yaml', label: 'YAML' },
        { id: 'history', label: 'History', count: 7 },
      ]}
      initial="overview"
    />
  </div>
);

/** The strip with its panel: choosing a tab switches the section below it. The panel is named by the selected tab. */
export const WithPanel = () => (
  <Sections id="tabs-panel" label="Item sections" tabs={COUNTED} initial="overview" />
);

/** The segmented variant: the faces in one well of the control height, the selection a thumb that slides to the chosen face. */
export const Segmented = () => (
  <Sections
    id="tabs-segmented"
    label="Item sections"
    tabs={ICONS}
    initial="items"
    variant="segmented"
  />
);

// The control beside the strip in the row below; it holds a choice of its own.
function Density() {
  const [value, setValue] = useState('comfortable');
  return (
    <SegmentedControl
      label="Density"
      options={[
        { value: 'comfortable', label: 'Comfortable' },
        { value: 'compact', label: 'Compact' },
      ]}
      value={value}
      onValueChange={setValue}
    />
  );
}

/** The segmented strip in a row of controls: it is the control height outside, so its edges line up with a segmented control beside it. */
export const SegmentedBesideControls = () => (
  <Sections
    id="tabs-segmented-row"
    label="Item sections"
    tabs={PLAIN}
    initial="overview"
    variant="segmented"
    beside={<Density />}
  />
);

/** One tab: a strip of one, still a tablist, with one stop and nowhere to go. */
export const OneTab = () => (
  <Sections
    id="tabs-one"
    label="Item sections"
    tabs={[{ id: 'overview', label: 'Overview' }]}
    initial="overview"
  />
);
