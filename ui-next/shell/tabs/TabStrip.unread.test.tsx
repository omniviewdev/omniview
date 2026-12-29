import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { makeNotices } from '../core/notices/testing';
import { boot } from '../core/tabs/testing';
import { createNoticesAnnouncer } from '../notices/host';
import { Shell } from '../Shell';

// The list of all tabs is a part of its own that is read when it is wanted. A window that is offline then cannot read it. What a browser does with the real chunk is not seen here.

const window_ = vi.hoisted(() => ({ offline: true, reads: 0 }));
vi.mock('../stripLists', () => ({
  get AllTabs() {
    window_.reads += 1;
    if (window_.offline) {
      throw new TypeError('Failed to fetch dynamically imported module');
    }

    return () => (
      <span data-all-tabs="">
        <button type="button">All tabs</button>
      </span>
    );
  },
}));

/** jsdom lays nothing out: the strip is told how wide its faces are beside the room it has. */
function faces(width: number): void {
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(width);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(100);
}

beforeEach(() => {
  window_.offline = true;
  window_.reads = 0;
  vi.spyOn(console, 'warn').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function mount() {
  const h = boot({ home: false });
  h.openAll(['alpha', 'beta']);
  const announcer = createNoticesAnnouncer();
  render(
    <Shell
      registration={{ plugin: { name: 'Cloud' } }}
      tabs={h.store}
      renderPage={({ id }) => <p>{`page of ${id}`}</p>}
      empty={<p>Nothing open</p>}
      onNewTab={undefined}
      notices={{ store: makeNotices().store, announcer }}
    />,
  );
  return { said: () => announcer.polite.getSnapshot().text };
}

const unread = { name: 'Couldn’t load the list of all tabs. Retry' };

it('keeps the window and the keyboard on Retry, says a second failure, and hands the keyboard to the list once it is read', async () => {
  faces(500);
  const { said } = mount();
  const user = userEvent.setup();
  const retry = await screen.findByRole('button', unread);
  expect(screen.getAllByRole('tab')).toHaveLength(2);
  expect(screen.getByRole('tabpanel')).toHaveTextContent('page of');

  await user.click(retry);
  await waitFor(() => {
    expect(said()).toBe('Still couldn’t load the list of all tabs.');
  });
  expect(retry).toHaveFocus();

  window_.offline = false;
  await user.keyboard('{Enter}');

  await waitFor(() => {
    expect(screen.getByRole('button', { name: 'All tabs' })).toHaveFocus();
  });
  expect(screen.queryByRole('button', unread)).toBeNull();
});

it('warns of nothing where every tab is in view', async () => {
  faces(100);
  mount();

  await waitFor(() => {
    expect(window_.reads).toBeGreaterThan(0);
  });
  await Promise.resolve();
  expect(screen.queryByRole('button', unread)).toBeNull();
});
