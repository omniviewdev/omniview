import {
  Button,
  Field,
  FormActions,
  InspectorPanel,
  PluginIcon,
  ResourceChip,
  Stack,
  TagList,
  TextInput,
  useMenu,
} from '@omniviewdev/kit';
import { useState, type ReactNode } from 'react';
import styles from './InspectorPanel.examples.module.css';

const noop = () => undefined;

// The panel is data: the facts are text, lists of text and a few words, and every command is a callback of the owner's. Nothing here is wired to anything. The data is neutral: items of a service, each with a state.

/** The box a panel is drawn in: what the window's right-hand region gives it, 360 px by 480. The panel fills it and draws no edge of its own. */
function Region({ children }: { readonly children: ReactNode }) {
  return <div className={styles.region}>{children}</div>;
}

/** The quick view of a thing: its icon and title, the state and a few words under it, facts as text, as an identifier with its Copy button and as a list of chips, a value that is missing as the dash, the primary action, and the owner's menu (registered once with `useMenu`, which the window's `MenuHost` opens) behind More actions. */
export const Default = () => {
  const menu = useMenu([
    { kind: 'action', id: 'open-tab', label: 'Open in new tab', onSelect: noop },
    { kind: 'action', id: 'copy', label: 'Copy name', onSelect: noop },
    { kind: 'separator', id: 'rule' },
    { kind: 'action', id: 'remove', label: 'Remove\u2026', destructive: true, onSelect: noop },
  ]);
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
          {
            label: 'Identifier',
            value: 'i-02048ad7d2f67a78c',
            mono: true,
            copyLabel: 'identifier',
          },
          { label: 'Owner' },
          { label: 'Labels', value: ['checkout', 'backend', 'stable'] },
          { label: 'Created', value: '2026-11-13 08:42' },
        ]}
        primary={{ label: 'Open', icon: 'arrow-right', onSelect: noop }}
        menu={{ id: menu, key: 'orders-api' }}
        onCopy={noop}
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
      notice={{
        tone: 'error',
        title: 'Cannot reach it.',
        message: 'The address did not answer. Check the network, then try again.',
      }}
      primary={{ label: 'Retry', icon: 'refresh', onSelect: noop }}
      onClose={noop}
    />
  </Region>
);

/** The primary action's own request is in flight: it says so at once (`aria-busy`) and its glyph becomes the loader after a second. The button keeps its place and its label. */
export const PrimaryBusy = () => (
  <Region>
    <InspectorPanel
      title="billing-worker"
      icon="server"
      status={{ role: 'progress', label: 'Retrying' }}
      rows={[
        { label: 'Kind', value: 'Worker' },
        { label: 'Region', value: 'north-2' },
      ]}
      primary={{ label: 'Retry', icon: 'refresh', busy: true, onSelect: noop }}
      onClose={noop}
    />
  </Region>
);

/** More than the box holds: the header and the footer stay where they are and the body scrolls, and it is a Tab stop only now. A long title and a long meta line wrap, a long value breaks inside its line, and a long list of chips wraps in rows. The primary action cannot run yet: it keeps its button and says why. */
export const LongContent = () => (
  <Region>
    <InspectorPanel
      title="orders-api-with-a-name-that-is-much-longer-than-the-room-the-panel-gives-it"
      icon="server"
      meta="checkout-platform-team · north-1 · i-02048ad7d2f67a78c-and-a-long-identifier"
      status={{ role: 'progress', label: 'Updating' }}
      rows={[
        { label: 'Kind', value: 'Deployment' },
        {
          label: 'Image',
          value: 'registry.example.io/orders/orders-api:1.8.2-with-a-long-tag-and-a-digest',
          mono: true,
          copyLabel: 'image',
        },
        {
          label: 'Description',
          value:
            'Receives orders from the storefront, checks stock with the inventory service and hands paid orders to fulfilment.',
        },
        { label: 'Owner', value: 'The platform team of the checkout group' },
        {
          label: 'Labels',
          value: [
            'checkout',
            'backend',
            'stable',
            'tier-1',
            'team-platform',
            'region-north',
            'cost-4410',
            'tracing-enabled',
            'canary-off',
            'owner-checkout-platform-team',
            'release-train-27',
          ],
        },
        { label: 'Created', value: '2026-11-13 08:42' },
        { label: 'Updated', value: '2026-11-29 22:10' },
        { label: 'Revision', value: '41' },
      ]}
      notice={{
        tone: 'info',
        title: 'Rolling out.',
        message: 'Two of three replicas run the new version. The rollout ends in about a minute.',
      }}
      primary={{
        label: 'Open',
        icon: 'arrow-right',
        disabledReason: 'The rollout is not finished.',
        onSelect: noop,
      }}
      onCopy={noop}
      onClose={noop}
    />
  </Region>
);

/** The thing's own glyph, as the window's visual store has it (`visual`): the key of the thing, the key of its kind and the glyph to draw until the store has one. Here no store is provided, so the fallback is drawn. */
export const WithVisual = () => (
  <Region>
    <InspectorPanel
      title="checkout-7f9c"
      visual={{ visual: 'res:checkout-7f9c', type: 'type:orders/deployment', fallback: 'server' }}
      meta="Deployment · north-1"
      status={{ role: 'running', label: 'Running' }}
      rows={[{ label: 'Region', value: 'checkout' }]}
      onClose={noop}
    />
  </Region>
);

/** The owner's own mark in the icon's place (`lead`): here the icon of a plugin, which draws the plugin's own image and falls back to a glyph. It is decoration, and it wins over `icon` and `visual`. */
export const WithLead = () => (
  <Region>
    <InspectorPanel
      title="checkout-7f9c"
      lead={<PluginIcon fallback="package" tone="teal" size={20} tint />}
      meta="Deployment · north-1"
      status={{ role: 'running', label: 'Running' }}
      rows={[{ label: 'Region', value: 'checkout' }]}
      onClose={noop}
    />
  </Region>
);

/** The owner's own parts after the facts and the notice, in the body, 12 px from them: the labels of the thing and the things it is related to. They scroll with the facts. */
export const WithBody = () => (
  <Region>
    <InspectorPanel
      title="checkout-7f9c"
      icon="server"
      meta="Deployment · north-1"
      rows={[{ label: 'Region', value: 'checkout' }]}
      onClose={noop}
    >
      <TagList
        label="Labels"
        items={[
          { key: 'app', value: 'checkout' },
          { key: 'tier', value: 'backend' },
          { key: 'canary' },
        ]}
      />
      <ResourceChip kind="Service" icon="network">
        checkout-svc
      </ResourceChip>
    </InspectorPanel>
  </Region>
);

/** A panel that is a form: what removes the thing at the start of the footer, what leaves it and what saves it at the end. The footer never scrolls. */
export const WithFormFooter = () => {
  const [name, setName] = useState('orders');
  return (
    <Region>
      <InspectorPanel
        title="orders.example.test"
        icon="pencil"
        meta="Route"
        onClose={noop}
        footer={
          <FormActions
            lead={
              <Button variant="secondary" tone="danger" onClick={noop}>
                Delete
              </Button>
            }
            cancel={{ label: 'Cancel', onSelect: noop }}
            primary={{ label: 'Save changes', onSelect: noop }}
          />
        }
      >
        <Stack gap={12}>
          <Field label="Name">
            <TextInput value={name} mono suffix=".example.test" onValueChange={setName} />
          </Field>
        </Stack>
      </InspectorPanel>
    </Region>
  );
};
