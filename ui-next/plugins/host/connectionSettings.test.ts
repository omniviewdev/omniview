import type * as api from '@omniviewdev/runtime/api';
import type * as runtime from '@omniviewdev/runtime/runtime';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ConnectionSettingsV1 } from '../contract/v1';
import { connectionSettingsOf } from './connectionSettings';
import { connectionsHostsOf } from './connectionsHost';
import { connection, connectionStore, hostConnections } from './homeTesting';
import { createQuestions } from './connections/questions';

// What a plugin's own page asks of the settings its connections hold (LH5): the host's service, asked for the plugin that holds the handle and for the keys of that plugin's own list, and nothing else. The service and the host's events are
// faked; the answers they give are the Go side's words (`backend/pkg/plugin/settings/connections_test.go` holds the other half of each).

const service = vi.hoisted(() => ({ GetConnectionSettings: vi.fn(), CommitConnectionSettings: vi.fn(), ResetConnectionSettings: vi.fn() }));
const bus = vi.hoisted(() => ({ handlers: new Set<(event: { readonly data?: unknown }) => void>(), reconnects: new Set<() => void>() }));

vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({ ...(await importOriginal<typeof api>()), SettingsService: service }));
vi.mock('@omniviewdev/runtime/runtime', async (importOriginal) => ({
  ...(await importOriginal<typeof runtime>()),
  Events: {
    On: (_name: string, handler: (event: { readonly data?: unknown }) => void) => {
      bus.handlers.add(handler);
      return () => bus.handlers.delete(handler);
    },
  },
  onEventsReconnect: (listener: () => void) => {
    bus.reconnects.add(listener);
    return () => bus.reconnects.delete(listener);
  },
}));

const ours = { settings: [{ id: 'count', label: 'Count', type: 'integer', inherited: '1', value: '9007199254740993' }], running: true, inSync: true, withheld: 0 };

function pages() {
  const store = connectionStore([connection('acme', 'north-1', 'north'), connection('acme', 'south-2', 'south'), connection('other', 'east-3', 'east')]);
  const verbs = { connect: vi.fn(), check: vi.fn(), disconnect: vi.fn(), remove: vi.fn(), rename: vi.fn(), refresh: vi.fn(), questions: createQuestions() };
  return connectionSettingsOf(connectionsHostsOf(hostConnections(store), verbs));
}

const told = (data: unknown) => {
  for (const handler of [...bus.handlers]) {
    handler({ data });
  }
};

beforeEach(() => {
  service.GetConnectionSettings.mockResolvedValue(ours);
  service.CommitConnectionSettings.mockResolvedValue(ours);
  service.ResetConnectionSettings.mockResolvedValue(ours);
});

afterEach(() => {
  vi.clearAllMocks();
  bus.handlers.clear();
  bus.reconnects.clear();
  vi.restoreAllMocks();
});

describe('what a page reads and writes of its connections\' settings', () => {
  it('asks the host for its own plugin and the key, and tells the settings as the host said them: a number is the digits it was stored as', async () => {
    const acme = pages()('acme');

    expect(await acme.read('north-1')).toEqual({ ok: true, ...ours });
    expect(service.GetConnectionSettings).toHaveBeenCalledWith('acme', 'north-1');
    await acme.write('north-1', { set: { count: '9007199254740993', image: 'x' }, clear: ['offset'] });
    expect(service.CommitConnectionSettings).toHaveBeenCalledWith('acme', 'north-1', { count: '9007199254740993', image: 'x' }, ['offset']);
    await acme.write('south-2', {});
    expect(service.CommitConnectionSettings).toHaveBeenLastCalledWith('acme', 'south-2', {}, []);
    await acme.reset('north-1');
    expect(service.ResetConnectionSettings).toHaveBeenCalledWith('acme', 'north-1');
  });

  it('is the one handle for a plugin however often it is asked for, and each plugin\'s is its own', () => {
    const of = pages();
    expect(of('acme')).toBe(of('acme'));
    expect(of('other')).not.toBe(of('acme'));
  });

  it('is bound to its own plugin: a page of acme cannot read, write, reset or hear another plugin\'s connection, nor a key that nobody lists', async () => {
    const acme = pages()('acme');
    const listener = vi.fn();

    for (const key of ['east-3', 'nowhere', '']) {
      expect(await acme.read(key)).toEqual({ ok: false, reason: 'failed' });
      expect(await acme.write(key, { set: { image: 'x' } })).toEqual({ ok: false, reason: 'failed' });
      expect(await acme.reset(key)).toEqual({ ok: false, reason: 'failed' });
      acme.subscribe(key, listener)();
    }

    expect(service.GetConnectionSettings).not.toHaveBeenCalled();
    expect(service.CommitConnectionSettings).not.toHaveBeenCalled();
    expect(service.ResetConnectionSettings).not.toHaveBeenCalled();
    expect(bus.handlers.size + bus.reconnects.size).toBe(0);
  });

  it('answers each refusal of the host as a word and the plugin\'s own words for a refused setting, and a word it does not know as `failed`', async () => {
    const acme = pages()('acme');
    const refused = async (answer: Record<string, unknown>) => {
      service.CommitConnectionSettings.mockResolvedValueOnce({ settings: [], running: false, inSync: false, withheld: 0, ...answer });
      return acme.write('north-1', { set: { count: '-1' } });
    };

    expect(await refused({ refusal: 'invalid', fields: { count: 'A count cannot be negative.' } })).toEqual({ ok: false, reason: 'invalid', fields: { count: 'A count cannot be negative.' } });
    for (const reason of ['notRunning', 'unsupported', 'corrupt']) {
      expect(await refused({ refusal: reason })).toMatchObject({ ok: false, reason });
    }

    expect(await refused({ refusal: 'failed' })).toMatchObject({ ok: false, reason: 'failed' });
    expect(await refused({ refusal: 'some word of a later host' })).toMatchObject({ ok: false, reason: 'failed' });
  });

  it('never rejects: a call that fails is `failed`', async () => {
    const acme = pages()('acme');
    service.GetConnectionSettings.mockRejectedValueOnce(new Error('the host went away'));

    expect(await acme.read('north-1')).toEqual({ ok: false, reason: 'failed' });
  });

  it('says nothing to the console, whatever the host answers', async () => {
    const spies = (['debug', 'error', 'info', 'log', 'warn'] as const).map((level) => vi.spyOn(console, level).mockImplementation(() => undefined));
    const acme = pages()('acme');
    service.CommitConnectionSettings.mockRejectedValueOnce(new Error('registry.example/never-logged:1'));

    await acme.write('north-1', { set: { image: 'registry.example/never-logged:1' } });
    await acme.read('nowhere');
    await acme.read('north-1');

    for (const spy of spies) {
      expect(spy).not.toHaveBeenCalled();
    }
  });
});

describe('what a page is told of a change', () => {
  const hear = (acme: ConnectionSettingsV1) => {
    const listener = vi.fn();
    return { listener, stop: acme.subscribe('north-1', listener) };
  };

  it('hears a change of this plugin\'s connection settings, from any window, and of its plugin-level settings, which the connections inherit', () => {
    const { listener } = hear(pages()('acme'));

    told({ kind: 'connection', pluginId: 'acme' });
    told({ kind: 'plugin', pluginId: 'acme' });

    expect(listener).toHaveBeenCalledTimes(2);
  });

  it('does not hear another plugin\'s, the host\'s, or anything that is not a settings scope', () => {
    const { listener } = hear(pages()('acme'));

    told({ kind: 'connection', pluginId: 'other' });
    told({ kind: 'host' });
    told({ kind: 'appearance', pluginId: 'acme' });
    told({ pluginId: 'acme' });
    told('acme');
    told(null);
    told(undefined);

    expect(listener).not.toHaveBeenCalled();
  });

  it('reads again when the events connection comes back, which tells nothing that happened meanwhile, and stops listening to either when it is stopped', () => {
    const { listener, stop } = hear(pages()('acme'));

    for (const reconnect of [...bus.reconnects]) {
      reconnect();
    }

    expect(listener).toHaveBeenCalledTimes(1);

    stop();
    told({ kind: 'connection', pluginId: 'acme' });
    expect(listener).toHaveBeenCalledTimes(1);
    expect(bus.handlers.size + bus.reconnects.size).toBe(0);
  });
});
