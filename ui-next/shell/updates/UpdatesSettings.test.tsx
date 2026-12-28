import type { ReactNode } from 'react';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PageSlotContext } from '../settings/view/slots';
import { createHostSlots } from '../settings/view/coreSlots';
import { UpdatesContext } from './context';
import { createUpdates } from './store';
import { available, fakeHost, wireStatus } from './testing';

afterEach(cleanup);

const slot = (host: ReturnType<typeof fakeHost>, showFeatures = false): ReactNode =>
  createHostSlots(undefined, undefined, host.client)
    .group('general/updates')!
    .render({
      form: {
        subscribe: () => () => undefined,
        field: (id: string) =>
          id === 'developer.show_feature_channels' ? { value: showFeatures } : undefined,
      },
    } as unknown as PageSlotContext);

const channel = (name: string, over: Readonly<Record<string, unknown>> = {}) => ({
  channel: name,
  status: 'active',
  desktopVersion: '',
  stateExists: false,
  stateError: '',
  ...over,
});
const onUiNext = (over: Readonly<Record<string, unknown>> = {}) =>
  wireStatus({ channel: 'feature-ui-next', ...over });
const picker = async () => screen.findByRole('combobox', { name: 'Release channel' });
const offered = () => screen.getAllByRole('option').map((option) => option.textContent);

/** The host of an app on ui-next, which has Stable (new here) and Nightly (with data). */
function switchingHost(status = onUiNext()) {
  const host = fakeHost(status);
  host.held.channels = {
    current: 'feature-ui-next',
    error: '',
    options: [
      channel('stable'),
      channel('nightly', { stateExists: true }),
      channel('feature-ui-next', { desktopVersion: '1.0.0', stateExists: true }),
      channel('feature-new', { desktopVersion: '2.0.0' }),
      channel('feature-unbuilt'),
      channel('feature-old', { status: 'archived', desktopVersion: '0.9.0' }),
    ],
  };
  return host;
}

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

describe('the release channel in Settings', () => {
  it('switches to another channel with a copy of the data, then opens the dialog that restarts', async () => {
    const host = switchingHost();
    let sheet = true;
    const updates = createUpdates(host.client, { modalOpen: () => sheet });
    updates.attach({ main: true });
    render(
      <UpdatesContext
        value={{
          updates,
          leave: () => {
            sheet = false;
          },
        }}
      >
        {slot(host)}
      </UpdatesContext>,
    );
    const user = userEvent.setup();
    await screen.findByRole('option', { name: 'Stable' });
    expect(await picker()).toHaveValue('feature-ui-next');
    expect(offered()).toEqual(['Stable', 'Nightly', 'ui-next']);
    expect(screen.queryByRole('button', { name: /switch/ })).toBeNull();

    await user.selectOptions(await picker(), 'stable');
    expect(
      screen.getByText('This app becomes Stable. The ui-next data stays on this computer.'),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('checkbox', { name: 'Copy my settings, plugins and connections' }),
    ).toBeChecked();
    expect(
      screen.getByText('Some passwords and tokens are copied; others must be entered again.'),
    ).toBeInTheDocument();
    expect(screen.getByText('The Stable build can be older than yours.')).toBeInTheDocument();
    host.client.switchChannel.mockImplementation(async () => {
      host.changed(onUiNext({ state: 'ready', availableVersion: '1.1.0', switchTarget: 'stable' }));
    });
    await user.click(screen.getByRole('button', { name: 'Download and switch to Stable' }));
    expect(host.client.switchChannel).toHaveBeenCalledExactlyOnceWith('stable', true);
    expect(
      await screen.findByText('Stable 1.1.0 is ready. Restart to switch.'),
    ).toBeInTheDocument();
    expect(screen.queryByRole('combobox')).toBeNull();

    // The button only opens the dialog, and is named for that: the restart is the dialog's.
    expect(screen.queryByRole('button', { name: /restart/i })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Open Software update' }));
    expect(updates.getSnapshot().open).toBe(true);
    expect(host.client.restart).not.toHaveBeenCalled();
  });

  it('starts the channel without the data when the person says so', async () => {
    const host = switchingHost();
    render(slot(host));
    const user = userEvent.setup();
    await screen.findByRole('option', { name: 'Stable' });
    await user.selectOptions(await picker(), 'stable');
    await user.click(screen.getByRole('checkbox'));
    expect(screen.getByText('Stable starts with no data.')).toBeInTheDocument();
    expect(screen.queryByText(/passwords/)).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Download and switch to Stable' }));
    expect(host.client.switchChannel).toHaveBeenCalledExactlyOnceWith('stable', false);
  });

  it('never copies over a channel that has data, and says that its own app may be open', async () => {
    const host = switchingHost(
      onUiNext({
        installation: {
          path: '/Applications/Omniview (feature-ui-next).app',
          manager: 'homebrew',
          package: 'omniview-feature-ui-next',
        },
      }),
    );
    render(slot(host));
    const user = userEvent.setup();
    await screen.findByRole('option', { name: 'Nightly' });
    await user.selectOptions(await picker(), 'nightly');
    expect(screen.queryByRole('checkbox')).toBeNull();
    expect(
      screen.getByText(
        'Nightly already has data and opens with it. If Nightly is open as a separate app, quit it first.',
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        'Homebrew still lists this app as omniview-feature-ui-next. Its next upgrade brings ui-next back.',
      ),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Download and switch to Nightly' }));
    expect(host.client.switchChannel).toHaveBeenCalledExactlyOnceWith('nightly', false);
  });

  it('names the channel of the cask, which an earlier switch did not change', async () => {
    const host = switchingHost(
      onUiNext({
        installation: {
          path: '/Applications/Omniview.app',
          manager: 'homebrew',
          package: 'omniview',
        },
      }),
    );
    render(slot(host));
    const user = userEvent.setup();
    await screen.findByRole('option', { name: 'Nightly' });
    await user.selectOptions(await picker(), 'nightly');
    expect(
      screen.getByText(
        'Homebrew still lists this app as omniview. Its next upgrade brings Stable back.',
      ),
    ).toBeInTheDocument();
    await user.selectOptions(await picker(), 'stable');
    expect(screen.queryByText(/Homebrew/)).toBeNull();
  });

  it('shows the version of the other build where the feed tells it', async () => {
    render(slot(switchingHost(), true));
    const user = userEvent.setup();
    await screen.findByRole('option', { name: 'new' });
    await user.selectOptions(await picker(), 'feature-new');
    expect(
      screen.getByText('The new build is 2.0.0 and can be older than yours.'),
    ).toBeInTheDocument();
  });

  it('offers the other feature channels only when the setting says so, and no archived or unbuilt one', async () => {
    render(slot(switchingHost(), true));
    await screen.findByRole('option', { name: 'new' });
    expect(offered()).toEqual(['Stable', 'Nightly', 'ui-next', 'new', 'unbuilt (no build yet)']);
    expect(screen.getByRole('option', { name: 'unbuilt (no build yet)' })).toBeDisabled();
  });

  it('keeps the choice after a switch that failed, and says why', async () => {
    const host = switchingHost();
    host.client.switchChannel.mockRejectedValue(
      new Error('channel stable has no release for this platform'),
    );
    render(slot(host));
    const user = userEvent.setup();
    await screen.findByRole('option', { name: 'Stable' });
    await user.selectOptions(await picker(), 'stable');
    await user.click(screen.getByRole('button', { name: 'Download and switch to Stable' }));
    expect(
      await screen.findByText('channel stable has no release for this platform'),
    ).toBeInTheDocument();
    expect(await picker()).toHaveValue('stable');
    expect(host.client.listChannels).toHaveBeenCalledTimes(2);
  });

  it('does not call a canceled switch a failure', async () => {
    const host = switchingHost();
    host.client.switchChannel.mockRejectedValue(new Error('context canceled: download stopped'));
    render(slot(host));
    const user = userEvent.setup();
    await screen.findByRole('option', { name: 'Stable' });
    await user.selectOptions(await picker(), 'stable');
    await user.click(screen.getByRole('button', { name: 'Download and switch to Stable' }));
    expect(screen.queryByText(/context canceled/)).toBeNull();
  });

  it.each([
    [
      { state: 'ready', availableVersion: '1.1.0' },
      'Restart to apply the downloaded update first.',
    ],
    [{ state: 'downloading', availableVersion: '1.1.0' }, 'An update is in progress.'],
    [{ installProblem: 'Move Omniview to Applications.' }, 'Move Omniview to Applications.'],
  ])('cannot switch while %o', async (over, reason) => {
    const host = switchingHost(onUiNext(over));
    render(slot(host));
    await screen.findByRole('option', { name: 'Stable' });
    expect(await picker()).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getAllByText(reason).length).toBeGreaterThan(0);
  });

  it('says that the channel was retired', async () => {
    const host = fakeHost(onUiNext());
    host.held.channels = {
      current: 'feature-ui-next',
      error: '',
      options: [
        channel('stable'),
        channel('nightly'),
        channel('feature-ui-next', { status: 'archived' }),
      ],
    };
    render(slot(host));
    expect(
      await screen.findByText('This channel was retired. Switch to Stable to get updates.'),
    ).toBeInTheDocument();
  });

  it('still offers Stable when the feature channels could not be read, and reads them again', async () => {
    const host = fakeHost(onUiNext());
    host.held.channels = {
      current: 'feature-ui-next',
      error: 'load channel index: offline',
      options: [
        channel('stable'),
        channel('nightly'),
        channel('feature-ui-next', { status: 'archived' }),
      ],
    };
    render(slot(host));
    expect(
      await screen.findByText(
        'The release channels could not be read. load channel index: offline',
      ),
    ).toBeInTheDocument();
    expect(offered()).toEqual(['Stable', 'Nightly', 'ui-next']);
    expect(screen.queryByText(/retired/)).toBeNull();
    host.held.channels = { ...host.held.channels, error: '' };
    await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }));
    await vi.waitFor(() => {
      expect(screen.queryByText(/could not be read/)).toBeNull();
    });
  });

  it('shows the way to a switch that was started before Settings was opened', async () => {
    const host = switchingHost(
      onUiNext({ state: 'downloading', availableVersion: '1.1.0', switchTarget: 'stable' }),
    );
    render(slot(host));
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Show progress' }));
    expect(host.client.showUpdates).toHaveBeenCalledExactlyOnceWith(false);
    act(() => {
      host.changed(onUiNext({ state: 'ready', availableVersion: '1.1.0', switchTarget: 'stable' }));
    });
    // The Settings window cannot restart: it says what its button does.
    await userEvent.setup().click(screen.getByRole('button', { name: 'Open Software update' }));
    expect(host.client.showUpdates).toHaveBeenCalledTimes(2);
    expect(host.client.restart).not.toHaveBeenCalled();
  });

  it('is absent from a build that does not update itself', async () => {
    const host = switchingHost(onUiNext({ state: 'unconfigured' }));
    render(slot(host));
    await screen.findByText('This build does not update itself.');
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(host.client.listChannels).not.toHaveBeenCalled();
  });
});
