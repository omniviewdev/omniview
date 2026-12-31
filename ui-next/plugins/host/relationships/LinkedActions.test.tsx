// @vitest-environment jsdom
import { LinkProvider, MenuHost, type LinkHandler } from '@omniviewdev/kit';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type {
  GraphEdge,
  GraphNeighbourhood,
  GraphNode,
  GraphVia,
} from '@omniviewdev/runtime/models';
import type { ActionDescriptor, DataState } from '@omniviewdev/runtime/ui/v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { farNode, neighbourhood, node, stubNode } from '../../../graph/testing';
import { ActionDialogs } from '../actions/ActionDialogs';
import { ActionHostContext } from '../actions/context';
import { loadDialogPart } from '../actions/dialogPart';
import type { ActionHost } from '../actions/host';
import { createActionRunner, type ActionRunner } from '../actions/run';
import { createActionStore, recordRevisionOf, type ActionStore } from '../actions/store';
import type { ActionItemV1, ActionTargetV1 } from '../actions/types';
import {
  relationshipsPortOf,
  type LinkedKind,
  type RelationshipsPort,
  type RelationshipsSource,
} from './port';
import { createRefreshes } from './refreshes';
import { RelationshipsSection } from './RelationshipsSection';
import { createBindingDouble, createPortDouble, link, REQUEST } from './testing';

// The actions of the resources a Relationships section names: offered on the rows that keys or a declared reference tie to one resource, made only when the menu opens, and run on the record that was read, on the row's plugin and connection. The record is
// read through the runtime's own `useBinding` and `useConnectionReadiness`: only the native view and what the host says of a connection are doubles.

/** What the host would tell: the connection's readiness, and the one record of the views that are open. */
type World = {
  graph: (binding: unknown) => unknown;
  readiness: { phase: string };
  snapshot: unknown;
  readonly listeners: Set<() => void>;
  readonly opens: Array<{
    readonly pluginID: string;
    readonly connection: string;
    readonly request: { binding: string; projection?: string };
  }>;
};
const world = vi.hoisted((): World => ({
  graph: () => undefined,
  readiness: { phase: 'connected' },
  snapshot: undefined,
  listeners: new Set(),
  opens: [],
}));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => world.graph(binding),
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/viewdata/store', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  openView: async (spec: (typeof world.opens)[number]) => {
    world.opens.push(spec);
    return {
      getSnapshot: () => world.snapshot,
      recordCount: () => 1,
      subscribe: (listener: () => void) => {
        world.listeners.add(listener);
        return () => world.listeners.delete(listener);
      },
      refresh: async () => undefined,
      visible: () => undefined,
      close: async () => undefined,
    };
  },
}));
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness',
  async (importOriginal) => ({
    ...(await importOriginal<Record<string, unknown>>()),
    getConnectionReadinessGeneration: () => 1,
    isConnectionReadinessCurrent: () => true,
    connectionReadinessStore: () => ({
      getSnapshot: () => world.readiness,
      subscribe: () => () => undefined,
      connect: async () => undefined,
      retry: async () => undefined,
    }),
  }),
);

type Read = {
  readonly incarnation?: string | undefined;
  readonly sourceRevision?: string;
  readonly id?: string | undefined;
  readonly phase?: DataState['phase'];
};

/** The snapshot of the view of the far gadget's record, or of none when the read ended without one. */
function snapshotOf(
  { incarnation, sourceRevision, id = 'g', phase = 'ready' }: Read,
  answers: number,
) {
  const record = {
    key: 'k',
    addressKey: 'a',
    targetId: 't',
    route: { connection: 'c1' },
    record: {
      reference: {
        address: { provider: 'cloud', authority: 'current', type: 'gadgets', scope: [], id },
        ...(incarnation === undefined ? {} : { incarnation }),
      },
      ...(sourceRevision === undefined ? {} : { sourceRevision }),
      representation: { id: 'json' },
      body: {},
      // What a record says that the host cut from a complete one: a field that the reader named and the object leaves out is not in it.
      coverage: {
        kind: 'partial',
        paths: [],
        projectedFrom: 'complete',
        get fields() {
          return (
            JSON.parse(world.opens.at(-1)?.request.projection ?? '{}') as { fields?: string[] }
          ).fields;
        },
      },
    },
  };
  return {
    viewGeneration: 'g1',
    complete: true,
    answers,
    readableGeneration: answers,
    records: new Map(phase === 'ready' ? [['k', record]] : []),
    status: { state: 'following' },
    state: {
      phase,
      freshness: 'live',
      coverage: 'complete',
      source: { owner: 'sessions', key: 'k' },
    },
  };
}

let answers = 0;
const publish = async (read: Read) => {
  answers += 1;
  world.snapshot = snapshotOf(read, answers);
  await act(async () => {
    for (const listener of [...world.listeners]) {
      listener();
    }
  });
  await flush();
};

beforeEach(() => {
  // The test engine has no modal dialogs.
  HTMLDialogElement.prototype.showModal ??= function showModal(this: HTMLDialogElement) {
    this.open = true;
  };

  world.readiness = { phase: 'connected' };
  world.snapshot = snapshotOf({ incarnation: 'uid-9' }, 1);
  answers = 1;
  world.opens.length = 0;
});

afterEach(() => {
  cleanup();
  world.listeners.clear();
});

const via = (over: Partial<GraphVia> = {}): GraphVia => ({
  kind: 'acme.serial',
  value: 'S-1',
  rule: 'uses-acme.serial',
  strength: 'strong',
  ...over,
});
const keyed = (target: number, over: Partial<GraphEdge> = {}): GraphEdge =>
  link(0, target, 'uses', { origin: 'keys', via: via(), ...over });
const declared = (target: number): GraphEdge => link(0, target, 'owns');
const withIncarnation = (held: GraphNode, incarnation: string): GraphNode => ({
  ...held,
  resource: { ...held.resource, reference: { ...held.resource.reference, incarnation } },
});

const alpha = node('widgets', 'alpha', 0);
const far = farNode('cloud', 'c1', 'gadgets', 'g', 1);
const other = farNode('cloud', 'c1', 'gadgets', 'h', 1);
const one = neighbourhood([alpha, far], [keyed(1)]);

// Only the members of a descriptor that the menu reads are said.
const item = (
  target: ActionTargetV1,
  id: string,
  over: Partial<ActionItemV1['descriptor']> = {},
  disabledReason?: string,
): ActionItemV1 => {
  const descriptor: Partial<ActionItemV1['descriptor']> = {
    id,
    label: id,
    scope: 'instance',
    effect: 'write',
    ...over,
  };
  return {
    ref: { action: id, target },
    descriptor: descriptor as ActionItemV1['descriptor'],
    ...(disabledReason === undefined ? {} : { disabledReason }),
  };
};

const restart = (target: ActionTargetV1) => [item(target, 'Restart')];

type Options = {
  readonly items?: (target: ActionTargetV1) => readonly ActionItemV1[];
  readonly kind?: Partial<LinkedKind>;
  readonly catalog?: 'ready' | 'unread' | 'unanswered';
  readonly runner?: (store: ActionStore) => ActionRunner;
  readonly kindOf?: RelationshipsPort['kindOf'];
  readonly hosted?: boolean;
  /** The window's own action store, in place of the double. */
  readonly store?: ActionStore;
};

function hostOf({ items = restart, catalog = 'ready', runner: makeRunner, store: real }: Options) {
  const release = vi.fn();
  const stopAccess = vi.fn();
  const listeners = new Set<() => void>();
  const store = {
    retain: vi.fn((_target: ActionTargetV1) => release),
    requestAccess: vi.fn((_target: ActionTargetV1) => stopAccess),
    items: vi.fn((target: ActionTargetV1) => items(target)),
    typeCatalog: () => ({ state: catalog, declared: new Map() }),
    snapshot: () => 0,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    current: () => true,
    catalogToken: () => undefined,
  };
  const runAction = vi.fn(
    async (_item: ActionItemV1, _options?: Parameters<ActionRunner['runAction']>[1]) => undefined,
  );
  const runner =
    makeRunner === undefined ? { runAction } : makeRunner(store as unknown as ActionStore);
  const host = {
    store: real ?? store,
    runner,
    subscribe: () => () => undefined,
    snapshot: () => 0,
    active: () => [],
    current: () => true,
    evidence: () => undefined,
    applyRecord: () => undefined,
  } as unknown as ActionHost;
  return { host, store, runner, runAction, release, stopAccess, listeners };
}

const links: LinkHandler = {
  hrefOf: () => '#',
  onOpen: () => undefined,
  resources: { hrefOf: () => '#', onOpen: () => undefined },
};

async function flush() {
  await act(async () => {
    for (let turn = 0; turn < 30; turn += 1) {
      await Promise.resolve();
    }
  });
}

async function open(answered: GraphNeighbourhood = one, options: Options = {}) {
  const binding = createBindingDouble(answered);
  world.graph = binding.use as (use: unknown) => unknown;
  const port = createPortDouble({});
  const kindOf = vi.fn(
    options.kindOf ??
      // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, as the host's calls do, which an async function would wrap away
      (() =>
        Object.assign(
          Promise.resolve({
            authority: 'current',
            pointRead: true,
            sensitive: false,
            ...options.kind,
          }),
          { cancel: () => undefined },
        )),
  );
  const actions = hostOf(options);
  const section = (
    <MenuHost>
      <LinkProvider handler={links}>
        <RelationshipsSection
          port={{ ...port.port, kindOf }}
          request={REQUEST}
          refreshes={createRefreshes()}
        />
      </LinkProvider>
    </MenuHost>
  );
  render(
    <QueryClientProvider client={new QueryClient()}>
      {options.hosted === false ? (
        section
      ) : (
        <ActionHostContext value={actions.host}>
          {section}
          {options.runner === undefined ? null : (
            <ActionDialogs runner={actions.runner as ActionRunner} />
          )}
        </ActionHostContext>
      )}
    </QueryClientProvider>,
  );
  await flush();
  return { ...actions, binding, kindOf, user: userEvent.setup() };
}

type User = ReturnType<typeof userEvent.setup>;
const buttons = () =>
  screen
    .queryAllByRole('button', { name: /^Actions of / })
    .map((button) => button.getAttribute('aria-label') ?? button.textContent);
const pressAlone = async (user: User, name = 'Actions of g') => {
  await user.click(screen.getByRole('button', { name }));
  await flush();
};
/** Opens the menu and waits for what it reads, however long that takes: a record that is told before it would be the first one, which is the one the opening stands for. */
const press = async (user: User, name?: string) => {
  await pressAlone(user, name);
  await waitFor(() => {
    expect(offers('Reading…')).toBe(false);
  });
};

const menu = () => screen.getByRole('menu', { hidden: true });
const entry = (name: string | RegExp) =>
  within(menu()).getByRole('menuitem', { name, hidden: true });
const offers = (name: string) =>
  within(menu()).queryByRole('menuitem', { name, hidden: true }) !== null;
const choose = async (user: User, name: string) => {
  await user.click(entry(name));
  await flush();
};

/** Says that the menu holds this one sentence, which cannot be chosen. */
const expectSaid = (sentence: string) => {
  expect(entry(sentence)).toHaveAttribute('aria-disabled', 'true');
  expect(within(menu()).getAllByRole('menuitem', { hidden: true })).toHaveLength(1);
};

// The form of an action is a part of its own. How long it takes to come is not what is asked here.
beforeAll(async () => {
  await loadDialogPart();
});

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
      farNode('cloud', 'c1', 'gadgets', 'past', 1, 'historical'),
      stubNode('cloud', 'secrets', 1),
    ];
    await open(
      neighbourhood(nodes, [
        keyed(1),
        declared(2),
        declared(3),
        keyed(4, { via: via({ strength: 'weak' }) }),
        keyed(5, { conflict: true }),
        keyed(6),
        keyed(7),
        keyed(8),
      ]),
    );

    expect(buttons().sort()).toEqual(['Actions of declared-exact', 'Actions of strong']);
  });

  it('offers none outside a host that can run one', async () => {
    await open(one, { hosted: false });

    expect(screen.getByRole('list', { name: 'Uses' })).toBeInTheDocument();
    expect(buttons()).toEqual([]);
  });

  it('asks and reads nothing before a menu opens, however many rows there are', async () => {
    const nodes = [
      alpha,
      ...Array.from({ length: 100 }, (_, i) =>
        farNode('cloud', 'c1', 'gadgets', `g${String(i)}`, 1),
      ),
    ];
    const { store, kindOf } = await open(
      neighbourhood(
        nodes,
        nodes.slice(1).map((_, i) => keyed(i + 1)),
      ),
    );

    expect(kindOf).not.toHaveBeenCalled();
    expect(world.opens).toEqual([]);
    expect(store.retain).not.toHaveBeenCalled();
    expect(store.requestAccess).not.toHaveBeenCalled();
  });
});

describe('what a menu reads', () => {
  const conditions = (field: string[]) => (target: ActionTargetV1) => [
    item(target, 'Restart'),
    item(target, 'Stop', {
      availability: {
        representation: 'json',
        reason: 'Stopped.',
        when: [{ field, op: 'present' }],
      },
    }),
  ];

  it("reads one record without its body, but for the fields the actions' conditions name", async () => {
    const { user } = await open(one, { items: conditions(['status', 'a/b']) });
    await press(user);

    expect(world.opens).toHaveLength(1);
    expect(world.opens[0]).toMatchObject({ pluginID: 'cloud', connection: 'c1' });
    expect(JSON.parse(world.opens[0].request.projection!)).toEqual({
      noBody: true,
      fields: ['/status/a~1b'],
    });
    expect(offers('Stop')).toBe(true);
  });

  it('never asks for a body of a sensitive kind, and says which actions need the resource open', async () => {
    const { user } = await open(one, {
      items: conditions(['data', 'token']),
      kind: { sensitive: true },
    });
    await press(user);

    expect(
      world.opens.map(({ request }) => JSON.parse(request.projection ?? 'null') as unknown),
    ).toEqual([{ noBody: true }]);
    expect(entry(/Stop/)).toHaveAttribute('aria-disabled', 'true');
    expect(entry(/Stop/)).toHaveAccessibleDescription('Open the resource to run this action.');
    expect(entry('Restart')).not.toHaveAttribute('aria-disabled', 'true');
  });

  it('reads nothing of a kind that cannot be read by its ID', async () => {
    const { user } = await open(one, { kind: { pointRead: false } });
    await press(user);

    expectSaid('Open this resource to act on it.');
    expect(world.opens).toEqual([]);
  });

  const described = (
    id: string,
    op: 'equals' | 'notEquals' | 'absent',
    field: string[],
  ): ActionItemV1['descriptor'] => ({
    id,
    label: id,
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'write',
    availability: {
      representation: 'json',
      reason: 'Not now.',
      when: [op === 'absent' ? { field, op } : { field, op, value: { kind: 'bool', value: true } }],
    },
  });

  it('judges a field that the object leaves out as absent, not as cut away', async () => {
    const actions = createActionStore(async () => [
      described('Pause', 'notEquals', ['spec', 'paused']),
      described('Resume', 'equals', ['spec', 'paused']),
      described('Cordon', 'absent', ['unschedulable']),
    ]);
    const { user } = await open(one, { store: actions });
    await press(user);

    expect(entry('Pause')).not.toHaveAttribute('aria-disabled', 'true');
    expect(entry('Cordon')).not.toHaveAttribute('aria-disabled', 'true');
    expect(entry('Resume')).toHaveAccessibleDescription('cloud says: “Not now.”');
  });

  it('asks the host to hold a kind that is not sensitive to a read by ID that is not sensitive', async () => {
    const { user } = await open();
    await press(user);

    expect(JSON.parse(world.opens[0].request.binding)).toMatchObject({
      require: 'pointNotSensitive',
    });
  });

  it('asks nothing of the kind for a sensitive one', async () => {
    const { user } = await open(one, { kind: { sensitive: true } });
    await press(user);

    expect(JSON.parse(world.opens[0].request.binding)).not.toHaveProperty('require');
  });

  it('takes no more fields than the host reads, and says which actions need the resource open', async () => {
    const many = Array.from({ length: 64 }, (_, i) => ({
      field: [`f${String(i)}`],
      op: 'present' as const,
    }));
    const { user } = await open(one, {
      items: (target) => [
        item(target, 'Wide', {
          availability: { representation: 'json', reason: 'No.', when: many },
        }),
        item(target, 'Extra', {
          availability: {
            representation: 'json',
            reason: 'No.',
            when: [{ field: ['one~more'], op: 'absent' }],
          },
        }),
        item(target, 'Plain'),
      ],
    });
    await press(user);

    expect(
      (JSON.parse(world.opens[0].request.projection ?? '{}') as { fields: string[] }).fields,
    ).toHaveLength(64);
    expect(entry(/Extra/)).toHaveAccessibleDescription('Open the resource to run this action.');
    expect(entry('Wide')).not.toHaveAttribute('aria-disabled', 'true');
    expect(entry('Plain')).not.toHaveAttribute('aria-disabled', 'true');
  });

  it("writes a tilde in a field's name as the pointer does", async () => {
    const { user } = await open(one, {
      items: (target) => [
        item(target, 'Stop', {
          availability: {
            representation: 'json',
            reason: 'No.',
            when: [{ field: ['a~b'], op: 'absent' }],
          },
        }),
      ],
    });
    await press(user);

    expect(JSON.parse(world.opens[0].request.projection ?? '{}')).toMatchObject({
      fields: ['/a~0b'],
    });
  });

  it('is still reading while the connection is connecting, and retains nothing of a kind it does not read', async () => {
    world.readiness = { phase: 'connecting' };
    const connecting = await open();
    await pressAlone(connecting.user);
    expectSaid('Reading…');
    cleanup();

    world.readiness = { phase: 'connected' };
    const unreadable = await open(one, { kind: { pointRead: false } });
    await press(unreadable.user);

    expect(unreadable.store.retain).not.toHaveBeenCalled();
  });

  it.each(['disconnected', 'error', 'unauthorized'])(
    'says that a connection that is %s is not connected, and asks it nothing',
    async (phase) => {
      world.readiness = { phase };
      const { user, kindOf } = await open();
      await press(user);

      expectSaid('This connection is not connected. Connect it to act on this resource.');
      expect(kindOf).not.toHaveBeenCalled();
      expect(world.opens).toEqual([]);
    },
  );

  /** The window's own store, whose list of actions is answered when the test says so. */
  const late = () => {
    const list = Promise.withResolvers<readonly ActionDescriptor[]>();
    return { list, store: createActionStore(async () => list.promise) };
  };

  it('offers the actions that are listed after the kind is known', async () => {
    const { list, store } = late();
    const { user } = await open(one, { store });
    await pressAlone(user);
    expectSaid('Reading…');

    list.resolve([
      {
        id: 'restart',
        label: 'Restart',
        description: '',
        icon: '',
        scope: 'instance',
        effect: 'write',
        streaming: false,
      },
    ]);

    await waitFor(() => {
      expect(offers('Restart')).toBe(true);
    });
  });

  it('says so when the list of actions cannot be read', async () => {
    const { list, store } = late();
    const { user } = await open(one, { store });
    await pressAlone(user);

    list.reject(new Error('no answer'));
    await flush();

    expectSaid('The actions of this resource could not be read.');
  });

  it('offers no action of a list that no longer holds, and then those of the new one', async () => {
    const action = (id: string, label: string): ActionDescriptor => ({
      id,
      label,
      description: '',
      icon: '',
      scope: 'instance',
      effect: 'write',
      streaming: false,
    });
    const next = Promise.withResolvers<readonly ActionDescriptor[]>();
    const discover = vi
      .fn<() => Promise<readonly ActionDescriptor[]>>()
      .mockResolvedValueOnce([action('old', 'Old')])
      .mockReturnValueOnce(next.promise);
    const store = createActionStore(discover);
    const { user } = await open(one, { store });
    await press(user);
    expect(offers('Old')).toBe(true);

    act(() => {
      store.invalidate('cloud', 'c1');
    });
    await flush();
    expectSaid('Reading…');

    next.resolve([action('new', 'New')]);
    await waitFor(() => {
      expect(offers('New')).toBe(true);
    });
  });

  describe('an action that only the plugin can say is allowed', () => {
    const armed = (id: string): ActionDescriptor => ({
      id,
      label: id,
      description: '',
      icon: '',
      scope: 'instance',
      effect: 'write',
      streaming: false,
      availability: { reason: '', provider: { operations: ['gadgets:update'] } },
    });
    const opened = async (
      answer: (
        action: string,
      ) => Promise<{ readonly action: string; readonly state: 'allowed' }> = async (action) => ({
        action,
        state: 'allowed',
      }),
    ) => {
      const ask = vi.fn(async (_target: ActionTargetV1, actions: readonly string[]) =>
        Promise.all(actions.map(answer)),
      );
      const discover = vi
        .fn<() => Promise<readonly ActionDescriptor[]>>()
        .mockResolvedValueOnce([armed('Old')])
        .mockResolvedValue([armed('New')]);
      const store = createActionStore(discover, undefined, undefined, ask);
      world.snapshot = snapshotOf({ incarnation: 'uid-9', sourceRevision: '1' }, 1);
      const { user, runAction } = await open(one, { store });
      await press(user);
      return { ask, store, user, runAction };
    };
    const expectOn = (name: string) => {
      expect(entry(name)).not.toHaveAttribute('aria-disabled', 'true');
    };

    it('is asked about once for one list and one version of the object', async () => {
      const { ask } = await opened();
      expectOn('Old');
      await publish({ incarnation: 'uid-9', sourceRevision: '1' });
      expectOn('Old');
      expect(ask).toHaveBeenCalledTimes(1);
    });

    it.each(['invalidate', 'reread'] as const)(
      'is asked about again when the list is read again under the open menu (%s)',
      async (again) => {
        const { ask, store } = await opened();
        act(() => {
          store[again]('cloud', 'c1');
        });
        await flush();

        expectOn('New');
        expect(ask).toHaveBeenCalledTimes(2);
      },
    );

    it('is asked about again when the object has changed under the open menu', async () => {
      const { ask } = await opened();
      await publish({ incarnation: 'uid-9', sourceRevision: '2' });

      expectOn('Old');
      expect(ask).toHaveBeenCalledTimes(2);
    });

    it('can be pressed all the while when the object changes twenty times', async () => {
      const never = new Promise<never>(() => undefined);
      let answered = false;
      const { ask, runAction, user } = await opened(async (action) => {
        if (answered) {
          return never;
        }

        answered = true;
        return { action, state: 'allowed' };
      });
      for (let version = 2; version <= 21; version += 1) {
        await publish({ incarnation: 'uid-9', sourceRevision: String(version) });
        expectOn('Old');
      }

      // Once for each version, as the row menu does.
      expect(ask).toHaveBeenCalledTimes(21);
      await choose(user, 'Old');
      expect(recordRevisionOf(runAction.mock.calls[0][0])).toBe('21');
      expect(runAction.mock.calls[0][0].disabledReason).toBeUndefined();
    });

    it('is not asked about again and again when the plugin gives no answer', async () => {
      const { ask } = await opened(async () => Promise.reject(new Error('no answer')));

      expect(entry('Old')).toHaveAttribute('aria-disabled', 'true');
      expect(ask).toHaveBeenCalledTimes(1);
    });

    it('is not asked about once the menu has closed', async () => {
      const { ask, store, user } = await opened();
      await user.keyboard('{Escape}');
      await flush();
      act(() => {
        store.invalidate('cloud', 'c1');
      });
      await flush();

      expect(ask).toHaveBeenCalledTimes(1);
    });

    it('is not asked about once an action was chosen, while its run waits and the object changes', async () => {
      const { ask, user, runAction } = await opened();
      // `runAction` of the double says nothing of the end of the run, so the opening stays.
      await choose(user, 'Old');
      expect(runAction).toHaveBeenCalledTimes(1);
      await publish({ incarnation: 'uid-9', sourceRevision: '2' });

      expect(ask).toHaveBeenCalledTimes(1);
    });
  });

  it('is still reading while the connection is being checked', async () => {
    world.readiness = { phase: 'checking' };
    const { user } = await open();
    await pressAlone(user);

    expectSaid('Reading…');
  });

  it.each([
    ['not-found', { phase: 'not-found' }, 'This resource is gone.'],
    ['replaced', { phase: 'replaced' }, 'This resource changed. Open it to act on it.'],
    ['denied', { phase: 'denied' }, 'You have no access to this resource.'],
    ['failed', { phase: 'failed' }, 'The actions of this resource could not be read.'],
    ['another address', { id: 'someone-else' }, 'This resource changed. Open it to act on it.'],
  ] as const)('says why there is nothing to run: %s', async (_name, read, sentence) => {
    world.snapshot = snapshotOf(read, 1);
    const { user } = await open();
    await press(user);

    expectSaid(sentence);
  });

  it('offers nothing of a resource that another has taken the place of', async () => {
    const { user } = await open(
      neighbourhood([alpha, withIncarnation(far, 'uid-old')], [keyed(1)]),
    );
    await press(user);

    expectSaid('This resource changed. Open it to act on it.');
  });

  it.each([
    ['ready', 'This resource has no actions.'],
    ['unanswered', 'The actions of this resource could not be read.'],
    ['unread', 'Reading…'],
  ] as const)(
    'tells no actions apart from actions not read: the catalog is %s',
    async (catalog, sentence) => {
      const { user } = await open(one, { items: () => [], catalog });
      await pressAlone(user);

      expectSaid(sentence);
    },
  );

  it('cancels the ask it no longer waits for', async () => {
    const cancel = vi.fn();
    const { user } = await open(one, {
      // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own
      kindOf: () => Object.assign(new Promise<LinkedKind>(() => undefined), { cancel }),
    });
    await pressAlone(user);
    expect(cancel).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    await flush();

    expect(cancel).toHaveBeenCalledTimes(1);
  });
});

describe('what the window knows of a kind', () => {
  const ask = async (type: string, declared: Record<string, unknown>) => {
    const source = {
      authority: { resolve: async () => ({ target: { authority: 'now', provider: 'cloud' } }) },
      // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own
      catalog: () =>
        Object.assign(
          Promise.resolve({
            provider: 'cloud',
            types: [{ type: 'gadgets', displayName: 'Gadget', queryDimensions: [], ...declared }],
          }),
          { cancel: () => undefined },
        ),
    } as unknown as RelationshipsSource;
    return relationshipsPortOf(source).kindOf('cloud', 'c1', type);
  };

  it("reads by ID and sensitivity from the plugin's catalog, under the authority that is current", async () => {
    await expect(ask('gadgets', {})).resolves.toEqual({
      authority: 'now',
      pointRead: false,
      sensitive: false,
    });
    await expect(
      ask('gadgets', { queryDimensions: [{ selectsId: true }], history: { sensitive: true } }),
    ).resolves.toEqual({ authority: 'now', pointRead: true, sensitive: true });
  });

  it('refuses a kind the plugin does not name', async () => {
    await expect(ask('others', {})).rejects.toThrow();
  });
});

describe('a menu that is opened', () => {
  it("is headed by the resource and runs the action on the record, on the row's plugin and connection, releasing when the run is done", async () => {
    const { user, store, runAction, release, stopAccess } = await open();
    await press(user);
    expect(
      within(menu()).getByRole('group', { name: 'Gadget g', hidden: true }),
    ).toBeInTheDocument();
    await publish({ incarnation: 'uid-9' });
    expect(store.retain).toHaveBeenCalledTimes(1);
    await choose(user, 'Restart');

    const [ran, options] = runAction.mock.calls[0];
    expect(ran.ref.target).toMatchObject({
      pluginID: 'cloud',
      route: { connection: 'c1' },
      reference: { incarnation: 'uid-9' },
    });
    expect(options).toMatchObject({ subject: 'Gadget g' });
    expect(options?.preview).toBeUndefined();
    expect(options?.current?.()).toBe(true);
    // Each hold on the answer is let go: the run takes its own.
    expect(stopAccess).toHaveBeenCalledTimes(store.requestAccess.mock.calls.length);
    expect(release).not.toHaveBeenCalled();
    await act(async () => {
      options?.release?.();
    });
    expect(release).toHaveBeenCalledTimes(1);
  });

  it('asks the run for a preview when its preview item is chosen', async () => {
    const { user, runAction } = await open(one, {
      items: (target) => [item(target, 'Restart', { preview: 'dryRun' })],
    });
    await press(user);
    await choose(user, 'Preview restart');

    expect(runAction.mock.calls[0][1]).toMatchObject({ preview: true });
  });

  it('releases what it held when it closes with nothing chosen', async () => {
    const { user, release, stopAccess } = await open();
    await press(user);
    await user.keyboard('{Escape}');
    await flush();

    expect(release).toHaveBeenCalledTimes(1);
    expect(stopAccess).toHaveBeenCalledTimes(1);
  });

  it('keeps the item that has the focus when the record is told again', async () => {
    // The window's own store: it forgets the actions of a kind that nothing retains, and reads them again.
    const described = (id: string, order: number): ActionItemV1['descriptor'] => ({
      id,
      label: id,
      description: '',
      icon: '',
      scope: 'instance',
      streaming: false,
      effect: 'write',
      order,
    });
    const actions = createActionStore(async () => [described('Restart', 0), described('Scale', 1)]);
    const retain = vi.spyOn(actions, 'retain');
    const { user, runAction } = await open(one, { store: actions });
    await press(user);
    // The test engine draws a popover as shut and focuses nothing in it, so the menu is told to it as a plain element; the focus is then the first Down's.
    menu().removeAttribute('popover');
    await act(async () => {
      entry('Restart').focus();
    });
    expect(entry('Restart')).toHaveFocus();
    await publish({ incarnation: 'uid-9' });
    await user.keyboard('{ArrowDown}{Enter}');
    await flush();

    expect(runAction.mock.calls.map(([ran]) => ran.ref.action)).toEqual(['Scale']);
    expect(retain).toHaveBeenCalledTimes(1);
  });

  it("says that the resource changed when the open menu's record becomes another one", async () => {
    const { user } = await open();
    await press(user);
    await publish({ incarnation: 'uid-10' });

    expectSaid('This resource changed. Open it to act on it.');
  });

  it.each([
    ['another object takes its name', { incarnation: 'uid-10' }],
    ['it is deleted', { phase: 'not-found' }],
  ] as const)(
    'holds a run that waits to the incarnation that was read: %s',
    async (_name, read) => {
      const { user, runAction } = await open();
      await press(user);
      await choose(user, 'Restart');
      const options = runAction.mock.calls[0][1];
      const changed = vi.fn();
      options?.watch?.(changed);
      expect(options?.current?.()).toBe(true);
      await publish(read);

      expect(options?.current?.()).toBe(false);
      expect(changed).toHaveBeenCalled();
    },
  );

  it('closes when its row leaves the answer', async () => {
    const { user, binding, release } = await open();
    await press(user);
    await act(async () => {
      binding.say(neighbourhood([alpha], []));
    });
    await flush();

    expect(screen.queryByRole('menu', { hidden: true })).toBeNull();
    expect(release).toHaveBeenCalledTimes(1);
  });

  it('runs nothing once its row has left the answer, and tells the run', async () => {
    const { user, runAction, binding } = await open();
    await press(user);
    await choose(user, 'Restart');
    const options = runAction.mock.calls[0][1];
    const changed = vi.fn();
    options?.watch?.(changed);
    await act(async () => {
      binding.say(neighbourhood([alpha], []));
    });
    await flush();

    expect(options?.current?.()).toBe(false);
    expect(changed).toHaveBeenCalled();
  });

  it('reads for the row it was opened on while an earlier run still waits', async () => {
    const { user, runAction } = await open(
      neighbourhood([alpha, far, other], [keyed(1), keyed(2)]),
    );
    await press(user);
    await choose(user, 'Restart');
    world.snapshot = snapshotOf({ id: 'h' }, 2);
    await press(user, 'Actions of h');
    await choose(user, 'Restart');

    expect(runAction.mock.calls.map(([ran]) => ran.ref.target.reference?.address.id)).toEqual([
      'g',
      'h',
    ]);
  });

  it('drops an opening once its run is over', async () => {
    const { user, runAction, listeners } = await open();
    await press(user);
    await choose(user, 'Restart');
    expect(listeners.size).toBeGreaterThan(0);
    await act(async () => {
      runAction.mock.calls[0][1]?.release?.();
    });

    expect(listeners.size).toBe(0);
  });

  it("gives the focus back to the row's button when the sheet that says an action failed took the form's place", async () => {
    const paramsSchema = {
      type: 'object',
      additionalProperties: false,
      properties: { mode: { type: 'string' } },
    } as const;
    await open(one, {
      items: (target) => [item(target, 'Scale', { paramsSchema })],
      runner: createActionRunner,
    });
    const button = screen.getByRole('button', { name: 'Actions of g' });
    // A pressed button takes no focus of its own in every engine: a click alone, as such an engine sends it.
    fireEvent.click(button, { detail: 1 });
    await waitFor(() => {
      expect(offers('Scale…')).toBe(true);
    });
    fireEvent.click(entry('Scale…'));
    await flush();
    await publish({ incarnation: 'uid-10' });
    fireEvent.click(
      within(await screen.findByRole('dialog', { name: / failed$/, hidden: true })).getByRole(
        'button',
        { name: 'Done', hidden: true },
      ),
    );
    await flush();

    expect(button).toHaveFocus();
  });

  it("names the resource in the form that asks for the action's parameters", async () => {
    const paramsSchema = {
      type: 'object',
      additionalProperties: false,
      properties: { mode: { type: 'string' } },
    } as const;
    const { user } = await open(one, {
      items: (target) => [item(target, 'Scale', { paramsSchema })],
      runner: createActionRunner,
    });
    await press(user);
    await choose(user, 'Scale…');

    expect(screen.getByRole('dialog', { name: /Scale/, hidden: true })).toHaveTextContent(
      'Gadget g',
    );
  });
});
