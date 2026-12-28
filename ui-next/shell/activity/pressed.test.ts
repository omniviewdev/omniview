import { expect, it, vi } from 'vitest';
import { followPresses, type PressedRuns } from './pressed';

const settled = async () => {
  await Promise.resolve();
  await Promise.resolve();
};

it('opens what was pressed before the window was there, and each press after', async () => {
  const answers: Array<Awaited<ReturnType<PressedRuns['take']>>> = [{ open: true, run: 'a' }];
  let press = () => undefined as void;
  const stopped = vi.fn();
  const opened: Array<string | undefined> = [];
  const stop = followPresses(
    {
      take: async () => answers.shift() ?? { open: false },
      subscribe: (listener) => {
        press = listener;
        return stopped;
      },
    },
    (run) => opened.push(run),
  );
  await settled();
  expect(opened).toEqual(['a']);

  press();
  await settled();
  expect(opened).toEqual(['a']);

  answers.push({ open: true, run: 'b' }, { open: true });
  press();
  press();
  await settled();
  expect(opened).toEqual(['a', 'b', undefined]);

  answers.push({ open: true, run: 'late' });
  press();
  stop();
  await settled();
  expect(opened).toEqual(['a', 'b', undefined, 'late']);
  expect(stopped).toHaveBeenCalledOnce();
});

it('opens nothing where the host does not answer', async () => {
  const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  const open = vi.fn();
  followPresses(
    { take: async () => Promise.reject(new Error('no')), subscribe: () => vi.fn() },
    open,
  );
  await settled();
  expect(open).not.toHaveBeenCalled();
  expect(warn).toHaveBeenCalledOnce();
  warn.mockRestore();
});
