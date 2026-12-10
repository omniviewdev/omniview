import { MenuHost } from '@omniviewdev/kit';
import type * as Runtime from '@omniviewdev/runtime/runtime';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as Wails from '@wailsio/runtime';
import { DetailPage } from '../page/DetailPage';
import { createNoticesStore } from './core/notices';
import { makePalette } from './core/palette/testing';
import type { InlineDetailSource } from './inlineDetailLayout';
import { createNoticesAnnouncer } from './notices/host';
import { installPopover, teardown as teardownPopover } from './notices/testing';
import { createAnnouncer } from './palette/host';
import { installDialog } from './palette/testing';
import { staticPanel } from './panel/testing';
import type { ShellRegistration } from './registration';
import { Shell } from './Shell';
import { STATIC_RAIL, staticTabs } from './testing';

const native = vi.hoisted(() => ({
  send: vi.fn<(name: string, payload: string) => Promise<void>>(),
  listen: undefined as ((event: { data: unknown }) => void) | undefined,
}));

vi.mock('@wailsio/runtime', async (load) => {
  const actual = await load<typeof Wails>();
  return { ...actual, Flags: { ...actual.Flags, GetFlag: (name: string) => name === 'nativeResourceEditor' } };
});

vi.mock('@omniviewdev/runtime/runtime', async (load) => {
  const actual = await load<typeof Runtime>();
  return {
    ...actual,
    Call: { ...actual.Call, ByName: native.send },
    Events: { ...actual.Events, On: (name: string, listener: (event: { data: unknown }) => void) => {
      if (name === 'resource:editor-command') native.listen = listener;
      return () => { if (native.listen === listener) native.listen = undefined; };
    } },
  };
});

const registration: ShellRegistration = {
  plugin: { name: 'Acme' }, rail: STATIC_RAIL, layout: 'frame',
  sidebar: { label: 'Acme navigation', title: 'Acme', nodes: [{ id: 'items', label: 'Items', icon: 'box' }] },
};

const calls = () => native.send.mock.calls.map(([, payload]) => JSON.parse(payload) as Record<string, unknown>);
const last = () => calls().at(-1);

function mockLayout(this: HTMLElement): DOMRect {
  const panel = document.querySelector<HTMLElement>('[data-shell-part="panel"]:not([hidden])');
  const height = panel ? 270 : 0;
  if (this === panel) return new DOMRect(5, 868 - height, 1430, height);
  const right = this.closest('[data-inspector]') ? 365 : 0;
  return new DOMRect(311, 164, 1104 - right, 687 - height);
}

beforeEach(() => {
  installDialog();
  vi.stubGlobal('webkit', { messageHandlers: { external: { postMessage: vi.fn() } } });
  vi.stubGlobal('innerWidth', 1440);
  vi.stubGlobal('innerHeight', 900);
  vi.spyOn(HTMLElement.prototype, 'getClientRects').mockImplementation(function (this: HTMLElement) {
    return (this.getAttribute('data-shell-part') === 'inlineDetailSlot' ? [mockLayout.call(this)] : []) as unknown as DOMRectList;
  });
  const getBounds = HTMLElement.prototype.getBoundingClientRect;
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const part = this.getAttribute('data-shell-part');
    return part === 'inlineDetailSlot' || part === 'panel' ? mockLayout.call(this) : getBounds.call(this);
  });
  native.send.mockResolvedValue(undefined);
});

afterEach(() => {
  teardownPopover();
  vi.unstubAllGlobals();
  native.send.mockReset();
});

function mount(value = registration) {
  const store = staticTabs([
    { title: 'Alpha', path: ['Alpha'], icon: 'box' },
    { title: 'Beta', path: ['Beta'], icon: 'box' },
  ]);
  const { active, tabs } = store.getSnapshot();
  const location = active === null ? undefined : tabs[active]?.location;
  if (!active || !location) throw new Error('The initial editor tab is not open');
  const refresh = vi.fn(async () => undefined);
  let current = true;
  let changed: (() => void) | undefined;
  const source: InlineDetailSource = {
    tab: active, location,
    root: { owner: 'acme', connection: 'north', viewId: 'detail', viewGeneration: '1:1', rowKey: 'alpha',
      reference: { address: { provider: 'acme', authority: 'north', type: 'acme:/items', id: 'alpha', scope: [] }, incarnation: '1' } },
    current: () => current, refresh,
    watch: listener => {
      changed = listener;
      return () => { changed = undefined; };
    },
  };
  const palette = { store: makePalette().palette, announcer: createAnnouncer(), opening: () => ({}) };
  const panel = staticPanel();
  const notices = { store: createNoticesStore(), announcer: createNoticesAnnouncer() };
  render(<Shell registration={value} tabs={store} empty={null} palette={palette} panel={panel} notices={notices} renderPage={({ id }) => id !== active
    ? <button type="button">Beta content</button>
    : <DetailPage definition={{ kind: 'Item', identity: { name: 'name' }, tile: { icon: 'box' }, tabs: [{ id: 'overview', label: 'Overview' }, { id: 'editor', label: 'Editor' }] }}
        params={{ name: 'Alpha' }} inlineEditor={source} source={{ state: { kind: 'ready' }, refreshing: false, refresh: source.refresh,
          view: { tabs: { overview: { kind: 'custom', content: 'Item overview' }, editor: { kind: 'manifest-editor', content: <button type="button">Local editor</button> } } } }} />} />, { wrapper: MenuHost });
  return { user: userEvent.setup(), panel, store, active, refresh, revoke: () => {
    current = false;
    changed?.();
  } };
}

async function open(user: UserEvent) {
  await user.click(screen.getByRole('tab', { name: 'Editor' }));
  await waitFor(() => { expect(last()).toHaveProperty('rect'); });
  const request = calls().find(entry => 'open' in entry)?.open as { sessionId: string } | undefined;
  if (!request) throw new Error('No editor session opened');
  return request.sessionId;
}

describe('native detail aperture in the shell', () => {
  it('lets keyboard palette and tab commands take the window, then returns to the same editor', async () => {
    const { user, active, store } = mount();
    const sessionId = await open(user);
    expect(screen.queryByRole('button', { name: 'Local editor' })).not.toBeInTheDocument();
    act(() => { native.listen?.({ data: { sessionId, command: 'palette' } }); });
    expect(screen.getByRole('combobox')).toHaveFocus();
    expect(last()).toMatchObject({ hide: { sessionId } });
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('combobox')).toBeNull();
    await waitFor(() => { expect(last()).toMatchObject({ rect: { sessionId, focus: true } }); });

    act(() => { native.listen?.({ data: { sessionId, command: 'nextTab' } }); });
    expect(screen.getByRole('button', { name: 'Beta content' })).toBeVisible();
    expect(last()).toMatchObject({ hide: { sessionId } });
    act(() => { native.listen?.({ data: { sessionId, command: 'palette' } }); });
    expect(screen.queryByRole('combobox')).toBeNull();
    act(() => { store.goto(1); });
    expect(store.getSnapshot().active).toBe(active);
    await waitFor(() => { expect(last()).toMatchObject({ rect: { sessionId, focus: true } }); });
    expect(calls().some(entry => 'close' in entry)).toBe(false);
  });

  it('gives a keyboard-opened shell context menu the slot until Escape returns it', async () => {
    installPopover();
    const query = document.querySelector.bind(document);
    vi.spyOn(document, 'querySelector').mockImplementation(selector => query(selector.replaceAll(':popover-open', '[data-test-popover-open]')));
    vi.stubGlobal('CSS', { ...window.CSS, supports: (condition: string) => condition === 'selector(:popover-open)' });
    const { user } = mount();
    const sessionId = await open(user);
    const tab = screen.getByRole('tab', { name: /^Alpha/ });
    act(() => { tab.focus(); });
    fireEvent.keyDown(tab, { key: 'F10', shiftKey: true });
    expect(screen.getByRole('menu', { name: 'Actions for Alpha' })).toBeVisible();
    await waitFor(() => { expect(last()).toMatchObject({ hide: { sessionId } }); });
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    await waitFor(() => { expect(last()).toMatchObject({ rect: { sessionId, focus: false } }); });
    expect(tab).toHaveFocus();
  });

  it('reports an ambiguous Apply after its source row is replaced', async () => {
    const { user, refresh, revoke } = mount();
    const sessionId = await open(user);
    act(revoke);
    expect(screen.getByRole('button', { name: 'Local editor' })).toBeVisible();
    act(() => { native.listen?.({ data: { sessionId, command: 'outcomeUnknown' } }); });
    expect(await screen.findByText('Apply outcome unknown')).toBeVisible();
    expect(refresh).toHaveBeenCalledOnce();
  });

  it('keeps the real inspector and panel tracks outside the native aperture, and removes it when the panel maximizes', async () => {
    const close = vi.fn();
    const { user, panel } = mount({ ...registration, inspector: { label: 'Item quick view', onClose: close, content: <button type="button">Inspect item</button> } });
    const sessionId = await open(user);
    expect(screen.getByRole('complementary', { name: 'Item quick view' })).toBeVisible();
    expect(last()).toMatchObject({ rect: { sessionId, inspector: true, width: 739, height: 687, panelHeight: 0 } });
    act(() => { panel.store.show(); });
    await waitFor(() => { expect(last()).toMatchObject({ rect: { sessionId, inspector: true, width: 739, height: 417, panelHeight: 270 } }); });
    expect(screen.getByRole('separator', { name: 'Resize panel' })).toBeVisible();
    act(() => { panel.store.toggleMaximized(); });
    await waitFor(() => { expect(last()).toMatchObject({ hide: { sessionId } }); });
    expect(screen.queryByRole('separator', { name: 'Resize panel' })).toBeNull();
    act(() => { panel.store.toggleMaximized(); });
    await waitFor(() => { expect(last()).toMatchObject({ rect: { sessionId, panelHeight: 270 } }); });
  });
});
