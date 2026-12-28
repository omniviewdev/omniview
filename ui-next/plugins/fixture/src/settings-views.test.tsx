import { screen, waitFor } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { createPluginViews } from '../../../shell/settings/plugins/pluginViews';
import { setting } from '../../../shell/settings/model/testing';
import { mount, teardown } from '../../../shell/settings/testing';
import { createHostSlots, SettingsSlots } from '../../../shell/settings/view/coreSlots';
import * as fixtureViews from './entry-settings-views';

afterEach(teardown);

// The fixture plugin's own bundle, drawn by the real Settings: the contract a plugin author writes against, end to end.
describe("the fixture plugin's settings views", () => {
  it("draws the plugin's swatch and board, and every write of theirs is the host's commit with the host's refusals", async () => {
    const slots = createHostSlots(createPluginViews({ load: async () => fixtureViews }));
    const m = await mount({
      wrapper: ({ children }: PropsWithChildren) => (
        <SettingsSlots value={slots}>{children}</SettingsSlots>
      ),
      prepare: (host) => {
        host.plugin(
          { id: 'acme', name: 'Acme Resources', description: '', icon: '' },
          [
            setting('accent', 'text', 'Accent color', '', 'blue', { editor: 'plugin:swatch' }),
            setting('batch', 'integer', 'Batch size', '', 50, { min: 1, max: 500 }),
          ],
          [],
          { page: 'plugin:board' },
        );
      },
    });
    await m.user.click(screen.getByRole('treeitem', { name: 'Acme Resources' }));
    await screen.findByText(/it reads accent, batch and nothing else/);
    await m.user.click(await screen.findByRole('radio', { name: 'green' }));
    await waitFor(() => {
      expect(m.host.pluginCalls.commit.at(-1)).toEqual(['acme', { accent: 'green' }]);
    });
    await m.user.click(screen.getByRole('button', { name: 'Make it violet' }));
    await waitFor(() => {
      expect(m.host.pluginCalls.commit.at(-1)).toEqual(['acme', { accent: 'violet' }]);
    });
    const commits = m.host.pluginCalls.commit.length;
    await m.user.click(screen.getByRole('button', { name: 'Try batch 999' }));
    await screen.findByText(/set batch to 999: (invalid|refused|failed)/);
    expect(m.host.pluginCalls.commit).toHaveLength(commits);
  });
});
