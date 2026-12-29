import { screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { category, setting } from '../model/testing';
import { mount, teardown } from '../testing';

afterEach(teardown);

describe('a plugin that declares more than one page', () => {
  it("routes each declared page under the plugin, with its own title and rows, and the root keeps the plugin's id", async () => {
    const m = await mount({
      prepare: (host) => {
        host.plugin(
          { id: 'example', name: 'Example', description: 'Example preferences.', icon: '' },
          [setting('root', 'toggle', 'Root switch', '', false)],
          [
            category(
              'tuning',
              'Tuning',
              'Fine tuning',
              '',
              [setting('knob', 'toggle', 'Knob', '', false)],
              { parent: 'plugin' },
            ),
          ],
        );
      },
    });
    await m.user.click(screen.getByRole('treeitem', { name: 'Example' }));
    expect(m.page.last()).toBe('plugin/example');
    expect(screen.getByText('Root switch')).toBeInTheDocument();
    await m.user.click(screen.getByRole('treeitem', { name: 'Tuning' }));
    expect(m.page.last()).toBe('plugin/example/tuning');
    expect(screen.getByRole('heading', { level: 3, name: 'Tuning' })).toBeInTheDocument();
    expect(screen.getByText('Knob')).toBeInTheDocument();
    expect(screen.queryByText('Root switch')).toBeNull();
  });
});
