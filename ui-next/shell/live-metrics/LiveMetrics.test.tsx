// @vitest-environment jsdom
import { MenuHost, PageHeader } from '@omniviewdev/kit';
import { useSignalQuery, useTableSignalDemand } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createElement, useEffect } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  HostCategory,
  HostSnapshot,
  SettingsChange,
  SettingsClient,
} from '../settings/model/types';
import type * as Runtime from '@omniviewdev/runtime';
import {
  createLiveSetting,
  PageLiveMetrics,
  WindowLiveMetrics,
  type LiveSetting,
} from './LiveMetrics';

const reads = vi.hoisted(() => ({ count: 0 }));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service',
  () => ({
    // A call of the bindings is a promise that can be cancelled.
    Query: (): unknown => {
      reads.count += 1;
      return Object.assign(Promise.resolve({ frames: [], noData: [] }), {
        cancel: () => undefined,
      });
    },
    Watch: async () => ({ key: '' }),
    Ack: async () => undefined,
    Close: async () => undefined,
    ListSessions: async () => [],
  }),
);

// What a binding under a page tells its header of an old answer goes through the runtime's scope, whose own test is the binding's: here the test tells the page itself.
const told = vi.hoisted(() => ({
  onOld: undefined as ((since: number) => () => void) | undefined,
}));
vi.mock('@omniviewdev/runtime', async (importOriginal) => {
  const real = await importOriginal<typeof Runtime>();
  return {
    ...real,
    LiveSignalsScope: (props: Runtime.LiveSignalsScopeProps) => {
      told.onOld = props.onOld ?? told.onOld;
      return createElement(real.LiveSignalsScope, props);
    },
  };
});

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
    snapshot: async () =>
      ({
        categories: {
          general: {
            id: 'general',
            settings: { live_metrics: { value: held } },
          } as unknown as HostCategory,
        },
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

const row = {};
const rows = new WeakMap([
  [
    row,
    {
      key: 'one',
      targetId: 'host-target',
      addressKey: 'one',
      route: { connection: 'tenant' },
      record: {
        reference: {
          incarnation: 'i',
          address: {
            provider: 'inventory',
            authority: 'a',
            type: 'machines',
            id: 'one',
            scope: [],
          },
        },
        body: { kind: 'map', value: {} },
        coverage: { kind: 'complete', paths: [] },
        representation: { id: 'json', revision: '1' },
      },
    },
  ],
]) as Parameters<typeof useTableSignalDemand>[0]['recordsByBody'];

/** A page's list that reads the CPU of the row it draws. */
function Reads() {
  const { register } = useTableSignalDemand({
    ownerPluginID: 'inventory',
    ownerConnectionID: 'tenant',
    resourceKey: 'machines',
    signalIDs: ['cpu'],
    recordsByBody: rows,
  });
  useEffect(() => register(row), [register]);
  return null;
}

/** Past the quiet the table waits for before it says which rows it draws. */
const drawn = async () =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(500);
  });

/** An object's page that reads the CPU of its object. */
function Machine() {
  useSignalQuery({
    subjects: [
      {
        pluginId: 'inventory',
        route: { connection: 'tenant' },
        reference: {
          address: {
            provider: 'inventory',
            authority: 'a',
            type: 'machines',
            id: 'one',
            scope: [],
          },
          incarnation: 'i',
        },
      },
    ],
    signals: ['cpu'],
    intervalMs: 15_000,
  });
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

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

/** A list that shows what was read at `since`, of a server that does not answer. */
function Old({ since }: { readonly since: number | undefined }) {
  useEffect(() => (since === undefined ? undefined : told.onOld?.(since)), [since]);
  return null;
}

describe('a page whose server does not answer', () => {
  it('says since when nothing answered where it says that it is live, and is live again when it answers', async () => {
    vi.setSystemTime(new Date(2026, 11, 7, 6, 0));
    const { setting } = host('normal');
    const shows = (since: number | undefined, reads: boolean) => (
      <MenuHost>
        <PageLiveMetrics setting={setting}>
          <PageHeader title="Machines" />
          {reads ? <Reads /> : null}
          <Old since={since} />
          <Old since={since === undefined ? undefined : since + 60_000} />
        </PageLiveMetrics>
      </MenuHost>
    );
    const view = render(shows(undefined, true));
    await flush();
    await drawn();
    expect(screen.getByRole('button', { name: 'Live' })).toBeDefined();

    view.rerender(shows(new Date(2026, 11, 7, 5, 56).getTime(), true));
    expect(screen.queryByRole('button', { name: 'Live' })).toBeNull();
    expect(screen.getByRole('button', { name: 'As of 5:56 AM' })).toBeDefined();

    view.rerender(shows(undefined, true));
    expect(screen.getByRole('button', { name: 'Live' })).toBeDefined();

    // A page that reads no live values says it too.
    cleanup();
    render(shows(new Date(2026, 11, 7, 5, 56).getTime(), false));
    expect(screen.getByText('As of 5:56 AM')).toBeDefined();
  });
});

describe('live metrics', () => {
  it('are offered on a page that reads them, and on no other', async () => {
    const { setting } = host('normal');
    const view = render(page(setting, false));
    await flush();
    expect(screen.queryByRole('button', { name: 'Live' })).toBeNull();

    view.rerender(page(setting, true));
    await drawn();
    view.rerender(page(setting, false));
    await drawn();
    expect(screen.queryByRole('button', { name: 'Live' })).toBeNull();
  });

  it('say how often the page asks, by the fastest reader on it, and how often it would ask if slower', async () => {
    const { setting } = host('normal');
    const view = render(page(setting, true));
    await flush();
    await drawn();
    const face = () => screen.getByRole('button', { name: 'Live' });
    const options = async () => {
      await act(async () => {
        fireEvent.click(face());
      });
      return screen.getAllByRole('menuitemradio', { hidden: true }).map((item) => item.textContent);
    };

    // A table that says no interval asks at the host's own.
    expect(face().getAttribute('data-ov-tip')).toBe('Live metrics: Every 30 s');
    view.rerender(
      <MenuHost>
        <WindowLiveMetrics setting={setting}>
          <PageLiveMetrics setting={setting}>
            <PageHeader title="Machines" />
            <Reads />
            <Machine />
          </PageLiveMetrics>
        </WindowLiveMetrics>
      </MenuHost>,
    );
    await drawn();
    expect(face().getAttribute('data-ov-tip')).toBe('Live metrics: Every 15 s');
    expect(await options()).toEqual(['Every 15 s', 'Every minute', 'Off']);
  });

  it('say what the host holds, and commit what the person chooses', async () => {
    const { setting, commits } = host('slower');
    render(page(setting, true));
    await flush();
    await drawn();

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

  it("read once, while off, at each press of the page's Refresh", async () => {
    const { setting } = host('off');
    const refreshed = vi.fn();
    render(
      <MenuHost>
        <WindowLiveMetrics setting={setting}>
          <PageLiveMetrics setting={setting}>
            <PageHeader
              title="Machine"
              commands={{
                utility: { id: 'refresh', label: 'Refresh machine', onSelect: refreshed },
              }}
            />
            <Machine />
          </PageLiveMetrics>
        </WindowLiveMetrics>
      </MenuHost>,
    );
    await flush();
    expect(reads.count).toBe(0);

    fireEvent.click(screen.getByRole('button', { name: 'Refresh machine' }));
    await flush();
    expect(reads.count).toBe(1);
    expect(refreshed).toHaveBeenCalledTimes(1);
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
    const setting = createLiveSetting(
      async () =>
        ({
          snapshot: async () => ({ categories: {} }) as unknown as HostSnapshot,
          commit: async () => Promise.reject(new Error('refused')),
          onChanged: () => () => undefined,
        }) as unknown as SettingsClient,
    );
    render(page(setting, true));
    await flush();
    await drawn();

    await act(async () => {
      setting.set('off');
    });
    await flush();

    expect(screen.getByRole('button', { name: 'Live' })).toBeTruthy();
    expect(warn).toHaveBeenCalledWith(
      '[settings] the live metrics choice could not be saved',
      expect.any(Error),
    );
    warn.mockRestore();
  });
});
