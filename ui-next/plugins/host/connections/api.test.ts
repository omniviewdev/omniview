import { beforeEach, expect, it, vi } from 'vitest';

const wire = vi.hoisted(() => ({ check: vi.fn(), start: vi.fn() }));

vi.mock('@omniviewdev/runtime/api', async original => {
  const actual = await original<{ ResourceClient: Record<string, unknown> }>();
  return { ...actual, ResourceClient: { ...actual.ResourceClient, CheckConnection: wire.check, StartConnection: wire.start } };
});

import { productionApi } from './api';

beforeEach(() => {
  vi.resetAllMocks();
  wire.start.mockResolvedValue({ status: 'CONNECTED' });
});

// The host takes a start that comes in the pause after a failure for a Retry, so nothing starts here without a check that calls it stopped.
it('starts what nobody pressed only where a check calls it stopped', async () => {
  wire.check.mockResolvedValueOnce({ status: 'UNAUTHORIZED' });
  await expect(productionApi.startUnasked?.('acme', 'main')).resolves.toMatchObject({ status: 'UNAUTHORIZED' });
  wire.check.mockRejectedValueOnce(new Error('It does not answer.'));
  await expect(productionApi.startUnasked?.('acme', 'main')).rejects.toThrow('It does not answer.');
  expect(wire.start).not.toHaveBeenCalled();

  wire.check.mockResolvedValueOnce({ status: 'DISCONNECTED' });
  await expect(productionApi.startUnasked?.('acme', 'main')).resolves.toMatchObject({ status: 'CONNECTED' });
  expect(wire.start).toHaveBeenCalledExactlyOnceWith('acme', 'main');
});
