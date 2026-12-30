import type * as api from '@omniviewdev/runtime/api';
import type * as runtime from '@omniviewdev/runtime/runtime';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { connectionSettingsOf } from './connectionSettings';
import { connectionsHostsOf } from './connectionsHost';
import { connection, connectionStore, hostConnections } from '../home/homeTesting';
import { createQuestions } from './questions';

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
  const verbs = { connect: vi.fn(), check: vi.fn(), disconnect: vi.fn(), remove: vi.fn(), rename: vi.fn(), offerTone: vi.fn(), refresh: vi.fn(), questions: createQuestions() };
  return connectionSettingsOf(connectionsHostsOf(hostConnections(store), verbs));
}

const told = (data: unknown) => {
  for (const handler of [...bus.handlers]) {
    handler({ data });
  }
};

beforeEach(() => {
  for (const verb of Object.values(service)) {
    verb.mockResolvedValue(ours);
  }
});

afterEach(() => {
  vi.clearAllMocks();
  bus.handlers.clear();
  bus.reconnects.clear();
  vi.restoreAllMocks();
});

describe('what a page reads and writes of its connections\' settings', () => {
  it('asks the host for its own plugin and the key, with a number as the digits it was stored as, from one handle for each plugin', async () => {
    const of = pages();
    const acme = of('acme');

    expect(of('acme')).toBe(acme);
    expect(of('other')).not.toBe(acme);
    expect(await acme.read('north-1')).toEqual({ ok: true, ...ours });
    await acme.write('north-1', { set: { count: '9007199254740993' }, clear: ['offset'] });
    await acme.write('south-2', {});
    await acme.write('north-1', { clearAll: true });
    expect(await acme.resetAll()).toEqual({ ok: true });
    await of('other').resetAll();
    await of('other').read('east-3');

    expect(service.GetConnectionSettings).toHaveBeenCalledWith('acme', 'north-1');
    expect(service.CommitConnectionSettings.mock.calls).toEqual([
      ['acme', 'north-1', { count: '9007199254740993' }, ['offset'], false],
      ['acme', 'south-2', {}, [], false],
      ['acme', 'north-1', {}, [], true],
    ]);
    expect(service.ResetConnectionSettings.mock.calls).toEqual([['acme'], ['other']]);
    expect(service.GetConnectionSettings).toHaveBeenLastCalledWith('other', 'east-3');
  });

  it.each([
    [{ refusal: 'invalid', fields: { count: 'A count cannot be negative.' } }, { ok: false, reason: 'invalid', fields: { count: 'A count cannot be negative.' } }],
    [{ refusal: 'notRunning' }, { ok: false, reason: 'notRunning' }],
    [{ refusal: 'unsupported' }, { ok: false, reason: 'unsupported' }],
    [{ refusal: 'corrupt' }, { ok: false, reason: 'corrupt' }],
    [{ refusal: 'failed' }, { ok: false, reason: 'failed' }],
    [{ refusal: 'a word of a later host' }, { ok: false, reason: 'failed' }],
  ])('answers the host\'s %j as %j, for a write and for a reset of every connection\'s values', async (answer, refusal) => {
    service.CommitConnectionSettings.mockResolvedValueOnce({ ...ours, ...answer });
    service.ResetConnectionSettings.mockResolvedValueOnce({ ...ours, ...answer });
    const acme = pages()('acme');

    expect(await acme.write('north-1', { set: { count: '-1' } })).toMatchObject(refusal);
    expect(await acme.resetAll()).toMatchObject({ ok: false, reason: refusal.reason });
  });

  it('is bound to its own plugin: a page of acme cannot read or write another plugin\'s connection, nor a key that nobody lists', async () => {
    const acme = pages()('acme');

    for (const key of ['east-3', 'nowhere', '']) {
      expect(await acme.read(key)).toEqual({ ok: false, reason: 'failed' });
      expect(await acme.write(key, { set: { image: 'x' } })).toEqual({ ok: false, reason: 'failed' });
      expect(await acme.write(key, { clearAll: true })).toEqual({ ok: false, reason: 'failed' });
    }

    for (const verb of [service.GetConnectionSettings, service.CommitConnectionSettings]) {
      expect(verb).not.toHaveBeenCalled();
    }
  });

  it('is told a new answer for each refusal: what one page does to the one it was given is not what another page reads', async () => {
    const of = pages();
    const given = await of('acme').read('nowhere');

    Reflect.set(given, 'reason', 'notRunning');

    expect(await of('other').read('nowhere')).toEqual({ ok: false, reason: 'failed' });
    expect(await of('acme').read('nowhere')).not.toBe(given);
  });

  it('never rejects and says nothing to the console, whatever the host answers', async () => {
    const spies = (['debug', 'error', 'info', 'log', 'warn'] as const).map((level) => vi.spyOn(console, level).mockImplementation(() => undefined));
    const acme = pages()('acme');
    service.CommitConnectionSettings.mockRejectedValueOnce(new Error('registry.example/never-logged:1'));
    service.ResetConnectionSettings.mockRejectedValueOnce(new Error('registry.example/never-logged:1'));

    expect(await acme.write('north-1', { set: { image: 'registry.example/never-logged:1' } })).toEqual({ ok: false, reason: 'failed' });
    expect(await acme.resetAll()).toEqual({ ok: false, reason: 'failed' });
    await acme.read('nowhere');

    for (const spy of spies) {
      expect(spy).not.toHaveBeenCalled();
    }
  });
});

describe('what a page is told of a change', () => {
  it('hears its plugin\'s connection and plugin-level settings and the events connection coming back, and nothing else, until it stops', () => {
    const listener = vi.fn();
    const stop = pages()('acme').subscribe(listener);

    told({ kind: 'connection', pluginId: 'acme' });
    told({ kind: 'plugin', pluginId: 'acme' });
    for (const reconnect of [...bus.reconnects]) {
      reconnect();
    }

    expect(listener).toHaveBeenCalledTimes(3);

    for (const data of [{ kind: 'connection', pluginId: 'other' }, { kind: 'host' }, { kind: 'appearance', pluginId: 'acme' }, { pluginId: 'acme' }, 'acme', null, undefined]) {
      told(data);
    }

    stop();
    told({ kind: 'connection', pluginId: 'acme' });

    expect(listener).toHaveBeenCalledTimes(3);
    expect(bus.handlers.size + bus.reconnects.size).toBe(0);
  });

  it('is registered for a plugin that lists no connection yet: the events are the plugin\'s', () => {
    const listener = vi.fn();
    pages()('late').subscribe(listener);

    told({ kind: 'connection', pluginId: 'late' });

    expect(listener).toHaveBeenCalledTimes(1);
  });

  it('calls every listener when one throws, and two subscriptions of one function are two', () => {
    const acme = pages()('acme');
    const throwing = vi.fn(() => {
      throw new Error('the page failed');
    });
    const heard = vi.fn();
    acme.subscribe(throwing);
    const first = acme.subscribe(heard);
    acme.subscribe(heard);

    expect(() => {
      told({ kind: 'connection', pluginId: 'acme' });
    }).not.toThrow();
    expect(heard).toHaveBeenCalledTimes(2);

    first();
    told({ kind: 'connection', pluginId: 'acme' });
    for (const reconnect of [...bus.reconnects]) {
      reconnect();
    }

    expect(heard).toHaveBeenCalledTimes(4);
    expect(throwing).toHaveBeenCalledTimes(3);
  });
});
