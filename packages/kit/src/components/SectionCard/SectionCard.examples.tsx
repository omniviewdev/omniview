import {
  Button,
  IconButton,
  KeyValue,
  SearchField,
  SectionCard,
  SectionPart,
  Select,
  TagList,
} from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './SectionCard.examples.module.css';

/** A title and nothing else: the lane is 29 px, a 28 px lane and its 1 px rule. A section with no body draws no body. */
export const TitleOnly = () => <SectionCard title="Details" />;

/** A count after the title, in the count box of the kit: how many the section holds. */
export const WithCount = () => <SectionCard title="Replicas" count={3} />;

/** A muted fragment after the title: the scope the section is about. A number of things is a count. */
export const WithMeta = () => <SectionCard title="Usage" meta="last 24 hours" />;

/** A command at the end of the lane: a ghost button of the row size, which keeps the lane at its height. */
export const WithAction = () => (
  <SectionCard
    title="Usage"
    actions={
      <Button variant="ghost" size="row" icon="refresh">
        Metrics
      </Button>
    }
  />
);

/** The count and the commands together: the count follows the title, the commands trail, 8 px apart. */
export const WithCountAndAction = () => (
  <SectionCard
    title="Replicas"
    count={3}
    actions={
      <>
        <IconButton icon="search" label="Search replicas" variant="ghost" size="row" />
        <Button variant="ghost" size="row">
          View all
        </Button>
      </>
    }
  />
);

const SETTINGS = [
  { name: 'LOG_LEVEL', value: 'info', source: 'defaults' },
  { name: 'CACHE_DIR', value: '/var/cache/app', source: 'inline' },
  { name: 'REGION', value: 'north-1', source: 'inline' },
];

const SOURCES = [
  { value: 'all', label: 'All sources (9)' },
  { value: 'defaults', label: 'defaults (2)' },
  { value: 'inline', label: 'Inline (6)' },
  { value: 'file', label: 'app-settings.yaml (1)' },
];

function SearchableSettings() {
  const [query, setQuery] = useState('');
  const [source, setSource] = useState('all');
  const shown = SETTINGS.filter((setting) =>
    setting.name.toLowerCase().includes(query.toLowerCase()),
  );
  return (
    <SectionCard
      title="Settings"
      count={9}
      actions={
        <>
          <SearchField
            label="Search settings"
            size="row"
            value={query}
            onValueChange={setQuery}
            count={
              query === '' ? undefined : `${String(shown.length)} of ${String(SETTINGS.length)}`
            }
          />
          <Select
            label="Source"
            width="normal"
            size="row"
            value={source}
            options={SOURCES}
            onValueChange={setSource}
          />
        </>
      }
    >
      <table className={styles.table}>
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">Value</th>
            <th scope="col">Source</th>
          </tr>
        </thead>
        <tbody>
          {shown.map((setting) => (
            <tr key={setting.name}>
              <td>{setting.name}</td>
              <td>{setting.value}</td>
              <td>{setting.source}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </SectionCard>
  );
}

/** The search and the filter of a section sit on its heading line, at the end of the lane: a search of the row size and a choice of one source. */
export const WithSearchAndFilter = () => (
  <div className={styles.full}>
    <SearchableSettings />
  </div>
);

/** Where the lane has no room for the title and the search and the filter, they go under the title and stay at its end, one under the other where they do not fit side by side. */
export const WithSearchAndFilterNarrow = () => (
  <div className={styles.narrow}>
    <SearchableSettings />
  </div>
);

/** A padded body: key-value rows, chips and text sit on the section's inset, 12 px above and below. */
export const PaddedBody = () => (
  <SectionCard title="Details" pad>
    <KeyValue
      columns={2}
      rows={[
        { label: 'Name', value: 'orders-api' },
        { label: 'Group', value: 'checkout' },
        { label: 'Created', value: '2026-11-13 09:42' },
        { label: 'Owner', value: 'north-yard' },
      ]}
    />
  </SectionCard>
);

/** Text in a padded body. */
export const PaddedText = () => (
  <SectionCard title="Description" pad>
    Receives orders from the storefront, checks stock with the inventory service and hands paid
    orders to fulfilment.
  </SectionCard>
);

/** A table sits flush: no `pad`, so its rows run the full width of the section under the rule. */
export const FlushTable = () => (
  <SectionCard title="Conditions" count={2}>
    <table className={styles.table}>
      <thead>
        <tr>
          <th scope="col">Type</th>
          <th scope="col">Status</th>
          <th scope="col">Reason</th>
        </tr>
      </thead>
      <tbody>
        <tr>
          <td>Available</td>
          <td>True</td>
          <td>MinimumReplicasAvailable</td>
        </tr>
        <tr>
          <td>Progressing</td>
          <td>True</td>
          <td>NewReplicaSetAvailable</td>
        </tr>
      </tbody>
    </table>
  </SectionCard>
);

/** The mark of what the section is about, and a count: the count keeps its box. */
export const WithMarkAndCount = () => (
  <SectionCard title="Connections" count={5} mark={{ icon: 'server' }} />
);

/** The same look at the next level: a section below a section of the page is an h3, and an h4 below that. */
export const LevelThree = () => (
  <SectionCard title="Containers" level={3} count={2} pad>
    Two containers run in each replica.
  </SectionCard>
);

/** The fourth level. */
export const LevelFour = () => (
  <SectionCard title="Init containers" level={4} pad>
    One container runs before the others start.
  </SectionCard>
);

/** A title that is longer than the lane clips with an ellipsis, and the commands keep their place. */
export const LongTitle = () => (
  <div className={styles.narrow}>
    <SectionCard
      title="Recent warnings from the orders-api rollout in the north-yard group"
      count={12}
      actions={
        <Button variant="ghost" size="row">
          Events
        </Button>
      }
    />
  </div>
);

/** The Labels section of a page's aside: chips in a padded body, the count in the lane, in the 342 px column. */
export const LabelsSection = () => (
  <div className={styles.narrow}>
    <SectionCard title="Labels" count={3} pad>
      <TagList
        label="Labels"
        items={[
          { key: 'app', value: 'orders-api' },
          { key: 'tier', value: 'backend' },
          { key: 'owner', value: 'north-yard' },
        ]}
      />
    </SectionCard>
  </div>
);

/** An open collapsible section: the toggle is the last control of the lane, a chevron up, named "Collapse <title>". The section keeps its own state. */
export const CollapsibleOpen = () => (
  <SectionCard title="Members" collapse={{ defaultOpen: true }} pad>
    Three members belong to this group.
  </SectionCard>
);

/** Closed: the body is not mounted, so a long list costs nothing; the chevron points down and the name is "Expand <title>". */
export const CollapsibleClosed = () => (
  <SectionCard title="Members" collapse={{}} pad>
    Three members belong to this group.
  </SectionCard>
);

/** The count stays in the lane when the section is closed. */
export const CollapsibleClosedWithCount = () => (
  <SectionCard title="Group A" count={3} collapse={{}} pad>
    Three members belong to this group.
  </SectionCard>
);

/** A menu button comes before the toggle; both are Tab stops. */
export const CollapsibleWithMenu = () => (
  <SectionCard
    title="Group A"
    count={3}
    collapse={{ defaultOpen: true }}
    actions={<IconButton icon="ellipsis" label="Actions for Group A" variant="ghost" size="row" />}
    pad
  >
    Three members belong to this group.
  </SectionCard>
);

/** The caller owns the state: `open` and `onOpenChange`, here kept in a hook. */
export const CollapsibleControlled = () => {
  const [open, setOpen] = useState(true);
  return (
    <SectionCard title="Members" count={3} collapse={{ open, onOpenChange: setOpen }} pad>
      Three members belong to this group.
    </SectionCard>
  );
};

/** A card with a part under what it always shows: the part has a heading of its own, with a choice of the row size, and opens below, and nothing above it moves. */
export const WithPart = () => {
  const [size, setSize] = useState('small');
  return (
    <SectionCard title="Node pool">
      <KeyValue rows={[{ label: 'Nodes', value: '12 of 20' }]} />
      <SectionPart
        title="Would a node be taken?"
        rows={3}
        collapse={{ defaultOpen: true }}
        actions={
          <Select
            label="Node size"
            width="normal"
            size="row"
            value={size}
            options={[
              { value: 'small', label: 'Small' },
              { value: 'large', label: 'Large' },
            ]}
            onValueChange={setSize}
          />
        }
      />
    </SectionCard>
  );
};

/** The state of what the section holds, after the title. */
export const WithStatus = () => (
  <SectionCard title="Life" status={{ role: 'healthy', label: 'All ready' }} />
);

/** In little room the title and the meta give way, and the state keeps its width; only a state too long alone is cut. */
export const StatusInLittleRoom = () => (
  <div className={styles.little}>
    <SectionCard
      title="Node pools of the group"
      status={{ role: 'attention', label: '2 not ready' }}
      count={12}
      meta="Acme Pools"
      mark={{ icon: 'package' }}
    />
    <SectionCard
      title="Life"
      status={{
        role: 'error',
        label: 'Upgrade failed after the hooks of the release ran out of time',
      }}
      actions={<Button size="row">Read</Button>}
    />
  </div>
);
