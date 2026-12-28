import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it, vi } from 'vitest';
import { credentialsClient } from './service';

// The page's calls that change the store go out as the host accepts them: the generated constant of the reset, the host's two words for when a change of a binding applies, and nothing a person typed. The binding is replaced, so that no call leaves the test; the Go source is read, so that the values are the host's.

vi.unmock('./service');

const reset = vi.hoisted(() => vi.fn());
const set = vi.hoisted(() => vi.fn());
const clear = vi.hoisted(() => vi.fn());
const issuers = vi.hoisted(() => vi.fn());
const offered = vi.hoisted(() => vi.fn());
const makeIssued = vi.hoisted(() => vi.fn());
const resetRecipe = vi.hoisted(() => vi.fn());
const listAll = vi.hoisted(() => vi.fn());
const revocations = vi.hoisted(() => vi.fn());
const declared = vi.hoisted(() => vi.fn());
const remove = vi.hoisted(() => vi.fn());
const plain = vi.hoisted(() => vi.fn());
const create = vi.hoisted(() => vi.fn());
const replace = vi.hoisted(() => vi.fn());
const rename = vi.hoisted(() => vi.fn());
const listBindings = vi.hoisted(() => vi.fn());
const listPlugins = vi.hoisted(() => vi.fn());

vi.mock(
  '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/credentialservice',
  () => ({
    ResetCredentialStore: reset,
    SetCredentialBinding: set,
    ClearCredentialBinding: clear,
    ListCredentialIssuers: issuers,
    ListCredentialCandidates: offered,
    CreateIssuedCredential: makeIssued,
    ResetIssuedCredential: resetRecipe,
    ListCredentials: listAll,
    ListCredentialRevocations: revocations,
    GetCredentialDeclarations: declared,
    DeleteCredential: remove,
    GetCredentialPlainFields: plain,
    CreateCredential: create,
    ReplaceCredentialMaterial: replace,
    RenameCredential: rename,
    ListCredentialBindings: listBindings,
  }),
);
vi.mock('@omniviewdev/runtime/api', () => ({ PluginManager: { ListPlugins: listPlugins } }));
const handlers = vi.hoisted(
  () => new Map<string, Set<(event: { readonly data?: unknown }) => void>>(),
);
vi.mock('@omniviewdev/runtime/runtime', () => ({
  Events: {
    On: (name: string, callback: (event: { readonly data?: unknown }) => void) => {
      handlers.set(name, (handlers.get(name) ?? new Set()).add(callback));
      return () => {
        handlers.get(name)?.delete(callback);
      };
    },
  },
  onEventsReconnect: () => () => undefined,
}));

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');
const types = readFileSync(
  path.join(repo, 'backend/pkg/plugin/credential_service_types.go'),
  'utf8',
);

describe('the reset call', () => {
  it('sends the one value the host accepts, as the Go source spells it, and answers the status the host gave', async () => {
    const status = { usable: true, reason: '', recovery: 'none' };
    reset.mockResolvedValue(status);
    await expect(credentialsClient.reset()).resolves.toBe(status);
    expect(reset).toHaveBeenCalledTimes(1);
    const [sent] = reset.mock.calls[0] ?? [];
    expect(sent).toBe('every-stored-credential-and-binding-of-every-plugin');
    expect(types).toContain(
      `CredentialStoreEraseEverything CredentialStoreErasure = "${String(sent)}"`,
    );
  });

  it('rejects with what the host rejected with', async () => {
    const refusal = new Error('refused');
    reset.mockRejectedValue(refusal);
    await expect(credentialsClient.reset()).rejects.toBe(refusal);
  });
});

describe('the calls that change a binding', () => {
  it("send the host's own words for when the change applies, as the Go source spells them, and answer what the host answered", async () => {
    expect(types).toContain('BindingApplyModeNextStart BindingApplyMode = "next-start"');
    expect(types).toContain('BindingApplyModeNow BindingApplyMode = "now"');
    const answer = { result: 'next-start', stoppedMeanwhile: false };
    set.mockResolvedValue(answer);
    clear.mockResolvedValue(answer);
    await expect(
      credentialsClient.bind('atlas', 'production', 'api', 'cr-1', 'next-start'),
    ).resolves.toBe(answer);
    await credentialsClient.bind('atlas', 'production', 'api', 'cr-1', 'now');
    await expect(
      credentialsClient.unbind('atlas', 'production', 'api', 'next-start'),
    ).resolves.toBe(answer);
    await credentialsClient.unbind('atlas', 'production', 'api', 'now');
    expect(set.mock.calls).toEqual([
      ['atlas', 'production', 'api', 'cr-1', 'next-start'],
      ['atlas', 'production', 'api', 'cr-1', 'now'],
    ]);
    expect(clear.mock.calls).toEqual([
      ['atlas', 'production', 'api', 'next-start'],
      ['atlas', 'production', 'api', 'now'],
    ]);
  });

  it('reject with what the host rejected with', async () => {
    const refusal = new Error('refused');
    set.mockRejectedValue(refusal);
    clear.mockRejectedValue(refusal);
    await expect(
      credentialsClient.bind('atlas', 'production', 'api', 'cr-1', 'next-start'),
    ).rejects.toBe(refusal);
    await expect(credentialsClient.unbind('atlas', 'production', 'api', 'now')).rejects.toBe(
      refusal,
    );
  });
});

describe('the calls of the issued credentials', () => {
  it("ask the host for what the page asks, and answer what it answered: the issuers, an issuer's candidates, the id of the recipe that was kept, and whether the issuer is asked again", async () => {
    issuers.mockResolvedValue([{ plugin: 'vault', issuer: 'tokens' }]);
    offered.mockResolvedValue([{ key: 'k' }]);
    makeIssued.mockResolvedValue({ id: 'issue-1', label: 'ci robot' });
    resetRecipe.mockResolvedValue({ reset: true });
    const signal = new AbortController().signal;
    await expect(credentialsClient.issuers(signal)).resolves.toEqual([
      { plugin: 'vault', issuer: 'tokens' },
    ]);
    await expect(credentialsClient.candidates('vault', 'tokens', signal)).resolves.toEqual([
      { key: 'k' },
    ]);
    expect(offered.mock.calls).toEqual([['vault', 'tokens']]);
    const request = {
      issuerPlugin: 'vault',
      issuer: 'tokens',
      parameters: { candidate: 'k', maxLeaseSeconds: 900 },
      issuerParameters: { audience: 'x' },
      inputs: { login: 'cr-1' },
      label: 'ci robot',
    };
    await expect(credentialsClient.createIssued('atlas', request)).resolves.toBe('issue-1');
    expect(makeIssued.mock.calls).toEqual([[request]]);
    await expect(credentialsClient.resetRecipe('atlas', 'issue-1')).resolves.toEqual({
      reset: true,
    });
    expect(resetRecipe.mock.calls).toEqual([['issue-1']]);
  });

  it('start no call for a signal that has ended, and reject with what the host rejected with', async () => {
    const ended = new AbortController();
    ended.abort();
    await expect(credentialsClient.issuers(ended.signal)).rejects.toThrow();
    await expect(credentialsClient.candidates('vault', 'tokens', ended.signal)).rejects.toThrow();
    const refusal = new Error('refused');
    makeIssued.mockRejectedValue(refusal);
    resetRecipe.mockRejectedValue(refusal);
    await expect(
      credentialsClient.createIssued('atlas', {
        issuerPlugin: 'v',
        issuer: 't',
        parameters: { candidate: 'k', maxLeaseSeconds: 0 },
        issuerParameters: {},
        inputs: {},
        label: 'l',
      }),
    ).rejects.toBe(refusal);
    await expect(credentialsClient.resetRecipe('atlas', 'issue-1')).rejects.toBe(refusal);
  });
});

describe('the calls that keep a credential', () => {
  it("name no plugin: a credential is the host's, and the plugin that the page makes a call from is the page's own", async () => {
    const signal = new AbortController().signal;
    plain.mockResolvedValue({ server: 'https://x' });
    await expect(credentialsClient.plainFields('atlas', 'cr-1', signal)).resolves.toEqual({
      server: 'https://x',
    });
    expect(plain.mock.calls).toEqual([['cr-1']]);
    await credentialsClient.create('atlas', {
      type: 'core.bearer/v1',
      label: 'l',
      material: { token: 'x' },
    });
    expect(create.mock.calls).toEqual([
      [{ type: 'core.bearer/v1', label: 'l', material: { token: 'x' } }],
    ]);
    await credentialsClient.replace('atlas', 'cr-1', { token: 'y' });
    expect(replace.mock.calls).toEqual([['cr-1', { token: 'y' }]]);
    await credentialsClient.rename('atlas', 'cr-1', 'another');
    expect(rename.mock.calls).toEqual([['cr-1', 'another']]);
    await credentialsClient.remove('atlas', 'cr-1');
    expect(remove.mock.calls).toEqual([['cr-1']]);
  });

  it('are listed under a plugin by the types that it takes: what its slots take, what its issuers take for their inputs and what it declares, and the records of no known type', async () => {
    const signal = new AbortController().signal;
    listAll.mockResolvedValue([
      { id: 'bearer', type: 'core.bearer/v1' },
      { id: 'mine', type: 'atlas.token/v1' },
      { id: 'vault-login', type: 'vault.login/v1' },
      { id: 'other', type: 'borealis.token/v1' },
      { id: 'basic', type: 'core.basic/v1' },
      { id: 'damaged', type: '' },
      { id: 'atlas-like', type: 'atlasx.token/v1' },
    ]);
    declared.mockResolvedValue({ slots: [{ name: 'api', accepts: ['core.bearer/v1'] }] });
    issuers.mockResolvedValue([
      {
        plugin: 'atlas',
        issuer: 'robot',
        inputs: [{ name: 'login', accepts: ['vault.login/v1'] }],
      },
      {
        plugin: 'borealis',
        issuer: 'robot',
        inputs: [{ name: 'basic', accepts: ['core.basic/v1'] }],
      },
    ]);
    const listed = await credentialsClient.credentials('atlas', signal);
    expect(declared.mock.calls).toEqual([['atlas']]);
    expect(listed?.map(({ id }) => id)).toEqual(['bearer', 'mine', 'vault-login', 'damaged']);
    await expect(
      credentialsClient.credentials(
        'atlas',
        (() => {
          const ended = new AbortController();
          ended.abort();
          return ended.signal;
        })(),
      ),
    ).rejects.toThrow();
  });
});

describe("the host's credentials, all at once", () => {
  it("are one call of the host's list, with no declarations and no issuers asked, and a signal that has ended starts none", async () => {
    declared.mockClear();
    issuers.mockClear();
    listAll.mockClear();
    listAll.mockResolvedValue([
      { id: 'a', type: '' },
      { id: 'b', type: 'core.bearer/v1' },
    ]);
    expect(
      (await credentialsClient.allCredentials(new AbortController().signal))?.map(({ id }) => id),
    ).toEqual(['a', 'b']);
    expect(listAll).toHaveBeenCalledTimes(1);
    expect(declared).not.toHaveBeenCalled();
    expect(issuers).not.toHaveBeenCalled();
    const ended = new AbortController();
    ended.abort();
    await expect(credentialsClient.allCredentials(ended.signal)).rejects.toBeDefined();
    expect(listAll).toHaveBeenCalledTimes(1);
  });
});

describe('the bindings of every plugin, all at once', () => {
  it('are one list for each plugin that declares the capability (and none of a plugin that does not), each binding with its plugin, and a signal that has ended starts none', async () => {
    listPlugins.mockResolvedValue([
      {
        id: 'atlas',
        enabled: true,
        phase: 'Running',
        metadata: { name: 'Atlas', capabilities: ['credential'] },
      },
      {
        id: 'plain',
        enabled: true,
        phase: 'Running',
        metadata: { name: 'Plain', capabilities: ['resource'] },
      },
      {
        id: 'borealis',
        enabled: true,
        phase: 'Running',
        metadata: { name: 'Borealis', capabilities: ['credential'] },
      },
    ]);
    listBindings.mockImplementation(async (plugin: string) =>
      plugin === 'atlas'
        ? [{ connection: 'a', slot: 'api', credential: 'c', exists: false, damaged: false }]
        : null,
    );
    const all = await credentialsClient.allBindings(new AbortController().signal);
    expect(listBindings.mock.calls).toEqual([
      ['atlas', ''],
      ['borealis', ''],
    ]);
    expect(all).toEqual([
      {
        connection: 'a',
        slot: 'api',
        credential: 'c',
        exists: false,
        damaged: false,
        plugin: 'atlas',
      },
    ]);
    const ended = new AbortController();
    ended.abort();
    listBindings.mockClear();
    await expect(credentialsClient.allBindings(ended.signal)).rejects.toBeDefined();
    expect(listBindings).not.toHaveBeenCalled();
  });
});

describe('the plugins that take a credential', () => {
  it('are those that declare the capability, and a built-in that the host answers slots for, which declares none', async () => {
    listPlugins.mockResolvedValue([
      {
        id: 'atlas',
        enabled: true,
        phase: 'Running',
        metadata: { name: 'Atlas', capabilities: ['credential'] },
      },
      {
        id: 'plain',
        enabled: true,
        phase: 'Running',
        metadata: { name: 'Plain', capabilities: ['resource'] },
      },
      {
        id: 'taker',
        origin: 'builtin',
        enabled: true,
        phase: 'Running',
        metadata: { name: 'Taker', capabilities: ['signals', 'ui'] },
      },
      {
        id: 'asleep',
        origin: 'builtin',
        enabled: false,
        phase: 'Installed',
        metadata: { name: 'Asleep', capabilities: ['signals', 'ui'] },
      },
      {
        id: 'takes-none',
        origin: 'builtin',
        enabled: true,
        phase: 'Running',
        metadata: { name: 'Takes none', capabilities: ['ui'] },
      },
    ]);
    declared.mockClear();
    declared.mockImplementation(async (plugin: string) => ({
      plugin,
      reason: { taker: '', asleep: 'not-loaded' }[plugin] ?? 'declares-nothing',
      types: [],
      slots: [],
    }));
    const listed = await credentialsClient.plugins(new AbortController().signal);
    expect(listed?.map(({ id, running }) => [id, running])).toEqual([
      ['atlas', true],
      ['taker', true],
      ['asleep', false],
    ]);
    expect(declared.mock.calls).toEqual([['taker'], ['asleep'], ['takes-none']]);
    declared.mockReset();
  });
});

describe('the leases of the issuers that revoke', () => {
  it("are asked of the host's journal and answered as the host answered, and a signal that has ended starts no call", async () => {
    const answer = [{ id: 'op-1', state: 'owed' }];
    revocations.mockResolvedValue(answer);
    const signal = new AbortController().signal;
    await expect(credentialsClient.revocations(signal)).resolves.toBe(answer);
    expect(revocations).toHaveBeenCalledTimes(1);
    expect(revocations.mock.calls[0]).toEqual([]);
    const ended = new AbortController();
    ended.abort();
    await expect(credentialsClient.revocations(ended.signal)).rejects.toThrow();
    expect(revocations).toHaveBeenCalledTimes(1);
    const refusal = new Error('refused');
    revocations.mockRejectedValue(refusal);
    await expect(credentialsClient.revocations(signal)).rejects.toBe(refusal);
  });

  it("are told of by the host's event, read as an id and nothing more", () => {
    const heard = vi.fn();
    const stop = credentialsClient.onEvent(heard);
    for (const handler of [...(handlers.get('credential/revocation_changed') ?? [])]) {
      handler({ data: { id: 'op-1', label: 'a label', handle: 'a handle' } });
    }

    expect(heard.mock.calls).toEqual([[{ kind: 'revocation', id: 'op-1' }]]);
    stop();
    expect(handlers.get('credential/revocation_changed')?.size).toBe(0);
  });
});

describe('the events that say the inventory moved', () => {
  const emit = (name: string, data: unknown): void => {
    for (const handler of [...(handlers.get(name) ?? [])]) {
      handler({ data });
    }
  };

  it('include a plugin that stops, not only one that runs: where an issued credential stands depends on whether its issuer runs, and the host says nothing else of its stop', () => {
    const heard = vi.fn();
    const stop = credentialsClient.onInventoryChanged(heard);
    emit('plugin/state_change', { pluginID: 'vault', from: 'Starting', to: 'Running' });
    expect(heard).toHaveBeenCalledTimes(1);
    emit('plugin/state_change', {
      pluginID: 'vault',
      from: 'Running',
      to: 'Stopped',
      reason: 'force: ',
    });
    emit('plugin/state_change', { pluginID: 'vault', from: 'Stopped', to: 'Stopped' });
    expect(heard).toHaveBeenCalledTimes(3);
    emit('plugin/state_change', { to: 'Stopped' });
    emit('plugin/state_change', null);
    expect(heard).toHaveBeenCalledTimes(3);
    stop();
    emit('plugin/state_change', { pluginID: 'vault', to: 'Running' });
    expect(heard).toHaveBeenCalledTimes(3);
  });
});
