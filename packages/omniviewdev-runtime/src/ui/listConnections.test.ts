import { beforeEach, describe, expect, it, vi } from 'vitest';
import { listConnections } from './listConnections';

const asked = vi.hoisted(() => vi.fn());
vi.mock('../resource/v2/client', () => ({ ListConnections: asked }));

describe('listConnections', () => {
  beforeEach(() => {
    asked.mockReset();
  });

  it('asks the backend of the named plugin once and answers its list', async () => {
    asked.mockResolvedValue([{ id: 'a', name: 'alpha' }]);
    await expect(listConnections({ plugin: 'acme' })).resolves.toEqual([
      { id: 'a', name: 'alpha' },
    ]);
    expect(asked).toHaveBeenCalledExactlyOnceWith('acme');
  });

  it('rejects with what the call rejected with, and does not turn a failure into an empty list', async () => {
    const failure = new Error('The backend did not answer.');
    asked.mockRejectedValue(failure);
    await expect(listConnections({ plugin: 'acme' })).rejects.toBe(failure);
  });

  it.each([[undefined], [{}], [{ plugin: '' }]])(
    'names no plugin to ask for %j, and asks none',
    async (options) => {
      await expect(listConnections(options)).rejects.toThrow(/needs the plugin/);
      expect(asked).not.toHaveBeenCalled();
    },
  );
});
