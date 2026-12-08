import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it, vi } from 'vitest';
import { credentialsClient } from './service';

// The page's one call that changes the store goes out as the host accepts it: the generated constant, and nothing a person typed. The binding is replaced, so that no call leaves the test; the Go source is read, so that the value is the host's.

const reset = vi.hoisted(() => vi.fn());

vi.mock('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/credentialservice', () => ({ ResetCredentialStore: reset }));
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
