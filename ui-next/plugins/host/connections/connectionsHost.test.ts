import type { IdentityEdits } from '../../../shell/connections/contracts';
import { describe, expect, it, vi } from 'vitest';
import type { ConnectionVerbs } from '.';
import { createQuestions } from './questions';
import { LOGGING_IN } from '../../../shell/connections/words';
import { connectionsHostsOf } from './connectionsHost';
import { connection, connectionStore, hostConnections } from '../home/homeTesting';

// What a custom page reads of its plugin's connections (KL2, KL4): the window's own list cut to one plugin, and what opening, starting, checking, stopping, removing and reading again ask of the window. The window is a fake store, fake actions and fake verbs.

const north = connection('acme', 'north-1', 'north', 'connected', { detail: 'Acme · region one' });
const south = connection('acme', 'south-2', 'south', 'unauthorized', {
  reason: 'The connection needs you to sign in.',
});
const east = connection('other', 'east-3', 'east');

function fakeVerbs() {
  const worked = async () => Promise.resolve({ ok: true as const });
  return {
    connect: vi.fn<ConnectionVerbs['connect']>(worked),
    check: vi.fn<ConnectionVerbs['check']>(worked),
    disconnect: vi.fn<ConnectionVerbs['disconnect']>(worked),
    remove: vi.fn<ConnectionVerbs['remove']>(worked),
    rename: vi.fn<ConnectionVerbs['rename']>(worked),
    offerTone: vi.fn<ConnectionVerbs['offerTone']>(worked),
    refresh: vi.fn<ConnectionVerbs['refresh']>(async () => Promise.resolve()),
    questions: createQuestions(),
  };
}

function mount() {
  const store = connectionStore([north, south, east]);
  const host = hostConnections(store);
  const verbs = fakeVerbs();
  return { store, host, verbs, handle: connectionsHostsOf(host, verbs)('acme') };
}

describe('how a connection looks, for a plugin', () => {
  it("opens the host's editor and hands over a colour for a connection of the plugin's own, and is absent where the host keeps no looks", async () => {
    const store = connectionStore([north, south, east]);
    const verbs = fakeVerbs();
    const open = vi.fn();
    const identity = { open } as unknown as IdentityEdits;
    const handle = connectionsHostsOf({ ...hostConnections(store), identity }, verbs)('acme');
    handle.editIdentity?.('north-1');
    expect(open).toHaveBeenCalledExactlyOnceWith('acme', 'north-1');
    await handle.offerTone?.('north-1', 'red');
    expect(verbs.offerTone).toHaveBeenCalledExactlyOnceWith('acme', 'north-1', 'red');

    const bare = connectionsHostsOf(hostConnections(store), verbs)('acme');
    expect(bare.editIdentity).toBeUndefined();
    expect(bare.offerTone).toBeUndefined();
  });
});

describe("the view of a plugin's connections", () => {
  it("lists this plugin's connections in the window's words and is the same object until one of them changes: another plugin's change draws nothing, and the connection that did not change is the one it was", () => {
    const { handle, store } = mount();
    const before = handle.getSnapshot();

    expect(before).toEqual({
      loaded: true,
      failed: false,
      connections: [
        {
          identity: { visual: 'conn:acme/north-1', name: 'north' },
          key: 'north-1',
          name: 'north',
          description: 'Acme · region one',
          labels: {},
          state: 'connected',
          word: 'Connected',
          role: 'healthy',
          reason: undefined,
        },
        {
          identity: { visual: 'conn:acme/south-2', name: 'south' },
          key: 'south-2',
          name: 'south',
          description: undefined,
          labels: {},
          state: 'unauthorized',
          word: 'Needs sign-in',
          role: 'attention',
          reason: 'The connection needs you to sign in.',
        },
      ],
    });

    store.set({ connections: [north, south, connection('other', 'east-3', 'east', 'failed')] });
    expect(handle.getSnapshot()).toBe(before);

    store.set({ connections: [north, connection('acme', 'south-2', 'south', 'connecting'), east] });
    const after = handle.getSnapshot();
    expect(after).not.toBe(before);
    expect(after.connections[0]).toBe(before.connections[0]);
    expect(after.connections[1]).toMatchObject({
      state: 'connecting',
      word: 'Connecting…',
      role: 'progress',
    });
  });

  it('is not read yet for a plugin whose first list the host does not have', () => {
    const { handle, store } = mount();
    store.set({ reading: ['acme'], connections: [east] });
    expect(handle.getSnapshot()).toMatchObject({ loaded: false, connections: [] });
    store.set({ reading: undefined });
    expect(handle.getSnapshot()).toMatchObject({ loaded: true, connections: [] });
  });

  // A page draws `busy` over the word, and would say that a connection connects while Home says that it logs in.
  it('tells that a start waits for a login in the word alone', () => {
    const waits = connection('acme', 'north-1', 'north', 'connecting', {
      busy: 'connecting',
      loggingIn: true,
      face: LOGGING_IN,
    });
    const [told] = connectionsHostsOf(
      hostConnections(connectionStore([waits])),
      fakeVerbs(),
    )('acme').getSnapshot().connections;

    expect(told).toMatchObject({ state: 'connecting', word: 'Logging in', role: 'progress' });
    expect(told?.busy).toBeUndefined();
  });

  it('tells a start that waits for a login over an older failure as one that connects, and a login of a connection that is up as connected', () => {
    const over = connection('acme', 'north-1', 'north', 'failed', {
      reason: 'The server refused.',
      code: 'CREDENTIAL_UNUSABLE',
      loggingIn: true,
      face: LOGGING_IN,
    });
    const up = connection('acme', 'south-2', 'south', 'connected', {
      loggingIn: true,
      face: LOGGING_IN,
    });
    const [failed, renews] = connectionsHostsOf(
      hostConnections(connectionStore([over, up])),
      fakeVerbs(),
    )('acme').getSnapshot().connections;

    expect(failed).toMatchObject({ state: 'connecting', word: 'Logging in', reason: undefined });
    expect(failed).not.toHaveProperty('credentialRefused');
    expect(renews).toMatchObject({ state: 'connected', word: 'Logging in' });
  });

  it('takes back a start of its own plugin\u2019s connection', async () => {
    const { handle, store } = mount();
    const cancel = vi.spyOn(store, 'cancel');
    await handle.cancel?.('south-2');
    expect(cancel).toHaveBeenCalledExactlyOnceWith('acme', 'south-2');
  });

  it("tells the labels the plugin's backend put on a connection, frozen, and what the window is doing to it", () => {
    const labelled = connection('acme', 'north-1', 'north', 'connected', {
      labels: Object.freeze({ env: 'prod', team: 'core' }),
      busy: 'checking',
    });
    const handle = connectionsHostsOf(
      hostConnections(connectionStore([labelled])),
      fakeVerbs(),
    )('acme');

    const [told] = handle.getSnapshot().connections;

    expect(told).toMatchObject({
      labels: { env: 'prod', team: 'core' },
      busy: 'checking',
      state: 'connected',
    });
    expect(Object.isFrozen(told?.labels)).toBe(true);
  });

  it("tells the name the source gave a connection a person named, and none for one nobody named; another plugin's page is told none of it", () => {
    const host = hostConnections(
      connectionStore([
        connection('acme', 'north-1', 'North prod', 'connected', { sourceName: 'kind-north' }),
        south,
        connection('other', 'east-3', 'Eastern', 'connected', { sourceName: 'kind-east' }),
      ]),
    );
    const [north0, south0] = connectionsHostsOf(host, fakeVerbs())('acme').getSnapshot()
      .connections;

    expect([north0?.sourceName, south0?.sourceName]).toEqual(['kind-north', undefined]);
    expect(
      JSON.stringify(connectionsHostsOf(host, fakeVerbs())('other').getSnapshot()),
    ).not.toContain('kind-north');
  });
});

describe('open and the verbs', () => {
  it("opens a connection of this plugin the way Home's row does, in a new tab when asked, and answers what the window answered: done, or why not", async () => {
    const { handle, host } = mount();
    host.go
      .mockResolvedValueOnce({ ok: true })
      .mockResolvedValueOnce({ ok: true })
      .mockResolvedValueOnce({ ok: false, reason: 'The connection needs you to sign in.' });

    await expect(handle.open('north-1')).resolves.toEqual({ ok: true });
    await handle.open('south-2', { newTab: true });
    await expect(handle.open('south-2')).resolves.toEqual({
      ok: false,
      reason: 'The connection needs you to sign in.',
    });

    expect(host.go.mock.calls).toEqual([
      ['acme', 'north-1', { how: 'smart', source: 'landing' }],
      ['acme', 'south-2', { how: 'new', source: 'landing' }],
      ['acme', 'south-2', { how: 'smart', source: 'landing' }],
    ]);
  });

  it('reads the keys held on the press that asked, as every link of the app does: a page hands on no event', async () => {
    const { handle, host } = mount();
    const button = document.body.appendChild(document.createElement('button'));
    button.addEventListener('click', () => {
      void handle.open('north-1');
    });

    for (const held of [
      {},
      { ctrlKey: true },
      { ctrlKey: true, shiftKey: true },
      { altKey: true },
    ]) {
      button.dispatchEvent(new MouseEvent('click', { bubbles: true, ...held }));
    }

    button.remove();
    await Promise.resolve();
    expect(host.go.mock.calls.map(([, , options]) => options.how)).toEqual([
      'smart',
      'background',
      'new',
      'smart',
    ]);
  });

  it("opens a connection in a window of its own when asked, and the window wins over the tab: the open model's `window` is asked for, and `newTab` alone is still a new tab", async () => {
    const { handle, host } = mount();

    await handle.open('north-1', { newWindow: true });
    await handle.open('south-2', { newTab: true, newWindow: true });
    await handle.open('south-2', { newTab: true, newWindow: false });

    expect(host.go.mock.calls).toEqual([
      ['acme', 'north-1', { how: 'window', source: 'landing' }],
      ['acme', 'south-2', { how: 'window', source: 'landing' }],
      ['acme', 'south-2', { how: 'new', source: 'landing' }],
    ]);
  });

  it("makes every verb the plugin's own, whatever the key: a page asks for its plugin's connections and for no other plugin's, and says what the window answered", async () => {
    const { handle, verbs } = mount();
    verbs.remove.mockResolvedValueOnce({
      ok: false,
      reason: 'This connection is not in the list any more.',
    });
    verbs.rename.mockResolvedValueOnce({
      ok: false,
      reason: 'A connection name is 120 characters at most.',
    });

    await handle.connect('north-1');
    await handle.check('north-1');
    await handle.disconnect('south-2');
    await expect(handle.remove('east-3')).resolves.toEqual({
      ok: false,
      reason: 'This connection is not in the list any more.',
    });
    expect(handle.rename).toBeTypeOf('function');
    await expect(handle.rename?.('east-3', 'East end')).resolves.toEqual({
      ok: false,
      reason: 'A connection name is 120 characters at most.',
    });
    await handle.refresh();

    expect(verbs.connect).toHaveBeenCalledExactlyOnceWith('acme', 'north-1');
    expect(verbs.check).toHaveBeenCalledExactlyOnceWith('acme', 'north-1');
    expect(verbs.disconnect).toHaveBeenCalledExactlyOnceWith('acme', 'south-2');
    expect(verbs.remove).toHaveBeenCalledExactlyOnceWith('acme', 'east-3');
    expect(verbs.rename).toHaveBeenCalledExactlyOnceWith('acme', 'east-3', 'East end');
    expect(verbs.refresh).toHaveBeenCalledExactlyOnceWith('acme');

    // A third argument that names another plugin changes nothing: the handle is the plugin's own.
    const renameAs = handle.rename as unknown as (
      key: string,
      name: string,
      plugin: string,
    ) => Promise<unknown>;
    await renameAs('west-9', 'West end', 'beta');
    expect(verbs.rename).toHaveBeenLastCalledWith('acme', 'west-9', 'West end');
  });

  it("tells a connection the host refused on its credential as failed, with the host's words and the flag that a page offers the Credentials page by, and no other", () => {
    const refused = connection('acme', 'west-4', 'west', 'failed', {
      reason: 'Its credential is not valid for this server.',
      code: 'CREDENTIAL_AUDIENCE_MISMATCH',
    });
    const signIn = connection('acme', 'south-2', 'south', 'unauthorized', {
      reason: 'The connection needs you to sign in.',
      code: 'UNAUTHORIZED',
    });
    const [west, south] = connectionsHostsOf(
      hostConnections(connectionStore([refused, signIn])),
      fakeVerbs(),
    )('acme').getSnapshot().connections;

    expect(west).toMatchObject({
      state: 'failed',
      word: 'Connection failed',
      credentialRefused: true,
    });
    expect(south).not.toHaveProperty('credentialRefused');
    expect(mount().handle.getSnapshot().connections[0]).not.toHaveProperty('credentialRefused');
  });

  it("opens the Credentials page for a plugin's page when the window has one, and has no member for it when it has not", () => {
    const open = vi.fn<() => void>();
    const store = connectionStore([north]);
    const handle = connectionsHostsOf(hostConnections(store), fakeVerbs(), open)('acme');

    handle.openCredentials?.();

    expect(open).toHaveBeenCalledTimes(1);
    expect(mount().handle).not.toHaveProperty('openCredentials');
  });

  it('refuses every verb in words in a window with no connection data, and reads no connection', async () => {
    const handle = connectionsHostsOf(undefined, undefined)('acme');
    const refused = { ok: false, reason: 'This window has no connections.' };

    expect(handle.getSnapshot()).toEqual({ loaded: true, failed: false, connections: [] });
    await expect(handle.open('north-1')).resolves.toEqual(refused);
    for (const verb of ['connect', 'check', 'disconnect', 'remove'] as const) {
      await expect(handle[verb]('north-1'), verb).resolves.toEqual(refused);
    }

    await expect(handle.rename?.('north-1', 'North')).resolves.toEqual(refused);
  });
});
