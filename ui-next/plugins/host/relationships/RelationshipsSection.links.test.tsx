import { LinkProvider, type LinkHandler, type ResourceLinkHandler } from '@omniviewdev/kit';
import * as RuntimeApi from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphIndexing, GraphNeighbourhood, GraphNode, GraphVia } from '@omniviewdev/runtime/models';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { GraphRefreshOutcome } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/models';
import { neighbourhood, node } from '../../../graph/testing';
import { createRefreshes } from './refreshes';
import { RelationshipsSection } from './RelationshipsSection';
import { createBindingDouble, createPortDouble, link, REQUEST, type RelistAnswer } from './testing';

// The Relationships section over the links that keys make, as a person meets it: how a row matched and why, the links that only evidence makes, what the caller may not read, and what the host's index of keys says of the connections the links come from. Invented
// resources and an invented kind of key (`acme.serial`); `useGraphBinding` is a double that says what each test says. The words are the Graph page's: `Sure`, `Probable`, `Not readable`, `Links incomplete`.

const hub = vi.hoisted(() => ({ use: undefined as unknown as (binding: unknown) => unknown }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => hub.use(binding),
}));

afterEach(() => {
  cleanup();
});

const alpha = node('widgets', 'alpha', 0);
const gadget = node('gadgets', 'g', 1);

/** A resource of another plugin and connection: the page is `acme`'s, this is `cloud`'s. */
const abroad = (type: string, id: string): GraphNode => {
  const held = node(type, id, 1);
  const { address } = held.resource.reference;
  return { ...held, resource: { ...held.resource, pluginID: 'cloud', route: { connection: 'c1' }, reference: { address: { ...address, provider: 'cloud' } } } };
};

const via = (over: Partial<GraphVia> = {}): GraphVia => ({ kind: 'acme.serial', value: 'S-1', rule: 'uses-acme.serial', strength: 'strong', ...over });
const keyed = (target: number, over: Partial<GraphEdge> = {}): GraphEdge => link(0, target, 'uses', { origin: 'keys', via: via(), ...over });
const indexing = (over: Partial<GraphIndexing> = {}): GraphIndexing => ({ plugin: 'cloud', connection: 'c1', type: 'groups', state: 'indexed', ...over });
const rowsOf = (list: string): HTMLElement[] => within(screen.getByRole('list', { name: list })).getAllByRole('listitem');

/** The window's side of a link: every resource has a page, and what was opened is kept. */
function hostOf() {
  const onOpen = vi.fn<ResourceLinkHandler['onOpen']>();
  const links: LinkHandler = { hrefOf: () => '#', onOpen: () => undefined, resources: { hrefOf: ({ plugin, connection, reference: { address } }) => `#/${plugin}/${connection}/${address.id}`, onOpen } };
  return { links, onOpen };
}

/** Draws the section over a binding that says `answer`, once what it asks at once has answered. */
async function open(answer: GraphNeighbourhood, options: { readonly relist?: RelistAnswer } = {}) {
  const binding = createBindingDouble(answer);
  hub.use = binding.use as (use: unknown) => unknown;
  const double = createPortDouble(options);
  const host = hostOf();
  await act(async () => {
    render(
      <LinkProvider handler={host.links}>
        <RelationshipsSection port={double.port} request={REQUEST} refreshes={createRefreshes()} />
      </LinkProvider>,
    );
  });

  return { ...double, ...host, binding, user: userEvent.setup() };
}

describe('how a row matched', () => {
  it('opens why two resources are linked: the key that joined them, its value, the rule and how sure the link is', async () => {
    const double = await open(neighbourhood([alpha, gadget], [keyed(1, { from: '1700000000000000' })]));

    const [row] = rowsOf('Uses');
    expect(row).toBeDefined();
    fireEvent.click(within(row!).getByRole('button', { name: 'Why linked' }));

    // The panel is in the top layer through the popover API, which the test engine does not draw, so it has no accessible name here: it is found as it is, open, by its label.
    const why = screen.getByRole('dialog', { hidden: true });
    expect(why).toHaveAttribute('aria-label', 'Why linked');
    expect(within(why).getByText('acme.serial')).toBeInTheDocument();
    expect(within(why).getByText('S-1')).toBeInTheDocument();
    expect(within(why).getByText('uses-acme.serial')).toBeInTheDocument();
    expect(within(why).getByText('Sure')).toBeInTheDocument();
    expect(screen.queryByRole('img', { name: 'Probable' })).toBeNull();
  });

  it('says the second key of a rule of a pair, and the keys of a row that two rules joined', async () => {
    const double = await open(neighbourhood([alpha, gadget], [keyed(1, { via: via({ with: { kind: 'acme.origin', value: 'O-9' } }) }), keyed(1, { via: via({ kind: 'acme.tag', value: 'T-1', rule: 'uses-acme.tag' }) })]));

    const [row] = rowsOf('Uses');
    expect(within(row!).getByRole('button', { name: 'Why linked' })).toHaveTextContent('+1');
    fireEvent.click(within(row!).getByRole('button', { name: 'Why linked' }));

    const why = screen.getByRole('dialog', { hidden: true });
    expect(within(why).getByText('acme.origin · O-9')).toBeInTheDocument();
    expect(within(why).getByText('T-1')).toBeInTheDocument();
  });

  it('marks a link that only evidence makes as probable, and no row that an identity proves', async () => {
    const other = node('gadgets', 'h', 1);
    await open(neighbourhood([alpha, gadget, other], [keyed(1, { via: via({ strength: 'weak', rule: 'uses-acme.shared' }) }), keyed(2)]));

    const [first, second] = rowsOf('Uses');
    expect(within(first!).getByRole('img', { name: 'Probable' })).toBeInTheDocument();
    expect(within(second!).queryByRole('img', { name: 'Probable' })).toBeNull();
  });

  it('says a conflict between the resources that are one thing', async () => {
    await open(neighbourhood([alpha, gadget], [keyed(1, { conflict: true })]));

    expect(within(rowsOf('Uses')[0]!).getByRole('img', { name: 'Conflict' })).toBeInTheDocument();
  });

  it('opens a resource of another plugin under that plugin and its connection, not the page\'s', async () => {
    const double = await open(neighbourhood([alpha, abroad('balancers', 'lb-1')], [keyed(1)]));

    await double.user.click(within(rowsOf('Uses')[0]!).getByRole('link', { name: /lb-1/u }));

    expect(double.onOpen).toHaveBeenCalledTimes(1);
    expect(double.onOpen.mock.calls[0]?.[0]).toMatchObject({ plugin: 'cloud', connection: 'c1', reference: { address: { type: 'balancers', id: 'lb-1' } } });
  });

  it('draws a declared relationship exactly as before: no key mark, no probable mark', async () => {
    await open(neighbourhood([alpha, gadget], [link(0, 1, 'uses')]));

    const [row] = rowsOf('Uses');
    expect(within(row!).queryByRole('button', { name: /Why linked/u })).toBeNull();
    expect(within(row!).queryByRole('img', { name: 'Probable' })).toBeNull();
    expect(screen.queryByRole('img', { name: 'Links incomplete' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Refresh links' })).toBeNull();
  });
});

describe('what the caller may not read', () => {
  /** What the hub sends of a resource the caller may not read: the plugin and the kind. The node holds a resource of a name that must never be drawn. */
  const hidden: GraphNode = { ...node('gadgets', 'secret-name', 1), stub: { plugin: 'cloud', type: 'balancers' } };

  it('says it by its kind alone, with nothing of what it is and nothing to open', async () => {
    const { user, onOpen } = await open(neighbourhood([alpha, hidden], [keyed(1, { sense: 'symmetric', via: via({ value: '' }) })]));

    const [row] = rowsOf('Not readable');
    expect(row).toHaveTextContent('balancers');
    expect(within(row!).getByRole('img', { name: 'Not readable' })).toBeInTheDocument();
    expect(within(row!).queryByRole('link')).toBeNull();
    expect(screen.queryByRole('list', { name: 'Uses' })).toBeNull();
    await user.click(row!);
    expect(onOpen).not.toHaveBeenCalled();
  });

  it('puts none of what the node holds, nor the link that reaches it, in the page or in a name a screen reader says', async () => {
    await open(neighbourhood([alpha, hidden], [keyed(1, { sense: 'symmetric', via: via({ value: 'S-1' }) })]));

    const everyName = [...document.body.querySelectorAll('[aria-label],[title],[data-testid],[id]')].map((one) => [one.getAttribute('aria-label'), one.getAttribute('title'), one.id].join(' ')).join(' ');
    expect(document.body.innerHTML).not.toMatch(/secret-name|S-1|acme\.serial/u);
    expect(everyName).not.toMatch(/secret-name|S-1/u);
    expect(screen.queryByRole('button', { name: /Why linked/u })).toBeNull();
  });

  it('is one row for each resource, so that two of one kind are two', async () => {
    await open(neighbourhood([alpha, hidden, { ...hidden }], [keyed(1, { sense: 'symmetric', via: via({ value: '' }) }), keyed(2, { sense: 'symmetric', via: via({ value: '' }) })]));

    expect(rowsOf('Not readable')).toHaveLength(2);
  });
});

describe('what the index of keys says', () => {
  it('says that the links are incomplete while a connection is being indexed, in place of showing none', async () => {
    await open(neighbourhood([alpha], [], { indexing: [indexing({ state: 'cold' })] }));

    expect(screen.getByRole('heading', { level: 2, name: 'Relationships' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Links incomplete' })).toBeInTheDocument();
    expect(screen.queryByRole('list')).toBeNull();
  });

  it('says that a count is at least what is listed while a connection is not all listed', async () => {
    await open(neighbourhood([alpha, gadget], [keyed(1)], { indexing: [indexing({ state: 'listing' })] }));

    expect(screen.queryByText('1')).toBeNull();
    expect(within(screen.getByRole('region', { name: 'Uses' })).getByText('1+')).toBeInTheDocument();
  });

  it('says a connection with no source of updates is as of its last list, and lists it again when the person asks, once for each ask', async () => {
    const double = await open(neighbourhood([alpha, gadget], [keyed(1)], { indexing: [indexing({ polled: true, listedAt: '1700000000000000' })] }));

    expect(screen.getByRole('img', { name: 'Links as of' })).toBeInTheDocument();
    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));

    expect(double.relisted).toEqual([{ plugin: 'cloud', connection: 'c1' }]);
    expect(screen.queryByRole('img', { name: 'Refresh refused' })).toBeNull();
  });

  it('says that the host refused to list again so soon, and when it may', async () => {
    const double = await open(neighbourhood([alpha, gadget], [keyed(1)], { indexing: [indexing({ polled: true, listedAt: '1700000000000000' })] }), {
      relist: { outcome: GraphRefreshOutcome.GraphRefreshRefused, retryAt: '1700000600000000' },
    });

    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));

    await screen.findByRole('img', { name: 'Refresh refused' });
    expect(document.querySelector('[data-relist="refused"]')?.textContent).toMatch(/\d{4}-\d\d-\d\d \d\d:\d\d:\d\d$/u);
  });

  it('offers no refresh for a connection whose types are kept current by their own updates', async () => {
    await open(neighbourhood([alpha], [], { indexing: [indexing({ state: 'listing' })] }));

    expect(screen.queryByRole('button', { name: 'Refresh links' })).toBeNull();
  });

  it('counts the references that matched nothing, and names none', async () => {
    await open(neighbourhood([alpha, gadget], [link(0, 1, 'uses')], { dangling: [{ kind: 'acme.serial', rule: 'dangling-rule', count: 3 }] }));

    expect(screen.getByRole('img', { name: 'Unmatched: 3' })).toBeInTheDocument();
    expect(document.body.innerHTML).not.toMatch(/dangling-rule|acme\.serial/u);
  });
});

describe('the links that only evidence makes', () => {
  it('are read only when the person turned them on, and read again when they change it', async () => {
    const double = await open(neighbourhood([alpha, gadget], [keyed(1)]));
    expect(double.linksBound).toEqual(['strong']);

    await act(async () => {
      double.turnWeak(true);
    });
    expect(double.linksBound).toEqual(['strong', 'all']);

    await act(async () => {
      double.turnWeak(false);
    });
    expect(double.linksBound).toEqual(['strong', 'all', 'strong']);
  });
});
