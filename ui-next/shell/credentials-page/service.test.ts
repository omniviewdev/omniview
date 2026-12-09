import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it, vi } from 'vitest';
import { credentialsClient } from './service';

// The page's calls that change the store go out as the host accepts them: the generated constant of the reset, the host's two words for when a change of a binding applies, and nothing a person typed. The binding is replaced, so that no call leaves the test; the Go source is read, so that the values are the host's.

const reset = vi.hoisted(() => vi.fn());
const set = vi.hoisted(() => vi.fn());
const clear = vi.hoisted(() => vi.fn());

vi.mock('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/credentialservice', () => ({ ResetCredentialStore: reset, SetCredentialBinding: set, ClearCredentialBinding: clear }));
vi.mock('@omniviewdev/runtime/api', () => ({ PluginManager: {} }));
vi.mock('@omniviewdev/runtime/runtime', () => ({ Events: { On: () => () => undefined }, onEventsReconnect: () => () => undefined }));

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
