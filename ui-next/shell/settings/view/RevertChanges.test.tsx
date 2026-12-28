import { screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { setting } from '../model/testing';
import { mount, teardown } from '../testing';

const open = async () => {
  const m = await mount({
    prepare: (host) => {
      host.plugin({ id: 'example', name: 'Example', description: '', icon: '' }, [
        setting('a', 'toggle', 'Alpha', '', false),
        setting('b', 'toggle', 'Beta', '', false),
      ]);
    },
  });
  await m.user.click(screen.getByRole('treeitem', { name: 'Example' }));
  return m;
};

afterEach(teardown);

describe('Revert changes in the page header', () => {
  it('shows after a setting of the page changed in this window, writes every such setting back in one commit, then hides', async () => {
    const m = await open();
    expect(screen.queryByRole('button', { name: 'Revert changes' })).toBeNull();
    const toggles = screen.getAllByRole('switch');
    expect(toggles.length).toBeGreaterThan(1);
    await m.user.click(toggles[0]);
    await m.user.click(toggles[1]);
    const revert = await screen.findByRole('button', { name: 'Revert changes' });
    expect(
      screen.getAllByRole('switch').map((toggle) => toggle.getAttribute('aria-checked')),
    ).toEqual(['true', 'true']);
    await m.user.click(revert);
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Revert changes' })).toBeNull();
    });
    expect(
      screen.getAllByRole('switch').map((toggle) => toggle.getAttribute('aria-checked')),
    ).toEqual(['false', 'false']);
  });

  it('does not show for a value that was changed and set back', async () => {
    const m = await open();
    const toggle = screen.getAllByRole('switch')[0];
    await m.user.click(toggle);
    await screen.findByRole('button', { name: 'Revert changes' });
    await m.user.click(screen.getAllByRole('switch')[0]);
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Revert changes' })).toBeNull();
    });
  });
});
