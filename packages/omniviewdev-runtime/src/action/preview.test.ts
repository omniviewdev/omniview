import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { ActionRequest } from '../resource/v2/domain';
import { decodeActionPreview, previewAction } from './preview';

const native = vi.hoisted(() => ({ invoke: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({ Call: { ByName: native.invoke } }));

const method = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.Preview';
const request: ActionRequest = {
  route: { connection: 'west' },
  reference: {
    address: { provider: 'p', authority: 'a', type: 'disk', scope: [], id: 'worker-03' },
    incarnation: 'original/3',
  },
  action: 'resize',
  input: { kind: 'map', value: { size: { kind: 'uint64', value: '18446744073709551615' } } },
};
const wire =
  '{"changes":[{"path":"/size","op":"replace","before":"1","after":"2"}],"warnings":["Review."],"blockers":["Locked."]}';

beforeEach(() => {
  native.invoke.mockReset();
});

describe('previewAction', () => {
  it('sends the exact request to the dry-run method and answers what the host answered, blockers as data', async () => {
    native.invoke.mockResolvedValueOnce(wire);
    await expect(previewAction('fixture/plugin', request)).resolves.toEqual({
      changes: [{ path: '/size', op: 'replace', before: '1', after: '2' }],
      warnings: ['Review.'],
      blockers: ['Locked.'],
    });
    expect(native.invoke).toHaveBeenCalledOnce();
    const [name, pluginID, encoded] = native.invoke.mock.calls[0] as [string, string, string];
    expect(name).toBe(method);
    expect(pluginID).toBe('fixture/plugin');
    expect(encoded).toContain('"value":"18446744073709551615"');
    expect(encoded).toContain('"action":"resize"');
  });

  it('never calls a run lane', async () => {
    native.invoke.mockResolvedValueOnce(wire);
    await previewAction('fixture/plugin', request);
    expect(native.invoke.mock.calls.map((call) => call[0])).toEqual([method]);
  });

  it('cancels the native call when the signal aborts, and sends nothing for a signal that is already aborted', async () => {
    const cancel = vi.fn();
    native.invoke.mockReturnValueOnce(new CancellablePromise<string>(() => undefined, cancel));
    const abort = new AbortController();
    const pending = previewAction('fixture/plugin', request, abort.signal);
    abort.abort();
    expect(cancel).toHaveBeenCalledOnce();
    void pending.catch(() => undefined);

    const aborted = new AbortController();
    aborted.abort();
    await expect(previewAction('fixture/plugin', request, aborted.signal)).rejects.toBeDefined();
    expect(native.invoke).toHaveBeenCalledOnce();
  });
});

describe('decodeActionPreview', () => {
  it('accepts an empty preview and a change with no values', () => {
    expect(decodeActionPreview('{"changes":[],"warnings":[],"blockers":[]}')).toEqual({
      changes: [],
      warnings: [],
      blockers: [],
    });
    expect(
      decodeActionPreview('{"changes":[{"path":"","op":"remove"}],"warnings":[],"blockers":[]}')
        .changes,
    ).toEqual([{ path: '', op: 'remove' }]);
  });

  it('keeps what the server would store instead, apart from the changes', () => {
    const preview = decodeActionPreview(
      '{"changes":[],"warnings":[],"blockers":[],"server":[{"path":"/a","op":"add","after":"1"}]}',
    );
    expect(preview).toEqual({
      changes: [],
      warnings: [],
      blockers: [],
      server: [{ path: '/a', op: 'add', after: '1' }],
    });
  });

  it.each([
    [
      'server changes that are not a list',
      '{"changes":[],"warnings":[],"blockers":[],"server":{}}',
    ],
    [
      'a server change with an unknown op',
      '{"changes":[],"warnings":[],"blockers":[],"server":[{"path":"/a","op":"move"}]}',
    ],
    ['a missing list', '{"changes":[],"warnings":[]}'],
    ['an extra member', '{"changes":[],"warnings":[],"blockers":[],"run":true}'],
    ['an unknown op', '{"changes":[{"path":"/a","op":"move"}],"warnings":[],"blockers":[]}'],
    [
      'a non-text value',
      '{"changes":[{"path":"/a","op":"add","after":3}],"warnings":[],"blockers":[]}',
    ],
    [
      'an extra change member',
      '{"changes":[{"path":"/a","op":"add","after":"1","note":"x"}],"warnings":[],"blockers":[]}',
    ],
    ['a non-text warning', '{"changes":[],"warnings":[1],"blockers":[]}'],
    ['a list that is not one', '{"changes":{},"warnings":[],"blockers":[]}'],
    ['a value that is not a preview', '[]'],
  ])('refuses %s', (_name, encoded) => {
    expect(() => decodeActionPreview(encoded)).toThrow(TypeError);
  });
});
