// @vitest-environment jsdom
import { MenuHost, PageHeader } from '@omniviewdev/kit';
import { useTableSignalDemand } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { HostCategory, HostSnapshot, SettingsChange, SettingsClient } from '../settings/model/types';
import { createLiveSetting, PageLiveMetrics, WindowLiveMetrics, type LiveSetting } from './LiveMetrics';

const flush = async (): Promise<void> => {
  await act(async () => {
    for (let turn = 0; turn < 8; turn += 1) {
      await Promise.resolve();
    }
  });
};

/** A host that holds `general.live_metrics`, and what was committed to it. */
function host(initial: string) {
  let held = initial;
  const commits: Array<Readonly<Record<string, unknown>>> = [];
  const listeners = new Set<(change: SettingsChange) => void>();
  const api = {
    snapshot: async () => ({
      categories: { general: { id: 'general', settings: { live_metrics: { value: held } } } as unknown as HostCategory },
    }) as unknown as HostSnapshot,
    commit: async (_scope: unknown, values: Readonly<Record<string, unknown>>) => {
      commits.push(values);
      held = String(values['general.live_metrics']);
      return undefined as never;
    },
    onChanged: (listener: (change: SettingsChange) => void) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  } as unknown as SettingsClient;
  return { commits, listeners, setting: createLiveSetting(async () => api) };
}

/** A page's list that reads the CPU of its rows, none of which is in view. */
function Reads() {
  useTableSignalDemand({ ownerPluginID: 'inventory', ownerConnectionID: 'tenant', resourceKey: 'machines', signalIDs: ['cpu'], recordsByBody: new WeakMap() });
  return null;
}

const page = (setting: LiveSetting, reads: boolean) => (
  <MenuHost>
    <WindowLiveMetrics setting={setting}>
      <PageLiveMetrics setting={setting}>
        <PageHeader title="Machines" />
        {reads ? <Reads /> : null}
      </PageLiveMetrics>
    </WindowLiveMetrics>
  </MenuHost>
);

afterEach(cleanup);

describe('live metrics', () => {
  it('are offered on a page that reads them, and on no other', async () => {
    const { setting } = host('normal');
    const view = render(page(setting, false));
    await flush();
    expect(screen.queryByRole('button', { name: 'Live' })).toBeNull();

    view.rerender(page(setting, true));
    expect(screen.getByRole('button', { name: 'Live' }).getAttribute('data-ov-tip')).toBe('Live metrics: Normal');
    view.rerender(page(setting, false));
    expect(screen.queryByRole('button', { name: 'Live' })).toBeNull();
  });

  it('say what the host holds, and commit what the person chooses', async () => {
    const { setting, commits } = host('slower');
    render(page(setting, true));
    await flush();

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Slower' }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('menuitemradio', { name: 'Off', hidden: true }));
    });
    await flush();

    expect(commits).toEqual([{ 'general.live_metrics': 'off' }]);
    expect(screen.getByRole('button', { name: 'Off' })).toBeTruthy();
  });

  it('listens to the host only while the window is drawn', async () => {
    const { setting, listeners } = host('normal');
    const view = render(page(setting, false));
    await flush();
    expect(listeners.size).toBe(1);

    view.unmount();
    expect(listeners.size).toBe(0);
  });

  it('keeps the choice the host holds when a commit is refused', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const setting = createLiveSetting(async () => ({
      snapshot: async () => ({ categories: {} }) as unknown as HostSnapshot,
      commit: async () => Promise.reject(new Error('refused')),
      onChanged: () => () => undefined,
    }) as unknown as SettingsClient);
    render(page(setting, true));
    await flush();

    await act(async () => {
      setting.set('off');
    });
    await flush();

    expect(screen.getByRole('button', { name: 'Live' })).toBeTruthy();
    expect(warn).toHaveBeenCalledWith('[settings] the live metrics choice could not be saved', expect.any(Error));
    warn.mockRestore();
  });
});
