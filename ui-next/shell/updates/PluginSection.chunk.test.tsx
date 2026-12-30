import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../palette/testing';
import { createUpdates } from './store';
import { fakeHost, gadgetUpdate } from './testing';
import { UpdatesDialog } from './UpdatesDialog';

// The plugins' part of the dialog is a chunk of its own. Here it cannot be loaded.
vi.mock('./PluginSection', () => {
  throw new Error('the chunk could not be loaded');
});

beforeAll(installDialog);
afterEach(cleanup);

describe('the Software update dialog without the chunk of its plugins’ part', () => {
  // A failed chunk stays failed in the window that asked for it, so only a new window can show the part.
  it('offers to reload the window, which can show it', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [gadgetUpdate] };
    const updates = createUpdates(host.client);
    updates.attach({ main: true });
    updates.request();
    const reload = vi.fn();
    render(<UpdatesDialog updates={updates} onReview={() => undefined} reload={reload} />);
    const user = userEvent.setup();

    expect(
      await screen.findByText(
        'The plugin updates could not be shown. Reload the window to try again.',
      ),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Reload window' }));

    expect(reload).toHaveBeenCalledOnce();
  });
});
