import { act, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { setting } from '../model/testing';
import type { HostSetting, PickOutcome, SettingsClient } from '../model/types';
import { mount, settle, teardown } from '../testing';

afterEach(teardown);

/** A plugin page with the given settings, opened through the search as a person would. */
async function open(settings: readonly HostSetting[], find: string) {
  const m = await mount({
    prepare: (host) => {
      host.plugin({ id: 'example', name: 'Example', description: '', icon: '' }, settings);
    },
  });
  await m.user.type(screen.getByRole('searchbox', { name: 'Search settings' }), `${find}{Enter}`);
  return m;
}

const targets = setting('targets', 'multiselect', 'Targets', 'Where to connect.', ['b'], {
  options: [
    { value: 'a', label: 'Alpha', description: '' },
    { value: 'b', label: 'Bravo', description: '' },
    { value: 'c', label: 'Charlie', description: '' },
  ],
});

describe('a multiple choice', () => {
  it('is a group of checkboxes named by its label, and keeps the options order whatever order they are ticked in', async () => {
    const m = await open([targets], 'Targets');
    const group = within(screen.getByRole('group', { name: 'Targets' }));
    expect(
      group
        .getAllByRole('checkbox')
        .map((box) => [
          box.getAttribute('aria-checked') ?? (box as HTMLInputElement).checked,
          (box.closest('label') ?? box).textContent,
        ]),
    ).toEqual([
      [false, 'Alpha'],
      [true, 'Bravo'],
      [false, 'Charlie'],
    ]);
    await m.user.click(group.getByRole('checkbox', { name: 'Charlie' }));
    await m.user.click(group.getByRole('checkbox', { name: 'Alpha' }));
    await settle(m.clock);
    expect(m.host.pluginCalls.commit.at(-1)).toEqual(['example', { targets: ['a', 'b', 'c'] }]);
    await m.user.click(group.getByRole('checkbox', { name: 'Bravo' }));
    await settle(m.clock);
    expect(m.host.pluginCalls.commit.at(-1)).toEqual(['example', { targets: ['a', 'c'] }]);
  });

  it('marks the row modified and resets to the default', async () => {
    const m = await open([targets], 'Targets');
    expect(screen.queryByRole('button', { name: 'Reset Targets to default' })).toBeNull();
    await m.user.click(screen.getByRole('checkbox', { name: 'Alpha' }));
    await settle(m.clock);
    expect(document.querySelector('[data-ov-part="settings-row"]')).toHaveAttribute(
      'data-ov-modified',
      'true',
    );
    await m.user.click(screen.getByRole('button', { name: 'Reset Targets to default' }));
    await settle(m.clock);
    expect(m.host.pluginCalls.commit.at(-1)).toEqual(['example', { targets: ['b'] }]);
  });
});

describe('a colour', () => {
  const tint = setting('tint', 'color', 'Accent tint', '', '#3871E1');

  it('is six hex digits beside the colour, and a value that is not a colour says so and is not saved', async () => {
    const m = await open([tint], 'Accent tint');
    const box = screen.getByRole('textbox', { name: 'Accent tint' });
    expect(box).toHaveValue('#3871E1');
    expect(document.querySelector('[data-ov-part="swatch"]')).not.toHaveAttribute('data-empty');
    await m.user.clear(box);
    await m.user.type(box, 'blue{Enter}');
    await settle(m.clock);
    expect(screen.getByText('Not a color. Use six hex digits, like #3871E1.')).toBeInTheDocument();
    expect(document.querySelector('[data-ov-part="swatch"]')).toHaveAttribute('data-empty', 'true');
    expect(m.host.pluginCalls.commit).toEqual([]);
    await m.user.clear(box);
    await m.user.type(box, '#00ff00{Enter}');
    await settle(m.clock);
    expect(m.host.pluginCalls.commit.at(-1)).toEqual(['example', { tint: '#00ff00' }]);
  });
});

describe('a number', () => {
  it('shows its unit and carries its bounds', async () => {
    const wait = setting('wait', 'integer', 'Wait time', '', 5, {
      unit: 's',
      min: 1,
      max: 10,
      step: 1,
    });
    await open([wait], 'Wait time');
    const box = screen.getByRole('spinbutton', { name: 'Wait time' });
    expect(box).toHaveAttribute('aria-valuemin', '1');
    expect(box).toHaveAttribute('aria-valuemax', '10');
    expect(box).toHaveAccessibleName('Wait time');
    expect(
      box.closest('[data-ov-part="settings-row"]')?.querySelector('[data-ov-part="unit"]'),
    ).toHaveTextContent('s');
  });
});

describe('a row', () => {
  it('says that a change waits for a restart before anything is changed', async () => {
    const quick = setting('cadence', 'text', 'Cadence', '', 'a', { requiresRestart: true });
    await open([quick], 'Cadence');
    expect(screen.getByText('Restart the plugin to apply.')).toBeInTheDocument();
  });

  it('is one aligned row with its label in a column of its own, and a list is stacked', async () => {
    const paths = setting('paths', 'text', 'Paths', '', ['/a'], {
      fileSelection: { enabled: true, multiple: true, allowFolders: false, relative: false },
    });
    const name = setting('name', 'text', 'Name', '', 'x');
    await open([paths, name], 'Name');
    const rows = [...document.querySelectorAll('[data-ov-part="settings-row"]')];
    expect(rows.map((row) => row.getAttribute('data-ov-layout'))).toEqual(['aligned', 'stacked']);
  });

  it('says why it cannot change while its condition fails, and the control does nothing', async () => {
    const on = setting('gate', 'toggle', 'Gate', '', false);
    const dep = setting('cadence', 'text', 'Cadence', '', 'a', {
      enabledWhen: { setting: 'gate', truthy: true },
      disabledReason: 'Turn on Gate first.',
    });
    const m = await open([on, dep], 'Cadence');
    expect(screen.getByText('Turn on Gate first.')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Cadence' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    await m.user.click(screen.getByRole('switch', { name: 'Gate' }));
    await settle(m.clock);
    expect(screen.queryByText('Turn on Gate first.')).toBeNull();
  });
});

const RESTART = 'Restart required to apply.';

describe('a list of files or folders', () => {
  const files = { enabled: true, multiple: true, allowFolders: false, relative: false };
  const lists = [
    setting('files', 'text', 'Config files', '', ['/a'], { fileSelection: files }),
    setting('folders', 'text', 'App folders', '', [], {
      fileSelection: { ...files, allowFolders: true },
    }),
    setting('relative', 'text', 'Relative files', '', [], {
      fileSelection: { ...files, relative: true },
    }),
    setting('words', 'text', 'Words', '', ['x']),
  ];

  async function openLists(browse: SettingsClient['browse']) {
    const m = await mount({
      prepare: (host) => {
        host.plugin({ id: 'example', name: 'Example', description: '', icon: '' }, lists);
        Object.assign(host.client, { browse });
      },
    });
    await m.user.type(
      screen.getByRole('searchbox', { name: 'Search settings' }),
      'Config files{Enter}',
    );
    return m;
  }

  it('is browsed for in the window that has a dialog, and in no other', async () => {
    await openLists(undefined);
    expect(screen.queryByRole('button', { name: 'Browse…' })).toBeNull();
    teardown();
    await openLists(async () => 'cancelled');
    expect(screen.getAllByRole('button', { name: 'Browse…' })).toHaveLength(2);
    expect(
      screen.getByRole('button', { name: 'Browse…', description: 'Add a file to Config files' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Browse…', description: 'Add a folder to App folders' }),
    ).toBeInTheDocument();
  });

  it('shows what the host added, and says why nothing was', async () => {
    let answer: (outcome: PickOutcome) => void = () => undefined;
    const browse = vi.fn<NonNullable<SettingsClient['browse']>>(
      async () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
    );
    const m = await openLists(browse);
    const button = screen.getByRole('button', {
      name: 'Browse…',
      description: 'Add a file to Config files',
    });
    const press = async (outcome: PickOutcome) => {
      await m.user.click(button);
      await act(async () => {
        answer(outcome);
        await Promise.resolve();
      });
      await settle(m.clock);
    };

    await press('there');
    expect(browse).toHaveBeenCalledExactlyOnceWith(
      { kind: 'plugin', pluginId: 'example' },
      'files',
    );
    expect(screen.getByText('It is in the list already.')).toBeInTheDocument();
    await press('cancelled');
    expect(screen.queryByText('It is in the list already.')).toBeNull();
    await press('failed');
    expect(screen.getByText('Couldn’t add it.')).toBeInTheDocument();
    await press('busy');
    expect(screen.getByText('Another dialog is open.')).toBeInTheDocument();
    await m.user.click(button);
    await m.user.click(button);
    expect(browse).toHaveBeenCalledTimes(5);
    await act(async () => {
      await m.host.client.commit({ kind: 'plugin', pluginId: 'example' }, { files: ['/a', '/b'] });
      answer('added');
    });
    await settle(m.clock);
    expect(screen.getByRole('textbox', { name: 'Config files, path 2' })).toHaveValue('/b');
    expect(screen.queryByText('Another dialog is open.')).toBeNull();

    // Saved, and not in effect: the row says what it says after any commit that ended so, until one is taken.
    await press('saved');
    expect(screen.getByText(RESTART)).toBeInTheDocument();
    await press('added');
    expect(screen.queryByText(RESTART)).toBeNull();
  });
});
