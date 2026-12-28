import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { ResourceReference } from '../resource/v2/domain';
import { accessActions, decodeActionAccess } from './access';

const native = vi.hoisted(() => ({ invoke: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({ Call: { ByName: native.invoke } }));

const method = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.Access';
const reference: ResourceReference = {
  address: { provider: 'p', authority: 'a', type: 'disk', scope: [], id: 'worker-03' },
  incarnation: 'original/3',
};

beforeEach(() => {
  native.invoke.mockReset();
});

describe('accessActions', () => {
  it('sends the connection and the one target with the action ids, and answers what the host answered', async () => {
    native.invoke.mockResolvedValueOnce(
      '[{"action":"resize","state":"denied","reason":"Your role cannot resize."},{"action":"snap","state":"allowed"}]',
    );
    await expect(
      accessActions('fixture/plugin', 'west', { reference, actions: ['resize', 'snap'] }),
    ).resolves.toEqual([
      { action: 'resize', state: 'denied', reason: 'Your role cannot resize.' },
      { action: 'snap', state: 'allowed' },
    ]);
    expect(native.invoke).toHaveBeenCalledOnce();
    const [name, pluginID, connection, encoded] = native.invoke.mock.calls[0] as [
      string,
      string,
      string,
      string,
    ];
    expect([name, pluginID, connection]).toEqual([method, 'fixture/plugin', 'west']);
    expect(JSON.parse(encoded)).toEqual({ reference, actions: ['resize', 'snap'] });
  });

  it('cancels the native call when the signal aborts, and sends nothing for a signal that is already aborted', async () => {
    const cancel = vi.fn();
    native.invoke.mockReturnValueOnce(new CancellablePromise<string>(() => undefined, cancel));
    const abort = new AbortController();
    const pending = accessActions(
      'fixture/plugin',
      'west',
      { reference, actions: ['resize'] },
      abort.signal,
    );
    abort.abort();
    expect(cancel).toHaveBeenCalledOnce();
    void pending.catch(() => undefined);

    const aborted = new AbortController();
    aborted.abort();
    await expect(
      accessActions('fixture/plugin', 'west', { reference, actions: ['resize'] }, aborted.signal),
    ).rejects.toBeDefined();
    expect(native.invoke).toHaveBeenCalledOnce();
  });
});

describe('decodeActionAccess', () => {
  it('reads an empty array and keeps the order', () => {
    expect(decodeActionAccess('[]')).toEqual([]);
    expect(
      decodeActionAccess('[{"action":"b","state":"unknown"},{"action":"a","state":"allowed"}]').map(
        ({ action }) => action,
      ),
    ).toEqual(['b', 'a']);
  });

  it.each([
    ['not an array', '{"action":"a","state":"allowed"}'],
    ['an unknown state', '[{"action":"a","state":"maybe"}]'],
    ['an extra member', '[{"action":"a","state":"allowed","note":"x"}]'],
    [
      'a reason on an answer that is not a denial',
      '[{"action":"a","state":"allowed","reason":"x"}]',
    ],
    ['a reason that is not text', '[{"action":"a","state":"denied","reason":3}]'],
    ['a repeated action', '[{"action":"a","state":"allowed"},{"action":"a","state":"unknown"}]'],
    ['a missing action', '[{"state":"allowed"}]'],
    ['a null entry', '[null]'],
  ])('refuses %s, never showing it', (_name, encoded) => {
    expect(() => decodeActionAccess(encoded)).toThrow(TypeError);
  });
});
