import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CollectionRootSource } from '../../../../packages/omniviewdev-runtime/src/resource/v2/extensionRoot';
import { createPanelStore, LIMITS, restorePanel } from '../../../shell/core/panel';
import type {
  ResourceShellFrame,
  ResourceShellTransport,
} from '../../../shell/panel/terminal/resourceShellFeed';
import { createTerminalSessions } from '../../../shell/panel/terminal/TerminalSessions';
import { TERMINAL_TOOL } from '../../../shell/panel/terminal/tool';
import type { DetailPageV1, ResourceShellRequestV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../../testing';
import type { ConnectionsState } from '../../../shell/connections/types';
import { pluginSource } from '../home/homeTesting';
import { createResourceShells } from './resourceShells';

// What a resource shell's tab is called. Before `title` the host named it by the resource's id, so two shells of one resource that are in two places of it (two workers of one item) were two tabs of one name, told apart
// only as twins (`orders-api`, `orders-api (2)`). The plugin knows the place, so it says the name in the request's `title` (`orders-api/app`, the form a log session of one place has) and the host does the rest: its text gate
// cleans and bounds the words, an absent name or one that is nothing once cleaned is the resource's id as it was, the strip numbers sessions of one name as twins as it always did, and the saved panel keeps the name the
// person saw. The name is the tab's alone: the producer is not told it, and it is no part of the locator a session's menu is verified against. The window's panel, its registry and the owner's handle are the real ones; the
// native side is a fake transport.

const owner = 'unit-owner';
const connection = 'west';
const item = 'orders-api';

const page: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/items',
  definition: {
    kind: 'Item',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    list: { page: 'widgets', label: 'Widgets' },
    tabs: [{ id: 'main', label: 'Overview' }],
  },
  usePage: () => {
    throw new Error('A resource shell must not mount the foreground page');
  },
};

const stops: Array<() => void> = [];
afterEach(() => {
  for (const stop of stops.splice(0)) {
    stop();
  }
});

function workspace() {
  const panel = createPanelStore();
  panel.registerTool(TERMINAL_TOOL);
  panel.syncPlugins([{ id: owner, tools: [] }]);
  const warn = vi.fn<(message: string, error?: unknown) => void>();
  const sessions = createTerminalSessions(panel, { warn });
  stops.push(sessions.attach());
  const plugins = pluginSource([
    {
      id: owner,
      name: 'Owner',
      phase: 'ready',
      generation: 'owner-life',
      contribution: acme({ pages: { item: page } }),
    },
  ]);
  const state: ConnectionsState = {
    loaded: true,
    read: new Set([owner]),
    failed: false,
    connections: [
      { plugin: owner, key: connection, name: 'West', state: 'connected', reason: undefined },
    ],
  };
  const connections = { getSnapshot: () => state, subscribe: () => () => undefined };
  const transport = {
    create: vi.fn(async (_owner: string, encoded: string) => {
      const { id } = JSON.parse(encoded) as { id: string };
      return { id, attachment: `${id}-lease`, replay: '' };
    }),
    check: vi.fn<ResourceShellTransport['check']>().mockResolvedValue(true),
    close: vi.fn<ResourceShellTransport['close']>().mockResolvedValue(undefined),
    write: vi.fn<ResourceShellTransport['write']>().mockResolvedValue(undefined),
    resize: vi.fn<ResourceShellTransport['resize']>().mockResolvedValue(undefined),
    read: (): PromiseLike<ResourceShellFrame> => new Promise<ResourceShellFrame>(() => undefined),
  } satisfies ResourceShellTransport;
  const shells = createResourceShells({
    plugins,
    connections,
    sessions,
    activated: () => true,
    transport,
  });
  const native = new CollectionRootSource(
    owner,
    connection,
    'native-view',
    'target',
    'provider',
    'cluster',
    'item',
  );
  const row: HostRecord = {
    key: 'a',
    addressKey: 'a',
    targetId: 'target',
    route: { connection },
    record: {
      reference: {
        address: { id: item, provider: 'provider', authority: 'cluster', type: 'item', scope: [] },
        incarnation: 'a',
      },
      representation: { id: 'native', revision: 'one' },
      coverage: { kind: 'complete', paths: [] },
      body: 'private resource body',
    },
  };
  native.remember(row, '1');
  native.publish('native-generation', new Map([[row.key, row]]));
  const handle = shells.handle(plugins.getSnapshot()[0], connection)!;
  /** The request a plugin writes for one place of the resource; `more` is what the member under test says. */
  const asked = (
    place: string,
    more: Readonly<Record<string, unknown>> = {},
  ): ResourceShellRequestV1 => ({
    record: row,
    route: { page: 'item', params: { name: item, child: place } },
    params: { child: place },
    ...more,
  });
  /** What the strip draws for a session: its whole name. */
  const tab = (id: string) => panel.selectors.sessionItem(panel.getSnapshot(), id)?.name;
  const opened = async (request: ResourceShellRequestV1): Promise<string> => {
    await handle.open(request);
    return panel.getSnapshot().order.at(-1)!;
  };

  return { panel, sessions, shells, transport, warn, handle, asked, tab, opened };
}

describe("the name of a resource shell's tab", () => {
  it('goes with the page the shell was opened from, which leads back to it', async () => {
    const w = workspace();
    const id = await w.opened(w.asked('app'));
    expect(w.panel.getSnapshot().sessions[id]?.route).toEqual({
      plugin: owner,
      contribution: 'item',
      params: { name: item, child: 'app', connection },
    });
  });

  it('is the title the plugin gives, so two shells in two places of one resource are two names and not twins', async () => {
    const w = workspace();
    const first = await w.opened(w.asked('app', { title: `${item}/app` }));
    const second = await w.opened(w.asked('worker', { title: `${item}/worker` }));
    expect([w.tab(first), w.tab(second)]).toEqual(['orders-api/app', 'orders-api/worker']);
    expect(w.warn).not.toHaveBeenCalled();
  });

  it("is the resource's id when the plugin gives none: a bundle written before the member is named as it was", async () => {
    const w = workspace();
    const first = await w.opened(w.asked('app'));
    const second = await w.opened(w.asked('worker', { title: undefined }));
    expect([w.tab(first), w.tab(second)]).toEqual(['orders-api', 'orders-api (2)']);
  });

  it('numbers shells of one title as twins, as the strip always did, and a title of another place is none of them', async () => {
    const w = workspace();
    const ids = [
      await w.opened(w.asked('app', { title: `${item}/app` })),
      await w.opened(w.asked('worker', { title: `${item}/worker` })),
      await w.opened(w.asked('app', { title: `${item}/app` })),
      await w.opened(w.asked('app', { title: `${item}/app` })),
    ];
    expect(ids.map(w.tab)).toEqual([
      'orders-api/app',
      'orders-api/worker',
      'orders-api/app (2)',
      'orders-api/app (3)',
    ]);
  });

  it("goes through the host's text gate: one line, no escape, no control or format character, and white space is one space", async () => {
    const w = workspace();
    const id = await w.opened(
      w.asked('app', { title: '\u001b[31m  orders-api/\u202eap\u200bp\u001b[0m\n\tone  two ' }),
    );
    expect(w.tab(id)).toBe('orders-api/app one two');
  });

  it("is cut at what the panel keeps of a title, with the gate's ellipsis, and the shell opens all the same", async () => {
    const w = workspace();
    const id = await w.opened(w.asked('app', { title: 'x'.repeat(LIMITS.text * 2) }));
    expect(w.tab(id)).toBe(`${'x'.repeat(LIMITS.text - 1)}…`);
    expect(w.tab(id)).toHaveLength(LIMITS.text);
  });

  it.each([
    ['empty', ''],
    ['white space', ' \t\n '],
    ['only what the gate takes out', '\u001b[0m\u200b\u202e \u0007'],
  ])(
    "is the resource's id when the title is nothing once cleaned (%s): a name for the tab is no reason to refuse a shell",
    async (_what, title) => {
      const w = workspace();
      expect(w.tab(await w.opened(w.asked('app', { title })))).toBe('orders-api');
    },
  );

  it.each([
    ['a number', 42],
    ['an object', { text: 'orders-api/app' }],
    ['null', null],
    ['a list', ['orders-api/app']],
  ])(
    'refuses a title that is %s before anything starts: only text is a name',
    async (_what, title) => {
      const w = workspace();
      await expect(w.handle.open(w.asked('app', { title }))).rejects.toThrow(
        'This resource shell is unavailable.',
      );
      expect(w.transport.create).not.toHaveBeenCalled();
      expect(w.panel.getSnapshot().order).toEqual([]);
    },
  );

  it("is told to nobody else: the producer's request holds the proof and the selectors only, and the session's locator no name", async () => {
    const w = workspace();
    const id = await w.opened(w.asked('app', { title: `${item}/app` }));
    const sent = w.transport.create.mock.calls[0][1];
    expect(Object.keys(JSON.parse(sent) as Record<string, unknown>).sort()).toEqual([
      'id',
      'params',
      'root',
    ]);
    expect(sent).not.toContain('orders-api/app');
    expect(w.shells.originOf(w.sessions.feedOf(id)!)?.route).toEqual({
      page: 'item',
      params: { name: item, child: 'app' },
    });
  });

  it('comes back from a saved window as it was drawn: the same names, twins numbered the same, every session ended', async () => {
    const w = workspace();
    const ids = [
      await w.opened(w.asked('app', { title: `${item}/app` })),
      await w.opened(w.asked('worker', { title: `${item}/worker` })),
      await w.opened(w.asked('app', { title: `${item}/app` })),
    ];
    const saved = JSON.parse(JSON.stringify(w.panel.serialise())) as unknown;
    const restored = restorePanel(saved, { now: 2_000 });
    if (!restored.ok) {
      throw new Error(restored.detail);
    }

    const back = createPanelStore({ initial: restored.state });
    back.registerTool(TERMINAL_TOOL);
    back.syncPlugins([{ id: owner, tools: [] }]);
    const drawn = ids.map((id) => back.selectors.sessionItem(back.getSnapshot(), id));
    expect(drawn.map((tab) => tab?.name)).toEqual([
      'orders-api/app',
      'orders-api/worker',
      'orders-api/app (2)',
    ]);
    expect(drawn.map((tab) => tab?.state)).toEqual(['ended', 'ended', 'ended']);
  });
});
