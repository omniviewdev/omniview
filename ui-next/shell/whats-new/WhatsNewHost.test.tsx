import { render, waitFor } from '@testing-library/react';
import type { ComponentProps } from 'react';
import { beforeEach, expect, it, vi } from 'vitest';
import { SettingsService } from '@omniviewdev/runtime/api';
import { keepSeenIn, readSeen, writeSeen } from './seen';
import { readNewsSetting } from './setting';
import { WhatsNewHost } from './WhatsNewHost';

type Props = ComponentProps<typeof WhatsNewHost>;
type Snapshot = { readonly main?: boolean; readonly status?: { readonly version: string } };

/** The updates of a window, which come to know the version after its first frame. */
const world = (first: Snapshot) => {
  let snapshot = first;
  const heard = new Set<() => void>();
  return {
    set: (next: Snapshot) => {
      snapshot = next;
      for (const one of heard) {
        one();
      }
    },
    updates: {
      subscribe: (listener: () => void) => {
        heard.add(listener);
        return () => heard.delete(listener);
      },
      getSnapshot: () => snapshot,
    } as unknown as Props['updates'],
  };
};
const notices = {
  notify: vi.fn(),
  remove: vi.fn(),
  getSnapshot: () => ({ active: [], recent: [] }),
} as unknown as Props['notices'];
const answer = (value: unknown) =>
  ({ categories: { general: { settings: { whats_new: { value } } } } }) as unknown as Awaited<
    ReturnType<typeof SettingsService.GetSnapshot>
  >;

beforeEach(() => {
  // No host: the record holds in the window.
  keepSeenIn({ read: async () => undefined, write: async () => undefined });
  keepSeenIn(undefined);
  vi.restoreAllMocks();
});

it('opens the page in the main window once the version is known, and once only', async () => {
  vi.spyOn(SettingsService, 'GetSnapshot').mockResolvedValue(answer('large'));
  void writeSeen({ version: '0.36.0', done: [] });
  const open = vi.fn(() => true);
  const { updates, set } = world({});
  const host = (more: Partial<Props> = {}) => (
    <WhatsNewHost updates={updates} notices={notices} hasRunBefore open={open} {...more} />
  );
  const { rerender } = render(host());
  set({ main: true, status: { version: '0.37.0' } });
  await waitFor(() => {
    expect(open).toHaveBeenCalledOnce();
  });
  rerender(host({ hasRunBefore: false }));
  set({ main: true, status: { version: '0.37.0' } });
  await new Promise((done) => setTimeout(done, 20));
  expect(open).toHaveBeenCalledOnce();
  expect(readSeen()?.version).toBe('0.37.0');
});

it('does not take the window from a person who is at work in it', async () => {
  vi.spyOn(SettingsService, 'GetSnapshot').mockResolvedValue(answer('always'));
  void writeSeen({ version: '0.36.0', done: [] });
  const open = vi.fn(() => true);
  const notify = vi.spyOn(notices, 'notify');
  const { updates, set } = world({});
  render(<WhatsNewHost updates={updates} notices={notices} hasRunBefore open={open} />);
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'l' }));
  set({ main: true, status: { version: '0.37.0' } });
  await waitFor(() => {
    expect(notify).toHaveBeenCalledOnce();
  });
  expect(open).not.toHaveBeenCalled();
});

it('tells it in one of two pages that start together', async () => {
  vi.spyOn(SettingsService, 'GetSnapshot').mockResolvedValue(answer('always'));
  let kept: string | undefined = JSON.stringify({ version: '0.36.0', done: [] });
  const slot = {
    read: async () => kept,
    write: async (text: string) => {
      kept = text;
    },
  };
  // The test DOM has no Web Locks: the pages of a browser wait for one another by them.
  let turn: Promise<unknown> = Promise.resolve();
  Object.defineProperty(navigator, 'locks', {
    configurable: true,
    value: { request: async (_: string, run: () => Promise<void>) => (turn = turn.then(run)) },
  });
  const open = vi.fn(() => true);
  const { updates } = world({ main: true, status: { version: '0.37.0' } });
  const host = (
    <WhatsNewHost updates={updates} notices={notices} hasRunBefore slot={slot} open={open} />
  );
  render(host);
  render(host);
  await waitFor(() => {
    expect(open).toHaveBeenCalled();
  });
  await new Promise((done) => setTimeout(done, 20));
  expect(open).toHaveBeenCalledOnce();
  Reflect.deleteProperty(navigator, 'locks');
});

it('tells all the same where the web view refuses its page the locks', async () => {
  vi.spyOn(SettingsService, 'GetSnapshot').mockResolvedValue(answer('always'));
  Object.defineProperty(navigator, 'locks', {
    configurable: true,
    value: { request: async () => Promise.reject(new DOMException('no', 'SecurityError')) },
  });
  void writeSeen({ version: '0.36.0', done: [] });
  const open = vi.fn(() => true);
  const { updates } = world({ main: true, status: { version: '0.37.0' } });
  render(<WhatsNewHost updates={updates} notices={notices} hasRunBefore open={open} />);
  await waitFor(() => {
    expect(open).toHaveBeenCalledOnce();
  });
  Reflect.deleteProperty(navigator, 'locks');
});

it('takes a scroll for work in the window', async () => {
  vi.spyOn(SettingsService, 'GetSnapshot').mockResolvedValue(answer('always'));
  void writeSeen({ version: '0.36.0', done: [] });
  const open = vi.fn(() => true);
  const notify = vi.spyOn(notices, 'notify');
  const { updates, set } = world({});
  render(<WhatsNewHost updates={updates} notices={notices} hasRunBefore open={open} />);
  window.dispatchEvent(new WheelEvent('wheel', { deltaY: 10 }));
  set({ main: true, status: { version: '0.37.0' } });
  await waitFor(() => {
    expect(notify).toHaveBeenCalledOnce();
  });
  expect(open).not.toHaveBeenCalled();
});

it.each([
  ['an empty search that the page focused', 'input', '', '', true],
  ['a field with text', 'input', 'typed', '', false],
  ['a terminal', 'textarea', '', 'xterm-helper-textarea', false],
] as const)('where the keyboard is in %s', async (_, tag, value, name, opens) => {
  vi.spyOn(SettingsService, 'GetSnapshot').mockResolvedValue(answer('always'));
  void writeSeen({ version: '0.36.0', done: [] });
  const field = document.body.appendChild(document.createElement(tag));
  field.className = name;
  field.value = value;
  field.focus();
  const open = vi.fn(() => true);
  const notify = vi.spyOn(notices, 'notify');
  const { updates } = world({ main: true, status: { version: '0.37.0' } });
  render(<WhatsNewHost updates={updates} notices={notices} hasRunBefore open={open} />);
  await waitFor(() => {
    expect(opens ? open : notify).toHaveBeenCalled();
  });
  expect(open).toHaveBeenCalledTimes(opens ? 1 : 0);
  field.remove();
});

it('leaves it to the main window', async () => {
  void writeSeen({ version: '0.36.0', done: [] });
  const { updates } = world({ main: false, status: { version: '0.37.0' } });
  render(
    <WhatsNewHost updates={updates} notices={notices} hasRunBefore open={vi.fn(() => true)} />,
  );
  await new Promise((done) => setTimeout(done, 20));
  expect(readSeen()?.version).toBe('0.36.0');
});

it('asks what the interface before left where the window saved no session', async () => {
  vi.spyOn(SettingsService, 'GetSnapshot').mockResolvedValue(answer('always'));
  const open = vi.fn(() => true);
  const { updates } = world({ main: true, status: { version: '0.37.0' } });
  render(
    <WhatsNewHost
      updates={updates}
      notices={notices}
      hasRunBefore={false}
      ranOldInterface={async () => true}
      open={open}
    />,
  );
  await waitFor(() => {
    expect(open).toHaveBeenCalledOnce();
  });
});

it('reads the choice of the person, and says when it cannot', async () => {
  const read = vi.spyOn(SettingsService, 'GetSnapshot');
  for (const [value, setting] of [
    ['always', 'always'],
    ['never', 'never'],
    ['large', 'large'],
    [undefined, 'large'],
  ] as const) {
    read.mockResolvedValueOnce(answer(value));
    expect(await readNewsSetting()).toBe(setting);
  }

  vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  read.mockRejectedValueOnce(new Error('starting'));
  expect(await readNewsSetting()).toBeUndefined();
});
