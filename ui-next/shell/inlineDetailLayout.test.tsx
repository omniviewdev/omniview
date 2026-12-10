import { MenuHost } from '@omniviewdev/kit';
import type * as Runtime from '@omniviewdev/runtime/runtime';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as Wails from '@wailsio/runtime';
import { DetailPage } from '../page/DetailPage';
import type { DetailSource } from '../page/detailDefinition';
import { createNoticesStore } from './core/notices';
import { makePalette } from './core/palette/testing';
import { InlineDetailReadBoundary, useInlineDetailRead } from './InlineDetailSlot';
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
  send: vi.fn<(name: string, payload: string, after?: number) => Promise<unknown>>(),
  admit: vi.fn<(sourceReceipt: string) => Promise<void>>(),
  place: vi.fn<() => Promise<void>>(),
  listen: undefined as ((event: { data: unknown }) => void) | undefined,
  registered: new Set<string>(),
  notices: new Map<string, { sequence: number; sourceReceipt?: string | undefined; attempt?: number | undefined; command: string; dirty?: boolean | undefined }[]>(),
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

const calls = () => native.send.mock.calls.flatMap(([name, payload]) =>
  name.endsWith('.ResourceEditor') ? [JSON.parse(payload) as Record<string, unknown>] : []);
const last = () => calls().at(-1);

const wireError = (code: string, status: number) => new Error(JSON.stringify({ type: 'about:blank', title: 'Native editor', detail: '', code, status }));

function notice(sessionId: string, command: string, sourceReceipt = '1:1', dirty?: boolean, attempt?: number): void {
  const entries = native.notices.get(sessionId) ?? [];
  entries.push({ sequence: (entries.at(-1)?.sequence ?? 0) + 1, sourceReceipt, command, dirty, attempt });
  native.notices.set(sessionId, entries);
  native.listen?.({ data: undefined });
}

function mockLayout(this: HTMLElement): DOMRect {
  const panel = document.querySelector<HTMLElement>('[data-shell-part="panel"]:not([hidden])');
  const height = panel ? 270 : 0;
  if (this === panel) return new DOMRect(5, 868 - height, 1430, height);
  const right = this.closest('[data-inspector]') ? 365 : 0;
  return new DOMRect(311, 164, window.innerWidth - 336 - right, 687 - height);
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
  native.send.mockImplementation(async (name, payload, after) => {
    if (name.endsWith('.ResourceEditorStatus')) {
      if (!native.registered.has(payload)) return [{ sequence: (after ?? 0) + 1, command: 'statusExpired' }];
      return native.notices.get(payload)?.filter(row => row.sequence > (after ?? 0)) ?? [];
    }
    const { rect, open } = JSON.parse(payload) as { rect?: { viewportWidth: number }; open?: { sessionId: string; root: { viewGeneration: string } } };
    if (open) {
      await native.admit(open.root.viewGeneration);
      native.registered.add(open.sessionId);
    }
    if (rect) {
      await native.place();
      if (rect.viewportWidth < 656) throw wireError('LAYOUT_UNSUPPORTED', 422);
    }
  });
});

afterEach(() => {
  teardownPopover();
  vi.unstubAllGlobals();
  native.send.mockReset();
  native.admit.mockReset();
  native.place.mockReset();
  native.registered.clear();
  native.notices.clear();
});

function DetailVisit({ receipt, withdrawn }: { readonly receipt: InlineDetailSource; readonly withdrawn: boolean }) {
  const [draft, setDraft] = useState('');
  const observed: DetailSource = { state: { kind: 'ready' }, refreshing: false, refresh: receipt.refresh, view: { tabs: {
    overview: { kind: 'custom', content: <p>Cached source data</p> },
    editor: { kind: 'manifest-editor', content: <>
      <button type="button">Local editor</button>
      <input aria-label="Local draft" value={draft} onChange={event => { setDraft(event.target.value); }} />
    </> },
  } } };
  const source = useInlineDetailRead(observed, receipt, receipt.tab, receipt.location, withdrawn);
  return <DetailPage definition={{ kind: 'Item', identity: { name: 'name' }, tile: { icon: 'box' }, tabs: [{ id: 'overview', label: 'Overview' }, { id: 'editor', label: 'Editor' }] }}
    params={{ name: 'Alpha' }} inlineEditor={receipt} source={source} />;
}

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
    available: () => true, current: () => current, refresh,
    watch: listener => {
      changed = listener;
      return () => { changed = undefined; };
    },
  };
  const palette = { store: makePalette().palette, announcer: createAnnouncer(), opening: () => ({}) };
  const panel = staticPanel();
  const notices = { store: createNoticesStore(), announcer: createNoticesAnnouncer() };
  const page = (receipt: InlineDetailSource) => <Shell registration={value} tabs={store} empty={null} palette={palette} panel={panel} notices={notices} renderPage={({ id }) => id !== active
    ? <button type="button">Beta content</button>
    : <InlineDetailReadBoundary tab={active} location={location}>
        {withdrawn => <DetailVisit receipt={receipt} withdrawn={withdrawn} />}
      </InlineDetailReadBoundary>} />;
  const view = render(page(source), { wrapper: MenuHost });
  return { user: userEvent.setup(), panel, store, active, refresh, rebind: () => {
    current = true;
    view.rerender(page({ ...source, root: { ...source.root, viewGeneration: '1:2' } }));
  }, revoke: () => {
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
    act(() => { notice(sessionId, 'palette'); });
    expect(await screen.findByRole('combobox')).toHaveFocus();
    expect(last()).toMatchObject({ hide: { sessionId } });
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('combobox')).toBeNull();
    await waitFor(() => { expect(last()).toMatchObject({ rect: { sessionId } }); });

    act(() => { notice(sessionId, 'nextTab'); });
    expect(await screen.findByRole('button', { name: 'Beta content' })).toBeVisible();
    expect(last()).toMatchObject({ hide: { sessionId } });
    act(() => { native.listen?.({ data: { sessionId, command: 'palette' } }); });
    expect(screen.queryByRole('combobox')).toBeNull();
    act(() => { store.goto(1); });
    expect(store.getSnapshot().active).toBe(active);
    await waitFor(() => { expect(last()).toMatchObject({ rect: { sessionId } }); });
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
    await waitFor(() => { expect(last()).toMatchObject({ rect: { sessionId } }); });
    expect(tab).toHaveFocus();
  });

  it('reports an ambiguous Apply after its source row is replaced', async () => {
    const { user, refresh, revoke } = mount();
    const sessionId = await open(user);
    act(revoke);
    expect(screen.getByText('Waiting for the current editor source…')).toBeVisible();
    act(() => { notice(sessionId, 'outcomeUnknown'); });
    expect(await screen.findByText('Apply outcome unknown')).toBeVisible();
    expect(refresh).not.toHaveBeenCalled();
    act(() => { notice(sessionId, 'withdrawn'); });
    expect(await screen.findByText('Refresh to check whether you can read this resource.')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Local editor' })).toBeNull();
  });

  it('withdraws cached detail content and the local draft until a fresh receipt passes exact private admission', async () => {
    vi.stubGlobal('innerWidth', 640);
    const { user, rebind } = mount();
    const sessionId = await open(user);
    await user.type(await screen.findByRole('textbox', { name: 'Local draft' }), 'must not survive denial');
    act(() => { notice(sessionId, 'readDenied'); });
    expect(await screen.findByText('Refresh to check whether you can read this resource.')).toBeVisible();
    expect(screen.queryByRole('textbox', { name: 'Local draft' })).toBeNull();
    expect(screen.queryByText('Cached source data')).toBeNull();
    expect(native.admit).toHaveBeenCalledExactlyOnceWith('1:1');

    const allow = Promise.withResolvers<void>();
    native.admit.mockReturnValueOnce(allow.promise);
    rebind();
    await waitFor(() => { expect(native.admit).toHaveBeenLastCalledWith('1:2'); });
    expect(screen.queryByText('Cached source data')).toBeNull();
    await act(async () => { allow.resolve(); });
    expect(await screen.findByText('Cached source data')).toBeVisible();
    await user.click(screen.getByRole('tab', { name: 'Editor' }));
    expect(await screen.findByRole('textbox', { name: 'Local draft' })).toHaveValue('');
    expect(calls().filter(entry => 'open' in entry)).toHaveLength(2);
    expect(calls().some(entry => 'rebind' in entry)).toBe(false);
  });

  it('permits an explicit refresh to recover exact read access without needing the list receipt to change', async () => {
    const { user, refresh } = mount();
    const sessionId = await open(user);
    act(() => { notice(sessionId, 'readDenied'); });
    expect(await screen.findByText('Refresh to check whether you can read this resource.')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Refresh Alpha' }));
    expect(await screen.findByText('Cached source data')).toBeVisible();
    expect(refresh).toHaveBeenCalledOnce();
    expect(native.admit.mock.calls).toEqual([['1:1'], ['1:1']]);
  });

  it('never exposes the local fallback when initial exact private admission fails', async () => {
    native.admit.mockRejectedValueOnce(wireError('FORBIDDEN', 403));
    const { user } = mount();
    await user.click(screen.getByRole('tab', { name: 'Editor' }));
    expect(await screen.findByText('Refresh to check whether you can read this resource.')).toBeVisible();
    expect(screen.queryByText('Cached source data')).toBeNull();
    expect(screen.queryByRole('textbox', { name: 'Local draft' })).toBeNull();
  });

  it('permits local drafting when the protected capability is unsupported but never offers an Apply target', async () => {
    native.admit.mockRejectedValueOnce(wireError('UNSUPPORTED', 501));
    const { user } = mount();
    await user.click(screen.getByRole('tab', { name: 'Editor' }));
    await user.type(await screen.findByRole('textbox', { name: 'Local draft' }), 'local draft');
    expect(screen.getByRole('textbox', { name: 'Local draft' })).toHaveValue('local draft');
    expect(screen.queryByRole('button', { name: 'Apply' })).toBeNull();
    expect(calls().some(entry => 'rect' in entry)).toBe(false);
  });

  it('does not confuse revoked source authority during placement with an unsupported rectangle', async () => {
    native.place.mockRejectedValueOnce(wireError('UNAVAILABLE', 503));
    const { user } = mount();
    const sessionId = await open(user);
    expect(await screen.findByText('Waiting for the current editor source…')).toBeVisible();
    expect(screen.queryByRole('textbox', { name: 'Local draft' })).toBeNull();
    act(() => { notice(sessionId, 'readDenied'); });
    expect(await screen.findByText('Refresh to check whether you can read this resource.')).toBeVisible();
  });

  it('recovers a temporarily rejected placement on authenticated relayout without reopening the document', async () => {
    native.place.mockRejectedValueOnce(wireError('UNAVAILABLE', 503));
    const { user } = mount();
    const sessionId = await open(user);
    expect(await screen.findByText('Waiting for the current editor source…')).toBeVisible();
    act(() => { notice(sessionId, 'relayout'); });
    await waitFor(() => { expect(screen.queryByText('Waiting for the current editor source…')).toBeNull(); });
    expect(native.place).toHaveBeenCalledTimes(2);
    expect(calls().filter(entry => 'open' in entry)).toHaveLength(1);
  });

  it('rechecks an authenticated preview conflict without retiring its private document', async () => {
    const { user } = mount();
    const sessionId = await open(user);
    act(() => { notice(sessionId, 'refreshNeeded'); });
    await waitFor(() => { expect(calls().find(entry => 'rebind' in entry)).toMatchObject({ rebind: { sessionId, root: { viewGeneration: '1:1' } } }); });
    expect(calls().some(entry => 'close' in entry)).toBe(false);
  });

  it('requires an exact fresh native read for a matching outcome even when the collection receipt did not advance', async () => {
    const { user, refresh } = mount();
    const sessionId = await open(user);
    act(() => { notice(sessionId, 'outcomeUnknown'); });
    expect(await screen.findByText('Apply outcome unknown')).toBeVisible();
    await waitFor(() => { expect(calls().find(entry => 'rebind' in entry)).toMatchObject({ rebind: { sessionId, root: { viewGeneration: '1:1' } } }); });
    expect(refresh).not.toHaveBeenCalled();
  });

  it('fails closed and warns when native cannot account for a missed terminal status', async () => {
    const { user } = mount();
    const sessionId = await open(user);
    act(() => {
      native.notices.set(sessionId, [{ sequence: 21, command: 'statusGap' }]);
      native.listen?.({ data: undefined });
    });
    expect(await screen.findByText('Apply outcome unknown')).toBeVisible();
    expect(screen.getByText('Refresh to check whether you can read this resource.')).toBeVisible();
    expect(screen.queryByRole('textbox', { name: 'Local draft' })).toBeNull();
  });

  it('does not consume unregistered expiry from a wake before native confirms first admission', async () => {
    const registrationReady = Promise.withResolvers<void>();
    native.admit.mockReturnValueOnce(registrationReady.promise);
    const { user } = mount();
    await user.click(screen.getByRole('tab', { name: 'Editor' }));
    await waitFor(() => { expect(native.admit).toHaveBeenCalledOnce(); });
    await act(async () => { native.listen?.({ data: undefined }); });
    expect(screen.queryByText('Apply outcome unknown')).toBeNull();
    expect(screen.queryByText('Refresh to check whether you can read this resource.')).toBeNull();
    await act(async () => { registrationReady.resolve(); });
    await waitFor(() => { expect(last()).toHaveProperty('rect'); });
    expect(screen.queryByText('Waiting for the current editor source…')).toBeNull();
  });

  it.each([
    { case: 'no write', pending: false, rejected: false, expiry: 'statusExpired', warn: false },
    { case: 'rejected write', pending: true, rejected: true, expiry: 'statusExpired', warn: false },
    { case: 'possibly dispatched write', pending: true, rejected: false, expiry: 'statusExpired', warn: true },
    { case: 'expired durable write proof', pending: false, rejected: false, expiry: 'expiredWrite', warn: true },
  ])('handles $case on expiry without clearing its draft flag', async ({ pending, rejected, expiry, warn }) => {
    const { user, store, active } = mount();
    const sessionId = await open(user);
    act(() => { notice(sessionId, 'draft', '1:1', true); });
    await waitFor(() => { expect(store.getSnapshot().tabs[active]?.flags.unsaved).toBe(true); });
    act(() => {
      if (pending) notice(sessionId, 'writePending', '1:1', undefined, 7);
      if (rejected) notice(sessionId, 'writeRejected', '1:1', undefined, 7);
      notice(sessionId, expiry);
    });
    expect(await screen.findByText('Refresh to check whether you can read this resource.')).toBeVisible();
    const warning = screen.queryByText('Apply outcome unknown');
    if (warn) expect(warning).toBeVisible();
    else expect(warning).toBeNull();
    expect(store.getSnapshot().tabs[active]?.flags.unsaved).toBe(true);
  });

  it('retains one private session across a new receipt without applying a stale completion to its newer draft', async () => {
    const { user, refresh, rebind, revoke, store, active } = mount();
    const sessionId = await open(user);
    act(revoke);
    expect(screen.getByText('Waiting for the current editor source…')).toBeVisible();
    rebind();
    await waitFor(() => { expect(calls().some(entry => 'rebind' in entry)).toBe(true); });
    await waitFor(() => { expect(screen.queryByText('Opening editor…')).toBeNull(); });
    expect(calls().find(entry => 'rebind' in entry)).toMatchObject({ rebind: { sessionId, root: { viewGeneration: '1:2' } } });
    expect(calls().some(entry => 'close' in entry)).toBe(false);

    act(() => { notice(sessionId, 'draft', '1:2', true); });
    await waitFor(() => { expect(store.getSnapshot().tabs[active]?.flags.unsaved).toBe(true); });
    await act(async () => { native.listen?.({ data: { sessionId, command: 'applied', sourceReceipt: '1:2' } }); });
    expect(store.getSnapshot().tabs[active]?.flags.unsaved).toBe(true);
    expect(refresh).not.toHaveBeenCalled();
    act(() => { notice(sessionId, 'applied', '1:1'); });
    expect(await screen.findByText('Changes applied')).toBeVisible();
    expect(store.getSnapshot().tabs[active]?.flags.unsaved).toBe(true);
    expect(refresh).not.toHaveBeenCalled();
  });

  it('keeps a usable local fallback on rejected bounds, then resumes native placement on resize', async () => {
    vi.stubGlobal('innerWidth', 640);
    const { user } = mount();
    const sessionId = await open(user);
    expect(await screen.findByRole('button', { name: 'Local editor' })).toBeVisible();
    vi.stubGlobal('innerWidth', 1440);
    fireEvent(window, new Event('resize'));
    await waitFor(() => { expect(last()).toMatchObject({ rect: { sessionId, viewportWidth: 1440 } }); });
    expect(screen.queryByRole('button', { name: 'Local editor' })).toBeNull();
    expect(calls().some(entry => 'close' in entry)).toBe(false);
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
