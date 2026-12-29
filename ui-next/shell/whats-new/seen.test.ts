import { beforeEach, expect, it, vi } from 'vitest';
import { movedOn } from './arrival';
import { changeSeen, keepSeenIn, loadSeen, readSeen, subscribeSeen, writeSeen } from './seen';

const slot = (kept?: string) => {
  const host = {
    kept,
    read: async () => host.kept,
    write: async (text: string) => {
      host.kept = text;
    },
  };
  keepSeenIn(host);
  return host;
};

let host = slot();
beforeEach(() => {
  host = slot();
});

it.each(['{', 'null', '[]', '5', '"x"', '{"version":7}', '{"version":{"v":2}}'])(
  'takes %s for nothing kept',
  async (kept) => {
    host.kept = kept;
    expect(await loadSeen()).toBeUndefined();
  },
);

it('keeps what it can read of a record', async () => {
  host.kept = '{"version":"0.37.0","from":3,"done":[1,"a",null]}';
  expect(await loadSeen()).toEqual({ version: '0.37.0', done: ['a'] });
});

it('answers the same object until something changes, and says so', async () => {
  await writeSeen({ version: '0.37.0', done: [] });
  const first = readSeen();
  expect(await loadSeen()).toBe(first);
  const heard = vi.fn();
  const stop = subscribeSeen(heard);
  await writeSeen({ version: '0.37.0', done: ['a'] });
  expect(heard).toHaveBeenCalledTimes(1);
  stop();
  await writeSeen({ version: '0.37.0', done: [] });
  expect(heard).toHaveBeenCalledTimes(1);
});

it('says when the host did not keep it, and holds it until the window closes', async () => {
  vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  vi.spyOn(host, 'write').mockRejectedValueOnce(new Error('full'));
  expect(await writeSeen({ version: '0.37.0', done: ['a'] })).toBe(false);
  expect(readSeen()?.done).toEqual(['a']);
});

it('makes a tick to what the host holds by then, so that another window keeps its own', async () => {
  await writeSeen({ version: '0.38.0', done: [] });
  host.kept = JSON.stringify({ version: '0.38.0', done: ['a'] });
  await changeSeen((seen) => ({ ...seen, done: [...seen.done, 'b'] }));
  expect(JSON.parse(host.kept ?? '{}')).toEqual({ version: '0.38.0', done: ['a', 'b'] });
  expect(readSeen()?.done).toEqual(['a', 'b']);
});

it('moves on to a version once, and not to one that was told before', () => {
  const first = movedOn({ version: '0.37.0', done: ['a'] }, '0.38.0');
  expect(first).toEqual({
    version: '0.38.0',
    from: '0.37.0',
    newest: '0.37.0',
    untold: true,
    done: ['a'],
  });
  expect(movedOn(first, '0.38.0')).toBe(first);
  const back = movedOn({ version: '0.38.0', newest: '0.38.0', done: [] }, '0.37.0');
  expect(back?.untold).toBeUndefined();
  expect(movedOn(back, '0.38.0')?.untold).toBeUndefined();
  expect(movedOn(back, '0.38.1')).toMatchObject({ from: '0.38.0', untold: true });
});

it('takes the steps along, however large the update, and also on a way back', () => {
  const minor = { version: '0.38.0', newest: '0.38.0', toDo: ['login'], done: [] };
  for (const version of ['0.38.1', '0.39.0', '0.37.0', '0.39.0-rc.1']) {
    expect(movedOn(minor, version)?.toDo).toEqual(['login']);
  }
});

it('remembers what a way back came from until its steps are said', () => {
  const first = movedOn(
    { version: '0.39.0', from: '0.38.0', newest: '0.39.0', done: [] },
    '0.38.2',
  );
  expect(first?.back).toEqual(['0.39.0', '0.38.0']);
  // 0.38.2 was closed before it said what it asks for.
  expect(movedOn(first, '0.38.1')?.back).toEqual(['0.39.0', '0.38.0']);
});
