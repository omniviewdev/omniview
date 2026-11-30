import { InspectorPanel, useMenu } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import styles from './InspectorPanel.examples.module.css';

const noop = () => undefined;

// The panel is data: the facts are text, lists of text and a few words, and every command is a callback of the owner's. Nothing here is wired to anything. The data is neutral: items of a service, each with a state.

/** The box a panel is drawn in: what the window's right-hand region gives it, 360 px by 480. The panel fills it and draws no edge of its own. */
function Region({ children }: { readonly children: ReactNode }) {
  return <div className={styles.region}>{children}</div>;
}

/** The owner's menu, registered once with `useMenu`; the panel only names it. The window's `MenuHost` opens it. */
function useItemMenu() {
  return useMenu([
    { kind: 'action', id: 'open-tab', label: 'Open in new tab', onSelect: noop },
    { kind: 'action', id: 'copy', label: 'Copy name', onSelect: noop },
    { kind: 'separator', id: 'rule' },
    { kind: 'action', id: 'remove', label: 'Remove\u2026', destructive: true, onSelect: noop },
  ]);
}

/** The quick view of a thing: its icon and title, the state and a few words under it, facts as text, as an identifier and as a list of chips, a value that is missing as the dash, the primary action, and the owner's menu behind More actions. */
export const Default = () => {
  const menu = useItemMenu();
  return (
    <Region>
      <InspectorPanel
        title="orders-api"
        icon="server"
        meta="checkout · north-1"
        status={{ role: 'running', label: 'Running' }}
        rows={[
          { label: 'Kind', value: 'Deployment' },
          { label: 'Version', value: '1.8.2' },
          { label: 'Region', value: 'north-1' },
          { label: 'Identifier', value: 'i-02048ad7d2f67a78c', mono: true },
          { label: 'Owner' },
          { label: 'Labels', value: ['checkout', 'backend', 'stable'] },
          { label: 'Created', value: '2026-11-13 08:42' },
        ]}
        primary={{ label: 'Open', icon: 'arrow-right', onSelect: noop }}
        menu={{ id: menu, key: 'orders-api' }}
        onClose={noop}
      />
    </Region>
  );
};

/** The least a panel needs: a title and Close. The header is 41 px, and the rest of the box is the body. */
export const Minimal = () => (
  <Region>
    <InspectorPanel title="orders-api" onClose={noop} />
  </Region>
);

/** A thing with a problem: the status says so in words, the notice under the facts says what and what to do, and the primary action is the way out. */
export const WithNotice = () => (
  <Region>
    <InspectorPanel
      title="billing-worker"
      icon="server"
      meta="billing · north-2"
      status={{ role: 'error', label: 'Failed' }}
      rows={[
        { label: 'Kind', value: 'Worker' },
        { label: 'Region', value: 'north-2' },
        { label: 'Last seen', value: '2026-11-29 22:10' },
      ]}
      notice={{ tone: 'error', title: 'Cannot reach it.', message: 'The address did not answer. Check the network, then try again.' }}
      primary={{ label: 'Retry', icon: 'refresh', onSelect: noop }}
      onClose={noop}
    />
  </Region>
);

/** A primary action that cannot run keeps its button and says why, and it stays a Tab stop. The notice says the same in words, where it is read. */
export const PrimaryUnavailable = () => (
  <Region>
    <InspectorPanel
      title="cache-primary"
      icon="database"
      meta="platform · north-1"
      status={{ role: 'attention', label: 'Needs sign-in' }}
      rows={[
        { label: 'Kind', value: 'Cache' },
        { label: 'Region', value: 'north-1' },
      ]}
      notice={{ tone: 'warning', message: 'The sign-in has expired. Sign in to open it.' }}
      primary={{ label: 'Open', disabledReason: 'Sign in to open it.', onSelect: noop }}
      onClose={noop}
    />
  </Region>
);

/** More than the box holds: the header and the footer stay where they are and the body scrolls. A long title and a long meta line wrap, a long value breaks inside its line, and a long list of chips wraps in rows. */
export const LongContent = () => {
  const menu = useItemMenu();
  return (
    <Region>
      <InspectorPanel
        title="orders-api-with-a-name-that-is-much-longer-than-the-room-the-panel-gives-it"
        icon="server"
        meta="checkout-platform-team · north-1 · i-02048ad7d2f67a78c-and-a-long-identifier"
        status={{ role: 'progress', label: 'Updating' }}
        rows={[
          { label: 'Kind', value: 'Deployment' },
          { label: 'Version', value: '1.8.2' },
          { label: 'Region', value: 'north-1' },
          { label: 'Image', value: 'registry.example.io/orders/orders-api:1.8.2-with-a-long-tag-and-a-digest', mono: true },
          { label: 'Description', value: 'Receives orders from the storefront, checks stock with the inventory service and hands paid orders to fulfilment.' },
          { label: 'Owner', value: 'The platform team of the checkout group' },
          { label: 'Labels', value: ['checkout', 'backend', 'stable', 'tier-1', 'team-platform', 'region-north', 'cost-4410', 'tracing-enabled', 'canary-off', 'owner-checkout-platform-team', 'release-train-27', 'audited'] },
          { label: 'Created', value: '2026-11-13 08:42' },
          { label: 'Updated', value: '2026-11-29 22:10' },
          { label: 'Revision', value: '41' },
        ]}
        notice={{ tone: 'info', title: 'Rolling out.', message: 'Two of three replicas run the new version. The rollout ends in about a minute.' }}
        primary={{ label: 'Open', icon: 'arrow-right', onSelect: noop }}
        menu={{ id: menu, key: 'orders-api' }}
        onClose={noop}
      />
    </Region>
  );
};
