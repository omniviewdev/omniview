import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createFolderPicker } from './folderPicker';

// A page's `settings.pickFolder`, over a host that answers when the test says: when a dialog is asked for, and what the page hears.

let press = 1;
let acting: boolean | undefined = true;
let front = true;
const answers: Array<{
  readonly resolve: (value: string) => void;
  readonly reject: (error: unknown) => void;
}> = [];
const pick = vi.fn(
  async (_plugin: string, _setting: string) =>
    new Promise<string>((resolve, reject) => {
      answers.push({ resolve, reject });
    }),
);
const picker = () =>
  createFolderPicker({
    pick,
    userActivation: () => acting,
    lastPress: () => press,
    focused: () => front,
  });

beforeEach(() => {
  press = 1;
  acting = true;
  front = true;
  answers.length = 0;
  pick.mockClear();
  vi.spyOn(console, 'warn').mockImplementation(() => undefined);
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe('a page that asks for a folder', () => {
  it.each([
    ['added', 'added'],
    ['saved', 'saved'],
    ['busy', 'busy'],
    ['there', 'there'],
    ['cancelled', 'cancelled'],
    ['failed', 'failed'],
    ['unavailable', 'unavailable'],
    ['/Users/ada/secret', 'failed'],
    ['', 'failed'],
  ])('hears of the answer %j as %j, and no other word', async (word, heard) => {
    const answer = picker()('acme', 'folders');
    answers[0]?.resolve(word);
    expect(await answer).toBe(heard);
    expect(pick).toHaveBeenCalledExactlyOnceWith('acme', 'folders');
  });

  it('hears that it failed when the host refuses the call', async () => {
    const answer = picker()('acme', 'folders');
    answers[0]?.reject(new Error('at /Users/ada'));
    expect(await answer).toBe('failed');
  });

  it.each([false, undefined])(
    'opens nothing without a press (the engine says %j)',
    async (says) => {
      acting = says;
      expect(await picker()('acme', 'folders')).toBe('failed');
      expect(pick).not.toHaveBeenCalled();
    },
  );

  it('opens nothing from a window that is not in front', async () => {
    front = false;
    expect(await picker()('acme', 'folders')).toBe('failed');
    expect(pick).not.toHaveBeenCalled();
  });

  it('opens one dialog for a press: a page that is refused a folder does not ask again by itself', async () => {
    const ask = picker();
    const first = ask('acme', 'folders');
    answers[0]?.resolve('cancelled');
    expect(await first).toBe('cancelled');
    expect(await ask('acme', 'folders')).toBe('failed');
    expect(pick).toHaveBeenCalledTimes(1);
    press = 2;
    const next = ask('acme', 'folders');
    answers[1]?.resolve('added');
    expect(await next).toBe('added');
  });

  it('has one dialog open: a second press for it waits for the same answer, and one for another is refused', async () => {
    const ask = picker();
    const first = ask('acme', 'folders');
    press = 2;
    const again = ask('acme', 'folders');
    expect(await ask('acme', 'others')).toBe('busy');
    expect(await ask('other', 'folders')).toBe('busy');
    answers[0]?.resolve('added');
    expect(await Promise.all([first, again])).toEqual(['added', 'added']);
    expect(pick).toHaveBeenCalledTimes(1);
  });
});
