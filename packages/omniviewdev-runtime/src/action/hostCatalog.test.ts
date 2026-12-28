import { beforeEach, describe, expect, it, vi } from 'vitest';
import { actionDescriptorDigestOf, GetHostActions } from './pinnedCatalog';

const native = vi.hoisted(() => ({ invoke: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({ Call: { ByName: native.invoke } }));

const method = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.ListHost';
const entry = {
  descriptor: {
    id: 'omniview/resource.delete.v1',
    label: 'Delete',
    description: '',
    icon: 'trash',
    scope: 'instance',
    streaming: false,
    effect: 'destructive',
  },
  digest: 'a'.repeat(64),
};

beforeEach(() => {
  native.invoke.mockReset();
});

describe('GetHostActions', () => {
  it('asks the host service for its list with no argument, and pins each descriptor to the digest the host gave it', async () => {
    native.invoke.mockResolvedValueOnce(JSON.stringify({ revision: 7, entries: [entry] }));
    const { revision, actions } = await GetHostActions();
    expect(native.invoke.mock.calls).toEqual([[method]]);
    expect(revision).toBe(7);
    expect(actions).toEqual([entry.descriptor]);
    expect(actionDescriptorDigestOf(actions[0])).toBe(entry.digest);
  });

  it('answers an empty list as one', async () => {
    native.invoke.mockResolvedValueOnce('{"revision":0,"entries":[]}');
    await expect(GetHostActions()).resolves.toEqual({ revision: 0, actions: [] });
  });

  it.each([
    ['a revision that is not a count', JSON.stringify({ revision: -1, entries: [] })],
    ['a revision that is text', JSON.stringify({ revision: '1', entries: [] })],
    ['entries that are not a list', JSON.stringify({ revision: 1, entries: {} })],
    ['an answer that is not an object', 'null'],
  ])('refuses %s', async (_name, answer) => {
    native.invoke.mockResolvedValueOnce(answer);
    await expect(GetHostActions()).rejects.toThrow();
  });
});
