import type { ReactNode } from 'react';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PageSlotContext } from '../settings/view/slots';
import { createHostSlots } from '../settings/view/coreSlots';
import { UpdatesContext } from './context';
import { createUpdates } from './store';
import { available, fakeHost } from './testing';

afterEach(cleanup);

const slot = (host: ReturnType<typeof fakeHost>): ReactNode => createHostSlots(undefined, undefined, host.client).group('general/updates')!.render({} as PageSlotContext);

describe('the updates group of Settings', () => {
  it('says where the app stands and asks the main window to check, from the Settings window', async () => {
    const host = fakeHost(available());
    render(slot(host));
    expect(await screen.findByText('Omniview 1.1.0 is available.')).toBeInTheDocument();
    expect(screen.getByText('Omniview 1.0.0 · Stable')).toBeInTheDocument();
    expect(screen.getByText(/^Last checked /)).toBeInTheDocument();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Check for updates…' }));
    expect(host.client.showUpdates).toHaveBeenCalledExactlyOnceWith(true);
  });

  it('closes the sheet and opens the dialog in the same window', async () => {
    const host = fakeHost();
    let sheet = true;
    const updates = createUpdates(host.client, { modalOpen: () => sheet });
    updates.attach({ main: true });
    const leave = vi.fn(() => {
      sheet = false;
    });
    render(<UpdatesContext value={{ updates, leave }}>{slot(host)}</UpdatesContext>);
    await userEvent.setup().click(screen.getByRole('button', { name: 'Check for updates…' }));
    expect(leave).toHaveBeenCalledOnce();
    expect(updates.getSnapshot().open).toBe(true);
    expect(host.client.showUpdates).not.toHaveBeenCalled();
  });
});
