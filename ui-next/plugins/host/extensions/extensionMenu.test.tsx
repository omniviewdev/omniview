import { MenuHost, menuTrigger, PageHeader, useMenu, type MenuItem } from '@omniviewdev/kit';
import { provideResourceOpener } from '@omniviewdev/runtime/api';
import { ErrorTypes, type ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { makeNotices, type Fixture } from '../../../shell/core/notices/testing';
import { installPopover, teardown } from '../../../shell/notices/testing';
import { createActionRunner } from '../actions/run';
import { createActionStore } from '../actions/store';
import {
  ExtensionAuthority,
  type ExtensionBinding,
  type ExtensionDemand,
  type ExtensionSource,
} from './extensionAuthority';
import { commandsOf, type CommandChosen } from './extensionCommand';
import { NoticesProvider } from '../../../shell/notices/context';
import type { NoticesBindings } from '../../../shell/notices/host';
import { ActionHostContext } from '../actions/context';
import type { ActionHost } from '../actions/host';
import { useHeaderMenu } from '../detail/DetailOutlets';
import type { DetailScope } from '../detail/detailScope';
import {
  contributedMenu,
  infoNotice,
  sidebarActs,
  withContributions,
  type Contributed,
  type MenuActs,
  type MenuOpening,
} from './extensionMenu';

const evaluate = vi.hoisted(() => vi.fn());
const { startResourceAction, callHostAction, planAction, readyIn } = vi.hoisted(() => ({
  startResourceAction: vi.fn(),
  callHostAction: vi.fn(),
  planAction: vi.fn(),
  readyIn: vi.fn(),
}));
vi.mock('./extensionFeature', () => ({ evaluateExtensionFeature: evaluate }));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  startResourceAction,
  callHostAction,
  PlanAction: planAction,
  withHostActionConnectionReady: async (
    plugin: string,
    route: { connection: string },
    run: () => Promise<unknown>,
  ) => {
    readyIn(plugin, route.connection);
    return run();
  },
  watchHostActionReadiness: () => () => undefined,
}));

// The composition every menu shares, over the real authority and the kit's real menu: the owner's items, a separator, then the contributors' in the authority's order; what is chosen goes back to the surface's own acts.

const locator = (name: string) => ({ package: '@unit/points', version: '1.0.0', export: name });
const contribution = vi.hoisted(() => vi.fn());
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/resource/v2/plugin-graph-client',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    Contribution: contribution,
  }),
);

const menu = {
  kind: 'menu',
  protocol: 'owner/actions@1',
  fields: { tag: 'string' },
  optional: ['tag'],
} as const;
const panel = { kind: 'view', protocol: 'owner/panels@1', fields: {} } as const;
const owner: ExtensionSource = {
  id: 'owner',
  generation: 'owner-life',
  ordinaryReady: true,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'owner',
    offers: [],
    bindings: [],
    points: [
      {
        ...menu,
        id: 'actions',
        label: 'Actions',
        placement: 'context-menu',
        contract: locator('actions'),
      },
      {
        ...panel,
        id: 'panels',
        label: 'Panels',
        placement: 'detail-tab',
        contract: locator('panels'),
      },
    ],
  }),
};
/** `opens` targets the contributor panel; `command` runs code; `action` names a backend action. `only` limits an item to one tag. */
type Item = {
  readonly id: string;
  readonly label: string;
  readonly opens?: true;
  readonly command?: true;
  readonly action?: string;
  readonly only?: string;
};
function contributor(
  id: string,
  items: readonly Item[],
  requires?: ExtensionSource['requires'],
): ExtensionSource {
  const offers = items.map((item) => ({
    ...menu,
    id: item.id,
    label: item.label,
    requests: ['tag'],
    action: item.opens
      ? { kind: 'openView', point: 'owner/panels', offer: 'panel' }
      : item.command
        ? { kind: 'command' }
        : item.action !== undefined
          ? { kind: 'action', id: item.action }
          : { kind: 'info' },
  }));
  const view = items.some((item) => item.opens);
  return {
    id,
    generation: `${id}-life`,
    ordinaryReady: false,
    ...(requires && { requires }),
    manifest: JSON.stringify({
      schemaVersion: 2,
      id,
      points: [],
      offers: [
        ...offers,
        ...(view ? [{ ...panel, id: 'panel', label: 'Panel', requests: [] }] : []),
      ],
      bindings: [
        ...items.map((item) => ({
          offer: item.id,
          target: 'owner/actions',
          ...(item.only === undefined ? {} : { when: [{ field: 'tag', equals: item.only }] }),
        })),
        ...(view ? [{ offer: 'panel', target: 'owner/panels' }] : []),
      ],
    }),
  };
}

const opening: MenuOpening = {
  owner: 'owner',
  ownerGeneration: 'owner-life',
  point: 'owner/actions',
  context: { tag: 'on' },
  subject: 'owner',
  connection: 'west',
  scopeKey: 'first',
  visit: {},
};
const own: readonly MenuItem[] = [
  { kind: 'action', id: 'copy', label: 'Copy name', onSelect: vi.fn() },
  { kind: 'action', id: 'describe', label: 'Describe', onSelect: vi.fn() },
];

const opens = (binding: ExtensionBinding) =>
  binding.declaration.kind === 'menu' && binding.declaration.action.kind === 'openView';
type Surface = { live: boolean; readonly watchers: Set<() => void>; readonly acts: MenuActs };
function surface(over: Partial<MenuActs> = {}): Surface {
  const state: Surface = {
    live: true,
    watchers: new Set(),
    acts: {
      current: () => state.live,
      watch: (changed) => {
        state.watchers.add(changed);
        return () => {
          state.watchers.delete(changed);
        };
      },
      destination: (binding) => (opens(binding) ? binding : undefined),
      info: vi.fn(),
      openView: vi.fn(),
      name: (plugin) => `${plugin} plugin`,
      ...over,
    },
  };
  return state;
}

/** A menu trigger over a real authority that holds the owner and the contributors, as a surface opens its menu: the definition runs when the menu opens. `place` says more of the opening than the owner's own facts do (what the menu is about). */
async function trigger(
  contributors: readonly ExtensionSource[],
  acts: MenuActs | ((authority: ExtensionAuthority) => MenuActs),
  place: Partial<MenuOpening> = {},
) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([owner, ...contributors]);
  const surfaceActs = typeof acts === 'function' ? acts(authority) : acts;
  let opened: Contributed | undefined;
  function Menu() {
    const id = useMenu(() => {
      opened = contributedMenu(authority, own, { ...opening, ...place }, surfaceActs);
      return opened ? withContributions(own, opened) : own;
    });
    return (
      <button type="button" {...menuTrigger(id)}>
        Actions
      </button>
    );
  }

  render(
    <MenuHost>
      <Menu />
    </MenuHost>,
  );
  const user = userEvent.setup();
  const button = screen.getByRole('button', { name: 'Actions' });
  return { authority, user, button, opened: () => opened, show: async () => user.click(button) };
}

/** What the open menu draws, in order, by the labels of its items. */
const drawn = () =>
  within(screen.getByRole('menu'))
    .getAllByRole('menuitem')
    .map((item) => item.getAttribute('aria-label'));
const note = (id: string, label: string): Item => ({ id, label });

beforeAll(installPopover);
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  evaluate.mockReset();
  startResourceAction.mockReset();
  callHostAction.mockReset();
});
afterAll(teardown);

describe("the owner's items and the contributed ones in one menu", () => {
  it("lists the contributed items after the owner's behind one separator, in ASCII order of the qualified offer, each named by its contributor, and qualifies a label that another item has", async () => {
    const { show } = await trigger(
      [
        contributor('zeta', [note('note', 'Describe')]),
        contributor('beta', [note('note', 'About')]),
        contributor('alpha', [note('note', 'About'), note('a-note', 'Copy name')]),
      ],
      surface().acts,
    );
    await show();
    expect(drawn()).toEqual([
      'Copy name',
      'Describe',
      'Copy name (alpha/a-note)',
      'About (alpha/note)',
      'About (beta/note)',
      'Describe (zeta/note)',
    ]);
    const rule = screen.getByRole('separator');
    expect([
      rule.previousElementSibling?.getAttribute('aria-label'),
      rule.nextElementSibling?.getAttribute('aria-label'),
    ]).toEqual(['Describe', 'Copy name (alpha/a-note)']);
    expect(screen.getByRole('menuitem', { name: 'About (beta/note)' })).toHaveAttribute(
      'aria-description',
      'beta plugin',
    );
    expect(screen.getByRole('menuitem', { name: 'Describe (zeta/note)' })).toHaveAttribute(
      'aria-description',
      'zeta plugin',
    );
    expect(screen.getByRole('menuitem', { name: 'Copy name' })).not.toHaveAttribute(
      'aria-description',
    );
  });

  it('shows at most twelve items, whatever the number of contributors, and takes one lease for the opening, not one for each item', async () => {
    const many = Array.from({ length: 13 }, (_, i) =>
      contributor(`c${String(i).padStart(2, '0')}`, [note('note', `Note ${String(i)}`)]),
    );
    const { show, authority } = await trigger(many, surface().acts);
    const place = vi.spyOn(authority, 'setPlacement');
    await show();
    expect(drawn()).toHaveLength(2 + 12);
    expect(screen.queryByRole('menuitem', { name: 'Note 12' })).toBeNull();
    expect(place).toHaveBeenCalledOnce();
  });

  it("is the owner's items alone, with no separator and no lease left, when nothing is eligible", async () => {
    const { show, authority } = await trigger(
      [contributor('alpha', [{ id: 'note', label: 'About', only: 'off' }])],
      surface().acts,
    );
    const end = vi.spyOn(authority, 'endPlacement');
    await show();
    expect(drawn()).toEqual(['Copy name', 'Describe']);
    expect(end).toHaveBeenCalledOnce();
  });

  it("places only the owner's declared menu point, of the generation the page was loaded for", async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, contributor('alpha', [note('note', 'About')])]);
    const { acts } = surface();
    expect(contributedMenu(authority, own, opening, acts)).toBeDefined();
    for (const other of [
      { ownerGeneration: 'an-older-load' },
      { point: 'owner/panels' },
      { point: 'owner/missing' },
    ]) {
      expect(contributedMenu(authority, own, { ...opening, ...other }, acts)).toBeUndefined();
    }
  });
});

describe('a choice', () => {
  it('offers an item that opens a view only while the surface has one to open, and gives the surface the view it named', async () => {
    const reachable = { on: false };
    const { acts } = surface({
      destination: (binding) => (reachable.on && opens(binding) ? binding : undefined),
    });
    const { show, user, button } = await trigger(
      [contributor('alpha', [{ id: 'show', label: 'Show', opens: true }, note('note', 'About')])],
      acts,
    );
    await show();
    expect(drawn()).toEqual(['Copy name', 'Describe', 'About']);
    await user.keyboard('{Escape}');
    reachable.on = true;
    await user.click(button);
    expect(drawn()).toEqual(['Copy name', 'Describe', 'About', 'Show']);
    await user.click(screen.getByRole('menuitem', { name: 'Show' }));
    expect(acts.openView).toHaveBeenCalledOnce();
    const [binding, , destination] = vi.mocked(acts.openView).mock.calls[0];
    expect(destination).toBe(binding);
    expect(acts.info).not.toHaveBeenCalled();
  });

  it('opens nothing, and ends the lease, when the view an item named was replaced after the menu was offered', async () => {
    let replaced = false;
    const { acts } = surface({
      destination: (binding) =>
        opens(binding) ? (replaced ? { ...binding } : binding) : undefined,
    });
    const { show, user, authority } = await trigger(
      [contributor('alpha', [{ id: 'show', label: 'Show', opens: true }])],
      acts,
    );
    const end = vi.spyOn(authority, 'endPlacement');
    await show();
    replaced = true;
    await user.click(screen.getByRole('menuitem', { name: 'Show' }));
    expect(acts.openView).not.toHaveBeenCalled();
    expect(end).toHaveBeenCalledOnce();
  });

  it('does nothing for an item that is stale: its scope ended and no one was told', async () => {
    const stale = surface();
    const { show, user, authority } = await trigger(
      [contributor('alpha', [note('note', 'About')])],
      stale.acts,
    );
    const end = vi.spyOn(authority, 'endPlacement');
    await show();
    stale.live = false;
    await user.click(screen.getByRole('menuitem', { name: 'About' }));
    expect(stale.acts.info).not.toHaveBeenCalled();
    expect(end).toHaveBeenCalledOnce();
  });
});

describe('the lease and the open menu', () => {
  it('ends its lease when the menu closes with none of its items chosen, and keeps it for a chosen item until that demand ends', async () => {
    const { acts } = surface();
    const { show, user, authority } = await trigger(
      [contributor('alpha', [note('note', 'About')])],
      acts,
    );
    const end = vi.spyOn(authority, 'endPlacement');
    await show();
    await user.keyboard('{Escape}');
    expect(end).toHaveBeenCalledTimes(1);
    await show();
    await user.click(screen.getByRole('menuitem', { name: 'Copy name' }));
    expect(end).toHaveBeenCalledTimes(2);
    await show();
    await user.click(screen.getByRole('menuitem', { name: 'About' }));
    expect(end).toHaveBeenCalledTimes(2);
    const [, demand] = vi.mocked(acts.info).mock.calls[0];
    authority.endDemand(demand);
    expect(end).toHaveBeenCalledTimes(3);
  });

  it('dismisses the open menu when an item it offered is withdrawn, and leaves it as it is for a newcomer', async () => {
    const { show, authority, button } = await trigger(
      [contributor('alpha', [note('note', 'About')])],
      surface().acts,
    );
    await show();
    await act(async () => {
      await authority.replaceSources([
        owner,
        contributor('alpha', [note('note', 'About')]),
        contributor('beta', [note('note', 'Beta')]),
      ]);
    });
    expect(drawn()).toEqual(['Copy name', 'Describe', 'About']);
    act(() => {
      authority.retireSource('alpha');
    });
    expect(screen.queryByRole('menu')).toBeNull();
    await waitFor(() => {
      expect(button).toHaveFocus();
    });
  });

  it('dismisses the open menu when the surface says that its scope changed', async () => {
    const changing = surface();
    const { show } = await trigger([contributor('alpha', [note('note', 'About')])], changing.acts);
    await show();
    changing.live = false;
    act(() => {
      changing.watchers.forEach((changed) => {
        changed();
      });
    });
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('dismisses at once a menu that was retired before it was shown', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, contributor('alpha', [note('note', 'About')])]);
    const contributed = contributedMenu(authority, own, opening, surface().acts)!;
    contributed.retire();
    const update = vi.fn();
    contributed.subscribe(update);
    expect(update).toHaveBeenCalledExactlyOnceWith(null);
  });

  it("keeps a chosen item's demand when another item is withdrawn, and ends it and the lease when the surface says that its scope changed", async () => {
    const changing = surface();
    const { show, user, authority } = await trigger(
      [contributor('alpha', [note('note', 'About')]), contributor('beta', [note('note', 'Beta')])],
      changing.acts,
    );
    const end = vi.spyOn(authority, 'endPlacement');
    await show();
    await user.click(screen.getByRole('menuitem', { name: 'About' }));
    const [, demand] = vi.mocked(changing.acts.info).mock.calls[0];
    act(() => {
      authority.retireSource('beta');
    });
    expect([demand.signal.aborted, end.mock.calls.length]).toEqual([false, 0]);
    changing.live = false;
    act(() => {
      changing.watchers.forEach((changed) => {
        changed();
      });
    });
    expect([demand.signal.aborted, end.mock.calls.length]).toEqual([true, 1]);
  });
});

describe("the owner's facts changing under an opening", () => {
  it('keeps an open menu while the new facts still allow what it offered, and dismisses it when they do not', async () => {
    const { show, opened } = await trigger(
      [
        contributor('alpha', [
          note('note', 'About'),
          { id: 'only-on', label: 'Only on', only: 'on' },
        ]),
      ],
      surface().acts,
    );
    await show();
    expect(drawn()).toEqual(['Copy name', 'Describe', 'About', 'Only on']);
    act(() => {
      opened()?.replace({ tag: 'on' });
    });
    expect(screen.getByRole('menu')).toBeVisible();
    act(() => {
      opened()?.replace({ tag: 'off' });
    });
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('ends a chosen item, and the lease with it, when the new facts change what it was chosen for', async () => {
    const { acts } = surface();
    const { show, user, authority, opened } = await trigger(
      [contributor('alpha', [note('note', 'About')])],
      acts,
    );
    const end = vi.spyOn(authority, 'endPlacement');
    await show();
    await user.click(screen.getByRole('menuitem', { name: 'About' }));
    const [, demand] = vi.mocked(acts.info).mock.calls[0];
    act(() => {
      opened()?.replace({ tag: 'on' });
    });
    expect(demand.signal.aborted).toBe(false);
    act(() => {
      opened()?.replace({ tag: 'other' });
    });
    expect([demand.signal.aborted, end.mock.calls.length]).toEqual([true, 1]);
  });
});

describe('information told as a notice', () => {
  /** The information item of a menu whose surface tells the answer as a notice, with the authority's answer as the test gives it. */
  async function ask(answer: () => Promise<{ text: string }>, current: () => boolean = () => true) {
    evaluate.mockImplementation(answer);
    const f = makeNotices();
    const open = await trigger([contributor('alpha', [note('note', 'About')])], (authority) => ({
      ...surface().acts,
      info: infoNotice(authority, f.store, current),
    }));
    await open.show();
    await open.user.click(screen.getByRole('menuitem', { name: 'About' }));
    return { f, ...open };
  }

  const told = (f: Fixture) =>
    f.store.selectors
      .recent()
      .map((record) => [
        record.source,
        record.title,
        record.text,
        record.severity,
        record.initiator,
      ]);

  it("is the contributor's notice, titled with the item's label, told once the answer is in", async () => {
    const answer = Promise.withResolvers<{ text: string }>();
    const { f } = await ask(async () => answer.promise);
    expect(told(f)).toEqual([]);
    await act(async () => {
      answer.resolve({ text: 'tools (one)' });
    });
    expect(told(f)).toEqual([['alpha', 'About', 'tools (one)', 'info', 'user']]);
  });

  /** One choice of the item `label`, in a menu that is about `about`, told through the notices of `f`: resolves once the `chosen`th choice has been told or counted. */
  async function choose(f: Fixture, label: string, about: string | undefined, chosen: number) {
    const open = await trigger(
      [contributor('alpha', [note('note', label)])],
      (authority) => ({ ...surface().acts, info: infoNotice(authority, f.store, () => true) }),
      { about },
    );
    await open.show();
    await open.user.click(screen.getByRole('menuitem', { name: label }));
    await waitFor(() => {
      expect(f.store.selectors.recent().reduce((sum, record) => sum + record.count, 0)).toBe(
        chosen,
      );
    });
    cleanup();
  }

  it('says what it was chosen for after the item, so that one item chosen for two things is two notices and for the same thing twice is one that counts', async () => {
    const f = makeNotices();
    evaluate.mockImplementation(async () => ({ text: 'tools (one)' }));
    for (const [index, about] of ['web', 'api', 'api', undefined].entries()) {
      await choose(f, 'About', about, index + 1);
    }

    expect(f.store.selectors.recent().map((record) => [record.title, record.count])).toEqual([
      ['About', 1],
      ['About · api 2 times', 2],
      ['About · web', 1],
    ]);
  });

  it("tells a long answer in full: the notice's sentence is cut, its details are not", async () => {
    const long = 'a'.repeat(300);
    const { f } = await ask(async () => ({ text: long }));
    await waitFor(() => {
      expect(
        f.store.selectors.recent().map((record) => [record.text.length <= 120, record.details]),
      ).toEqual([[true, long]]);
    });
  });

  it('says that the information is unavailable when it failed', async () => {
    const { f } = await ask(async () => Promise.reject(new Error('Private failure')));
    await waitFor(() => {
      expect(told(f)).toEqual([['alpha', 'About', 'Information unavailable.', 'warning', 'user']]);
    });
  });

  it('says nothing at all once the choice no longer stands', async () => {
    let standing = true;
    const answer = Promise.withResolvers<{ text: string }>();
    const { f } = await ask(
      async () => answer.promise,
      () => standing,
    );
    standing = false;
    await act(async () => {
      answer.resolve({ text: 'late' });
    });
    expect(told(f)).toEqual([]);
  });
});

describe('a named backend action', () => {
  const descriptor: ActionDescriptor = {
    id: 'clear-cache',
    label: 'Clear cache',
    description: '',
    icon: '',
    scope: 'plugin',
    effect: 'destructive',
    streaming: false,
    confirmation: { title: 'Clear the cache?', label: 'Clear' },
  };
  const action = { id: 'clear', label: 'Clear data', action: descriptor.id };

  async function catalog(selected = descriptor) {
    const load = vi.fn(
      async (
        plugin: string,
        route: { connection: string },
      ): Promise<readonly ActionDescriptor[]> => {
        if (route.connection) {
          return [{ ...descriptor, scope: 'connection', id: 'clear-connection' }];
        }

        return [plugin === 'alpha' ? selected : descriptor];
      },
    );
    const store = createActionStore(load);
    const runner = createActionRunner(store);
    for (const [pluginID, connection] of [
      ['alpha', ''],
      ['alpha', 'west'],
      ['owner', ''],
    ] as const) {
      store.retain({ pluginID, route: { connection } });
    }

    await Promise.resolve(); // The window prewarmed all three catalogs before opening a menu.
    const standing = surface();
    return {
      runner,
      store,
      load,
      acts: (authority: ExtensionAuthority) => {
        const { acts } = standing;
        return sidebarActs(
          authority,
          { ...acts, connection: 'west' },
          null,
          makeNotices().store,
          acts.name,
          { store, runner },
        );
      },
      leave() {
        standing.live = false;
        for (const changed of standing.watchers) {
          changed();
        }
      },
    };
  }

  it('uses only the contributor catalog and keeps ineligible offers out of the placement cap', async () => {
    const actions = await catalog();
    startResourceAction.mockResolvedValue({ id: 'recorded' });
    const { authority, user, show } = await trigger(
      [
        contributor('alpha', [
          { id: 'a', label: 'Missing', action: 'missing' },
          { id: 'b', label: 'Other scope', action: 'clear-connection' },
          { id: 'c', label: 'Another missing action', action: 'another' },
          action,
        ]),
        contributor('beta', [{ ...action, label: 'Wrong contributor' }]),
      ],
      actions.acts,
    );
    const described = authority
      .catalogue()
      .points.find((point) => point.point === opening.point)
      ?.entries.find((entry) => entry.offer === 'alpha/clear');
    expect(described).toMatchObject({
      label: 'Clear data',
      state: 'active',
      when: expect.stringContaining('fewer than 3'),
    });
    actions.load.mockClear();
    await show();
    expect(drawn()).toEqual(['Copy name', 'Describe', 'Clear data']);
    expect(actions.load).not.toHaveBeenCalled();
    expect(startResourceAction).not.toHaveBeenCalled();
    await user.click(screen.getByRole('menuitem', { name: 'Clear data' }));
    expect(startResourceAction).toHaveBeenCalledOnce();
    expect(startResourceAction.mock.calls[0]?.[0]).toEqual(
      expect.objectContaining({
        pluginID: 'alpha',
        request: {
          route: { connection: '' },
          action: descriptor.id,
          input: { kind: 'null' },
          expectedDescriptor: descriptor,
        },
      }),
    );
    expect(evaluate).not.toHaveBeenCalled();
    actions.runner.dispose();
    actions.store.dispose();
  });

  it("runs a contributor's action on the connection that the page's plugin lends it, and no other plugin's", async () => {
    const borrowed: ActionDescriptor = {
      id: 'mark',
      label: 'Mark',
      description: '',
      icon: '',
      scope: 'connection',
      effect: 'write',
      streaming: false,
      connectionOwner: 'owner',
    };
    const load = vi.fn(
      async (
        _plugin: string,
        route: { connection: string; owner?: string },
      ): Promise<readonly ActionDescriptor[]> =>
        route.owner === 'owner'
          ? [borrowed, { ...borrowed, id: 'elsewhere', connectionOwner: 'stranger' }]
          : [],
    );
    const store = createActionStore(load);
    const runner = createActionRunner(store);
    store.retain({ pluginID: 'alpha', route: { connection: 'west' }, owner: 'owner' });
    await Promise.resolve();
    startResourceAction.mockResolvedValue({ id: 'recorded' });
    const standing = surface();
    const { user, show } = await trigger(
      [
        contributor('alpha', [
          { id: 'mine', label: 'Mark it', action: 'mark' },
          { id: 'theirs', label: 'Elsewhere', action: 'elsewhere' },
        ]),
      ],
      (authority) =>
        sidebarActs(
          authority,
          { ...standing.acts, connection: 'west' },
          null,
          makeNotices().store,
          standing.acts.name,
          { store, runner },
        ),
    );
    await show();
    expect(drawn()).toEqual(['Copy name', 'Describe', 'Mark it']);
    await user.click(screen.getByRole('menuitem', { name: 'Mark it' }));
    // The route is the owner's connection, and it is the owner's that must be ready.
    expect(readyIn).toHaveBeenCalledWith('owner', 'west');
    expect(startResourceAction.mock.calls[0]?.[0]).toEqual(
      expect.objectContaining({
        pluginID: 'alpha',
        request: {
          route: { connection: 'west' },
          action: 'mark',
          input: { kind: 'null' },
          expectedDescriptor: borrowed,
        },
      }),
    );
    runner.dispose();
    store.dispose();
  });

  it('offers that action on the header of the page too, where the page has no item of its own', async () => {
    const borrowed: ActionDescriptor = {
      id: 'mark',
      label: 'Mark',
      description: '',
      icon: '',
      scope: 'connection',
      effect: 'write',
      streaming: false,
      connectionOwner: 'owner',
    };
    const store = createActionStore(
      async (_plugin, route: { connection: string; owner?: string }) =>
        route.owner === 'owner' ? [borrowed] : [],
    );
    const runner = createActionRunner(store);
    store.retain({ pluginID: 'alpha', route: { connection: 'west' }, owner: 'owner' });
    await Promise.resolve();
    const authority = new ExtensionAuthority();
    await authority.replaceSources([
      owner,
      contributor('alpha', [{ id: 'mine', label: 'Mark it', action: 'mark' }]),
    ]);
    const scope = {
      authority,
      owner: 'owner',
      generation: 'owner-life',
      subject: 'owner',
      connection: 'west',
      extensionScopeKey: 'first',
      visit: {},
      current: () => true,
      watch: () => () => undefined,
    } as unknown as DetailScope;
    const outlet = { point: 'actions', context: { tag: 'on' } };
    const bindings = {
      store: makeNotices().store,
      announcer: { announce: vi.fn() },
    } as unknown as NoticesBindings;
    function Page() {
      return <PageHeader title="West" extendMenu={useHeaderMenu(scope, outlet, [], 'West')} />;
    }

    render(
      <NoticesProvider notices={bindings}>
        <ActionHostContext value={{ store, runner } as unknown as ActionHost}>
          <MenuHost>
            <Page />
          </MenuHost>
        </ActionHostContext>
      </NoticesProvider>,
    );
    await userEvent
      .setup()
      .click(await screen.findByRole('button', { name: 'More actions for West' }));
    expect(drawn()).toEqual(['Mark it']);
    cleanup();
    runner.dispose();
    store.dispose();
  });

  it('offers an action that accepts objects only on an object of an accepted type, and has the host plan and ask: the window asks nothing and sends no yes', async () => {
    const borrowed: ActionDescriptor = {
      id: 'replace',
      label: 'Replace',
      description: '',
      icon: '',
      scope: 'connection',
      effect: 'destructive',
      streaming: false,
      connectionOwner: 'owner',
      confirmation: { title: 'Replace it?', label: 'Replace' },
      accepts: { types: ['nodes'], selection: 'one' },
    };
    const store = createActionStore(
      async (_plugin, route: { connection: string; owner?: string }) =>
        route.owner === 'owner' ? [borrowed] : [],
    );
    const runner = createActionRunner(store);
    store.retain({ pluginID: 'alpha', route: { connection: 'west' }, owner: 'owner' });
    await Promise.resolve();
    planAction.mockReturnValue(
      Object.assign(Promise.resolve({ message: 'Nothing would change.' }), { cancel: vi.fn() }),
    );
    const standing = surface();
    const on = async (
      type: string,
      {
        operations = ['catalog', 'get', 'update'],
        incarnation = 'uid-1',
      }: { readonly operations?: string[]; readonly incarnation?: string } = {},
    ) => {
      const address = { provider: 'p', authority: 'a', type, scope: [], id: 'ip-10-0-1-7' };
      // A page's reference may hold more than the host reads: only its known members are sent.
      const reference = {
        address,
        ...(incarnation === '' ? {} : { incarnation }),
        title: "the page's own",
      };
      const sent = { address, incarnation };
      const shown = await trigger(
        [
          contributor('alpha', [{ id: 'replace', label: 'Replace this', action: 'replace' }], {
            connections: [{ plugin: 'owner', operations, resource_types: ['nodes', 'cogs'] }],
          }),
        ],
        (authority) => ({
          ...sidebarActs(
            authority,
            { ...standing.acts, connection: 'west' },
            null,
            makeNotices().store,
            standing.acts.name,
            { store, runner },
          ),
          linked: { plugin: 'owner', connection: 'west', reference: () => reference },
        }),
      );
      await shown.show();
      return { ...shown, sent };
    };

    // The host takes no reference without an incarnation, and lends no change where the plugin does not ask for it.
    for (const refused of [{ incarnation: '' }, { operations: ['catalog', 'get'] }]) {
      const none = await on('nodes', refused);
      expect(screen.queryByRole('menu') === null ? [] : drawn()).toEqual(['Copy name', 'Describe']);
      await none.user.keyboard('{Escape}');
      cleanup();
    }

    const other = await on('cogs');
    expect(screen.queryByRole('menu') === null ? [] : drawn()).toEqual(['Copy name', 'Describe']);
    await other.user.keyboard('{Escape}');
    cleanup();

    const onNode = await on('nodes');
    expect(drawn()).toEqual(['Copy name', 'Describe', 'Replace this']);
    await onNode.user.click(screen.getByRole('menuitem', { name: 'Replace this' }));
    await waitFor(() => {
      expect(runner.getSnapshot()?.kind).toBe('result');
    });
    expect(planAction.mock.calls).toEqual([
      [
        'alpha',
        {
          route: { connection: 'west' },
          action: 'replace',
          input: { kind: 'null' },
          expectedDescriptor: borrowed,
          chosen: [onNode.sent],
        },
        expect.stringMatching(/^[0-9a-f-]{36}$/u),
      ],
    ]);
    expect(startResourceAction).not.toHaveBeenCalled();
    cleanup();

    // A refusal is said in the host's words, and a plugin's reasons as the plugin's.
    const refuse = async (error: Record<string, unknown>, said: string) => {
      const refused = Promise.reject(new Error(JSON.stringify(error)));
      // Made before the press that awaits it.
      refused.catch(() => undefined);
      planAction.mockReturnValue(Object.assign(refused, { cancel: vi.fn() }));
      const at = await on('nodes');
      await at.user.click(screen.getByRole('menuitem', { name: 'Replace this' }));
      await waitFor(() => {
        expect(runner.getSnapshot()).toMatchObject({ kind: 'failure', message: said });
      });
      act(() => {
        runner.getSnapshot()?.dismiss();
      });
      cleanup();
    };

    const conflict = {
      type: ErrorTypes.RESOURCE_CONFLICT,
      status: 409,
      code: 'CONFLICT',
      recovery: 'none',
      notDispatched: true,
    };
    await refuse(
      {
        ...conflict,
        title: 'It cannot run',
        detail: 'alpha says it cannot run now.',
        suggestions: ['Alpha says: \u201cThe pool is paused.\u201d'],
      },
      'It cannot run: alpha says it cannot run now. Alpha says: \u201cThe pool is paused.\u201d',
    );
    await refuse(
      {
        ...conflict,
        title: 'It changed',
        detail: 'It changed while you were asked. Nothing was written.',
      },
      'It changed: It changed while you were asked. Nothing was written.',
    );

    runner.dispose();
    store.dispose();
  });

  it('holds a run on a chosen object to the page, and not to the row it was chosen on: the row leaving withdraws nothing, the page leaving does', async () => {
    const borrowed: ActionDescriptor = {
      id: 'replace',
      label: 'Replace',
      description: '',
      icon: '',
      scope: 'connection',
      effect: 'destructive',
      streaming: false,
      connectionOwner: 'owner',
      confirmation: { title: 'Replace it?', label: 'Replace' },
      accepts: { types: ['nodes'], selection: 'one' },
    };
    const store = createActionStore(
      async (_plugin, route: { connection: string; owner?: string }) =>
        route.owner === 'owner' ? [borrowed] : [],
    );
    const runner = createActionRunner(store);
    store.retain({ pluginID: 'alpha', route: { connection: 'west' }, owner: 'owner' });
    await Promise.resolve();
    const call = Promise.withResolvers<{ message?: string }>();
    const cancel = vi.fn(() => {
      call.reject(new Error('context canceled'));
    });
    planAction.mockReturnValue(Object.assign(call.promise, { cancel }));
    const standing = surface();
    const reference = {
      address: { provider: 'p', authority: 'a', type: 'nodes', scope: [], id: 'ip-10-0-1-7' },
      incarnation: 'uid-1',
    };
    const shown = await trigger(
      [
        contributor('alpha', [{ id: 'replace', label: 'Replace this', action: 'replace' }], {
          connections: [
            {
              plugin: 'owner',
              operations: ['catalog', 'get', 'update'],
              resource_types: ['nodes'],
            },
          ],
        }),
      ],
      (authority) => ({
        ...sidebarActs(
          authority,
          { ...standing.acts, connection: 'west' },
          null,
          makeNotices().store,
          standing.acts.name,
          { store, runner },
        ),
        linked: { plugin: 'owner', connection: 'west', reference: () => reference },
      }),
    );
    await shown.show();
    await shown.user.click(screen.getByRole('menuitem', { name: 'Replace this' }));
    await waitFor(() => {
      expect(planAction).toHaveBeenCalledOnce();
    });
    // The row leaves the list, as when its object is deleted, and the window's lists of actions change.
    await act(async () => {
      shown.opened()?.retire();
      cleanup();
      store.retain({ pluginID: 'beta', route: { connection: 'west' }, owner: 'owner' });
    });
    expect(cancel).not.toHaveBeenCalled();
    standing.live = false;
    act(() => {
      for (const changed of standing.watchers) {
        changed();
      }
    });
    await waitFor(() => {
      expect(cancel).toHaveBeenCalledOnce();
    });
    runner.dispose();
    store.dispose();
  });

  it('dismisses an open menu when its catalog observation ends, and only a new opening can use its replacement', async () => {
    const actions = await catalog();
    startResourceAction.mockResolvedValue({ id: 'recorded' });
    const { user, show, opened } = await trigger([contributor('alpha', [action])], actions.acts);
    await show();
    const stale = opened()?.items[0];
    if (stale?.kind !== 'action') {
      throw new Error('Missing action');
    }

    await act(async () => {
      actions.store.invalidate('alpha', '');
    });
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    stale.onSelect();
    expect(startResourceAction).not.toHaveBeenCalled();

    await show();
    await user.click(screen.getByRole('menuitem', { name: 'Clear data' }));
    expect(startResourceAction).toHaveBeenCalledOnce();
    actions.runner.dispose();
    actions.store.dispose();
  });

  it('never sends a draft from a chosen action after the contributor reloads', async () => {
    const actions = await catalog({
      ...descriptor,
      paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } },
    });
    const peer = contributor('alpha', [action]);
    const { authority, user, show } = await trigger([peer], actions.acts);
    await show();
    await user.click(screen.getByRole('menuitem', { name: 'Clear data' }));
    const form = actions.runner.getSnapshot();
    if (form?.kind !== 'parameters') {
      throw new Error('Missing parameter form');
    }

    await authority.replaceSources([owner, { ...peer, generation: 'alpha-reloaded' }]);
    await act(async () => {
      form.submit({ kind: 'map', value: { mode: { kind: 'string', value: 'manual' } } });
    });
    expect(startResourceAction).not.toHaveBeenCalled();
    expect(evaluate).not.toHaveBeenCalled();
    actions.runner.dispose();
    actions.store.dispose();
  });

  it.each(['Done', 'navigation', 'contributor unload'] as const)(
    'keeps a read result through an unrelated catalog update, then releases it on %s',
    async (exit) => {
      const inspect: ActionDescriptor = {
        id: 'inspect-cache',
        label: 'Inspect cache',
        description: '',
        icon: '',
        scope: 'plugin',
        effect: 'read',
        streaming: false,
        outputSchema: { type: 'object', properties: { state: { type: 'string' } } },
      };
      const actions = await catalog(inspect);
      callHostAction.mockResolvedValue({
        kind: 'map',
        value: { state: { kind: 'string', value: 'Ready' } },
      });
      const { authority, user, show, opened } = await trigger(
        [contributor('alpha', [{ id: 'inspect', label: 'Inspect cache', action: inspect.id }])],
        actions.acts,
      );
      await show();
      await user.click(screen.getByRole('menuitem', { name: 'Inspect cache' }));

      await act(async () => {
        actions.store.invalidate('owner', '');
      });
      const result = actions.runner.getSnapshot();
      expect(result).toMatchObject({ kind: 'result', facts: [['state', 'Ready']] });
      if (result?.kind !== 'result') {
        throw new Error('Missing read result');
      }

      act(() => {
        if (exit === 'Done') {
          result.dismiss();
        } else if (exit === 'navigation') {
          actions.leave();
        } else {
          authority.retireSource('alpha');
        }
      });
      expect(actions.runner.getSnapshot()).toBeNull();
      expect(opened()?.live()).toBe(false);
      actions.runner.dispose();
      actions.store.dispose();
    },
  );
});

describe('a command item', () => {
  const task = (id: string, label: string): Item => ({ id, label, command: true });
  /** The acts of a surface that runs commands: the window's record, and a run that the test ends when it likes. */
  const running = () => {
    const run =
      vi.fn<(binding: ExtensionBinding, demand: ExtensionDemand, chosen: CommandChosen) => void>();
    return {
      run,
      release: () => {
        run.mock.calls.at(-1)![2].release();
      },
      acts: (authority: ExtensionAuthority): MenuActs => ({
        ...surface().acts,
        command: { commands: commandsOf(authority), run },
      }),
    };
  };

  /** Another showing of the same menu, as another page or another visit of it makes one: it is made and chosen from, no kit menu is opened. */
  const opening = (authority: ExtensionAuthority, acts: MenuActs, scopeKey = 'first') =>
    contributedMenu(authority, own, { ...openingOf(), scopeKey }, acts)!;
  const openingOf = (): MenuOpening => ({
    owner: 'owner',
    ownerGeneration: 'owner-life',
    point: 'owner/actions',
    context: { tag: 'on' },
    subject: 'owner',
    connection: 'west',
    scopeKey: 'first',
    visit: {},
  });
  const choose = (menu: Contributed, label: string) => {
    (
      menu.items.find((item) => 'label' in item && item.label === label) as Extract<
        MenuItem,
        { kind: 'action' }
      >
    ).onSelect();
  };

  it('is offered only where the surface runs commands, and listing it runs nothing', async () => {
    const { run, acts } = running();
    const without = await trigger(
      [contributor('alpha', [task('run', 'Run it'), note('note', 'About')])],
      surface().acts,
    );
    await without.show();
    expect(drawn()).toEqual(['Copy name', 'Describe', 'About']);
    await without.user.keyboard('{Escape}');
    cleanup();
    const { show } = await trigger(
      [contributor('alpha', [task('run', 'Run it'), note('note', 'About')])],
      acts,
    );
    await show();
    expect(drawn()).toEqual(['Copy name', 'Describe', 'About', 'Run it']);
    expect(run).not.toHaveBeenCalled();
  });

  it('ignores a second choice of an item that runs, from whichever menu makes it, and lets a run of another item and of another subject go on beside it', async () => {
    const { run, acts: surfaceActs } = running();
    const authority = new ExtensionAuthority();
    await authority.replaceSources([
      owner,
      contributor('alpha', [task('run', 'Run it'), task('other', 'Run other')]),
    ]);
    const acts = surfaceActs(authority);
    const [first, second, third] = [
      opening(authority, acts),
      opening(authority, acts),
      opening(authority, acts, 'second'),
    ];
    choose(first, 'Run it');
    choose(second, 'Run it');
    expect(run).toHaveBeenCalledOnce();
    choose(second, 'Run other');
    choose(third, 'Run it'); // The same item for another subject is another item.
    expect(run.mock.calls.map(([binding]) => binding.offer)).toEqual([
      'alpha/run',
      'alpha/other',
      'alpha/run',
    ]);
  });

  it('draws an open menu again when a run begins or ends in another menu, so that the item says so while the menu is open', async () => {
    const { run, release, acts: surfaceActs } = running();
    const { show, authority, user } = await trigger(
      [contributor('alpha', [task('run', 'Run it')])],
      surfaceActs,
    );
    const elsewhere = opening(authority, surfaceActs(authority));
    await show();
    expect(screen.getByRole('menuitem', { name: 'Run it' })).not.toHaveAttribute('aria-disabled');
    act(() => {
      choose(elsewhere, 'Run it');
    });
    await waitFor(() => {
      expect(screen.getByRole('menuitem', { name: 'Run it' })).toHaveAttribute(
        'aria-disabled',
        'true',
      );
    });
    expect(screen.getByRole('menu')).toBeVisible();
    expect(run).toHaveBeenCalledOnce();
    act(() => {
      release();
    });
    await waitFor(() => {
      expect(screen.getByRole('menuitem', { name: 'Run it' })).not.toHaveAttribute('aria-disabled');
    });
    await user.keyboard('{Escape}');
  });

  it('holds its opening until it starts: another menu opened ends an idle opening and not this one, and the end of its demand ends it, with the item busy until the run ends', async () => {
    const { run, release, acts: surfaceActs } = running();
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, contributor('alpha', [task('run', 'Run it')])]);
    const acts = surfaceActs(authority);
    const key = JSON.stringify([
      'owner/actions',
      'alpha/run',
      'alpha-life',
      'owner',
      'west',
      'first',
    ]);
    const [idle, held, other] = [
      opening(authority, acts, 'idle'),
      opening(authority, acts),
      opening(authority, acts, 'other'),
    ];
    choose(held, 'Run it');
    for (const menu of [idle, held, other]) {
      menu.supersede();
    }

    expect([idle.live(), held.live(), other.live()]).toEqual([false, true, false]);
    const [, demand] = run.mock.calls[0];
    expect(demand.signal.aborted).toBe(false);
    authority.endDemand(demand); // The run started, or its choice ended: the demand is over.
    expect([held.live(), commandsOf(authority).running(key)]).toEqual([false, true]); // The opening is over; the run and its item are not.
    release();
    expect(commandsOf(authority).running(key)).toBe(false);
  });

  it.each([
    [
      'the run starting, which ends its demand',
      (authority: ExtensionAuthority, demand: ExtensionDemand) => {
        authority.endDemand(demand);
      },
    ],
    [
      'its contributor being withdrawn',
      (authority: ExtensionAuthority) => {
        authority.retireSource('alpha');
      },
    ],
  ])(
    'ends the opening with its demand, which %s ends, and leaves the item busy until the run ends',
    async (_what, end) => {
      const { run, release, acts: surfaceActs } = running();
      const authority = new ExtensionAuthority();
      await authority.replaceSources([owner, contributor('alpha', [task('run', 'Run it')])]);
      const held = opening(authority, surfaceActs(authority));
      const key = JSON.stringify([
        'owner/actions',
        'alpha/run',
        'alpha-life',
        'owner',
        'west',
        'first',
      ]);
      choose(held, 'Run it');
      expect([held.live(), commandsOf(authority).running(key)]).toEqual([true, true]);
      end(authority, run.mock.calls[0][1]);
      expect([held.live(), commandsOf(authority).running(key)]).toEqual([false, true]);
      release();
      expect(commandsOf(authority).running(key)).toBe(false);
    },
  );

  it('ends its demand when the owner changes the facts it was chosen for, and not when the facts it asked for stay: a surface whose run ends with its demand lets the item go', async () => {
    const run = vi.fn<
      (binding: ExtensionBinding, demand: ExtensionDemand, chosen: CommandChosen) => void
    >((_binding, demand, chosen) => {
      demand.signal.addEventListener('abort', chosen.release, { once: true });
    });
    const { show, user, opened } = await trigger(
      [contributor('alpha', [task('run', 'Run it')])],
      (authority) => ({ ...surface().acts, command: { commands: commandsOf(authority), run } }),
    );
    await show();
    await user.click(screen.getByRole('menuitem', { name: 'Run it' }));
    const [, demand] = run.mock.calls[0];
    act(() => {
      opened()?.replace({ tag: 'on' });
    });
    expect(demand.signal.aborted).toBe(false);
    act(() => {
      opened()?.replace({ tag: 'other' });
    });
    expect(demand.signal.aborted).toBe(true);
    await show();
    expect(screen.getByRole('menuitem', { name: 'Run it' })).not.toHaveAttribute('aria-disabled');
  });

  it('hands the surface what the command was chosen for: the words the surface gave, and nothing when it gave none, for the key of a scope is never a name', async () => {
    const { run, acts: surfaceActs } = running();
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, contributor('alpha', [task('run', 'Run it')])]);
    const acts = surfaceActs(authority);
    choose(opening(authority, acts, 'first-row'), 'Run it');
    choose(
      contributedMenu(
        authority,
        own,
        { ...openingOf(), scopeKey: 'uid-1', about: 'Terminal one' },
        acts,
      )!,
      'Run it',
    );
    expect(run.mock.calls.map(([, , chosen]) => chosen.about)).toEqual([undefined, 'Terminal one']);
  });

  it("keys a run by its contributor's load: the same item of a load that replaced it is another item, and runs", async () => {
    const { run, acts: surfaceActs } = running();
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, contributor('alpha', [task('run', 'Run it')])]);
    const acts = surfaceActs(authority);
    choose(opening(authority, acts), 'Run it');
    await authority.replaceSources([
      owner,
      { ...contributor('alpha', [task('run', 'Run it')]), generation: 'alpha-two' },
    ]);
    choose(opening(authority, acts), 'Run it');
    expect(run).toHaveBeenCalledTimes(2);
  });

  it('takes no place on the foreground lane: it runs beside the information a person chooses next, and chosen while information is being read it leaves that alone', async () => {
    const { run, acts: surfaceActs } = running();
    const authority = new ExtensionAuthority();
    await authority.replaceSources([
      owner,
      contributor('alpha', [task('run', 'Run it'), note('note', 'About')]),
    ]);
    const acts = surfaceActs(authority);
    choose(opening(authority, acts, 'one'), 'Run it');
    choose(opening(authority, acts, 'two'), 'About');
    const [, command] = run.mock.calls[0];
    const [, information] = vi.mocked(acts.info).mock.calls[0];
    expect([command.signal.aborted, information.signal.aborted]).toEqual([false, false]);
    choose(opening(authority, acts, 'three'), 'Run it'); // The same item for another subject, while the information is still being read.
    expect([command.signal.aborted, information.signal.aborted, run.mock.calls.length]).toEqual([
      false,
      false,
      2,
    ]);
  });

  it('leaves nothing running when its choice cannot begin a demand: a stale item does nothing, and the item is not left disabled', async () => {
    const stale = surface();
    const { run } = running();
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, contributor('alpha', [task('run', 'Run it')])]);
    const acts: MenuActs = { ...stale.acts, command: { commands: commandsOf(authority), run } };
    const menu = opening(authority, acts);
    stale.live = false;
    choose(menu, 'Run it');
    expect(run).not.toHaveBeenCalled();
    stale.live = true;
    choose(opening(authority, acts), 'Run it');
    expect(run).toHaveBeenCalledOnce(); // The refused choice did not leave the item running.
  });
});

describe('a menu item that opens what the subject is linked to', () => {
  // The menu loads this file when a submenu opens. Its first load, on a busy machine, takes longer than a waitFor waits.
  beforeAll(async () => {
    await import('./openLinked');
  });

  const offer = (id: string, ...kinds: readonly string[]) => ({
    offer: { ...menu, id, label: 'Open', requests: [], action: { kind: 'openLinked' } },
    binding: {
      offer: id,
      target: 'owner/actions',
      when: kinds.map((linked): { linked: string; of?: string } => ({ linked })),
    },
  });
  const opener = (
    id: string,
    ...offers: ReadonlyArray<ReturnType<typeof offer>>
  ): ExtensionSource => ({
    id,
    generation: `${id}-life`,
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id,
      points: [],
      offers: offers.map((one) => one.offer),
      bindings: offers.map((one) => one.binding),
    }),
  });
  const alpha = opener('alpha', offer('open', 'widgets'));
  const resource = (
    id: string,
    type = 'widgets',
    connection = 'north',
    scope: readonly string[] = [],
  ) => ({
    pluginID: 'alpha',
    route: { connection },
    reference: {
      address: {
        provider: 'alpha',
        authority: 'a',
        type,
        scope: scope.map((value) => ({ dimension: 'ns', value })),
        id,
      },
    },
  });
  type Found = ReturnType<typeof resource>;
  type Answered = {
    readonly linked: 'yes' | 'no' | 'unknown';
    readonly nodes: readonly Found[];
    readonly truncated?: boolean;
  };
  const answer =
    (of: (kind: string) => Answered) =>
    async (
      _contributor: string,
      _subject: unknown,
      {
        asks,
      }: {
        readonly asks: ReadonlyArray<{ readonly id: string; readonly kinds: readonly string[] }>;
      },
    ) => ({
      asks: asks.map(({ id, kinds }) => {
        const { linked, nodes, truncated = false } = of(kinds[0]);
        return { id, linked, nodes: nodes.map((one) => ({ resource: one })), truncated };
      }),
    });
  const found = (...nodes: readonly Found[]) =>
    answer(() => ({ linked: nodes.length ? 'yes' : 'no', nodes }));
  const named = (...ids: readonly string[]) => found(...ids.map((id) => resource(id)));

  const subjectReference = resource('subject').reference;
  const object = { plugin: 'owner', connection: 'west', reference: () => subjectReference };
  /** The object as a list's menu names it: by its row, with no page of its own on screen. */
  const ofRow = (tab: () => string) => ({ ...object, tab });
  const opened = vi.fn<(resource: unknown) => 'opened'>(() => 'opened');
  let close: () => void = () => undefined;
  beforeEach(() => {
    close = provideResourceOpener(opened);
    opened.mockClear();
    contribution.mockReset();
  });
  afterEach(() => {
    close();
  });

  const rows = (menuName?: string) =>
    within(screen.getByRole('menu', menuName === undefined ? undefined : { name: menuName }))
      .getAllByRole('menuitem')
      .map((row) => row.getAttribute('aria-label'));
  const openLinked = async (
    user: ReturnType<typeof userEvent.setup>,
    row = screen.getByRole('menuitem', { name: 'Open linked' }),
  ) => {
    act(() => {
      row.focus();
    });
    await user.keyboard('{ArrowRight}');
  };

  const listed = async (
    answered: (...args: Parameters<ReturnType<typeof answer>>) => Promise<unknown>,
    expected: readonly string[],
    sources: readonly ExtensionSource[] = [alpha],
    linked: MenuActs['linked'] = object,
    opens?: MenuActs['opens'],
  ) => {
    contribution.mockImplementation(answered);
    const menuOf = await trigger(sources, surface({ linked, opens }).acts);
    await menuOf.show();
    await openLinked(menuOf.user);
    await waitFor(() => {
      expect(rows('Open linked')).toEqual(expected);
    });
    return menuOf;
  };

  it('holds one row for a contributor from the start, reads when its submenu opens, and never changes the menu it is in', async () => {
    let deliver: (value: unknown) => void = () => undefined;
    contribution.mockImplementation(
      async () =>
        new Promise((resolve) => {
          deliver = resolve;
        }),
    );
    const { show, user } = await trigger(
      [opener('alpha', offer('open', 'widgets'), offer('again', 'widgets'))],
      surface({ linked: object }).acts,
    );
    await show();
    const before = rows();
    expect(before).toEqual(['Copy name', 'Describe', 'Open linked']);
    expect(
      screen.getByRole('menuitem', { name: 'Open linked' }).getAttribute('aria-description'),
    ).toContain('alpha');
    expect(contribution).not.toHaveBeenCalled();

    await openLinked(user);
    expect(rows('Open linked')).toEqual(['Reading…']);
    await waitFor(() => {
      expect(contribution).toHaveBeenCalledOnce();
    });
    expect(contribution).toHaveBeenCalledWith(
      'alpha',
      { pluginID: 'owner', route: { connection: 'west' }, reference: subjectReference },
      { asks: [{ id: expect.any(String), kinds: ['widgets'] }] },
    );
    await act(async () => {
      deliver(
        await named('w1', 'w2\u202e')('alpha', {}, { asks: [{ id: '0', kinds: ['widgets'] }] }),
      );
    });

    await waitFor(() => {
      expect(rows('Open linked')).toEqual(['Open w1', 'Open w2']);
    });
    expect(
      within(screen.getByRole('menu', { name: 'Actions' }))
        .getAllByRole('menuitem')
        .map((row) => row.getAttribute('aria-label')),
    ).toEqual(before);
    await user.click(screen.getByRole('menuitem', { name: 'Open w2' }));
    expect(opened.mock.calls.map(([one]) => one)).toEqual([
      { plugin: 'alpha', connection: 'north', reference: resource('w2\u202e').reference },
    ]);
  });

  it('lists five of a contributor, then how many more, which opens the object where the menu is not on its page', async () => {
    const { user } = await listed(
      named('w1', 'w2', 'w3', 'w4', 'w5', 'w6', 'w7'),
      ['Open w1', 'Open w2', 'Open w3', 'Open w4', 'Open w5', '+2 more'],
      [alpha],
      ofRow(() => 'A'),
    );
    await user.click(screen.getByRole('menuitem', { name: '+2 more' }));
    expect(opened.mock.calls.map(([one]) => one)).toEqual([
      { plugin: 'owner', connection: 'west', reference: subjectReference },
    ]);
  });

  it('says that there is more of a read that was cut, which it cannot count', async () => {
    await listed(
      answer(() => ({ linked: 'yes', nodes: [resource('w1')], truncated: true })),
      ['Open w1', 'More…'],
    );
  });

  it('tells apart two of one name, and shortens a long one in the middle with the whole of it in its tip', async () => {
    const long =
      'arn:aws:elasticloadbalancing:eu-west-1:123456789012:targetgroup/payments/0123456789abcdef';
    await listed(
      found(
        resource('web', 'widgets', 'north', ['one']),
        resource('web', 'gadgets', 'south'),
        resource(long),
      ),
      ['Open web', 'Open web', 'Open arn:aws:e…oup/payments/0123456789abcdef'],
    );
    const [first, second, third] = within(
      screen.getByRole('menu', { name: 'Open linked' }),
    ).getAllByRole('menuitem');
    expect([
      first?.getAttribute('aria-description'),
      second?.getAttribute('aria-description'),
    ]).toEqual(['widgets · one · north', 'gadgets · south']);
    expect(third?.getAttribute('data-ov-tip')).toBe(long);
    // A name of its own says no more than itself.
    expect(third?.getAttribute('aria-description')).toBe(long);
  });

  it('draws what the host has no page for as that, and not to be chosen', async () => {
    await listed(
      named('w1', 'w2'),
      ['Open w1', 'Open w2'],
      [alpha],
      object,
      ({ reference }) => reference.address.id === 'w1',
    );
    expect(screen.getByRole('menuitem', { name: 'Open w1' })).not.toHaveAttribute('aria-disabled');
    expect(screen.getByRole('menuitem', { name: 'Open w2' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(screen.getByRole('menuitem', { name: 'Open w2' })).toHaveAttribute(
      'data-ov-tip',
      'No page shows it.',
    );
  });

  it('says that nothing is linked unless every type that the item names is', async () => {
    const both = opener('alpha', offer('open', 'widgets', 'gadgets'));
    await listed(
      answer((kind) =>
        kind === 'widgets'
          ? { linked: 'yes', nodes: [resource('w1')] }
          : { linked: 'no', nodes: [] },
      ),
      ['Nothing linked'],
      [both],
    );
  });

  it('tells two rows of one name of a lent type apart with no connection', async () => {
    const lending = opener('alpha', {
      offer: offer('open').offer,
      binding: {
        offer: 'open',
        target: 'owner/actions',
        when: [{ linked: 'widgets', of: 'owner' }],
      },
    });
    const lent = (scope: string) => ({
      ...resource('w', 'widgets', 'secret', [scope]),
      pluginID: 'owner',
    });
    await listed(found(lent('one'), lent('two')), ['Open w', 'Open w'], [lending]);
    expect(
      within(screen.getByRole('menu', { name: 'Open linked' }))
        .getAllByRole('menuitem')
        .map((row) => row.getAttribute('aria-description')),
    ).toEqual(['widgets · one', 'widgets · two']);
  });

  it('lists what is linked of its own type and of a lent type of the same name, each asked apart', async () => {
    const lent = {
      offer: offer('lent').offer,
      binding: {
        offer: 'lent',
        target: 'owner/actions',
        when: [{ linked: 'widgets', of: 'owner' }],
      },
    };
    await listed(
      async (_contributor, _subject, { asks }) => ({
        asks: asks.map((one) => ({
          id: one.id,
          linked: 'yes',
          truncated: false,
          nodes: [
            {
              resource:
                'of' in one ? { ...resource('theirs'), pluginID: 'owner' } : resource('mine'),
            },
          ],
        })),
      }),
      ['Open theirs', 'Open mine'],
      [opener('alpha', offer('open', 'widgets'), lent)],
    );
  });

  it('asks for the types of the page’s plugin by its name, and says where one is not shared', async () => {
    const lending = opener('alpha', {
      offer: offer('open').offer,
      binding: {
        offer: 'open',
        target: 'owner/actions',
        when: [{ linked: 'widgets', of: 'owner' }],
      },
    });
    await listed(
      async (_contributor, _subject, { asks }) => ({
        asks: asks.map(({ id }) => ({
          id,
          linked: 'no',
          nodes: [],
          truncated: false,
          notLent: ['widgets'],
        })),
      }),
      ['Not shared'],
      [lending],
    );
    expect(contribution.mock.calls[0]?.[2]).toEqual({
      asks: [{ id: '0', of: 'owner', kinds: ['widgets'] }],
    });
  });

  it('says that it could not be read of a read that failed, and that it is not read yet where the links are not known', async () => {
    await listed(async () => Promise.reject(new Error('lost')), ['Could not be read']);
    cleanup();
    await listed(
      answer(() => ({ linked: 'unknown', nodes: [] })),
      ['Not read yet'],
    );
  });

  it('is not offered for a menu whose object cannot be named, and reads nothing', async () => {
    const { show } = await trigger(
      [alpha],
      surface({ linked: { ...object, reference: () => undefined } }).acts,
    );
    await show();
    expect(drawn()).toEqual(['Copy name', 'Describe']);
    expect(contribution).not.toHaveBeenCalled();
  });

  it('reads once for an opening, however often its submenu is opened', async () => {
    const { user } = await listed(named('w1'), ['Open w1']);
    await user.keyboard('{ArrowLeft}');
    await openLinked(user);
    expect(rows('Open linked')).toEqual(['Open w1']);
    expect(contribution).toHaveBeenCalledOnce();
  });

  it('ends the demand once it has opened what was chosen, and publishes nothing for an opening that is over', async () => {
    contribution.mockImplementation(named('w1'));
    const { authority, show, user } = await trigger([alpha], surface({ linked: object }).acts);
    const end = vi.spyOn(authority, 'endDemand');
    await show();
    await openLinked(user);
    await user.click(await screen.findByRole('menuitem', { name: 'Open w1' }));
    expect(opened).toHaveBeenCalledOnce();
    expect(end).toHaveBeenCalledOnce();

    let deliver: (value: unknown) => void = () => undefined;
    contribution.mockReset().mockImplementation(
      async () =>
        new Promise((resolve) => {
          deliver = resolve;
        }),
    );
    const visit = {};
    const made = contributedMenu(
      authority,
      own,
      { ...opening, visit },
      surface({ linked: object }).acts,
    )!;
    const update = vi.fn<Parameters<Contributed['subscribe']>[0]>();
    const closed = made.subscribe(update);
    const row = made.items[0] as Extract<MenuItem, { readonly kind: 'submenu' }>;
    act(() => {
      row.onOpen?.();
    });
    await waitFor(() => {
      expect(contribution).toHaveBeenCalledOnce();
    });
    // What the page itself reads of its object's links is for what it draws, and these read their own.
    expect(authority.linkedWants(visit)).toEqual([]);
    // The opening ends while the read is out, before the menu has put down what it follows.
    act(() => {
      made.retire();
    });
    await act(async () => {
      deliver({ asks: [] });
    });
    expect(update.mock.calls).toEqual([[null]]);
    closed();
  });

  it("opens a long name from what tells it: the end of a load balancer's, which holds its name", async () => {
    const arn =
      'arn:aws:elasticloadbalancing:eu-west-1:123456789012:loadbalancer/app/payments/50dc6c495c0c9188';
    await listed(named(arn), ['Open arn:aws:e…app/payments/50dc6c495c0c9188']);
  });

  /** The page of a tab as the shell keeps it, with its Relationships section. */
  const pages: HTMLElement[] = [];
  const page = (tab: string) => {
    const element = document.createElement('div');
    element.setAttribute('data-page-slot', '');
    element.setAttribute('data-tab-id', tab);
    element.innerHTML =
      '<div data-detail-part="header"></div><section data-detail-section="host/relationships">Relationships</section>';
    pages.push(element);
    return element;
  };

  afterEach(() => {
    act(() => {
      fireEvent.pointerDown(document.body);
    });
    pages.splice(0).forEach((element) => {
      element.remove();
    });
  });
  const sectionOf = (element: HTMLElement) => element.querySelector('section');
  const many = named('w1', 'w2', 'w3', 'w4', 'w5', 'w6');

  it('shows the section of the tab that has the object after a row opened it, when the page stops being held back and until the next press', async () => {
    let active = 'A';
    opened.mockImplementation(() => {
      active = 'B';
      return 'opened';
    });
    const elsewhere = page('A');
    const there = page('B');
    there.setAttribute('data-holding', '');
    document.body.append(elsewhere, there);
    const { user } = await listed(
      many,
      ['Open w1', 'Open w2', 'Open w3', 'Open w4', 'Open w5', '+1 more'],
      [alpha],
      ofRow(() => active),
    );

    await user.click(screen.getByRole('menuitem', { name: '+1 more' }));
    expect(document.activeElement).not.toBe(sectionOf(there));
    act(() => {
      there.removeAttribute('data-holding');
    });
    await waitFor(() => {
      expect(document.activeElement).toBe(sectionOf(there));
    });

    // The person does something else: a section drawn again is left alone.
    fireEvent.keyDown(document.body, { key: 'Tab' });
    const again = document.createElement('section');
    again.setAttribute('data-detail-section', 'host/relationships');
    act(() => {
      sectionOf(there)?.replaceWith(again);
    });
    await act(async () => undefined);
    expect(document.activeElement).not.toBe(again);
  });

  it("draws the rest of a row's links as that, where no page shows the object", async () => {
    await listed(
      many,
      ['Open w1', 'Open w2', 'Open w3', 'Open w4', 'Open w5', '+1 more'],
      [alpha],
      ofRow(() => 'A'),
      ({ plugin }) => plugin !== 'owner',
    );
    const more = screen.getByRole('menuitem', { name: '+1 more' });
    expect(more).toHaveAttribute('aria-disabled', 'true');
    expect(more).toHaveAttribute('data-ov-tip', 'No page shows it.');
  });

  it('asks again whether it is offered when an entry is chosen', async () => {
    const state = surface({ linked: object });
    contribution.mockImplementation(named('w1'));
    const { show, user } = await trigger([alpha], state.acts);
    await show();
    await openLinked(user);
    const entry = await screen.findByRole('menuitem', { name: 'Open w1' });

    // The scope ends and nothing has said so yet.
    state.live = false;
    await user.click(entry);

    expect(opened).not.toHaveBeenCalled();
  });

  it("publishes its own items alone when a command redraws it: the owner's are the surface's to draw", async () => {
    const run = opener('alpha', offer('open', 'widgets'));
    contribution.mockImplementation(named('w1'));
    const { authority } = await trigger([run], surface({ linked: object }).acts);
    const made = contributedMenu(authority, own, opening, surface({ linked: object }).acts);
    const update = vi.fn<Parameters<NonNullable<typeof made>['subscribe']>[0]>();
    made?.subscribe(update);
    const submenu = made?.items[0];
    act(() => {
      if (submenu?.kind === 'submenu') {
        submenu.onOpen?.();
      }
    });

    await waitFor(() => {
      expect(update).toHaveBeenCalled();
    });
    expect(
      update.mock.calls
        .flatMap(([items]) => items ?? [])
        .map((one) => ('label' in one ? one.label : '')),
    ).not.toContain('Copy name');
  });

  it('publishes its own items alone when a command of another showing redraws it', async () => {
    const source = contributor('beta', [{ id: 'task', label: 'Run it', command: true }]);
    const acts = (authority: ExtensionAuthority): MenuActs => ({
      ...surface().acts,
      command: { commands: commandsOf(authority), run: vi.fn() },
    });
    let surfaceActs!: MenuActs;
    const { authority } = await trigger([source], (made) => {
      surfaceActs = acts(made);
      return surfaceActs;
    });
    const update = vi.fn<Parameters<Contributed['subscribe']>[0]>();
    contributedMenu(authority, own, { ...opening, visit: {} }, surfaceActs)!.subscribe(update);
    const other = contributedMenu(authority, own, { ...opening, visit: {} }, surfaceActs)!;

    act(() => {
      (other.items[0] as Extract<MenuItem, { readonly kind: 'action' }>).onSelect();
    });

    expect(
      update.mock.calls
        .flatMap(([items]) => items ?? [])
        .map((one) => ('label' in one ? one.label : '')),
    ).toEqual(['Run it']);
  });

  it('is not offered where the surface has no object to read links of', async () => {
    const { show } = await trigger([alpha], surface().acts);
    await show();
    expect(drawn()).toEqual(['Copy name', 'Describe']);
  });
});
