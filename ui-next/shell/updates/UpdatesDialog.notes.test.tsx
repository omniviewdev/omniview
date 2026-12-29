import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../palette/testing';
import type { Release } from '../whats-new/core/types';
import { change, RELEASES } from '../whats-new/fixtures';
import { createUpdates } from './store';
import { available, fakeHost } from './testing';
import { UpdatesDialog } from './UpdatesDialog';

// What the running app carries of its own releases: a patch that the server may never have been sent. The tree's own notes change with every release.
vi.mock('virtual:releases', () => ({
  releases: [
    {
      version: '0.37.1',
      base: '0.37.0',
      areas: {},
      changes: [{ id: 'own-patch', kind: 'fixed', area: 'a', title: 'Own patch', text: 'X.' }],
    },
  ],
}));

beforeAll(installDialog);
afterEach(cleanup);

const wire = (releases = RELEASES): string =>
  JSON.stringify(releases.map((release) => ({ schema: 'omniview.release/v1', ...release })));

const commits = [{ sha: 'a', subject: 'feat: a commit' }];
function mount(from: string, to: string, notes: () => Promise<string>, over = {}) {
  const host = fakeHost(
    available({ version: from, availableVersion: to, changes: commits, ...over }),
  );
  host.client.releaseNotes.mockImplementation(notes);
  const updates = createUpdates(host.client);
  updates.attach({ main: true });
  updates.request();
  render(<UpdatesDialog updates={updates} onReview={vi.fn()} />);
  return host;
}

const news = async () => within(await screen.findByRole('region', { name: 'What’s new' }));

describe('what an update brings, before it', () => {
  it('shows the highlights, what to do, and every change on demand', async () => {
    mount('0.36.0', '0.37.0', async () => wire());
    const film = within(await screen.findByRole('list', { name: 'Highlights' }));
    expect(film.getAllByRole('heading').map((node) => node.textContent)).toEqual([
      'Topology',
      'Themes',
    ]);
    expect((await news()).getByText('Check the access of each connection.')).toBeVisible();
    expect(screen.queryByText('feat: a commit')).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Changes' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'All changes' }));
    expect(screen.getByRole('heading', { name: 'Changes' })).toBeVisible();
    expect(screen.getByRole('group', { name: 'Changes' })).toHaveFocus();
    expect(screen.queryByRole('button', { name: 'All changes' })).toBeNull();
  });

  it('merges the versions in between, and shows a patch whole', async () => {
    mount('0.37.0', '0.37.2', async () => wire());
    expect((await news()).getByRole('region', { name: 'Highlight' })).toHaveTextContent('Fix all');
    expect(screen.getByText('The leak')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'All changes' })).toBeNull();
  });

  it('says that nobody will notice an update of that kind', async () => {
    mount('0.37.2', '0.37.3', async () => wire());
    expect(await screen.findByText('No visible changes')).toBeVisible();
  });

  it('puts what comes before the update first', async () => {
    const steps = [
      change('after', { action: 'Sign in again.' }),
      change('before', { action: 'Close the terminals.', when: 'before' }),
    ];
    mount('0.37.0', '0.38.0', async () =>
      wire([{ version: '0.38.0', base: '0.37.0', areas: {}, changes: steps }]),
    );
    const card = (await screen.findByRole('heading', { name: 'To do' })).closest(
      '[data-ov-part="section-card"]',
    );
    expect(
      within(card as HTMLElement)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(['The beforeClose the terminals.Before', 'The afterSign in again.After']);
  });

  it.each([
    ['there are none', async () => Promise.reject(new Error('404'))],
    ['they are broken', async () => '<html>'],
    ['they do not know this version', async () => wire(RELEASES.slice(0, 1))],
  ])('lists the commits, and offers the update, where %s', async (_, notes) => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const host = mount('0.37.0', '0.37.1', notes);
    expect(await screen.findByText('feat: a commit')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Download' }));
    expect(host.client.download).toHaveBeenCalledOnce();
    warn.mockRestore();
  });

  it.each([
    ['the notes begin after the version that runs', RELEASES, '0.35.0', '0.37.0'],
    [
      'a release on the way is in a later format',
      RELEASES.map((release) =>
        release.version === '0.37.1' ? { ...release, schema: 'omniview.release/v2' } : release,
      ),
      '0.37.0',
      '0.37.2',
    ],
    [
      'a change on the way cannot be read',
      RELEASES.map((release) =>
        release.version === '0.37.2'
          ? { ...release, changes: [...release.changes, { kind: 'new' }] }
          : release,
      ),
      '0.37.0',
      '0.37.2',
    ],
  ])('lists the commits, and not half of what is new, where %s', async (_, releases, from, to) => {
    mount(from, to, async () => wire(releases as typeof RELEASES));
    expect(await screen.findByText('feat: a commit')).toBeVisible();
    expect(screen.queryByText('No visible changes')).toBeNull();
  });

  it('keeps what is read while it is open, whatever a later look brings, and never the older answer', async () => {
    const said: Array<(notes: string) => void> = [];
    const host = mount('0.36.0', '0.37.0', async () => new Promise<string>((ok) => said.push(ok)));
    await waitFor(() => {
      expect(said).toHaveLength(1);
    });
    act(() => {
      host.changed(
        available({
          version: '0.36.0',
          availableVersion: '0.37.0',
          changes: commits,
          lastCheckedAt: '2026-12-29T00:00:00Z',
        }),
      );
    });
    await waitFor(() => {
      expect(said).toHaveLength(2);
    });
    said[0]?.(wire());
    expect(await screen.findByRole('list', { name: 'Highlights' })).toBeVisible();
    await act(async () => {
      said[1]?.('<html>');
      await Promise.resolve();
    });
    expect(screen.getByRole('list', { name: 'Highlights' })).toBeVisible();
  });

  it('shows notes that a check brings while it is open', async () => {
    const answers = ['[]', wire()];
    const host = mount('0.36.0', '0.37.0', async () => answers.shift() ?? wire());
    expect(await screen.findByText('feat: a commit')).toBeVisible();
    act(() => {
      host.changed(
        available({
          version: '0.36.0',
          availableVersion: '0.37.0',
          changes: commits,
          lastCheckedAt: '2026-12-29T00:00:00Z',
        }),
      );
    });
    expect(await screen.findByRole('list', { name: 'Highlights' })).toBeVisible();
  });

  it('tells what the running version carries where its own notes were never sent', async () => {
    const release = (version: string, base: string) => ({
      version,
      base,
      areas: {},
      changes: [change(version.replaceAll('.', '-'))],
    });
    // 0.37.1 is not in the answer, and was not what the new one was made from.
    mount('0.37.1', '0.38.0', async () =>
      wire([release('0.37.0', '0.36.0'), release('0.38.0', '0.37.0')]),
    );
    expect(await screen.findByRole('heading', { name: 'Not in this update' })).toBeVisible();
  });

  it('gives the newest answer to whoever opens it next, in whichever order they come', async () => {
    const said: Array<(notes: string) => void> = [];
    const host = fakeHost();
    host.client.releaseNotes.mockImplementation(
      async () => new Promise<string>((ok) => said.push(ok)),
    );
    const updates = createUpdates(host.client);
    updates.attach({ main: true });
    const told = (title: string) =>
      wire([{ version: '0.37.0', base: '0.36.0', areas: {}, changes: [change('a', { title })] }]);
    for (const lastCheckedAt of ['1', '2']) {
      host.changed(available({ version: '0.36.0', availableVersion: '0.37.0', lastCheckedAt }));
      await waitFor(() => {
        expect(said).toHaveLength(Number(lastCheckedAt));
      });
    }
    const newest = updates.notesOf('0.37.0');
    said[1]?.(told('Corrected'));
    await newest;
    said[0]?.(told('As it was'));
    await waitFor(() => {
      expect(host.client.releaseNotes).toHaveBeenCalledTimes(2);
    });
    await new Promise((later) => {
      setTimeout(later, 0);
    });
    expect(updates.notesHere('0.37.0')?.[0]?.changes[0]?.title).toBe('Corrected');
  });

  it('reads corrected notes at the next check', async () => {
    const host = mount('0.36.0', '0.37.0', async () => wire());
    await screen.findByRole('list', { name: 'Highlights' });
    const asked = host.client.releaseNotes.mock.calls.length;
    const again = (lastCheckedAt: string) => {
      act(() => {
        host.changed(
          available({
            version: '0.36.0',
            availableVersion: '0.37.0',
            changes: commits,
            lastCheckedAt,
          }),
        );
      });
    };
    again('2026-12-29T00:00:00Z');
    again('2026-12-29T00:00:00Z');
    expect(host.client.releaseNotes).toHaveBeenCalledTimes(asked + 1);
  });

  it('keeps the room, and the focus, when a newer version comes while it is open', async () => {
    const host = mount('0.36.0', '0.37.0', async () => wire());
    (await screen.findByRole('button', { name: 'All changes' })).focus();
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(528);
    host.client.releaseNotes.mockImplementation(async () => new Promise(() => undefined));
    act(() => {
      host.changed(available({ version: '0.36.0', availableVersion: '0.38.0', changes: commits }));
    });
    const room = screen.getByRole('region', { name: 'What’s new' });
    expect(room).toHaveAttribute('data-held');
    expect(room.style.getPropertyValue('--_room')).toMatch(/px$/);
    vi.restoreAllMocks();
    expect(screen.getByRole('dialog')).toContainElement(document.activeElement as HTMLElement);
  });

  it('keeps the room for notes that were not there when the host found the update', async () => {
    const host = fakeHost(
      available({ version: '0.36.0', availableVersion: '0.37.0', changes: commits }),
    );
    host.client.releaseNotes.mockImplementation(async () => '[]');
    const updates = createUpdates(host.client);
    updates.attach({ main: true });
    await waitFor(() => {
      expect(host.client.releaseNotes).toHaveBeenCalledOnce();
    });
    expect(await updates.notesOf('0.37.0')).toBeUndefined();
    updates.request();
    render(<UpdatesDialog updates={updates} onReview={vi.fn()} />);
    expect(screen.getByRole('region', { name: 'What’s new' })).toHaveAttribute('data-held');
  });

  it('gives the focus to the commits that a button brought', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    mount('0.36.0', '0.37.0', async () => Promise.reject(new Error('404')), {
      changes: Array.from({ length: 30 }, (__, at) => ({ sha: `${at}`, subject: `feat: ${at}` })),
    });
    const all = await screen.findByRole('button', { name: 'Show all 30' });
    all.focus();
    fireEvent.click(all);
    expect(screen.getByText('feat: 29').closest('ul')).toHaveFocus();
    warn.mockRestore();
  });

  it('says that there are no notes where there are no commits either', async () => {
    mount('0.36.0', '0.37.0', async () => '[]', { changes: [] });
    expect(await screen.findByText('No release notes yet.')).toBeVisible();
  });

  it('leaves out what is about another system or about plugins', async () => {
    const brought = [
      change('mine'),
      change('mac', { platforms: ['macos'] }),
      change('sdk', { audience: 'plugin-author' }),
    ];
    mount('0.37.0', '0.38.0', async () =>
      wire([{ version: '0.38.0', base: '0.37.0', areas: {}, changes: brought }]),
    );
    expect(await screen.findByText('The mine')).toBeVisible();
    expect(screen.queryByText('The mac')).toBeNull();
    expect(screen.queryByText('The sdk')).toBeNull();
  });

  it('has the notes at the first frame where the host found the update before', async () => {
    const host = fakeHost(available({ version: '0.36.0', availableVersion: '0.37.0' }));
    host.client.releaseNotes.mockImplementation(async () => wire());
    const updates = createUpdates(host.client);
    updates.attach({ main: true });
    updates.request();
    await waitFor(() => {
      expect(updates.notesHere('0.37.0')).toBeDefined();
    });
    render(<UpdatesDialog updates={updates} onReview={vi.fn()} />);
    expect(screen.getByRole('list', { name: 'Highlights' })).toBeVisible();
    expect(screen.getByRole('region', { name: 'What’s new' })).not.toHaveAttribute('data-held');
    expect(host.client.releaseNotes).toHaveBeenCalledOnce();
  });

  it('keeps the room of notes that come late, whatever comes, until all of them are asked for', async () => {
    let answer: (text: string) => void = () => undefined;
    const late = async () =>
      new Promise<string>((done) => {
        answer = done;
      });
    mount('0.36.0', '0.37.0', late);
    const room = async () => screen.findByRole('region', { name: 'What’s new' });
    expect(await room()).toHaveAttribute('data-held');
    await waitFor(() => {
      answer(wire());
      expect(screen.getByRole('list', { name: 'Highlights' })).toBeVisible();
    });
    expect(await room()).toHaveAttribute('data-held');
    fireEvent.click(screen.getByRole('button', { name: 'All changes' }));
    expect(await room()).not.toHaveAttribute('data-held');
    cleanup();
    mount('0.36.0', '0.37.0', late);
    await room();
    await waitFor(() => {
      answer('[]');
      expect(screen.getByText('feat: a commit')).toBeVisible();
    });
    expect(await room()).toHaveAttribute('data-held');
  });

  it('asks again for notes that were not there yet', async () => {
    const answers = ['[]', wire()];
    const host = fakeHost();
    host.client.releaseNotes.mockImplementation(async () => answers.shift() ?? '[]');
    const updates = createUpdates(host.client);
    expect(await updates.notesOf('0.37.0')).toBeUndefined();
    expect(await updates.notesOf('0.37.0')).toHaveLength(RELEASES.length);
    expect(updates.notesHere('0.37.0')).toHaveLength(RELEASES.length);
  });

  it('says which fixes the version on offer does not have', async () => {
    const leak = change('leak', { kind: 'security', title: 'The leak' });
    mount('0.37.1', '0.38.0', async () =>
      wire([
        { version: '0.37.0', areas: {}, changes: [] },
        { version: '0.37.1', areas: {}, changes: [leak] },
        { version: '0.38.0', base: '0.37.0', areas: {}, changes: [change('new')] },
      ]),
    );
    const card = (await screen.findByRole('heading', { name: 'Not in this update' })).closest(
      '[data-ov-part="section-card"]',
    );
    expect(card).toHaveTextContent('The leak');
  });

  it('stays while it looks for a newer one, and shows how far it is above the notes', async () => {
    const host = mount('0.36.0', '0.37.0', async () => wire());
    const list = await screen.findByRole('list', { name: 'Highlights' });
    act(() => {
      host.changed(available({ state: 'checking', version: '0.36.0', availableVersion: '0.37.0' }));
    });
    expect(list).toBeVisible();
    const bar = screen.getByRole('progressbar', { name: 'Checking for updates' });
    expect(bar.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('lists the commits, and offers the update, where the notes cannot be drawn', async () => {
    const said = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const host = fakeHost(
      available({ version: '0.36.0', availableVersion: '0.37.0', changes: commits }),
    );
    const updates = createUpdates(host.client);
    // What no reader lets through today.
    const broken = [{ version: '0.37.0' }] as unknown as readonly Release[];
    render(
      <UpdatesDialog
        updates={{ ...updates, notesOf: async () => broken, notesHere: () => broken }}
        onReview={vi.fn()}
      />,
    );
    updates.attach({ main: true });
    updates.request();
    expect(await screen.findByText('feat: a commit')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Download' })).toBeVisible();
    said.mockRestore();
    warn.mockRestore();
  });

  it('offers the update while the notes are on their way, and keeps the place of their bar', async () => {
    mount('0.36.0', '0.37.0', async () => new Promise<string>(() => undefined));
    expect(await screen.findByRole('button', { name: 'Download' })).toBeVisible();
    expect(screen.getByRole('region', { name: 'What’s new' }).firstElementChild).toHaveAttribute(
      'aria-busy',
      'true',
    );
  });

  it('does not ask for the notes of a nightly or of another channel', async () => {
    const nightly = mount('0.0.0-nightly.1', '0.0.0-nightly.2', async () => wire(), {
      channel: 'nightly',
    });
    expect(await screen.findByText('feat: a commit')).toBeVisible();
    cleanup();
    const other = mount('0.37.0', '0.0.0-nightly.2', async () => wire(), {
      switchTarget: 'nightly',
    });
    expect(await screen.findByText('feat: a commit')).toBeVisible();
    await waitFor(() => {
      expect(nightly.client.releaseNotes).not.toHaveBeenCalled();
      expect(other.client.releaseNotes).not.toHaveBeenCalled();
    });
  });
});
