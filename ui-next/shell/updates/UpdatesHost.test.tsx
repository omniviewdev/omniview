import { act, cleanup, render, screen, within } from '@testing-library/react';
import { useEffect, useState } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { BarFace } from '../chrome/itemFace';
import { makeNotices, manualClock } from '../core/notices/testing';
import { installDialog } from '../palette/testing';
import { updatesItem } from './item';
import { createUpdates, type Updates } from './store';
import { available, fakeHost, gadgetUpdate, type FakeHost } from './testing';
import { IDENTIFY_RETRY_MS, UpdatesHost } from './UpdatesHost';

beforeAll(installDialog);
afterEach(cleanup);

/** What the window's bar is told of the item, with none of the bar's own timing: `PluginHost.updates.test.tsx` has the real one. */
function Items({ updates }: { readonly updates: Updates }) {
  const [{ watch, run }] = useState(() => updatesItem(updates));
  const [face, setFace] = useState<BarFace<'status-bar'> | null>(null);
  useEffect(() => {
    const watching = new AbortController();
    watch(setFace, watching);
    return () => {
      watching.abort();
    };
  }, [watch]);
  return (
    <ul aria-label="Status bar">
      {face === null ? null : (
        <li>
          <button type="button" onClick={run}>
            {face.text}
          </button>
        </li>
      )}
    </ul>
  );
}

const yes = () => true;
const no = () => false;

function mount(host: FakeHost, isMain: () => Promise<boolean> | boolean = yes) {
  const updates = createUpdates(host.client);
  render(
    <>
      <Items updates={updates} />
      <UpdatesHost
        updates={updates}
        isMain={isMain}
        notices={makeNotices({}, manualClock()).store}
        onReview={vi.fn()}
      />
    </>,
  );
  return updates;
}

const bar = () => screen.getByRole('list', { name: 'Status bar' });

describe('the updates of a shell window', () => {
  it('has a status item only for an app update, which opens the dialog', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [{ pluginID: 'gadget' }], applied: [], failed: [] };
    mount(host);
    await act(async () => {
      host.emit('plugin/init_complete');
    });
    expect(within(bar()).queryByRole('button')).toBeNull();

    act(() => {
      host.changed(available({ state: 'downloading' }));
      host.emit('wails:updater:download-progress', { written: 1, total: 4 });
    });
    expect(within(bar()).getByRole('button')).toHaveTextContent('Downloading update 25%');

    act(() => {
      host.changed(available({ state: 'ready' }));
    });
    act(() => {
      within(bar()).getByRole('button', { name: 'Restart to update' }).click();
    });
    expect(await screen.findByRole('dialog', { name: 'Software update' })).toBeInTheDocument();
  });

  it('says in the status bar that the app is being switched to another channel', async () => {
    const host = fakeHost();
    mount(host);
    act(() => {
      host.changed(available({ state: 'downloading', switchTarget: 'stable' }));
      host.emit('wails:updater:download-progress', { written: 1, total: 4 });
    });
    expect(within(bar()).getByRole('button')).toHaveTextContent('Downloading Stable 25%');
    act(() => {
      host.changed(available({ state: 'ready', switchTarget: 'stable' }));
    });
    expect(within(bar()).getByRole('button', { name: 'Restart to switch' })).toBeInTheDocument();
  });

  it('says in the status bar that the plugins are being updated once the dialog is closed, and opens it again', async () => {
    const host = fakeHost();
    host.held.plugins = {
      available: [{ ...gadgetUpdate, pluginID: 'cog', name: 'Cog' }, gadgetUpdate],
    };
    host.client.install.mockImplementation(async () => new Promise(() => undefined));
    const updates = mount(host);
    await act(async () => {
      host.emit('update/open', { check: true });
    });
    await act(async () => {
      void updates.updateAll();
    });
    act(() => {
      updates.close();
    });
    expect(screen.queryByRole('dialog')).toBeNull();

    act(() => {
      within(bar()).getByRole('button', { name: 'Updating plugins' }).click();
    });

    expect(screen.getByRole('dialog', { name: 'Software update' })).toBeInTheDocument();
  });

  it('still offers an update whose download failed', async () => {
    mount(fakeHost(available({ state: 'error', error: 'The download was cut off.' })));
    expect(
      await within(bar()).findByRole('button', { name: 'Update available' }),
    ).toBeInTheDocument();
  });

  it('opens the dialog for the host’s request', async () => {
    const host = fakeHost();
    mount(host);
    await act(async () => {
      host.emit('update/open', { check: true });
    });
    expect(screen.getByRole('dialog', { name: 'Software update' })).toBeInTheDocument();
    expect(host.client.check).toHaveBeenCalledOnce();
  });

  it('hands requests to the host when the window cannot say who it is', async () => {
    vi.useFakeTimers();
    const warned = vi.fn(async () => Promise.reject(new Error('no list')));
    const host = fakeHost();
    const updates = mount(host, warned);
    await act(async () => vi.advanceTimersByTimeAsync(IDENTIFY_RETRY_MS));
    act(() => {
      updates.request();
    });
    expect(warned).toHaveBeenCalledTimes(2);
    expect(host.client.showUpdates).toHaveBeenCalledExactlyOnceWith(false);
    vi.useRealTimers();
  });

  it('leaves the dialog to the main window elsewhere', async () => {
    const host = fakeHost(available());
    mount(host, no);
    await act(async () => Promise.resolve());
    act(() => {
      within(bar()).getByRole('button', { name: 'Update available' }).click();
    });
    expect(host.client.showUpdates).toHaveBeenCalledExactlyOnceWith(false);
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
