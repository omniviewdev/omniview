import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../palette/testing';
import { createUpdates } from './store';
import { available, fakeHost, gadgetUpdate, wireStatus, type FakeHost } from './testing';
import type { PluginUpdate } from './types';
import { UpdatesDialog } from './UpdatesDialog';

beforeAll(installDialog);
afterEach(cleanup);

const onReview = vi.fn<(update: PluginUpdate) => void>();

async function mount(host: FakeHost) {
  const updates = createUpdates(host.client);
  updates.attach({ main: true });
  updates.request();
  render(<UpdatesDialog updates={updates} onReview={onReview} />);
  await screen.findByText(/Omniview 1\.0\.0|1\.0\.0 →/);
  return { updates, user: userEvent.setup() };
}

const button = (name: string, where?: 'footer') => (where === undefined ? screen : within(screen.getByRole('group'))).getByRole('button', { name });

describe('the Software update dialog', () => {
  it('says the app is up to date, with its channel and when it was checked', async () => {
    const host = fakeHost(wireStatus({ channel: 'feature-ui-next' }));
    const { user } = await mount(host);
    expect(screen.getByRole('dialog', { name: 'Software update' })).toBeInTheDocument();
    expect(screen.getByText('Omniview is up to date.')).toBeInTheDocument();
    expect(screen.getByText('Omniview 1.0.0 · ui-next')).toBeInTheDocument();
    expect(screen.getByText(/^Last checked /)).toBeInTheDocument();
    await user.click(button('Check for updates'));
    expect(host.client.check).toHaveBeenCalledOnce();
  });

  it('lists what is new, twelve at first, and offers the download', async () => {
    const changes = Array.from({ length: 14 }, (_, index) => ({ sha: `sha${index}`, subject: `<b>change ${index}</b>` }));
    const host = fakeHost(available({ changes, changesPartial: true, compareUrl: 'https://example.test/compare', releaseUrl: 'https://example.test/release', size: 1024 * 1024 }));
    const { user } = await mount(host);
    const list = screen.getByRole('region', { name: 'What’s new' });
    expect(within(list).getAllByRole('listitem')).toHaveLength(12);
    expect(within(list).getByText('<b>change 0</b>')).toBeInTheDocument();
    expect(within(list).getByText('Older changes are on the compare page.')).toBeInTheDocument();
    await user.click(button('Show all 14'));
    expect(within(list).getAllByRole('listitem')).toHaveLength(14);
    await user.click(button('Compare on GitHub'));
    await user.click(button('Release notes'));
    expect(host.client.openURL.mock.calls).toEqual([['https://example.test/compare'], ['https://example.test/release']]);
    await user.click(button('Download'));
    expect(host.client.download).toHaveBeenCalledOnce();
    expect(button('Later')).toBeInTheDocument();
  });

  it('lists first what a person can notice, and everything on Show all', async () => {
    const changes = ['feat: a', 'chore(deps)!: b', 'fix(ui): c', 'docs: d', 'plain e'].map((subject) => ({ sha: subject, subject }));
    const { user } = await mount(fakeHost(available({ changes })));
    const listed = () => within(screen.getByRole('region', { name: 'What’s new' })).getAllByRole('listitem').map((item) => item.textContent);
    expect(listed()).toEqual(['feat: a', 'fix(ui): c', 'plain e']);
    expect(screen.getByRole('status')).toHaveTextContent('An update is available.');
    await user.click(button('Show all 5'));
    expect(listed()).toHaveLength(5);
  });

  it('lists the changes as they are when none is one a person can notice', async () => {
    await mount(fakeHost(available({ changes: [{ sha: 'a', subject: 'ci: a' }] })));
    expect(screen.getByRole('listitem')).toHaveTextContent('ci: a');
    expect(screen.queryByRole('button', { name: /^Show all/ })).toBeNull();
  });

  it('shows the download as it goes, and cancels it', async () => {
    const host = fakeHost(available({ state: 'downloading' }));
    const { user } = await mount(host);
    host.emit('wails:updater:download-progress', { written: 512, total: 1024 });
    expect(await screen.findByRole('progressbar', { name: 'Downloading the update' })).toHaveAttribute('aria-valuenow', '50');
    expect(screen.getByText('512 B of 1 KiB · 50%')).toBeInTheDocument();
    expect(button('Restart to update')).toHaveAttribute('aria-disabled', 'true');
    button('Cancel download').focus();
    await user.keyboard('{Enter}');
    expect(host.client.cancel).toHaveBeenCalledOnce();
    act(() => {
      host.changed(available({ state: 'verifying' }));
    });
    expect(button('Close', 'footer')).toHaveFocus();
  });

  it.each([['verifying', 'Verifying the download'], ['installing', 'Preparing the update']])('holds Restart to update while %s', async (state, label) => {
    await mount(fakeHost(available({ state })));
    expect(screen.getByRole('progressbar', { name: label })).toBeInTheDocument();
    expect(button('Restart to update')).toHaveAttribute('aria-disabled', 'true');
    expect(screen.queryByRole('button', { name: /Download|Check/ })).toBeNull();
  });

  it('shows an error over the found update and tries again', async () => {
    const host = fakeHost(available({ state: 'error', error: 'The download was cut off.' }));
    const { user } = await mount(host);
    expect(screen.getByRole('alert')).toHaveTextContent('The download was cut off.');
    expect(screen.getByText('1.0.0 → 1.1.0')).toBeInTheDocument();
    await user.click(button('Try again'));
    expect(host.client.download).toHaveBeenCalledOnce();
    expect(host.client.check).not.toHaveBeenCalled();
  });

  it('says nothing of a last check after a first check that failed', async () => {
    await mount(fakeHost(wireStatus({ state: 'error', error: 'No release.', lastCheckedAt: '' })));
    expect(screen.queryByText(/checked/i)).toBeNull();
  });

  it('says a canceled download was canceled', async () => {
    await mount(fakeHost(available({ state: 'error', canceled: true })));
    expect(screen.getByRole('status')).toHaveTextContent('The download was canceled.');
  });

  it('draws one bar while a check downloads', async () => {
    const host = fakeHost();
    host.client.check.mockImplementationOnce(async () => {
      host.changed(available({ state: 'downloading' }));
      await new Promise(() => undefined);
    });
    const { user } = await mount(host);
    await user.click(button('Check for updates'));
    expect(screen.getAllByRole('progressbar')).toHaveLength(1);
  });

  it('shows the failure of this window over the host’s older one', async () => {
    const host = fakeHost(available({ state: 'ready', error: 'An earlier update was rolled back.' }));
    host.client.restart.mockRejectedValueOnce(new Error('The swap helper did not start.'));
    const { user } = await mount(host);
    await user.click(button('Restart to update'));
    expect(await screen.findByRole('alert')).toHaveTextContent('The swap helper did not start.');
  });

  it('reads the status again after a read that failed', async () => {
    const host = fakeHost();
    host.client.status.mockRejectedValueOnce(new Error('The host did not answer.'));
    const updates = createUpdates(host.client);
    updates.attach({ main: true });
    updates.request();
    render(<UpdatesDialog updates={updates} onReview={onReview} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('The host did not answer.');
    await userEvent.setup().click(button('Try again'));
    expect(await screen.findByText('Omniview is up to date.')).toBeInTheDocument();
  });

  it.each([[true, 'Copied'], [false, 'Couldn’t copy. Select the command and copy it.']])('says whether the command was copied (%s)', async (works, said) => {
    const host = fakeHost(available({ installProblem: 'Another account owns the app.', installation: { manager: 'homebrew', package: 'omniview' } }));
    const { user } = await mount(host);
    // After `userEvent.setup`, which puts a clipboard of its own on the navigator.
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async () => (works ? undefined : Promise.reject(new Error('refused'))) } });
    Object.defineProperty(document, 'execCommand', { configurable: true, value: () => false });
    await user.click(screen.getByRole('button', { name: /Copy/ }));
    expect(await screen.findByText(said)).toBeInTheDocument();
  });

  it('tries an error with nothing found by checking again', async () => {
    const host = fakeHost(wireStatus({ state: 'error', error: 'The feed could not be read.' }));
    const { user } = await mount(host);
    await user.click(button('Try again'));
    expect(host.client.check).toHaveBeenCalledOnce();
  });

  it('offers the installer and the Homebrew command when the app cannot replace itself', async () => {
    const host = fakeHost(available({ installProblem: 'The app is owned by another account.', installerUrl: 'https://example.test/app.dmg', installation: { manager: 'homebrew', package: 'omniview' } }));
    const { user } = await mount(host);
    expect(screen.getByText('The app is owned by another account.')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Homebrew command' })).toHaveValue('brew upgrade --cask omniviewdev/tap/omniview');
    await user.click(button('Download installer'));
    expect(host.client.openURL).toHaveBeenCalledWith('https://example.test/app.dmg');
    expect(screen.queryByRole('button', { name: 'Download' })).toBeNull();
  });

  it('says updating a Homebrew copy here is fine', async () => {
    await mount(fakeHost(wireStatus({ installation: { manager: 'homebrew', package: 'omniview' } })));
    expect(screen.getByText('Homebrew installed this copy. Updating here is fine.')).toBeInTheDocument();
  });

  it('says why a build does not update', async () => {
    await mount(fakeHost(wireStatus({ state: 'unconfigured', unsupportedReason: 'The server manages updates.' })));
    expect(screen.getByText('The server manages updates.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Check for updates' })).toBeNull();
  });

  it('lists the work a restart ends before restarting, then holds everything', async () => {
    const host = fakeHost(available({ state: 'ready' }));
    host.held.work = [{ kind: 'terminal', description: 'A shell in north' }];
    const { user } = await mount(host);
    await user.click(button('Restart to update'));
    expect(await screen.findByText('A shell in north')).toBeInTheDocument();
    expect(screen.queryByText('1.0.0 → 1.1.0')).toBeNull();
    expect(host.client.restart).not.toHaveBeenCalled();
    await user.click(button('Restart anyway'));
    expect(host.client.restart).toHaveBeenCalledExactlyOnceWith(true);
    expect(screen.getAllByRole('status').map((line) => line.textContent)).toContain('Restarting…');
    expect(button('Restarting…')).toHaveAttribute('aria-disabled', 'true');
  });

  it('still offers the restart of a staged update when a later attempt failed', async () => {
    await mount(fakeHost(available({ state: 'ready', error: 'The feed could not be read.' })));
    expect(screen.getByRole('alert')).toHaveTextContent('The feed could not be read.');
    expect(button('Restart to update')).toBeInTheDocument();
  });

  it('lists plugin updates for review, what was updated and what failed', async () => {
    const host = fakeHost();
    host.held.plugins = {
      available: [gadgetUpdate],
      applied: [{ pluginID: 'sprocket', name: 'Sprocket', fromVersion: '1.0.0', version: '1.0.1' }],
      failed: [{ pluginID: 'cog', name: 'Cog', message: 'The signature did not match.' }],
    };
    const { updates, user } = await mount(host);
    await updates.check();
    const section = await screen.findByRole('region', { name: 'Plugins' });
    expect(section).toHaveTextContent('Gadget 1.0.0 → 1.2.0');
    expect(section).toHaveTextContent('Updated automatically');
    expect(section).toHaveTextContent('The signature did not match.');
    await user.click(within(section).getByRole('button', { name: /Review update/ }));
    expect(onReview).toHaveBeenCalledExactlyOnceWith(gadgetUpdate);
  });

  it('updates every listed plugin with one press, each with the release that was shown, and says which was not', async () => {
    const host = fakeHost();
    const cog = { ...gadgetUpdate, pluginID: 'cog', name: 'Cog', release: { version: '1.2.0', previousRevision: 'r2' } };
    host.held.plugins = { available: [cog, gadgetUpdate] };
    host.client.install.mockImplementationOnce(async () => Promise.reject(new Error('a signed address that is not to be shown')));
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { updates, user } = await mount(host);
    await updates.check();
    const section = await screen.findByRole('region', { name: 'Plugins' });
    expect(section).toHaveTextContent('A plugin may run code: update only plugins you trust.');
    expect(host.client.install).not.toHaveBeenCalled();

    host.client.pluginUpdates.mockImplementation(async () => ({ available: [cog] }));
    await user.click(within(section).getByRole('button', { name: 'Update 2 plugins' }));

    expect(host.client.install.mock.calls).toEqual([['cog', cog.release], ['gadget', gadgetUpdate.release]]);
    await vi.waitFor(() => expect(section).toHaveTextContent('Cog was not updated.'));
    expect(section).not.toHaveTextContent('signed address');
    expect(section).not.toHaveTextContent('Gadget');
    expect(warned).toHaveBeenCalledExactlyOnceWith('[updates] a plugin was not updated', new Error('a signed address that is not to be shown'));
    warned.mockRestore();
  });

  it('offers no step for all where one plugin has an update', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [gadgetUpdate] };
    const { updates } = await mount(host);
    await updates.check();
    const section = await screen.findByRole('region', { name: 'Plugins' });
    expect(within(section).queryByRole('button', { name: /^Update \d/ })).toBeNull();
  });

  it('says what stands in the way of a release, with nothing to press', async () => {
    const host = fakeHost();
    host.held.plugins.blocked = [{ pluginID: 'cog', name: 'Cog', version: '2.0.0', message: '2.0.0 has no build for this computer.' }];
    const { updates } = await mount(host);
    await updates.check();
    const section = await screen.findByRole('region', { name: 'Plugins' });
    expect(section).toHaveTextContent('Cog: 2.0.0 has no build for this computer.');
    expect(within(section).queryByRole('button')).not.toBeInTheDocument();
    expect(within(section).queryByRole('alert')).not.toBeInTheDocument();
  });
});
