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
  await screen.findAllByText(/^(?:Omniview )?1\.0\.0/);
  return { updates, user: userEvent.setup() };
}

const button = (name: string, where?: 'footer') =>
  (where === undefined ? screen : within(screen.getByRole('group'))).getByRole('button', { name });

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
    const changes = Array.from({ length: 14 }, (_, index) => ({
      sha: `sha${index}`,
      subject: `<b>change ${index}</b>`,
    }));
    const host = fakeHost(
      available({
        changes,
        changesPartial: true,
        compareUrl: 'https://example.test/compare',
        releaseUrl: 'https://example.test/release',
        size: 1024 * 1024,
      }),
    );
    const { user } = await mount(host);
    await screen.findByText('<b>change 0</b>');
    const list = screen.getByRole('region', { name: 'What’s new' });
    expect(within(list).getAllByRole('listitem')).toHaveLength(12);
    expect(within(list).getByText('<b>change 0</b>')).toBeInTheDocument();
    expect(within(list).getByText('Older changes are on the compare page.')).toBeInTheDocument();
    await user.click(button('Show all 14'));
    expect(within(list).getAllByRole('listitem')).toHaveLength(14);
    await user.click(button('Compare on GitHub'));
    await user.click(button('Release notes'));
    expect(host.client.openURL.mock.calls).toEqual([
      ['https://example.test/compare'],
      ['https://example.test/release'],
    ]);
    await user.click(button('Download'));
    expect(host.client.download).toHaveBeenCalledOnce();
    expect(button('Later')).toBeInTheDocument();
  });

  it('names the other channel of a switch, and restarts to switch', async () => {
    const host = fakeHost(
      wireStatus({
        state: 'downloading',
        channel: 'feature-ui-next',
        switchTarget: 'stable',
        availableVersion: '1.1.0',
      }),
    );
    const { user } = await mount(host);
    expect(screen.getByText('Stable channel')).toBeInTheDocument();
    act(() => {
      host.changed(
        wireStatus({
          state: 'ready',
          channel: 'feature-ui-next',
          switchTarget: 'stable',
          availableVersion: '1.1.0',
        }),
      );
    });
    expect(screen.getByText('Stable 1.1.0 is ready. Restart to switch.')).toBeInTheDocument();
    await user.click(button('Restart to switch'));
    expect(host.client.restart).toHaveBeenCalledExactlyOnceWith(false);
  });

  it('lists first what a person can notice, and everything on Show all', async () => {
    const changes = ['feat: a', 'chore(deps)!: b', 'fix(ui): c', 'docs: d', 'plain e'].map(
      (subject) => ({ sha: subject, subject }),
    );
    const { user } = await mount(fakeHost(available({ changes })));
    // The commits are listed once the release notes were asked for and there are none.
    await screen.findByText('feat: a');
    const listed = () =>
      within(screen.getByRole('region', { name: 'What’s new' }))
        .getAllByRole('listitem')
        .map((item) => item.textContent);
    expect(listed()).toEqual(['feat: a', 'fix(ui): c', 'plain e']);
    expect(screen.getByRole('status')).toHaveTextContent('An update is available.');
    await user.click(button('Show all 5'));
    expect(listed()).toHaveLength(5);
  });

  it('lists the changes as they are when none is one a person can notice', async () => {
    await mount(fakeHost(available({ changes: [{ sha: 'a', subject: 'ci: a' }] })));
    expect(await screen.findByRole('listitem')).toHaveTextContent('ci: a');
    expect(screen.queryByRole('button', { name: /^Show all/ })).toBeNull();
  });

  it('shows the download as it goes, and cancels it', async () => {
    const host = fakeHost(available({ state: 'downloading' }));
    const { user } = await mount(host);
    host.emit('wails:updater:download-progress', { written: 512, total: 1024 });
    expect(
      await screen.findByRole('progressbar', { name: 'Downloading the update' }),
    ).toHaveAttribute('aria-valuenow', '50');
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

  it.each([
    ['verifying', 'Verifying the download'],
    ['installing', 'Preparing the update'],
  ])('holds Restart to update while %s', async (state, label) => {
    await mount(fakeHost(available({ state })));
    expect(screen.getByRole('progressbar', { name: label })).toBeInTheDocument();
    expect(button('Restart to update')).toHaveAttribute('aria-disabled', 'true');
    expect(screen.queryByRole('button', { name: /Download|Check/ })).toBeNull();
  });

  it('shows an error over the found update and tries again', async () => {
    const host = fakeHost(available({ state: 'error', error: 'The download was cut off.' }));
    const { user } = await mount(host);
    expect(screen.getByRole('alert')).toHaveTextContent('The download was cut off.');
    expect(screen.getByText('1.1.0')).toBeInTheDocument();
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
    const host = fakeHost(
      available({ state: 'ready', error: 'An earlier update was rolled back.' }),
    );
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

  it.each([
    [true, 'Copied'],
    [false, 'Couldn’t copy. Select the command and copy it.'],
  ])('says whether the command was copied (%s)', async (works, said) => {
    const host = fakeHost(
      available({
        installProblem: 'Another account owns the app.',
        installation: { manager: 'homebrew', package: 'omniview' },
      }),
    );
    const { user } = await mount(host);
    // After `userEvent.setup`, which puts a clipboard of its own on the navigator.
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: async () => (works ? undefined : Promise.reject(new Error('refused'))) },
    });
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
    const host = fakeHost(
      available({
        installProblem: 'The app is owned by another account.',
        installerUrl: 'https://example.test/app.dmg',
        installation: { manager: 'homebrew', package: 'omniview' },
      }),
    );
    const { user } = await mount(host);
    expect(screen.getByText('The app is owned by another account.')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Homebrew command' })).toHaveValue(
      'brew upgrade --cask omniviewdev/tap/omniview',
    );
    await user.click(button('Download installer'));
    expect(host.client.openURL).toHaveBeenCalledWith('https://example.test/app.dmg');
    expect(screen.queryByRole('button', { name: 'Download' })).toBeNull();
  });

  it('says updating a Homebrew copy here is fine', async () => {
    await mount(
      fakeHost(wireStatus({ installation: { manager: 'homebrew', package: 'omniview' } })),
    );
    expect(
      screen.getByText('Homebrew installed this copy. Updating here is fine.'),
    ).toBeInTheDocument();
  });

  it('says why a build does not update', async () => {
    await mount(
      fakeHost(
        wireStatus({ state: 'unconfigured', unsupportedReason: 'The server manages updates.' }),
      ),
    );
    expect(screen.getByText('The server manages updates.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Check for updates' })).toBeNull();
  });

  it('lists the work a restart ends before restarting, then holds everything', async () => {
    const host = fakeHost(available({ state: 'ready' }));
    host.held.work = [{ kind: 'terminal', description: 'A shell in north' }];
    const { user } = await mount(host);
    await user.click(button('Restart to update'));
    expect(await screen.findByText('A shell in north')).toBeInTheDocument();
    expect(screen.queryByText('1.1.0')).toBeNull();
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

  /** An error as the host's binding rejects with it. */
  const refusal = (type: string, title: string, detail: string, status = 422) =>
    new Error(JSON.stringify({ type, title, detail, status }));

  /** A host of two plugins in which `alpha`, listed first, installs only once `beta` is updated, and every try of it starts `beta` again, which changes what its offer is bound to. */
  function borrowingHost() {
    const host = fakeHost();
    const revisions = { alpha: 1, beta: 1 };
    const done = new Set<string>();
    const offer = (pluginID: 'alpha' | 'beta', name: string) => ({
      ...gadgetUpdate,
      pluginID,
      name,
      registry: 'Main',
      release: { previousRevision: revisions[pluginID] },
    });
    host.client.pluginUpdates.mockImplementation(async () => ({
      available: [offer('alpha', 'Alpha'), offer('beta', 'Beta')].filter(
        ({ pluginID }) => !done.has(pluginID),
      ),
    }));
    host.client.install.mockImplementation(async (pluginID, release) => {
      const id = pluginID as 'alpha' | 'beta';
      if ((release as { previousRevision: number }).previousRevision !== revisions[id]) {
        throw refusal(
          'omniview:plugin/selection-changed',
          'Installed plugin changed',
          'Review the current installed version.',
          409,
        );
      }

      if (id === 'alpha' && !done.has('beta')) {
        revisions.beta += 1;
        throw refusal(
          'omniview:plugin/load-failed',
          'Failed to load plugin after install',
          'raw text of a process',
          500,
        );
      }

      done.add(id);
    });
    return host;
  }

  async function pressUpdateAll(host: FakeHost) {
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { updates, user } = await mount(host);
    await updates.check();
    const section = await screen.findByRole('region', { name: 'Plugins' });
    const pass = vi.spyOn(updates, 'updateAll');
    await user.click(within(section).getByRole('button', { name: /^Update \d+ plugins$/ }));
    // What a test waits for to read how the pass ended, however long a loaded machine takes.
    const ended = async () => act(async () => pass.mock.results[0]?.value);
    return { section, warned, ended };
  }

  it('takes a stable release for a plugin on a channel by its own press only, and says what it is', async () => {
    const host = fakeHost();
    const stable = {
      ...gadgetUpdate,
      pluginID: 'harbor',
      name: 'Harbor',
      version: '0.23.1',
      channel: 'stable',
      release: { ...gadgetUpdate.release, previousChannel: 'feature-rc' },
    };
    host.held.plugins = { available: [stable] };
    const { updates, user } = await mount(host);
    await updates.check();
    const section = await screen.findByRole('region', { name: 'Plugins' });
    expect(section).toHaveTextContent(
      '0.23.1 is a finished version; this plugin stays on feature-rc.',
    );
    expect(within(section).getByRole('button', { name: /^Review update/ })).toBeEnabled();
    expect(within(section).queryByRole('button', { name: /^Update \d+/ })).toBeNull();

    host.held.plugins = { available: [stable, gadgetUpdate] };
    await updates.check();
    const pass = vi.spyOn(updates, 'updateAll');
    await user.click(await within(section).findByRole('button', { name: 'Update 1 plugin' }));
    // The pass itself, however long a loaded machine takes to load its chunk.
    await act(async () => pass.mock.results[0]?.value);
    expect(updates.getSnapshot()).toMatchObject({ updating: false, updated: 1 });
    expect(host.client.install.mock.calls.map(([id]) => id)).toEqual([gadgetUpdate.pluginID]);
  });

  it('updates a plugin that is pinned to stable with the others, and says nothing of a channel', async () => {
    const host = fakeHost();
    host.held.plugins = {
      available: [
        { ...gadgetUpdate, release: { ...gadgetUpdate.release, previousChannel: 'stable' } },
      ],
    };
    const { updates } = await mount(host);
    await updates.check();
    const section = await screen.findByRole('region', { name: 'Plugins' });
    expect(within(section).getByRole('button', { name: 'Update 1 plugin' })).toBeEnabled();
    expect(section).not.toHaveTextContent('finished version');
  });

  it('updates a borrower and its owner with one press, though the borrower is listed first, and ends on how many', async () => {
    const host = borrowingHost();
    const { section, warned, ended } = await pressUpdateAll(host);
    await ended();
    expect(within(section).getByText('2 plugins updated')).toHaveFocus();
    expect(host.client.install.mock.calls.map(([id]) => id)).toEqual(['alpha', 'beta', 'alpha']);
    expect(within(section).queryByRole('alert')).toBeNull();
    expect(section).not.toHaveTextContent('was not');
    expect(warned).toHaveBeenCalledOnce();
    warned.mockRestore();
  });

  it('names the plugin it is at and how many are left', async () => {
    const host = fakeHost();
    host.held.plugins = {
      available: [{ ...gadgetUpdate, pluginID: 'cog', name: 'Cog' }, gadgetUpdate],
    };
    host.client.install.mockImplementation(async () => new Promise(() => undefined));
    const { section, warned } = await pressUpdateAll(host);
    await vi.waitFor(() => expect(section).toHaveTextContent('Updating Cog. 2 left.'));
    warned.mockRestore();
  });

  it('shows the registry and the channel of each update', async () => {
    const host = fakeHost();
    host.held.plugins = {
      available: [{ ...gadgetUpdate, registry: 'Team registry', channel: 'feature-new' }],
    };
    const { updates } = await mount(host);
    await updates.check();
    expect(await screen.findByRole('region', { name: 'Plugins' })).toHaveTextContent(
      'Team registry · new',
    );
    expect(screen.getByRole('region', { name: 'Plugins' })).not.toHaveTextContent('Waiting');
    host.held.plugins = { available: [{ ...gadgetUpdate, waitsFor: 1 }] };
    await updates.check();
    await vi.waitFor(() =>
      expect(screen.getByRole('region', { name: 'Plugins' })).toHaveTextContent(
        'Waiting for 1 activity',
      ),
    );
    host.held.plugins = { available: [{ ...gadgetUpdate, waitsForTabs: 1 }] };
    await updates.check();
    await vi.waitFor(() =>
      expect(screen.getByRole('region', { name: 'Plugins' })).toHaveTextContent(
        'Waiting for unsaved changes in 1 place',
      ),
    );
    expect(screen.getByRole('region', { name: 'Plugins' })).not.toHaveTextContent('operation');
    host.held.plugins = { available: [{ ...gadgetUpdate, waitsFor: 2, waitsForTabs: 3 }] };
    await updates.check();
    await vi.waitFor(() =>
      expect(screen.getByRole('region', { name: 'Plugins' })).toHaveTextContent(
        'Waiting for 2 activities and unsaved changes in 3 places',
      ),
    );
    host.held.plugins = { available: [{ ...gadgetUpdate, waitsForOthers: '1 terminal' }] };
    await updates.check();
    await vi.waitFor(() =>
      expect(screen.getByRole('region', { name: 'Plugins' })).toHaveTextContent(
        'Waiting for 1 terminal',
      ),
    );
    host.held.plugins = {
      available: [
        {
          ...gadgetUpdate,
          waitsFor: 1,
          waitsForOthers: '1 terminal, 2 port forwards',
          waitsForTabs: 1,
        },
      ],
    };
    await updates.check();
    await vi.waitFor(() =>
      expect(screen.getByRole('region', { name: 'Plugins' })).toHaveTextContent(
        'Waiting for 1 activity, 1 terminal, 2 port forwards and unsaved changes in 1 place',
      ),
    );
  });

  it.each([
    [
      'a package whose signature is wrong',
      refusal(
        'omniview:plugin/verification-failed',
        'Package verification failed',
        'The package signature is not valid. Nothing was installed.',
      ),
      'Package verification failed',
      'The package signature is not valid. Nothing was installed.',
    ],
    [
      'a release that is in, with its cleanup left',
      refusal(
        'omniview:plugin/committed-cleanup-pending',
        'Plugin committed; backup cleanup pending',
        'candidate commit is confirmed; recovery files at /state/stage',
        500,
      ),
      'Release applied; cleanup pending',
      'The host installed the selected release. Installation cleanup remains.',
    ],
    [
      'an error whose sentence is not the host’s own',
      refusal(
        'omniview:plugin/install-failed',
        'Plugin archive rollback requires recovery',
        'open https://signed.example/?token=x',
        500,
      ),
      'Plugin archive rollback requires recovery',
      '',
    ],
    [
      'a release for an older Omniview',
      refusal(
        'omniview:plugin/incompatible',
        'Cog 2.0.0 is for an older Omniview',
        'Nothing was installed.',
      ),
      'Cog 2.0.0 is for an older Omniview',
      'Nothing was installed.',
    ],
    [
      'a plugin whose owner still needs its update',
      refusal(
        'omniview:plugin/owner-update-needed',
        'Update not installed',
        'This plugin needs the Cedar update first.',
      ),
      'Update not installed',
      'This plugin needs the Cedar update first.',
    ],
  ])('says of %s what the host says, and no more', async (_case, error, title, detail) => {
    const host = fakeHost();
    host.held.plugins = {
      available: [{ ...gadgetUpdate, pluginID: 'cog', name: 'Cog' }, gadgetUpdate],
    };
    host.client.install.mockImplementation(async (id) => {
      if (id === 'cog') {
        throw error;
      }
    });
    const { section, warned } = await pressUpdateAll(host);
    const notice = await within(section).findByRole('alert');
    expect(notice.textContent).toBe(`Cog: ${title}${detail === '' ? '' : ` ${detail}`}`);
    expect(section).not.toHaveTextContent(/kept|signed\.example|recovery files/);
    warned.mockRestore();
  });

  it('does not count as failed a plugin that was updated elsewhere meanwhile', async () => {
    const host = fakeHost();
    const cog = { ...gadgetUpdate, pluginID: 'cog', name: 'Cog' };
    host.held.plugins = { available: [cog, gadgetUpdate] };
    host.client.install.mockImplementation(async (id) => {
      host.held.plugins = { available: id === 'cog' ? [gadgetUpdate] : [] };
      if (id === 'cog') {
        throw refusal(
          'omniview:plugin/selection-changed',
          'Installed plugin changed',
          'Review the current installed version.',
          409,
        );
      }
    });
    const { section, warned } = await pressUpdateAll(host);
    await vi.waitFor(() => expect(section).toHaveTextContent('1 plugin updated'));
    expect(within(section).queryByRole('alert')).toBeNull();
    warned.mockRestore();
  });

  it('says once, what the press met, of a plugin that the automatic update had failed on too', async () => {
    const host = fakeHost();
    host.held.plugins = {
      available: [{ ...gadgetUpdate, pluginID: 'cog', name: 'Cog' }, gadgetUpdate],
      failed: [
        { pluginID: 'cog', name: 'Cog', message: 'The registry did not answer in time.' },
        { pluginID: 'sprocket', name: 'Sprocket', message: 'The signature did not match.' },
      ],
    };
    host.client.install.mockImplementation(async (id) => {
      if (id === 'cog') {
        throw refusal(
          'omniview:plugin/verification-failed',
          'Package verification failed',
          'The package signature is not valid.',
        );
      }
    });
    const { section, warned } = await pressUpdateAll(host);
    await within(section).findByRole('alert');
    expect(section).toHaveTextContent('Cog: Package verification failed');
    expect(section).not.toHaveTextContent('Cog was not updated.');
    expect(section).toHaveTextContent('Sprocket was not updated.');
    warned.mockRestore();
  });

  it('gives the focus to Close when the press’s button goes and nothing was updated', async () => {
    const host = fakeHost();
    host.held.plugins = {
      available: [{ ...gadgetUpdate, pluginID: 'cog', name: 'Cog' }, gadgetUpdate],
    };
    const { updates, user } = await mount(host);
    await updates.check();
    const press = within(await screen.findByRole('region', { name: 'Plugins' })).getByRole(
      'button',
      { name: 'Update 2 plugins' },
    );
    // Both were updated elsewhere since the list was read.
    host.held.plugins = {};
    await user.click(press);
    await vi.waitFor(() => expect(button('Close', 'footer')).toHaveFocus());
  });

  it('updates a single plugin with one press too', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [gadgetUpdate] };
    const { updates } = await mount(host);
    await updates.check();
    const section = await screen.findByRole('region', { name: 'Plugins' });
    expect(within(section).getByRole('button', { name: 'Update 1 plugin' })).toBeInTheDocument();
  });

  it('makes the plugin update the main button where the app has nothing to take', async () => {
    const host = fakeHost(wireStatus({ state: 'error', error: 'The feed could not be read.' }));
    host.held.plugins = {
      available: [gadgetUpdate, { ...gadgetUpdate, pluginID: 'cog', name: 'Cog' }],
    };
    const { updates } = await mount(host);
    await updates.check();

    expect(await screen.findByRole('button', { name: 'Update 2 plugins' })).toHaveAttribute(
      'data-ov-variant',
      'primary',
    );
    expect(button('Try again', 'footer')).toHaveAttribute('data-ov-variant', 'secondary');
  });

  it("keeps the app's own update as the main button where there is one", async () => {
    const host = fakeHost(available());
    host.held.plugins = {
      available: [gadgetUpdate, { ...gadgetUpdate, pluginID: 'cog', name: 'Cog' }],
    };
    const { updates } = await mount(host);
    await updates.check();

    expect(await screen.findByRole('button', { name: 'Update 2 plugins' })).toHaveAttribute(
      'data-ov-variant',
      'secondary',
    );
    expect(button('Download', 'footer')).toHaveAttribute('data-ov-variant', 'primary');
  });

  it('says that no release is published on the channel, and that nothing failed', async () => {
    await mount(fakeHost(wireStatus({ state: 'up-to-date', unpublished: true })));

    expect(
      screen.getByText('No release is published on the Stable channel yet.'),
    ).toBeInTheDocument();
    expect(screen.queryByText(/failed|up to date/)).toBeNull();
    expect(button('Check for updates', 'footer')).toBeInTheDocument();
  });

  it('says what stands in the way of a release, with nothing to press', async () => {
    const host = fakeHost();
    host.held.plugins.blocked = [
      {
        pluginID: 'cog',
        name: 'Cog',
        version: '2.0.0',
        message: '2.0.0 has no build for this computer.',
      },
    ];
    const { updates } = await mount(host);
    await updates.check();
    const section = await screen.findByRole('region', { name: 'Plugins' });
    expect(section).toHaveTextContent('Cog: 2.0.0 has no build for this computer.');
    expect(within(section).queryByRole('button')).not.toBeInTheDocument();
    expect(within(section).queryByRole('alert')).not.toBeInTheDocument();
  });
});
