import { expect, it, vi } from 'vitest';
import { createViewFiles } from './viewFiles';

const listing = (revision: number) => ({ revision, views: [], refused: [], pending: [] });

it('reads at once, again after a change, and keeps the newer of two answers', async () => {
  const asked: Array<{ answer: (value: ReturnType<typeof listing>) => void; refuse: (reason: Error) => void }> = [];
  let changed = () => undefined as void;
  const files = createViewFiles({
    list: async () => new Promise((answer, refuse) => {
      asked.push({ answer, refuse });
    }),
    subscribe: (heard) => {
      changed = heard;
    },
  });
  const heard = vi.fn();
  files.subscribe(heard);
  expect(asked).toHaveLength(2); // At creation, and for a reader that found nothing held.
  asked[1]?.answer(listing(1));
  await vi.waitFor(() => {
    expect(files.getSnapshot()?.revision).toBe(1);
  });

  changed();
  changed();
  // Both reads are under way before either is answered, the later one first.
  await new Promise((done) => {
    setTimeout(done);
  });
  asked[3]?.answer(listing(3));
  asked[2]?.answer(listing(2));
  await vi.waitFor(() => {
    expect(files.getSnapshot()?.revision).toBe(3);
  });
  expect(files.getSnapshot()?.revision).toBe(3);
  // The first answer, the change, and the newer answer: the older one, late, told nothing.
  expect(heard).toHaveBeenCalledTimes(3);
});

it('holds no view where the host could not be read, so that no page waits, and takes the next answer', async () => {
  const answers: Array<Promise<ReturnType<typeof listing>>> = [Promise.reject(new Error('no')), Promise.resolve(listing(0))];
  const files = createViewFiles({ list: async () => answers.shift() ?? listing(0), subscribe: () => undefined });
  await vi.waitFor(() => {
    expect(files.getSnapshot()?.views).toEqual([]);
  });

  files.subscribe(() => undefined);
  await vi.waitFor(() => {
    expect(files.getSnapshot()?.revision).toBe(0);
  });
});

it('marks what it holds as out of date from a change until the answer is in', async () => {
  let answer = (_: ReturnType<typeof listing>) => undefined as void;
  let changed = () => undefined as void;
  const files = createViewFiles({
    list: async () => new Promise((done) => {
      answer = done;
    }),
    subscribe: (heard) => {
      changed = heard;
    },
  });
  await new Promise((done) => {
    setTimeout(done);
  });
  answer(listing(1));
  await vi.waitFor(() => {
    expect(files.getSnapshot()?.revision).toBe(1);
  });

  changed();
  expect(files.getSnapshot()?.stale).toBe(true);
  await new Promise((done) => {
    setTimeout(done);
  });
  answer(listing(1));
  await vi.waitFor(() => {
    expect(files.getSnapshot()?.stale).toBeUndefined();
  });
});
