import { MenuHost, menuTrigger, useMenu, type MenuItem } from '@omniviewdev/kit';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { makeNotices, type Fixture } from '../../shell/core/notices/testing';
import { installPopover, teardown } from '../../shell/notices/testing';
import { ExtensionAuthority, type ExtensionBinding, type ExtensionDemand, type ExtensionSource } from './extensionAuthority';
import { contributedMenu, infoNotice, withContributions, type Contributed, type MenuActs, type MenuOpening } from './extensionMenu';

const evaluate = vi.hoisted(() => vi.fn());
vi.mock('./extensionFeature', () => ({ evaluateExtensionFeature: evaluate }));

// The composition every menu shares, over the real authority and the kit's real menu: the owner's items, a separator, then the contributors' in the authority's order; what is chosen goes back to the surface's own acts.

const locator = (name: string) => ({ package: '@unit/points', version: '1.0.0', export: name });
const menu = { kind: 'menu', protocol: 'owner/actions@1', fields: { tag: 'string' }, optional: ['tag'] } as const;
const panel = { kind: 'view', protocol: 'owner/panels@1', fields: {} } as const;
const owner: ExtensionSource = { id: 'owner', generation: 'owner-life', ordinaryReady: true,
  manifest: JSON.stringify({ schemaVersion: 1, id: 'owner', offers: [], bindings: [], points: [
    { ...menu, id: 'actions', label: 'Actions', placement: 'context-menu', contract: locator('actions') },
    { ...panel, id: 'panels', label: 'Panels', placement: 'detail-tab', contract: locator('panels') },
  ] }) };
/** `opens`: the item opens a view (its contributor's `panel`, bound to the owner's tab point) and not information. `only`: the item is for this `tag` alone. */
type Item = { readonly id: string; readonly label: string; readonly opens?: true; readonly only?: string };
function contributor(id: string, items: readonly Item[]): ExtensionSource {
  const offers = items.map(item => ({ ...menu, id: item.id, label: item.label, requests: ['tag'],
    action: item.opens ? { kind: 'openView', point: 'owner/panels', offer: 'panel' } : { kind: 'info' } }));
  const view = items.some(item => item.opens);
  return { id, generation: `${id}-life`, ordinaryReady: false,
    manifest: JSON.stringify({ schemaVersion: 1, id, points: [], offers: [...offers, ...(view ? [{ ...panel, id: 'panel', label: 'Panel', requests: [] }] : [])],
      bindings: [...items.map(item => ({ offer: item.id, target: 'owner/actions', ...(item.only === undefined ? {} : { when: [{ field: 'tag', equals: item.only }] }) })),
        ...(view ? [{ offer: 'panel', target: 'owner/panels' }] : [])] }) };
}

const opening: MenuOpening = { owner: 'owner', ownerGeneration: 'owner-life', point: 'owner/actions', context: { tag: 'on' }, subject: 'owner', connection: 'west', scopeKey: 'first', visit: {} };
const own: readonly MenuItem[] = [
  { kind: 'action', id: 'copy', label: 'Copy name', onSelect: vi.fn() },
  { kind: 'action', id: 'describe', label: 'Describe', onSelect: vi.fn() },
];

const opens = (binding: ExtensionBinding) => binding.declaration.kind === 'menu' && binding.declaration.action.kind === 'openView';
type Surface = { live: boolean; readonly watchers: Set<() => void>; readonly acts: MenuActs };
function surface(over: Partial<MenuActs> = {}): Surface {
  const state: Surface = { live: true, watchers: new Set(), acts: {
    current: () => state.live,
    watch: changed => {
      state.watchers.add(changed);
      return () => {
        state.watchers.delete(changed);
      };
    },
    destination: binding => (opens(binding) ? binding : undefined), info: vi.fn(), openView: vi.fn(), name: plugin => `${plugin} plugin`, ...over,
  } };
  return state;
}

/** A menu trigger over a real authority that holds the owner and the contributors, as a surface opens its menu: the definition runs when the menu opens. */
async function trigger(contributors: readonly ExtensionSource[], acts: MenuActs | ((authority: ExtensionAuthority) => MenuActs)) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([owner, ...contributors]);
  const surfaceActs = typeof acts === 'function' ? acts(authority) : acts;
  let opened: Contributed | undefined;
  function Menu() {
    const id = useMenu(() => {
      opened = contributedMenu(authority, own, opening, surfaceActs);
      return opened ? withContributions(own, opened) : own;
    });
    return <button type="button" {...menuTrigger(id)}>Actions</button>;
  }

  render(<MenuHost><Menu /></MenuHost>);
  const user = userEvent.setup();
  const button = screen.getByRole('button', { name: 'Actions' });
  return { authority, user, button, opened: () => opened, show: async () => user.click(button) };
}

/** What the open menu draws, in order, by the labels of its items. */
const drawn = () => within(screen.getByRole('menu')).getAllByRole('menuitem').map(item => item.getAttribute('aria-label'));
const note = (id: string, label: string): Item => ({ id, label });

beforeAll(installPopover);
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  evaluate.mockReset();
});
afterAll(teardown);

describe('the owner\'s items and the contributed ones in one menu', () => {
  it('lists the contributed items after the owner\'s behind one separator, in ASCII order of the qualified offer, each named by its contributor, and qualifies a label that another item has', async () => {
    const { show } = await trigger([contributor('zeta', [note('note', 'Describe')]), contributor('beta', [note('note', 'About')]), contributor('alpha', [note('note', 'About'), note('a-note', 'Copy name')])], surface().acts);
    await show();
    expect(drawn()).toEqual(['Copy name', 'Describe', 'Copy name (alpha/a-note)', 'About (alpha/note)', 'About (beta/note)', 'Describe (zeta/note)']);
    const rule = screen.getByRole('separator');
    expect([rule.previousElementSibling?.getAttribute('aria-label'), rule.nextElementSibling?.getAttribute('aria-label')]).toEqual(['Describe', 'Copy name (alpha/a-note)']);
    expect(screen.getByRole('menuitem', { name: 'About (beta/note)' })).toHaveAttribute('aria-description', 'beta plugin');
    expect(screen.getByRole('menuitem', { name: 'Describe (zeta/note)' })).toHaveAttribute('aria-description', 'zeta plugin');
    expect(screen.getByRole('menuitem', { name: 'Copy name' })).not.toHaveAttribute('aria-description');
  });

  it('shows at most twelve items, whatever the number of contributors, and takes one lease for the opening, not one for each item', async () => {
    const many = Array.from({ length: 13 }, (_, i) => contributor(`c${String(i).padStart(2, '0')}`, [note('note', `Note ${String(i)}`)]));
    const { show, authority } = await trigger(many, surface().acts);
    const place = vi.spyOn(authority, 'setPlacement');
    await show();
    expect(drawn()).toHaveLength(2 + 12);
    expect(screen.queryByRole('menuitem', { name: 'Note 12' })).toBeNull();
    expect(place).toHaveBeenCalledOnce();
  });

  it('is the owner\'s items alone, with no separator and no lease left, when nothing is eligible', async () => {
    const { show, authority } = await trigger([contributor('alpha', [{ id: 'note', label: 'About', only: 'off' }])], surface().acts);
    const end = vi.spyOn(authority, 'endPlacement');
    await show();
    expect(drawn()).toEqual(['Copy name', 'Describe']);
    expect(end).toHaveBeenCalledOnce();
  });

  it('places only the owner\'s declared menu point, of the generation the page was loaded for', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([owner, contributor('alpha', [note('note', 'About')])]);
    const { acts } = surface();
    expect(contributedMenu(authority, own, opening, acts)).toBeDefined();
    for (const other of [{ ownerGeneration: 'an-older-load' }, { point: 'owner/panels' }, { point: 'owner/missing' }]) {
      expect(contributedMenu(authority, own, { ...opening, ...other }, acts)).toBeUndefined();
    }
  });
});

describe('a choice', () => {
  it('runs nothing before it, then asks the surface to run the information with the exact demand, once', async () => {
    const { acts } = surface();
    const { show, user } = await trigger([contributor('alpha', [note('note', 'About')])], acts);
    await show();
    expect(acts.info).not.toHaveBeenCalled();
    await user.click(screen.getByRole('menuitem', { name: 'About' }));
    expect(acts.info).toHaveBeenCalledOnce();
    const [binding, demand] = vi.mocked(acts.info).mock.calls[0];
    expect([binding.offer, demand.input]).toEqual(['alpha/note', { tag: 'on' }]);
    expect(acts.openView).not.toHaveBeenCalled();
  });

  it('offers an item that opens a view only while the surface has one to open, and gives the surface the view it named', async () => {
    const reachable = { on: false };
    const { acts } = surface({ destination: binding => (reachable.on && opens(binding) ? binding : undefined) });
    const { show, user, button } = await trigger([contributor('alpha', [{ id: 'show', label: 'Show', opens: true }, note('note', 'About')])], acts);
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
    const { acts } = surface({ destination: binding => (opens(binding) ? (replaced ? { ...binding } : binding) : undefined) });
    const { show, user, authority } = await trigger([contributor('alpha', [{ id: 'show', label: 'Show', opens: true }])], acts);
    const end = vi.spyOn(authority, 'endPlacement');
    await show();
    replaced = true;
    await user.click(screen.getByRole('menuitem', { name: 'Show' }));
    expect(acts.openView).not.toHaveBeenCalled();
    expect(end).toHaveBeenCalledOnce();
  });

  it('does nothing for an item that is stale: its scope ended and no one was told', async () => {
    const stale = surface();
    const { show, user, authority } = await trigger([contributor('alpha', [note('note', 'About')])], stale.acts);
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
    const { show, user, authority } = await trigger([contributor('alpha', [note('note', 'About')])], acts);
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
    const { show, authority, button } = await trigger([contributor('alpha', [note('note', 'About')])], surface().acts);
    await show();
    await act(async () => {
      await authority.replaceSources([owner, contributor('alpha', [note('note', 'About')]), contributor('beta', [note('note', 'Beta')])]);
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
      changing.watchers.forEach(changed => {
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

  it('keeps a chosen item\'s demand when another item is withdrawn, and ends it and the lease when the surface says that its scope changed', async () => {
    const changing = surface();
    const { show, user, authority } = await trigger([contributor('alpha', [note('note', 'About')]), contributor('beta', [note('note', 'Beta')])], changing.acts);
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
      changing.watchers.forEach(changed => {
        changed();
      });
    });
    expect([demand.signal.aborted, end.mock.calls.length]).toEqual([true, 1]);
  });
});

describe('the owner\'s facts changing under an opening', () => {
  it('keeps an open menu while the new facts still allow what it offered, and dismisses it when they do not', async () => {
    const { show, opened } = await trigger([contributor('alpha', [note('note', 'About'), { id: 'only-on', label: 'Only on', only: 'on' }])], surface().acts);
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
    const { show, user, authority, opened } = await trigger([contributor('alpha', [note('note', 'About')])], acts);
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
    const open = await trigger([contributor('alpha', [note('note', 'About')])], authority => ({ ...surface().acts, info: infoNotice(authority, f.store, current) }));
    await open.show();
    await open.user.click(screen.getByRole('menuitem', { name: 'About' }));
    return { f, ...open };
  }

  const told = (f: Fixture) => f.store.selectors.recent().map(record => [record.source, record.title, record.text, record.severity, record.initiator]);

  it('is the contributor\'s notice, titled with the item\'s label, told once the answer is in', async () => {
    const answer = Promise.withResolvers<{ text: string }>();
    const { f } = await ask(async () => answer.promise);
    expect(told(f)).toEqual([]);
    await act(async () => {
      answer.resolve({ text: 'tools (one)' });
    });
    expect(told(f)).toEqual([['alpha', 'About', 'tools (one)', 'info', 'user']]);
  });

  it('tells a long answer in full: the notice\'s sentence is cut, its details are not', async () => {
    const long = 'a'.repeat(300);
    const { f } = await ask(async () => ({ text: long }));
    await waitFor(() => {
      expect(f.store.selectors.recent().map(record => [record.text.length <= 120, record.details])).toEqual([[true, long]]);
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
    const { f } = await ask(async () => answer.promise, () => standing);
    standing = false;
    await act(async () => {
      answer.resolve({ text: 'late' });
    });
    expect(told(f)).toEqual([]);
  });
});
