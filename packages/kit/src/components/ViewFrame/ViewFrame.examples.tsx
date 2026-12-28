import { Button, PageHeader, TabPanel, Tabs, Text, ViewFrame } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './ViewFrame.examples.module.css';

const LINES = Array.from(
  { length: 60 },
  (_, index) => `Line ${String(index + 1)} of a section longer than its viewport`,
);

const TABS = [
  { id: 'overview', label: 'Overview' },
  { id: 'events', label: 'Events', count: 60 },
  { id: 'yaml', label: 'YAML' },
];

function Lines({ count }: { readonly count: number }) {
  return (
    <>
      {LINES.slice(0, count).map((line) => (
        <div key={line} className={styles.row}>
          <Text>{line}</Text>
        </div>
      ))}
    </>
  );
}

/**
 * The rule for a large view with tabs: the header and the tab strip are chrome and stay; the active tab's panel is the one scroll region. Scroll the panel to the bottom
 * and switch tabs: the header and the strip do not move, and a short tab leaves no gap in the layout.
 */
export const WithTabs = () => {
  const [selected, setSelected] = useState('events');
  return (
    <div className={styles.box}>
      <ViewFrame
        label="Item sections"
        header={
          <PageHeader
            title="checkout"
            level={2}
            commands={{ primary: { id: 'edit', label: 'Edit', onSelect: () => undefined } }}
          />
        }
        tabs={
          <Tabs
            id="frame-tabs"
            label="Item sections"
            tabs={TABS}
            selected={selected}
            onSelect={setSelected}
          />
        }
      >
        <TabPanel id="frame-tabs" selected={selected}>
          <Lines count={selected === 'overview' ? 4 : 60} />
        </TabPanel>
      </ViewFrame>
    </div>
  );
};

/** A view with no tabs: the header stays, the content scrolls. The region is named and a Tab stop, so the keyboard scrolls it. */
export const WithoutTabs = () => (
  <div className={styles.box}>
    <ViewFrame
      label="Settings"
      header={
        <PageHeader
          title="Settings"
          level={2}
          commands={{ utility: { id: 'reset', label: 'Reset', onSelect: () => undefined } }}
        />
      }
    >
      <Lines count={60} />
    </ViewFrame>
  </div>
);

/** A tab that owns its scrolling (a virtualized table, an editor): `fill` gives it the whole body and the frame adds no second scrollbar. */
export const FillBody = () => (
  <div className={styles.box}>
    <ViewFrame label="Items" fill header={<PageHeader title="Items" level={2} />}>
      <div>
        <Button variant="secondary" onClick={() => undefined}>
          Its own toolbar
        </Button>
        <Lines count={4} />
      </div>
    </ViewFrame>
  </div>
);
