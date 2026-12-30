import {
  Button,
  Icon,
  KindTile,
  Link,
  LinkProvider,
  TabTooltip,
  type LinkHandler,
  type PageLinkTarget,
} from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import styles from './TabTooltip.examples.module.css';

// The tab's tooltip is the body of the window's one hover card; the parts page has that host already, so each example draws the body on a surface like the card's.

const QUIET: LinkHandler = {
  hrefOf: (target: PageLinkTarget) => `#/${target.page}`,
  onOpen: () => undefined,
};

function Card({ children }: { readonly children: ReactNode }) {
  return <div className={styles.card}>{children}</div>;
}

/** A page of a plugin: the tab's glyph and name, the plugin's icon and name, the connection it is read in, where the page sits and the states it is in. */
export const Page = () => (
  <Card>
    <TabTooltip
      title="orders-api · Worker"
      glyph={<Icon name="box" />}
      plugin={{ name: 'Acme', icon: 'blocks', tone: 'orange' }}
      connection={{ name: 'north-yard', visual: 'conn:acme/north' }}
      path={['Workers', 'orders-api']}
      status={[
        { role: 'healthy', label: 'Connected' },
        { role: 'attention', label: 'Unsaved changes' },
      ]}
    />
  </Card>
);

/** A page of the host's own, which belongs to no plugin and is read in no connection: the head and the states it is in. */
export const HostPage = () => (
  <Card>
    <TabTooltip
      title="Plugins"
      glyph={<Icon name="package" />}
      status={[{ role: 'info', label: 'Pinned' }]}
    />
  </Card>
);

/** A page read in no connection: the plugin and the page's path, and no row for a connection. */
export const NoConnection = () => (
  <Card>
    <TabTooltip
      title="Acme"
      glyph={<Icon name="blocks" />}
      plugin={{ name: 'Acme', icon: 'blocks', tone: 'orange' }}
      path={['Acme', 'Connections']}
    />
  </Card>
);

/** Names that are longer than the card wrap and are never cut: the path breaks between crumbs, a long name breaks anywhere. */
export const LongNames = () => (
  <Card>
    <TabTooltip
      title="orders-api-6f7c9d8b5-x2k4q-with-a-very-long-generated-suffix · Worker"
      glyph={<Icon name="box" />}
      plugin={{ name: 'A plugin with a long name', icon: 'blocks' }}
      connection={{
        name: 'north-yard-production-cluster-in-the-european-region',
        visual: 'conn:acme/north',
      }}
      path={[
        'A plugin with a long name',
        'north-yard-production-cluster-in-the-european-region',
        'Workers',
        'orders-api-6f7c9d8b5-x2k4q-with-a-very-long-generated-suffix',
      ]}
    />
  </Card>
);

/** A session's card: its subject under the head as a link, facts of its owner's after the connection, its state, a sentence and two buttons. */
export const Session = () => (
  <Card>
    <LinkProvider handler={QUIET}>
      <TabTooltip
        title="Logs"
        glyph={<Icon name="scroll-text" />}
        subject={
          <>
            <KindTile icon="box" tone="blue" />
            <Link to={{ page: 'workers', params: { name: 'orders-api' } }}>Worker orders-api</Link>
          </>
        }
        plugin={{ name: 'Acme', icon: 'blocks', tone: 'orange' }}
        connection={{ name: 'north-yard', visual: 'conn:acme/north' }}
        rows={[{ label: 'Group', value: 'checkout' }]}
        status={[{ role: 'running', label: 'Streaming' }]}
        statusLabel="State"
        note="The connection closed before the first line arrived."
      >
        <Button size="compact">Open worker</Button>
        <Button size="compact">Stop</Button>
      </TabTooltip>
    </LinkProvider>
  </Card>
);
