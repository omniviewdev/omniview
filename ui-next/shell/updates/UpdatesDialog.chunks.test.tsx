import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../palette/testing';
import { createUpdates } from './store';
import { fakeHost, gadgetUpdate } from './testing';
import { UpdatesDialog } from './UpdatesDialog';

// The pass of "Update all" is a chunk of its own, loaded at the press. Here it cannot be loaded.
vi.mock('./updateEach', () => {
  throw new Error('the chunk could not be loaded');
});

beforeAll(installDialog);
afterEach(cleanup);

describe('the Software update dialog without the chunk of the pass', () => {
  it('says that the update could not start, and reloads the window on request', async () => {
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const host = fakeHost();
    host.held.plugins = {
      available: [{ ...gadgetUpdate, pluginID: 'cog', name: 'Cog' }, gadgetUpdate],
    };
    const updates = createUpdates(host.client);
    updates.attach({ main: true });
    updates.request();
    const reload = vi.fn();
    render(<UpdatesDialog updates={updates} onReview={() => undefined} reload={reload} />);
    await updates.check();
    const user = userEvent.setup();
    const section = await screen.findByRole('region', { name: 'Plugins' });

    await user.click(within(section).getByRole('button', { name: 'Update 2 plugins' }));

    expect(await within(section).findByRole('alert')).toHaveTextContent(
      'The update could not start. Reload the window to try again.',
    );
    expect(within(section).getByRole('button', { name: 'Update 2 plugins' })).not.toHaveAttribute(
      'aria-busy',
      'true',
    );
    expect(
      within(section).getAllByRole('button', { name: /Review update/ })[0],
    ).not.toHaveAttribute('aria-disabled', 'true');
    await user.click(within(section).getByRole('button', { name: 'Reload window' }));
    expect(reload).toHaveBeenCalledOnce();
    expect(host.client.install).not.toHaveBeenCalled();
    warned.mockRestore();
  });
});
