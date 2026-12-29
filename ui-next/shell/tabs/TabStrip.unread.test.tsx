import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, it, vi } from 'vitest';
import { boot } from '../core/tabs/testing';
import { Shell } from '../Shell';

// The list of all tabs is a part of its own that is read when it is wanted. A window that is offline then cannot read it.

const window_ = vi.hoisted(() => ({ offline: true }));
vi.mock('./AllTabs', () => ({
  get default() {
    if (window_.offline) {
      throw new TypeError('Failed to fetch dynamically imported module');
    }

    return () => <p>the list of all tabs</p>;
  },
}));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

it('says that the list of all tabs could not load, keeps the window, and reads it again on Retry', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  const h = boot({ home: false });
  h.openAll(['alpha', 'beta']);
  render(
    <Shell
      registration={{ plugin: { name: 'Cloud' } }}
      tabs={h.store}
      renderPage={({ id }) => <p>{`page of ${id}`}</p>}
      empty={<p>Nothing open</p>}
      onNewTab={undefined}
    />,
  );
  const user = userEvent.setup();

  const retry = await screen.findByRole('button', {
    name: 'Couldn’t load the list of all tabs. Retry',
  });
  expect(screen.getAllByRole('tab')).toHaveLength(2);
  expect(screen.getByRole('tabpanel')).toHaveTextContent('page of');

  window_.offline = false;
  await user.click(retry);

  expect(await screen.findByText('the list of all tabs')).toBeInTheDocument();
  expect(retry).not.toBeInTheDocument();
});
