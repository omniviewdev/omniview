import { Call } from '@wailsio/runtime';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { askShown, releaseShown } from './shown';

vi.mock('@wailsio/runtime', () => ({ Call: { ByName: vi.fn() } }));

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';
const call = vi.mocked(Call.ByName);
const answer = (name: string) => ({ labels: [], resource: { name } });

beforeEach(() => {
  call.mockReset();
});

describe('what a window asks about the resources it shows', () => {
  it('is one call for each connection in one turn, and each ask has its own answer', async () => {
    call.mockImplementation(((
      _method: string,
      _plugin: string,
      connection: string,
      _page: string,
      asks: ReadonlyArray<{ readonly key: string }>,
    ) =>
      Promise.resolve(
        asks.map(({ key }) => answer(`${connection}/${key}`)),
      )) as unknown as typeof Call.ByName);
    const rows = Array.from({ length: 35 }, (_, at) =>
      askShown('owner', 'west', `key-${String(at)}`, at + 1, []),
    );
    const other = askShown('owner', 'east', 'key-0', 36, [{ label: 'app' }], ['phase']);

    await expect(Promise.all(rows)).resolves.toEqual(
      Array.from({ length: 35 }, (_, at) => answer(`west/key-${String(at)}`)),
    );
    await expect(other).resolves.toEqual(answer('east/key-0'));
    expect(
      call.mock.calls.map(([method, plugin, connection, , asks]) => [
        method,
        plugin,
        connection,
        (asks as readonly unknown[]).length,
      ]),
    ).toEqual([
      [`${service}.ShownResource`, 'owner', 'west', 35],
      [`${service}.ShownResource`, 'owner', 'east', 1],
    ]);
    expect(call.mock.calls[1]?.[4]).toEqual([
      { key: 'key-0', number: 36, tests: [{ label: 'app' }], facts: ['phase'] },
    ]);
  });

  it('fails the ask the host did not answer, and every ask of a call that failed', async () => {
    call.mockImplementationOnce((() =>
      Promise.resolve([answer('a'), null])) as unknown as typeof Call.ByName);
    const kept = askShown('owner', 'west', 'a', 1, []);
    const refused = askShown('owner', 'west', 'b', 2, []);
    await expect(kept).resolves.toEqual(answer('a'));
    await expect(refused).rejects.toThrow('as many resources as it may');

    call.mockImplementationOnce((() =>
      Promise.reject(new Error('away'))) as unknown as typeof Call.ByName);
    await expect(
      Promise.allSettled([
        askShown('owner', 'west', 'a', 3, []),
        askShown('owner', 'west', 'b', 4, []),
      ]),
    ).resolves.toMatchObject([{ status: 'rejected' }, { status: 'rejected' }]);
  });

  it('releases what one turn lets go in one call, and more than the host takes in several', async () => {
    call.mockImplementation((() => Promise.resolve()) as unknown as typeof Call.ByName);
    await Promise.all(
      Array.from({ length: 300 }, (_, at) =>
        releaseShown('owner', 'west', `key-${String(at)}`, at + 1),
      ),
    );
    expect(
      call.mock.calls.map(([method, , , , asks]) => [method, (asks as readonly unknown[]).length]),
    ).toEqual([
      [`${service}.ShownRelease`, 256],
      [`${service}.ShownRelease`, 44],
    ]);
  });
});
