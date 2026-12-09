import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it, vi } from 'vitest';
import { credentialsClient } from './service';

// The page's calls that change the store go out as the host accepts them: the generated constant of the reset, the host's two words for when a change of a binding applies, and nothing a person typed. The binding is replaced, so that no call leaves the test; the Go source is read, so that the values are the host's.

const reset = vi.hoisted(() => vi.fn());
const set = vi.hoisted(() => vi.fn());
const clear = vi.hoisted(() => vi.fn());
const issuers = vi.hoisted(() => vi.fn());
const offered = vi.hoisted(() => vi.fn());
const makeIssued = vi.hoisted(() => vi.fn());
const resetRecipe = vi.hoisted(() => vi.fn());

vi.mock('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/credentialservice', () => ({ ResetCredentialStore: reset, SetCredentialBinding: set, ClearCredentialBinding: clear, ListCredentialIssuers: issuers, ListCredentialCandidates: offered, CreateIssuedCredential: makeIssued, ResetIssuedCredential: resetRecipe }));
vi.mock('@omniviewdev/runtime/api', () => ({ PluginManager: {} }));
const handlers = vi.hoisted(() => new Map<string, Set<(event: { readonly data?: unknown }) => void>>());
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
const types = readFileSync(path.join(repo, 'backend/pkg/plugin/credential_service_types.go'), 'utf8');

describe('the reset call', () => {
  it('sends the one value the host accepts, as the Go source spells it, and answers the status the host gave', async () => {
    const status = { usable: true, reason: '', recovery: 'none' };
    reset.mockResolvedValue(status);
    await expect(credentialsClient.reset()).resolves.toBe(status);
    expect(reset).toHaveBeenCalledTimes(1);
    const [sent] = reset.mock.calls[0] ?? [];
    expect(sent).toBe('every-stored-credential-and-binding-of-every-plugin');
    expect(types).toContain(`CredentialStoreEraseEverything CredentialStoreErasure = "${String(sent)}"`);
  });

  it('rejects with what the host rejected with', async () => {
    const refusal = new Error('refused');
    reset.mockRejectedValue(refusal);
    await expect(credentialsClient.reset()).rejects.toBe(refusal);
  });
});

describe('the calls that change a binding', () => {
  it('send the host\'s own words for when the change applies, as the Go source spells them, and answer what the host answered', async () => {
    expect(types).toContain('BindingApplyModeNextStart BindingApplyMode = "next-start"');
    expect(types).toContain('BindingApplyModeNow BindingApplyMode = "now"');
    const answer = { result: 'next-start', stoppedMeanwhile: false };
    set.mockResolvedValue(answer);
    clear.mockResolvedValue(answer);
    await expect(credentialsClient.bind('atlas', 'production', 'api', 'cr-1', 'next-start')).resolves.toBe(answer);
    await credentialsClient.bind('atlas', 'production', 'api', 'cr-1', 'now');
    await expect(credentialsClient.unbind('atlas', 'production', 'api', 'next-start')).resolves.toBe(answer);
    await credentialsClient.unbind('atlas', 'production', 'api', 'now');
    expect(set.mock.calls).toEqual([['atlas', 'production', 'api', 'cr-1', 'next-start'], ['atlas', 'production', 'api', 'cr-1', 'now']]);
    expect(clear.mock.calls).toEqual([['atlas', 'production', 'api', 'next-start'], ['atlas', 'production', 'api', 'now']]);
  });

  it('reject with what the host rejected with', async () => {
    const refusal = new Error('refused');
    set.mockRejectedValue(refusal);
    clear.mockRejectedValue(refusal);
    await expect(credentialsClient.bind('atlas', 'production', 'api', 'cr-1', 'next-start')).rejects.toBe(refusal);
    await expect(credentialsClient.unbind('atlas', 'production', 'api', 'now')).rejects.toBe(refusal);
  });
});

describe('the calls of the issued credentials', () => {
  it('ask the host for what the page asks, and answer what it answered: the issuers, an issuer\'s candidates, the id of the recipe that was kept, and whether the issuer is asked again', async () => {
    issuers.mockResolvedValue([{ plugin: 'vault', issuer: 'tokens' }]);
    offered.mockResolvedValue([{ key: 'k' }]);
    makeIssued.mockResolvedValue({ id: 'issue-1', label: 'ci robot' });
    resetRecipe.mockResolvedValue({ reset: true });
    const signal = new AbortController().signal;
    await expect(credentialsClient.issuers(signal)).resolves.toEqual([{ plugin: 'vault', issuer: 'tokens' }]);
    await expect(credentialsClient.candidates('vault', 'tokens', signal)).resolves.toEqual([{ key: 'k' }]);
    expect(offered.mock.calls).toEqual([['vault', 'tokens']]);
    const request = { issuerPlugin: 'vault', issuer: 'tokens', parameters: { candidate: 'k', maxLeaseSeconds: 900 }, issuerParameters: { audience: 'x' }, inputs: { login: 'cr-1' }, label: 'ci robot' };
    await expect(credentialsClient.createIssued('atlas', request)).resolves.toBe('issue-1');
    expect(makeIssued.mock.calls).toEqual([['atlas', request]]);
    await expect(credentialsClient.resetRecipe('atlas', 'issue-1')).resolves.toEqual({ reset: true });
    expect(resetRecipe.mock.calls).toEqual([['atlas', 'issue-1']]);
  });

  it('start no call for a signal that has ended, and reject with what the host rejected with', async () => {
    const ended = new AbortController();
    ended.abort();
    await expect(credentialsClient.issuers(ended.signal)).rejects.toThrow();
    await expect(credentialsClient.candidates('vault', 'tokens', ended.signal)).rejects.toThrow();
    const refusal = new Error('refused');
    makeIssued.mockRejectedValue(refusal);
    resetRecipe.mockRejectedValue(refusal);
    await expect(credentialsClient.createIssued('atlas', { issuerPlugin: 'v', issuer: 't', parameters: { candidate: 'k', maxLeaseSeconds: 0 }, issuerParameters: {}, inputs: {}, label: 'l' })).rejects.toBe(refusal);
    await expect(credentialsClient.resetRecipe('atlas', 'issue-1')).rejects.toBe(refusal);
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
    emit('plugin/state_change', { pluginID: 'vault', from: 'Running', to: 'Stopped', reason: 'force: ' });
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
