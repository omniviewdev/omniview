// The window's new frame (`../newFrame.ts`) over invented places and tabs, for the looks and the geometry of its two rows. Built or served with OMNIVIEW_NEW_FRAME=1.
//
//   ?case=three  (default) three folders and one place in none     ?case=sixty  ten folders of six     ?case=home  the window's own page is on screen
//   &here=<name>  the place on screen     &theme=<id>
import '@omniviewdev/kit/styles.css';
import '../../global.css';
import { MenuHost, ThemeProvider, TooltipHost } from '@omniviewdev/kit';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { createRoot } from 'react-dom/client';
import { Shell, type ShellRegistration } from '..';
import { addListener, tellAll } from '../../listen';
import type {
  Place,
  PlaceMark,
  PlacesSource,
  PlaceUnit,
  ShellPlaces,
  SwitcherRow,
} from '../frame/types';
import { createAnnouncer } from '../palette/host';
import { makePalette } from '../core/palette/testing';
import { createSettingsControl } from '../settings/host';
import { staticPanel } from '../panel/testing';
import { staticTabs } from '../testing';

const params = new URLSearchParams(window.location.search);
const CASE = params.get('case') ?? 'three';
const HERE = params.get('here') ?? (CASE === 'home' ? undefined : 'prod-eu');

const MARKS: Readonly<Record<string, PlaceMark>> = {
  payments: { kind: 'signIn', word: 'Needs sign-in' },
  'rack-b': { kind: 'shell', word: 'A terminal is open' },
  'talos-lab': { kind: 'failed', word: 'Not responding' },
  'stores-b': { kind: 'moved', word: 'Moved' },
  'prod-us': { kind: 'unsaved', word: 'Unsaved changes' },
};
const place = (name: string): Place => ({
  id: name,
  name,
  app: 'Kubernetes',
  identity: connectionIdentity({ plugin: 'kubernetes', key: name, name }),
  kept: false,
  state: { role: 'healthy', word: 'Connected' },
  mark: MARKS[name],
});
const folder = (name: string, ...of: readonly string[]): PlaceUnit => ({
  id: `folder:${name}`,
  folder: { name },
  places: of.map(place),
});
const units: readonly PlaceUnit[] =
  CASE === 'sixty'
    ? [
        'Storefront',
        'Homelab',
        'Platform',
        'Stores',
        'Customers',
        'Data',
        'Edge',
        'Labs',
        'Old',
        'Ops',
      ].map((name, at) =>
        folder(
          name,
          ...(at === 2 ? ['prod-eu', 'platform-us-cluster-01'] : []),
          ...['a', 'b', 'c', 'd'].map((letter) => `${name.toLowerCase()}-${letter}`),
        ),
      )
    : [
        folder('Storefront', 'prod-eu', 'prod-us', 'payments'),
        folder('Data platform', 'analytics'),
        folder('Homelab', 'rack-b', 'talos-lab'),
        { id: 'one', places: [place('platform-us-cluster-01')] },
      ];
const all = units.flatMap(({ places }) => places);
const rowOf = ({ id, name, app, identity }: Place): SwitcherRow => ({
  id,
  key: name,
  name,
  app,
  identity: identity ?? connectionIdentity({ plugin: 'kubernetes', key: name, name }),
  folder: units.find((unit) => unit.places.some((one) => one.id === id))?.folder?.name,
  word: name.startsWith('prod') ? 'Production' : undefined,
  state:
    name === 'talos-lab'
      ? { role: 'error', word: 'Not responding' }
      : { role: 'healthy', word: 'Connected' },
  open: name === 'prod-us',
});
let said: ShellPlaces = { units, chosen: all.find(({ name }) => name === HERE) };
const listeners = new Set<() => void>();
const tell = (next: ShellPlaces): void => {
  said = next;
  tellAll(listeners);
};
const places: PlacesSource = {
  getSnapshot: () => said,
  subscribe: (listener) => addListener(listeners, listener),
  of: () => 'here',
  here: () => 'here',
  choose: (id) => {
    tell({ units, chosen: all.find((one) => one.id === id) });
  },
  switcher: () => [
    { id: 'here', label: 'This one', rows: all.slice(0, 1).map(rowOf) },
    { id: 'back', label: 'Back to', rows: all.slice(1, 2).map(rowOf) },
    { id: 'app', label: 'More of Kubernetes', rows: all.slice(2).map(rowOf) },
  ],
  home: () => {
    tell({ units });
  },
  itemsOf: () => [
    { kind: 'action', id: 'open-new', label: 'Open in new tab', onSelect: () => undefined },
  ],
};

const pages = [
  'checkout · Deployment',
  'Pods',
  'Releases',
  'Nodes',
  'gateway-7f868866f8-8492q · Pod',
];
const tabs = staticTabs(
  pages.map((title) => ({ title, icon: 'box' as const, path: ['Kubernetes', title] })),
  1,
);
tabs.pin(tabs.getSnapshot().order[0], true);
const announcer = createAnnouncer();
const registration: ShellRegistration = {
  plugin: { name: 'Kubernetes' },
  sidebar: {
    label: 'Kubernetes',
    title: 'Resources',
    nodes: ['Overview', 'Nodes', 'Pods', 'Deployments'].map((label) => ({
      id: label,
      label,
      icon: 'box' as const,
    })),
    current: 'Pods',
  },
};

createRoot(document.getElementById('root') ?? document.body).render(
  <ThemeProvider themeId={params.get('theme') === 'light' ? 'light' : 'dark'}>
    <TooltipHost />
    <MenuHost>
      <Shell
        registration={HERE === undefined ? { plugin: { name: 'Omniview' } } : registration}
        tabs={tabs}
        renderPage={() => null}
        empty={null}
        onNewTab={() => undefined}
        panel={staticPanel()}
        palette={{
          store: makePalette({ announce: announcer.announce }).palette,
          announcer,
          opening: () => ({}),
        }}
        settings={createSettingsControl({ load: async () => new Promise<never>(() => undefined) })}
        places={places}
        homeMenu={() => [
          { kind: 'action', id: 'app', label: 'Kubernetes', onSelect: () => undefined },
        ]}
      />
    </MenuHost>
  </ThemeProvider>,
);
