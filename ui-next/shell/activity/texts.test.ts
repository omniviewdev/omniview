import { expect, it, vi } from 'vitest';
import { readTextsOnOpen } from './texts';

it('asks for missing texts each time a list of messages is opened, and at nothing else', () => {
  const store = <T>(first: T) => {
    let state = first;
    const listeners = new Set<() => void>();
    return {
      getSnapshot: () => state,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      set: (next: T) => {
        state = next;
        listeners.forEach((listener) => {
          listener();
        });
      },
    };
  };

  const bell = store({ open: false });
  const panel = store<{ open: boolean; tool: string | null }>({ open: true, tool: 'logs' });
  const read = vi.fn();
  const stop = readTextsOnOpen(bell, panel, read);
  expect(read).not.toHaveBeenCalled();
  bell.set({ open: true });
  bell.set({ open: true });
  expect(read).toHaveBeenCalledTimes(1);
  panel.set({ open: true, tool: 'operations' });
  panel.set({ open: true, tool: 'operations' });
  expect(read).toHaveBeenCalledTimes(2);
  panel.set({ open: false, tool: 'operations' });
  panel.set({ open: true, tool: 'operations' });
  expect(read).toHaveBeenCalledTimes(3);
  stop();
  bell.set({ open: false });
  bell.set({ open: true });
  expect(read).toHaveBeenCalledTimes(3);
});
