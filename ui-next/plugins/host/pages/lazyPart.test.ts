import { expect, it, vi } from 'vitest';
import { componentOf, lazyPart, readAhead } from './lazyPart';

/** A loader as a build writes it: the chunk's own file name, hashed, and, for a chunk that holds more than one module, the member that is this one. */
const built = (source: string, load: () => Promise<unknown>) =>
  Object.assign(load, { toString: () => source });

// WebKit keeps a module that failed for its address: the same address is never requested again, not even after a reload.
it('asks for a chunk that failed under a new address, at the next ask and at each one after', async () => {
  const load = built(
    '()=>fn(()=>import("./Part-Bx1_9.js"),__vite__mapDeps([1]))',
    vi.fn().mockRejectedValue(new TypeError('Importing a module script failed.')),
  );
  const importFrom = vi
    .fn()
    .mockRejectedValueOnce(new Error('still'))
    .mockResolvedValue({ Part: 'here' });
  const ask = lazyPart(load, importFrom);
  await expect(ask()).rejects.toThrow('Importing');
  expect(importFrom).not.toHaveBeenCalled();
  await expect(ask()).rejects.toThrow('still');
  await expect(ask()).resolves.toEqual({ Part: 'here' });
  expect(importFrom.mock.calls).toEqual([['./Part-Bx1_9.js?retry=1'], ['./Part-Bx1_9.js?retry=2']]);
});

it('takes the member of a shared chunk as the loader does', async () => {
  const load = built(
    '()=>fn(()=>import(`./edit-CQ.js`).then(t=>t.e),__vite__mapDeps([2]))',
    vi.fn().mockRejectedValue(new Error('offline')),
  );
  const ask = lazyPart(load, vi.fn().mockResolvedValue({ e: { Edit: 'here' } }));
  await expect(ask()).rejects.toThrow('offline');
  await expect(ask()).resolves.toEqual({ Edit: 'here' });
});

it('asks the loader again where no build wrote an address, and holds what came', async () => {
  const load = built(
    '() => import("/ui-next/Part.tsx")',
    vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValue('here'),
  );
  const importFrom = vi.fn();
  const ask = lazyPart(load, importFrom);
  await expect(ask()).rejects.toThrow('offline');
  await expect(ask()).resolves.toBe('here');
  await expect(ask()).resolves.toBe('here');
  expect(load).toHaveBeenCalledTimes(2);
  expect(importFrom).not.toHaveBeenCalled();
});

it('leaves a part that cannot be loaded to its boundary where nothing is given to stand for it', async () => {
  const load = lazyPart(async () => Promise.reject(new Error('offline')));
  await expect(componentOf(load, () => 'part')()).rejects.toThrow('offline');
  await expect(componentOf(load, () => 'part', 'lost')()).resolves.toEqual({ default: 'lost' });
});

it("reads ahead in the app's own window alone: a browser that is offline would keep the failure", async () => {
  const load = vi.fn().mockRejectedValue(new Error('offline'));
  readAhead([load]);
  expect(load).not.toHaveBeenCalled();

  vi.stubGlobal('webkit', { messageHandlers: { external: { postMessage: () => undefined } } });
  readAhead([load]);
  vi.unstubAllGlobals();
  expect(load).toHaveBeenCalledOnce();
});
