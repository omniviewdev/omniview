import { describe, expect, it, vi } from 'vitest';
import type { NoticeHandle, NoticeInput } from '../../../shell/core/notices/types';
import { DATA_SOURCES_ROUTE } from '../../../shell/data-sources-page';
import type { WindowState } from '../../../shell/session/window';
import { takeEarlierTabs, tellUnreadSetups } from './unreadSetupNotice';

describe('the notice of a setup of an earlier Omniview that is not read', () => {
  it('says which built-in it is, once for each, with the way to Data sources that works after a restart', async () => {
    const notify = vi.fn((_spec: NoticeInput): NoticeHandle => ({
      id: '1',
      refused: '',
      record: undefined,
      dismiss: () => true,
    }));
    await tellUnreadSetups(async () => ({ 'First Source': '~/.state/old.json' }), { notify });

    expect(notify.mock.calls.map(([spec]) => spec)).toEqual([
      {
        title: 'First Source needs to be set up again',
        detail: 'The old setup is not read. Revoke its tokens or delete ~/.state/old.json',
        severity: 'warning',
        initiator: 'system',
        key: 'unread-setup/First Source',
        actions: [{ label: 'Data sources', primary: true, route: DATA_SOURCES_ROUTE }],
      },
    ]);
  });

  it('says nothing where the host has nothing to tell, or cannot say', async () => {
    const notify = vi.fn<(spec: NoticeInput) => NoticeHandle>();
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    await tellUnreadSetups(async () => ({}), { notify });
    await tellUnreadSetups(async () => Promise.reject(new Error('no host')), { notify });
    expect(notify).not.toHaveBeenCalled();
    expect(warned.mock.calls).toEqual([
      ['[setup] the earlier setups were not read', new Error('no host')],
    ]);
    warned.mockRestore();
  });

  it('says in that one notice that the open tabs were not carried over', async () => {
    const notify = vi.fn((_spec: NoticeInput): NoticeHandle => ({
      id: '1',
      refused: '',
      record: undefined,
      dismiss: () => true,
    }));
    await tellUnreadSetups(
      async () => ({ 'First Source': '~/.state/old.json' }),
      { notify },
      async () => true,
    );

    expect(notify.mock.calls.map(([spec]) => spec.detail)).toEqual([
      'Open tabs did not come over. Revoke its old tokens or delete ~/.state/old.json',
    ]);
  });

  it('says it of the tabs alone to a person who had no setup, once, and names no setup', async () => {
    const notify = vi.fn((_spec: NoticeInput): NoticeHandle => ({
      id: '1',
      refused: '',
      record: undefined,
      dismiss: () => true,
    }));
    await tellUnreadSetups(
      async () => ({}),
      { notify },
      async () => true,
    );

    expect(notify.mock.calls.map(([spec]) => spec)).toEqual([
      {
        title: 'Open tabs from the earlier version are not reopened',
        detail: 'Open the pages you need again.',
        severity: 'info',
        initiator: 'system',
        key: 'earlier-tabs',
      },
    ]);
  });
});

describe('the tabs an earlier Omniview left in the main window', () => {
  /** The `pages` slot as 0.36 saved it: it always had a tab, its own Home where the person opened nothing. */
  const pages = (...paths: readonly string[]) =>
    JSON.stringify({
      version: 1,
      tabs: Object.fromEntries(
        paths.map((path, index) => [`t${index}`, { id: `t${index}`, path }]),
      ),
      panes: [],
    });
  const opened = pages('/', '/resources/acme/north');

  async function left(slots: Record<string, string>, own = 'main') {
    const client: WindowState = {
      GetState: async () => ({ ...slots }),
      SaveState: async (_name, slot, text) => {
        slots[slot] = text;
      },
    };
    return takeEarlierTabs({ client, name: async () => own });
  }

  it('are told of once', async () => {
    const slots = { pages: opened };
    expect(await left(slots)).toBe(true);
    expect(await left(slots)).toBe(false);
  });

  it('are not told of where Home was all there was', async () => {
    expect(await left({ pages: pages('/') })).toBe(false);
  });

  it('are not told of where there were none, where this version has run already, or in another window', async () => {
    expect(await left({})).toBe(false);
    expect(await left({ pages: opened, session: '{}' })).toBe(false);
    expect(await left({ pages: opened }, 'w-2')).toBe(false);
  });
});
