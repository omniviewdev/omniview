import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { StaticShell, staticTabs } from '../testing';
import { staticPanel, type StaticSession } from './testing';

// The list of all sessions is read when it is wanted, as the list of all tabs is (`TabStrip.unread.test.tsx`).

const window_ = vi.hoisted(() => ({ offline: true }));
vi.mock('../stripLists', () => ({
  get AllSessions() {
    if (window_.offline) {
      throw new TypeError('Failed to fetch dynamically imported module');
    }

    return ({ label }: { readonly label: string }) => (
      <span data-all-tabs="">
        <button type="button">{`All ${label} sessions`}</button>
      </span>
    );
  },
}));

const session = (title: string, extra: Partial<StaticSession> = {}): StaticSession => ({
  tool: 'terminal',
  title,
  state: 'running',
  ...extra,
});

beforeEach(() => {
  // jsdom lays nothing out: the strip is told how wide its faces are beside the room it has.
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(500);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(100);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

it('keeps the panel where the list of all sessions cannot be read, and reads it at Retry', async () => {
  const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  render(
    <StaticShell
      registration={{ plugin: { name: 'Acme' } }}
      tabs={staticTabs([])}
      panel={staticPanel({
        tools: [{ id: 'terminal', label: 'Terminal', icon: 'terminal' }],
        open: true,
        sessions: [session('orders'), session('payments')],
      })}
    />,
  );
  const retry = await screen.findByRole('button', {
    name: 'Couldn’t load the list of all Terminal sessions. Retry',
  });
  expect(screen.getByRole('tab', { name: 'orders' })).toBeInTheDocument();
  expect(warn).toHaveBeenCalledWith(
    '[tabs] the list of all Terminal sessions could not be read',
    expect.any(Error),
  );

  window_.offline = false;
  await userEvent.setup().click(retry);
  await waitFor(() => {
    expect(screen.getByRole('button', { name: 'All Terminal sessions' })).toHaveFocus();
  });
});
