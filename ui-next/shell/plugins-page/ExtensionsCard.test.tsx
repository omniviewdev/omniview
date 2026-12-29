import type {
  ExtensionEdge,
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import {
  ExtensionAuthority,
  type ExtensionSource,
} from '../../plugins/host/extensions/extensionAuthority';
import { ExtensionFactsContext } from './extensionFacts';
import { inventoryEntry } from './core/testing';
import { installedOf } from './core/inventory';
import { DetailsCard } from './DetailsCard';
import { ExtensionsCard } from './ExtensionsCard';

// What a plugin's page on the Plugins page says of its extension points (EX5b, A28): the places it lets others add to, what it adds, the facts and the read each uses and the condition that decides where it shows, and why it cannot say it when it cannot.

afterEach(cleanup);

const point = 'owner/tabs';
const definition = {
  protocol: 'owner/item@1',
  kind: 'view',
  fields: { kind: 'string', tag: 'string' },
  optional: ['tag'],
} as const;
const tabs = {
  ...definition,
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail tabs',
  contract: { package: '@unit/points', version: '1.2.0', export: 'tabs' },
} as const satisfies ExtensionPoint;
const detail = {
  ...definition,
  id: 'detail',
  label: 'Detail',
  requests: ['kind'],
} as const satisfies ExtensionOffer;
const more = {
  ...definition,
  id: 'more',
  label: 'More',
  requests: ['kind', 'tag'],
} as const satisfies ExtensionOffer;

function source(
  id: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
  bindings: readonly ExtensionEdge[],
  rest: Partial<ExtensionSource> = {},
): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
  return {
    id,
    generation: 'one',
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
    ...rest,
  };
}

const owner = source('owner', [tabs], [], [], { name: 'Owner', version: '2.0.0' });
const peer = source(
  'peer',
  [],
  [detail, more],
  [
    { offer: 'detail', target: point },
    {
      offer: 'more',
      target: point,
      when: [
        { field: 'kind', equals: 'item' },
        { field: 'tag', equals: 'on' },
      ],
    },
  ],
  { name: 'Peer', version: '0.4.0' },
);

const drawn = (authority: ExtensionAuthority | null, id: string) =>
  render(
    <ExtensionFactsContext.Provider value={authority}>
      <ExtensionsCard id={id} />
    </ExtensionFactsContext.Provider>,
  );

const expand = () => {
  fireEvent.click(screen.getByRole('button', { name: 'Expand Extensions' }));
};

describe('the card', () => {
  it('fails by name in a mount that does not say what extension authority it has', () => {
    expect(() => render(<ExtensionsCard id="any" />)).toThrow(
      'ExtensionFactsContext.Provider is missing',
    );
  });

  it('says which parts of a plugin are made for a later Omniview, also when that is all of them', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([
      owner,
      source(
        'later',
        [],
        [{ ...detail, badge: 'new' } as unknown as ExtensionOffer],
        [{ offer: 'detail', target: point }],
      ),
    ]);
    drawn(authority, 'later');
    expand();
    expect(
      screen.getByText('Needs a newer Omniview. Left out: offers.detail.badge'),
    ).toBeInTheDocument();
    authority.dispose();
  });

  it('lists what a plugin lets others add, with its place and its facts', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, peer]);
    drawn(authority, 'owner');
    expect(screen.queryByText('Detail tabs')).not.toBeInTheDocument();
    expand();
    const card = screen.getByRole('region', { name: 'Extensions' });
    expect(
      within(card).getByRole('heading', { name: 'Lets other plugins add' }),
    ).toBeInTheDocument();
    expect(within(card).getByText('Detail tabs')).toBeInTheDocument();
    expect(within(card).getByText('Detail tab · owner/tabs')).toBeInTheDocument();
    expect(within(card).getByText('Facts: kind, tag')).toBeInTheDocument();
    expect(within(card).queryByRole('heading', { name: 'Adds' })).toBeNull();
    authority.dispose();
  });

  it('lists what a plugin adds to other plugins, by the owner and the point, with the facts it uses and the condition it shows under', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, peer]);
    drawn(authority, 'peer');
    expand();
    const card = screen.getByRole('region', { name: 'Extensions' });
    expect(within(card).getByRole('heading', { name: 'Adds' })).toBeInTheDocument();
    expect(within(card).getByText('Detail → Owner › Detail tabs')).toBeInTheDocument();
    expect(within(card).getByText('View · reads kind')).toBeInTheDocument();
    expect(within(card).getByText('More → Owner › Detail tabs')).toBeInTheDocument();
    expect(
      within(card).getByText(
        'View · reads kind, tag · only when kind equals item and tag equals on',
      ),
    ).toBeInTheDocument();
    expect(within(card).queryByRole('heading', { name: 'Lets other plugins add' })).toBeNull();
    authority.dispose();
  });

  it('draws nothing for a plugin with no extension manifest, and where the window has no authority', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, peer]);
    expect(drawn(authority, 'nobody').container).toBeEmptyDOMElement();
    cleanup();
    expect(drawn(null, 'owner').container).toBeEmptyDOMElement();
    authority.dispose();
  });

  it('says why in its place when the manifest was refused, with the host\u2019s sentence', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([
      source('broken', [], [], [], {
        name: 'Broken',
        error: 'extensions.v2.json could not be read.',
      }),
    ]);
    drawn(authority, 'broken');
    expand();
    const card = screen.getByRole('region', { name: 'Extensions' });
    expect(
      within(card).getByText(
        'Its extension manifest was refused: extensions.v2.json could not be read.',
      ),
    ).toBeInTheDocument();
    authority.dispose();
  });

  it('says why in its place when the plugin is installed and not running, and takes the sentence away when it runs', async () => {
    const authority = new ExtensionAuthority();
    authority.setNotRunning([
      {
        id: 'peer',
        name: 'Peer',
        sentence: 'Turned off, so nothing of its extensions is read. Turn it on to read them.',
      },
    ]);
    drawn(authority, 'peer');
    expand();
    expect(
      screen.getByText(
        'Turned off, so nothing of its extensions is read. Turn it on to read them.',
      ),
    ).toBeInTheDocument();
    await act(async () => {
      authority.setNotRunning([]);
      await authority.replaceSources([owner, peer]);
    });
    expect(screen.queryByText(/Turned off/)).toBeNull();
    expect(screen.getByRole('heading', { name: 'Adds' })).toBeInTheDocument();
    authority.dispose();
  });

  it('says what a menu item a plugin adds does: it shows information, or runs a command, which asks first and says when that is destructive', async () => {
    const menu = {
      protocol: 'owner/action@1',
      kind: 'menu',
      fields: { tag: 'string' },
      optional: ['tag'],
    } as const;
    const actions = {
      ...menu,
      id: 'actions',
      label: 'Actions',
      placement: 'context-menu',
      contract: { ...tabs.contract, export: 'actions' },
    } as const satisfies ExtensionPoint;
    const offers = [
      { ...menu, id: 'note', label: 'Note', requests: ['tag'], action: { kind: 'info' } },
      { ...menu, id: 'sync', label: 'Sync', requests: [], action: { kind: 'command' } },
      {
        ...menu,
        id: 'wipe',
        label: 'Wipe',
        requests: [],
        action: {
          kind: 'command',
          confirm: {
            title: 'Wipe it?',
            body: 'It cannot be undone.',
            verb: 'Wipe',
            destructive: true,
          },
        },
      },
    ] as const satisfies readonly ExtensionOffer[];
    const authority = new ExtensionAuthority();
    await authority.replaceSources([
      source('owner', [actions], [], [], { name: 'Owner' }),
      source(
        'peer',
        [],
        offers,
        offers.map((each) => ({ offer: each.id, target: 'owner/actions' })),
        { name: 'Peer' },
      ),
    ]);
    drawn(authority, 'peer');
    expand();
    const card = screen.getByRole('region', { name: 'Extensions' });
    expect(
      within(card).getByText('Menu item that shows information · reads tag'),
    ).toBeInTheDocument();
    expect(within(card).getByText('Menu item that runs a command')).toBeInTheDocument();
    expect(
      within(card).getByText('Menu item that runs a command, asks first (destructive)'),
    ).toBeInTheDocument();
    authority.dispose();
  });

  it('says in its place that the host was started with every extension off, for a plugin that runs and is not read', async () => {
    const authority = new ExtensionAuthority();
    authority.setNotRead([
      {
        id: 'peer',
        name: 'Peer',
        sentence:
          'Started with every extension off for this run, so nothing of its extensions is read.',
      },
    ]);
    drawn(authority, 'peer');
    expand();
    expect(
      screen.getByText(
        'Started with every extension off for this run, so nothing of its extensions is read.',
      ),
    ).toBeInTheDocument();
    authority.dispose();
  });
});

describe('the rows of a plugin that shares or reads facts of types', () => {
  const set = {
    protocol: 'owner/row-facts@1',
    types: [{ provider: 'owner', type: 'rows' }],
    fields: { phase: 'string', turns: 'number' },
  } as const;
  const publisher = {
    id: 'owner',
    generation: 'one',
    ordinaryReady: false,
    name: 'Owner',
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'owner',
      points: [],
      offers: [],
      bindings: [],
      facts: [set],
    }),
  };
  const tab: ExtensionOffer = {
    id: 'tab',
    label: 'Tab',
    kind: 'view',
    protocol: 'host/resource-tab@1',
    facts: set,
    requests: ['name', 'phase'],
  };
  const reader = source('peer', [], [tab], [{ offer: 'tab', target: 'host/resource-tab' }]);

  it.each([
    ['owner', 'Shares', 'With all plugins, facts: row-facts@1 (phase, turns).'],
    ['peer', 'Reads', 'Facts: row-facts@1 of Owner (phase).'],
  ])('says of %s what it %s', async (id, label, words) => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([publisher, reader]);
    render(
      <ExtensionFactsContext.Provider value={authority}>
        <DetailsCard plugin={installedOf(inventoryEntry(id))} />
      </ExtensionFactsContext.Provider>,
    );
    expect(screen.getByText(label, { selector: 'dt' }).nextElementSibling).toHaveTextContent(words);
    authority.dispose();
  });
});
