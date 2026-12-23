// @vitest-environment jsdom
import { LinkProvider, MenuHost, type LinkHandler } from '@omniviewdev/kit';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphNeighbourhood, GraphNode, GraphVia } from '@omniviewdev/runtime/models';
import type * as RuntimeUi from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { farNode, neighbourhood, node, stubNode } from '../../../graph/testing';
import { ActionHostContext } from '../actions/context';
import type { ActionHost } from '../actions/host';
import type { ActionItemV1, ActionTargetV1 } from '../actions/types';
import { createRefreshes } from './refreshes';
import { RelationshipsSection } from './RelationshipsSection';
import { createBindingDouble, createPortDouble, link, REQUEST } from './testing';

// The actions of the resources a Relationships section names: offered on the rows that keys or a declared reference tie to one resource, read only when the menu opens, and run on the record that was read, on the row's plugin and connection.

type Read = { data: unknown; state: { phase: string; error?: { code: string } } };
const hub = vi.hoisted(() => ({ use: undefined as unknown as (binding: unknown) => unknown, object: undefined as unknown as (binding: unknown) => unknown, objectsRead: [] as unknown[] }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({ ...(await importOriginal<typeof RuntimeApi>()), useGraphBinding: (binding: unknown) => hub.use(binding) }));
vi.mock('@omniviewdev/runtime/ui/v2', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeUi>()),
  useBinding: (binding: unknown) => {
    if (binding !== undefined) {
      hub.objectsRead.push(binding);
    }

    return hub.object(binding);
  },
}));

afterEach(() => {
  cleanup();
  hub.objectsRead.length = 0;
});

const via = (over: Partial<GraphVia> = {}): GraphVia => ({ kind: 'acme.serial', value: 'S-1', rule: 'uses-acme.serial', strength: 'strong', ...over });
const keyed = (target: number, over: Partial<GraphEdge> = {}): GraphEdge => link(0, target, 'uses', { origin: 'keys', via: via(), ...over });
const declared = (target: number): GraphEdge => link(0, target, 'owns');
const withIncarnation = (held: GraphNode, incarnation: string): GraphNode => ({ ...held, resource: { ...held.resource, reference: { ...held.resource.reference, incarnation } } });

const alpha = node('widgets', 'alpha', 0);
const far = farNode('cloud', 'c1', 'gadgets', 'g', 1);

/** The record the host answers for the object binding of the far gadget. */
const recordOf = (incarnation?: string, id = 'g') => ({
  key: 'k', addressKey: 'a', targetId: 't', route: { connection: 'c1' },
  record: { reference: { address: { provider: 'cloud', authority: 'current', type: 'gadgets', scope: [], id }, ...(incarnation === undefined ? {} : { incarnation }) }, representation: 'json', body: { kind: 'map', value: {} } },
});

const answer = (items: readonly ActionItemV1[]) => ({ items });

function hostOf(items: (target: ActionTargetV1) => readonly ActionItemV1[]) {
  const release = vi.fn();
  const stopAccess = vi.fn();
  const listeners = new Set<() => void>();
  const store = {
    retain: vi.fn((_target: ActionTargetV1) => release),
    requestAccess: vi.fn((_target: ActionTargetV1) => stopAccess),
    items: vi.fn((target: ActionTargetV1) => items(target)),
    typeCatalog: () => ({ state: 'ready' as const, declared: new Map() }),
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    current: () => true,
  };
  const runner = { runAction: vi.fn(async (_item: ActionItemV1, _options?: { current: () => boolean; release?: () => void }) => undefined) };
  const host = { store, runner, subscribe: () => () => undefined, snapshot: () => 0, active: () => [], current: () => true, evidence: () => undefined, applyRecord: () => undefined } as unknown as ActionHost;
  return { host, store, runner, release, stopAccess };
}

// Only the members of a descriptor that the menu reads are said.
const item = (target: ActionTargetV1, id: string, over: Partial<ActionItemV1> = {}): ActionItemV1 => {
  const descriptor: Partial<ActionItemV1['descriptor']> = { id, label: id, scope: 'instance', effect: 'write' };
  return { ref: { action: id, target }, descriptor: descriptor as ActionItemV1['descriptor'], ...over };
};

const links: LinkHandler = { hrefOf: () => '#', onOpen: () => undefined, resources: { hrefOf: () => '#', onOpen: () => undefined } };

const flush = async () => {
  await act(async () => {
    for (let turn = 0; turn < 20; turn += 1) {
      await Promise.resolve();
    }
  });
};

async function open(answered: GraphNeighbourhood, read: Read = { data: recordOf(), state: { phase: 'ready' } }, items: (target: ActionTargetV1) => readonly ActionItemV1[] = (target) => [item(target, 'Restart')]) {
  const binding = createBindingDouble(answered);
  hub.use = binding.use as (use: unknown) => unknown;
  hub.object = (asked) => (asked === undefined ? { data: undefined, state: { phase: 'idle' } } : read);
  const port = createPortDouble({});
  const actions = hostOf(items);
  const view = render(
    <ActionHostContext value={actions.host}>
      <MenuHost>
        <LinkProvider handler={links}>
          <RelationshipsSection port={port.port} request={REQUEST} refreshes={createRefreshes()} />
        </LinkProvider>
      </MenuHost>
    </ActionHostContext>,
  );
  await flush();
  return { ...actions, ...port, binding, view, user: userEvent.setup() };
}

const buttons = () => screen.queryAllByRole('button', { name: /^Actions of / }).map((button) => button.getAttribute('aria-label') ?? button.textContent);
const press = async (user: ReturnType<typeof userEvent.setup>, name = 'Actions of g') => {
  await user.click(screen.getByRole('button', { name }));
  await flush();
};

const menu = () => screen.getByRole('menu', { hidden: true });
const entry = (name: string | RegExp) => within(menu()).getByRole('menuitem', { name, hidden: true });

describe('which rows offer actions', () => {
  it('offers them on a strong link and on a declared reference that names one incarnation, and on no other row', async () => {
    const nodes = [
      alpha,
      farNode('cloud', 'c1', 'gadgets', 'strong', 1),
      withIncarnation(node('gadgets', 'declared-exact', 1), 'uid-1'),
      node('gadgets', 'declared-loose', 1),
      farNode('cloud', 'c1', 'gadgets', 'weak', 1),
      farNode('cloud', 'c1', 'gadgets', 'torn', 1),
      farNode('cloud', 'c1', 'gadgets', 'gone', 1, 'removed'),
      stubNode('cloud', 'secrets', 1),
    ];
    await open(neighbourhood(nodes, [keyed(1), declared(2), declared(3), keyed(4, { via: via({ strength: 'weak' }) }), keyed(5, { conflict: true }), keyed(6), keyed(7)]));

    expect(buttons().sort()).toEqual(['Actions of declared-exact', 'Actions of strong']);
  });

  it('reads nothing and discovers nothing before a menu opens, however many rows there are', async () => {
    const nodes = [alpha, ...Array.from({ length: 100 }, (_, i) => farNode('cloud', 'c1', 'gadgets', `g${String(i)}`, 1))];
    const { store } = await open(neighbourhood(nodes, nodes.slice(1).map((_, i) => keyed(i + 1))));

    expect(hub.objectsRead).toEqual([]);
    expect(store.retain).not.toHaveBeenCalled();
    expect(store.requestAccess).not.toHaveBeenCalled();
  });
});

describe('a menu that is opened', () => {
  it('reads the one record and runs the action on it, on the row\'s plugin and connection, releasing when the run is done', async () => {
    const { user, store, runner, release, stopAccess } = await open(neighbourhood([alpha, far], [keyed(1)]), { data: recordOf('uid-9'), state: { phase: 'ready' } });
    await press(user);
    expect(hub.objectsRead.at(-1)).toMatchObject({ source: 'object', plugin: 'cloud', subject: { route: { connection: 'c1' }, reference: { address: { authority: 'current', type: 'gadgets', id: 'g' } } } });
    expect(store.retain).toHaveBeenCalledTimes(1);
    expect(store.requestAccess).toHaveBeenCalledTimes(1);
    await user.click(entry('Restart'));
    await flush();

    const [ran, options] = runner.runAction.mock.calls[0];
    expect(ran.ref.target).toMatchObject({ pluginID: 'cloud', route: { connection: 'c1' }, reference: { incarnation: 'uid-9' } });
    expect(options?.current()).toBe(true);
    expect(stopAccess).toHaveBeenCalled();
    expect(release).not.toHaveBeenCalled();
    options!.release!();
    expect(release).toHaveBeenCalledTimes(1);
  });

  it('releases what it held when it closes with nothing chosen', async () => {
    const { user, release, stopAccess } = await open(neighbourhood([alpha, far], [keyed(1)]));
    await press(user);
    await user.keyboard('{Escape}');
    await flush();

    expect(release).toHaveBeenCalledTimes(1);
    expect(stopAccess).toHaveBeenCalledTimes(1);
  });

  it('offers nothing of a resource that another has taken the place of', async () => {
    const { user, store } = await open(neighbourhood([alpha, withIncarnation(far, 'uid-old')], [keyed(1)]), { data: recordOf('uid-new'), state: { phase: 'ready' } });
    await press(user);

    expect(entry('This resource changed. Open it to act on it.')).toHaveAttribute('aria-disabled', 'true');
    expect(within(menu()).queryByRole('menuitem', { name: 'Restart', hidden: true })).toBeNull();
    expect(store.retain).not.toHaveBeenCalled();
  });

  it('says that a connection is not connected, and starts nothing', async () => {
    const { user, store } = await open(neighbourhood([alpha, far], [keyed(1)]), { data: undefined, state: { phase: 'unavailable', error: { code: 'CONNECTION_NOT_STARTED' } } });
    await press(user);

    expect(entry('This connection is not connected. Connect it to act on this resource.')).toHaveAttribute('aria-disabled', 'true');
    expect(store.retain).not.toHaveBeenCalled();
  });

  it('shows why an item is disabled in the plugin\'s words', async () => {
    const { user } = await open(neighbourhood([alpha, far], [keyed(1)]), undefined, (target) => answer([item(target, 'Stop', { disabledReason: 'acme says: "It is stopped."' })]).items);
    await press(user);

    expect(entry(/Stop/)).toHaveAttribute('aria-disabled', 'true');
    expect(entry(/Stop/)).toHaveAccessibleDescription('acme says: "It is stopped."');
  });

  it('runs nothing once its row has left the answer', async () => {
    const { user, runner, binding } = await open(neighbourhood([alpha, far], [keyed(1)]));
    await press(user);
    await user.click(entry('Restart'));
    await flush();
    const [, options] = runner.runAction.mock.calls[0];
    await act(async () => {
      binding.say(neighbourhood([alpha], []));
    });
    await flush();

    expect(options?.current()).toBe(false);
  });
});
