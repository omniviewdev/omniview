import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createNoticesStore, createTabsStore, type TabsStore } from '../../shell';
import type { FrameV1, PaletteCommandV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../testing';
import { createContributions, type PluginSource } from './contributions';
import { contributorName, createHostNotices, failureNotice, mutedPlugins, toastMsOf, type HostNotices } from './notices';
import { setting } from '../../shell/settings/model/testing';
import type { HostCategory } from '../../shell/settings/model/types';
import { createHostPalette, type HostPalette } from './palette';
import type { PluginEntry } from './pluginStore';
import { Published } from './published';

// What the host does with the failure of a plugin's page command (ch16 S75, S77, S78, S85, S89a; docs/ui-next/status/E0-1.md): the command fails with the host's `apperror`, and the person gets a toast made of the
// class's words and the plugin's one sentence, whose Retry asks the same command again. The palette is NOT a source (S85: never a toast for palette feedback), and while it is open it holds the stack back (S89a).
// Built over the real tab model, the real palette and the real notices model; the plugin is invented (West) and fails with what the runtime's hooks throw: the envelope, as a `RuntimeError` whose message is its JSON.

/** The envelope as the host sends it (`apperror.AppError`, the eight of E0-1). */
const envelope = (code: string, type: string, title: string, status: number, detail: string) => ({ type, title, status, detail, code, requestId: '5b8c2f6e-7a43-4e0a-9d1f-0c7a1d2e3f40', recovery: 'none' });
const TIMEOUT = envelope('TIMEOUT', 'omniview:resource/timeout', 'Timed out', 408, 'The cluster did not complete the request in time.');
const FORBIDDEN = envelope('FORBIDDEN', 'omniview:resource/forbidden', 'Access denied', 403, 'The operation is not permitted.');

/** What Wails gives the page: an error whose `message` is the envelope's JSON and whose `cause` is the same object. */
const wails = (body: Readonly<Record<string, unknown>>): Error => Object.assign(new Error(JSON.stringify(body)), { cause: body });

type World = {
  readonly notices: HostNotices;
  readonly palette: HostPalette;
  /** What the tab model opened. */
  readonly opened: () => number;
  readonly tabs: TabsStore;
  readonly set: (next: readonly PluginEntry[]) => void;
  readonly stop: () => void;
};

const west = (commands: Record<string, PaletteCommandV1> = {}): PluginEntry => ({
  id: 'west',
  name: 'West plugin',
  phase: 'ready',
  contribution: acme({
    plugin: { name: 'West' },
    palette: {
      providers: { things: { kind: 'match', section: 'Things', filter: 'commands', match: () => [{ id: 'c1', label: 'Fail on purpose', icon: 'refresh', command: { id: 'fail' } }] } },
      commands,
    },
  }),
});

function build(entry: PluginEntry = west()): World {
  let entries: readonly PluginEntry[] = [entry];
  const heard = new Set<() => void>();
  const plugins: PluginSource = {
    getSnapshot: () => entries,
    subscribe: (listener) => {
      heard.add(listener);
      return () => {
        heard.delete(listener);
      };
    },
  };
  const contributions = createContributions({ plugins, frames: new Published<FrameV1>() });
  const tabs = createTabsStore({ contributions });
  const notices = createHostNotices({ tabs, plugins, contributions, platform: 'other' });
  const palette = createHostPalette({ tabs, plugins, contributions, nodes: new Published(), panel: undefined, platform: 'other', onCloseWindow: undefined });
  const stops = [palette.attach(), notices.attach({ subscribe: palette.store.subscribe, open: () => palette.store.getSnapshot().open })];
  return {
    notices,
    palette,
    opened: () => tabs.getSnapshot().order.length,
    tabs,
    set: (next) => {
      entries = next;
      for (const listener of [...heard]) {
        listener();
      }
    },
    stop: () => {
      for (const stop of stops) {
        stop();
      }
    },
  };
}

const toastOf = (w: World) => w.notices.store.getSnapshot().toasts.items[0];
const retry = () => vi.fn<() => void>();

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('a command of a page that fails with the host\'s error', () => {
  it('is a failure toast of that plugin: the class\'s title and the plugin\'s one sentence, sticky, and an alert (E0-1: title the class\'s, detail the sentence)', () => {
    const w = build();
    failureNotice(w.notices.store, 'west', wails(TIMEOUT), retry());
    const toast = toastOf(w);
    expect(toast).toMatchObject({ sticky: true, urgent: true });
    expect(toast?.record).toMatchObject({ source: 'west', sourceName: 'West', severity: 'error', kind: 'message', title: 'Timed out', text: 'The cluster did not complete the request in time.', urgent: true });
    expect(w.notices.store.getSnapshot().recent[0]?.details).toContain('Code: TIMEOUT');
    w.stop();
  });

  it('keeps the host\'s own words for a class the host words itself (FORBIDDEN), whatever the plugin said', () => {
    const w = build();
    failureNotice(w.notices.store, 'west', wails(FORBIDDEN), retry());
    expect(toastOf(w)?.record).toMatchObject({ title: 'Access denied', text: 'The operation is not permitted.' });
    w.stop();
  });

  it('is a generic failure that shows none of its text when it is not the host\'s envelope: raw text is never chrome', () => {
    const w = build();
    failureNotice(w.notices.store, 'west', new Error('connect ECONNREFUSED 10.0.0.5:5432 password=hunter2'), retry());
    expect(toastOf(w)?.record).toMatchObject({ title: 'Operation failed', text: 'The operation could not be completed.' });
    expect(JSON.stringify(w.notices.store.getSnapshot())).not.toContain('hunter2');
    w.stop();
  });

  it('is no notice when it was a cancellation', () => {
    const w = build();
    failureNotice(w.notices.store, 'west', new DOMException('The operation was aborted.', 'AbortError'), retry());
    expect(w.notices.store.getSnapshot().recent).toEqual([]);
    w.stop();
  });

  it('is told once in the console: the plugin\'s own error is for its author', () => {
    const w = build();
    failureNotice(w.notices.store, 'west', wails(TIMEOUT), retry());
    expect(console.error).toHaveBeenCalledTimes(1);
    w.stop();
  });

  it('folds a failure that happens again into the one toast, with its count (S82)', () => {
    const w = build();
    for (let times = 0; times < 3; times += 1) {
      failureNotice(w.notices.store, 'west', wails(TIMEOUT), retry());
    }

    expect(w.notices.store.getSnapshot().toasts.items).toHaveLength(1);
    expect(toastOf(w)?.record).toMatchObject({ title: 'Timed out 3 times', count: 3 });
    w.stop();
  });
});

describe('the Retry of that toast', () => {
  it('is the one primary button, drawn with the verb\'s glyph, and runs the command again: acting drops the toast', () => {
    const again = retry();
    const w = build();
    failureNotice(w.notices.store, 'west', wails(TIMEOUT), again);
    const record = toastOf(w)?.record;
    expect(record?.actions.map((action) => [action.label, action.variant, action.icon, action.disabled])).toEqual([['Retry', 'primary', 'rotate-cw', '']]);
    expect(w.notices.store.run(record?.id ?? '', 'again')).toMatchObject({ status: 'done' });
    expect(again).toHaveBeenCalledTimes(1);
    expect(w.notices.store.getSnapshot().toasts.items).toEqual([]);
    w.stop();
  });

  it('puts the toast back with a count when the command fails again: one toast, "Timed out 2 times", not two', () => {
    const w = build();
    const again = vi.fn(() => {
      failureNotice(w.notices.store, 'west', wails(TIMEOUT), again);
    });
    failureNotice(w.notices.store, 'west', wails(TIMEOUT), again);
    w.notices.store.run(toastOf(w)?.record?.id ?? '', 'again');
    expect(again).toHaveBeenCalledTimes(1);
    expect(w.notices.store.getSnapshot().toasts.items).toHaveLength(1);
    expect(toastOf(w)?.record).toMatchObject({ title: 'Timed out 2 times', count: 2 });
    w.stop();
  });

  it('is unavailable, and so no button, once the plugin has left: its reason is in the toast', () => {
    const w = build();
    failureNotice(w.notices.store, 'west', wails(TIMEOUT), retry());
    w.set([]);
    const record = toastOf(w)?.record;
    expect(record?.actions[0]).toMatchObject({ label: 'Retry' });
    expect(record?.actions[0]?.disabled).not.toBe('');
    expect(record?.reason).toMatch(/^Retry is unavailable\./);
    w.stop();
  });
});

describe('the palette is not a source (S85) and is a modal (S89a)', () => {
  const failing = (): PaletteCommandV1['run'] => () => {
    throw wails(TIMEOUT);
  };

  /** Runs the plugin's failing command from the palette, the way a person does. */
  function run(w: World): void {
    w.palette.store.open({ kind: 'commands' });
    w.palette.store.setQuery('fail on purpose');
    w.palette.store.activate(w.palette.store.getSnapshot().rows[0]?.id);
  }

  it('makes no toast of a command that fails in it: the palette says "This command failed." in its status line, in the host\'s words, and stays open', () => {
    const w = build(west({ fail: { run: failing() } }));
    run(w);
    expect(w.palette.store.getSnapshot().open).toBe(true);
    expect(JSON.stringify(w.palette.store.getSnapshot())).toContain('This command failed.');
    expect(JSON.stringify(w.palette.store.getSnapshot())).not.toContain('The cluster did not complete the request in time.');
    w.palette.store.close();
    expect(w.notices.store.getSnapshot().recent).toEqual([]);
    expect(w.notices.store.getSnapshot().toasts.items).toEqual([]);
    w.stop();
  });

  it('suspends the stack while it is open, and gives it back when it closes: a toast is never drawn over a dialog', () => {
    const w = build();
    failureNotice(w.notices.store, 'west', wails(TIMEOUT), retry());
    expect(w.notices.store.getSnapshot().toasts.items).toHaveLength(1);
    w.palette.store.open({});
    expect(w.notices.store.getSnapshot().toasts).toMatchObject({ suspended: true, items: [] });
    w.palette.store.close();
    expect(w.notices.store.getSnapshot().toasts.suspended).toBe(false);
    expect(toastOf(w)?.record).toMatchObject({ title: 'Timed out' });
    w.stop();
  });

  it('lets the stack go on when the window goes while the palette is open', () => {
    const w = build();
    w.palette.store.open({});
    expect(w.notices.store.getSnapshot().toasts.suspended).toBe(true);
    w.stop();
    expect(w.notices.store.getSnapshot().toasts.suspended).toBe(false);
  });
});

describe('an action that opens a page', () => {
  const page = { plugin: 'west', contribution: 'widgets', params: {} };

  it('is a button that opens the page through the tab model, and a warning that carries it stays until the user acts (S77)', () => {
    const w = build();
    w.notices.store.forSource('west').notify({ title: 'Quota is close', severity: 'warning', actions: [{ id: 'go', label: 'Open widgets', route: page }] });
    expect(toastOf(w)).toMatchObject({ sticky: true });
    expect(toastOf(w)?.record?.actions[0]).toMatchObject({ label: 'Open widgets', disabled: '' });
    expect(w.notices.store.run(toastOf(w)?.record?.id ?? '', 'go')).toMatchObject({ status: 'done' });
    expect(w.opened()).toBe(1);
    w.stop();
  });

  it('is no button for a plugin that is not there: the page says why in words, and the warning closes by itself (nothing to act on)', () => {
    const w = build();
    w.notices.store.forSource('west').notify({ title: 'Quota is close', severity: 'warning', actions: [{ id: 'go', label: 'Open gadgets', route: { plugin: 'nowhere', contribution: 'gadgets', params: {} } }] });
    const toast = toastOf(w);
    expect(toast).toMatchObject({ sticky: false });
    expect(toast?.record?.actions[0]?.disabled).not.toBe('');
    expect(toast?.record?.reason).toMatch(/^Open gadgets is unavailable\./);
    w.stop();
  });
});

describe('the page the person is on', () => {
  const page = { plugin: 'west', contribution: 'widgets', params: {} };
  const target = { label: 'Widgets', kind: 'page', route: page };
  const opens = (w: World) => w.notices.store.getSnapshot().recent[0]?.actions.some((action) => action.kind === 'open');

  it('is offered no Open while the tab on screen is at that page, and one once the tab moves on or another tab is on screen', () => {
    const w = build();
    const first = w.tabs.open({ route: page }, { how: 'new' });
    expect(first.status).toBe('done');
    w.notices.store.notify({ title: 'Synced', target });
    expect(opens(w)).toBe(false);

    // The tab on screen goes to another page: the notice asks again.
    w.tabs.navigate(w.tabs.getSnapshot().active ?? '', { route: { plugin: 'west', contribution: 'gadgets', params: {} } });
    expect(opens(w)).toBe(true);

    // The page is on screen again, in another tab.
    w.tabs.open({ route: page }, { how: 'new' });
    expect(opens(w)).toBe(false);
    w.tabs.activate(w.tabs.getSnapshot().order[0] ?? '');
    expect(opens(w)).toBe(true);
    w.stop();
  });

  it('is no longer the page on screen once a view an extension mounted is: such a view is not offered as a destination', () => {
    const w = build();
    const at = w.tabs.open({ route: page }, { how: 'new' });
    w.notices.store.notify({ title: 'Synced', target });
    expect(at.status).toBe('done');
    expect(opens(w)).toBe(false);

    const view = w.tabs.open({ route: { kind: 'extension-view', plugin: 'west', point: 'tools', offer: 'beta/inspect' } }, { how: 'new' });
    expect(view.status).toBe('done');
    expect(w.tabs.getSnapshot().tabs[w.tabs.getSnapshot().active ?? '']?.location.route.kind).toBe('extension-view');
    expect(opens(w)).toBe(true);
    w.stop();
  });
});

describe('what the host hands the shell', () => {
  it('has a store, the window\'s live regions and a notification centre: the summary toast has its Show', () => {
    const w = build();
    expect(typeof w.notices.store.getSnapshot).toBe('function');
    expect(typeof w.notices.announcer.announce).toBe('function');
    expect(typeof w.notices.centre?.open).toBe('function');
    w.stop();
  });

  it('opens the centre when the summary toast\'s Show asks (the store\'s seam is the centre\'s own open)', () => {
    const w = build();
    for (let index = 1; index <= 5; index += 1) {
      w.notices.store.notify({ title: `Notice ${String(index)}`, severity: 'error', source: `p${String(index)}` });
    }

    expect(w.notices.centre?.getSnapshot().open).toBe(false);
    expect(w.notices.store.showSummary()).toBe(true);
    expect(w.notices.centre?.getSnapshot().open).toBe(true);
    w.stop();
  });

  it('closes the centre when the palette opens: a modal owns the window, as the browser\'s own modal would close a popover (S89a)', () => {
    const w = build();
    w.notices.centre?.open();
    w.palette.store.open({});
    expect(w.notices.centre?.getSnapshot().open).toBe(false);
    w.stop();
  });

  it('says a plugin by its name in what it folds, and the host as Omniview', () => {
    const w = build();
    const plugin = w.notices.store.forSource('west');
    for (let index = 0; index < 3; index += 1) {
      plugin.notify({ title: `Thing ${String(index)}`, group: 'things', severity: 'warning' });
    }

    expect(w.notices.store.getSnapshot().recent[0]).toMatchObject({ title: '3 notifications from West' });
    expect(w.notices.store.notify({ title: 'Hello' }).record).toMatchObject({ sourceName: 'Omniview' });
    w.stop();
  });
});

describe('what a plugin is called wherever the host says a contributor', () => {
  it('is its contribution\u2019s name once it is ready, else the name its manifest gave the authority (a contributor with no route), else its id', () => {
    const authority = { sourceName: (id: string): string | undefined => (id === 'route-less' ? 'Route Less' : undefined) };
    expect(contributorName([west()], authority, 'west')).toBe('West');
    expect(contributorName([west()], authority, 'route-less')).toBe('Route Less');
    expect(contributorName([west()], authority, 'nobody')).toBe('nobody');
    expect(contributorName([west()], null, 'route-less')).toBe('route-less');
  });

  it('is what a notice from a contributor with no route says of its source', () => {
    const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
    const contributions = createContributions({ plugins, frames: new Published<FrameV1>() });
    const tabs = createTabsStore({ contributions });
    const notices = createHostNotices({ tabs, plugins, contributions, platform: 'other', authority: { sourceName: (id) => (id === 'route-less' ? 'Route Less' : undefined) } });
    expect(notices.store.forSource('route-less').notify({ title: 'Hello' }).record).toMatchObject({ sourceName: 'Route Less' });
  });
});

describe('the notification duration the host holds', () => {
  const category = (value: unknown): HostCategory => ({ id: 'notifications', label: '', description: '', icon: '', settings: { toastDuration: { ...setting('toastDuration', 'integer', 'Duration', '', 8), value } } });

  it('is a whole number of seconds inside the host\'s bounds, in milliseconds', () => {
    expect(toastMsOf(category(2))).toBe(2000);
    expect(toastMsOf(category(15))).toBe(15_000);
    expect(toastMsOf(category(60))).toBe(60_000);
  });

  it('is eight seconds when the host has said nothing, or something outside its own bounds', () => {
    expect(toastMsOf(undefined)).toBe(8000);
    expect(toastMsOf({ ...category(8), settings: {} })).toBe(8000);
    for (const bad of [1, 61, 0, -4, 2.5, '12', null, Number.NaN]) {
      expect(toastMsOf(category(bad))).toBe(8000);
    }
  });
});

describe('the toast duration in the host\'s notices', () => {
  it('is followed while the window is attached, and sets how long a calm toast stays', async () => {
    const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
    const contributions = createContributions({ plugins, frames: new Published<FrameV1>() });
    const tabs = createTabsStore({ contributions });
    const stopped = vi.fn();
    const start = vi.fn(() => stopped);
    const notices = createHostNotices({ tabs, plugins, contributions, platform: 'other', toastDuration: { get: () => 3000, start } });
    expect(start).not.toHaveBeenCalled();

    const detach = notices.attach({ subscribe: () => () => undefined, open: () => false });
    expect(start).toHaveBeenCalledTimes(1);
    notices.store.notify({ title: 'Saved' });
    expect(notices.store.getSnapshot().toasts.items).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(2999);
    expect(notices.store.getSnapshot().toasts.items).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(2);
    expect(notices.store.getSnapshot().toasts.items).toHaveLength(0);

    detach();
    expect(stopped).toHaveBeenCalledTimes(1);
  });
});

describe('the plugins that are muted, for the notice of a run', () => {
  it('says which, and says so only when that changes', async () => {
    vi.useFakeTimers();
    const store = createNoticesStore();
    const muted = mutedPlugins(store);
    const heard = vi.fn();
    const stop = muted.subscribe(heard);
    store.notify({ title: 'Something else', source: { plugin: 'west' } } as never);
    await vi.advanceTimersByTimeAsync(50);
    expect(heard).not.toHaveBeenCalled();
    store.mute('West-Cloud');
    await vi.advanceTimersByTimeAsync(50);
    expect([muted.has('West-Cloud'), muted.has('west'), heard.mock.calls.length]).toEqual([true, false, 1]);
    await vi.advanceTimersByTimeAsync(3_600_050);
    expect([muted.has('West-Cloud'), heard.mock.calls.length]).toEqual([false, 2]);
    stop();
    vi.useRealTimers();
  });
});
