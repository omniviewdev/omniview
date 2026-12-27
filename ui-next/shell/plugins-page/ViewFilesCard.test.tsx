import { render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { PluginEntry } from '../../plugins/host/pluginStore';
import { createViewFiles } from '../../plugins/host/viewFiles';
import { acme } from '../../plugins/testing';
import { ViewFilesCard } from './ViewFilesCard';

const refused = [
  { plugin: 'acme', file: 'views/pump.yaml', line: 9, path: '/sections/0/rows/0/label', message: 'A label is at most 3 words.', hint: 'Shorten it.' },
  { plugin: 'other', file: 'views/cog.yaml', message: 'The file could not be read.' },
];
const views = [{ plugin: 'acme', provider: 'acme', type: 'pumps', sections: [] }, { plugin: 'acme', provider: 'acme', type: 'cogs', sections: [] }];
const files = createViewFiles({ list: async () => ({ revision: 1, views, refused, pending: [] }), subscribe: () => undefined });
const entries: readonly PluginEntry[] = [{ id: 'acme', name: 'Acme', phase: 'ready', contribution: acme({ pages: { pump: { kind: 'detail', resourceType: 'type:acme/pumps', definition: { kind: 'Pump', tile: { icon: 'box' }, identity: { name: 'name' }, tabs: [] }, usePage: () => ({ source: { state: { kind: 'loading' }, view: undefined, refreshing: false, refresh: async () => undefined } }) } } }) }];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };

it('names the file, the line and the place of what is refused of this plugin alone', async () => {
  render(<ViewFilesCard files={() => files} plugins={plugins} id="acme" />);
  const card = await screen.findByRole('region', { name: 'View files' });
  expect(card.textContent).toContain('views/pump.yaml:9');
  expect(card.textContent).toContain('/sections/0/rows/0/label');
  expect(card.textContent).toContain('A label is at most 3 words.');
  expect(card.textContent).not.toContain('views/cog.yaml');
  // A type the plugin draws a page for has its file named; one it draws no page for is used and is not.
  expect(card.textContent).toContain('pumpsThe plugin draws this type with a page of its own');
  expect(card.textContent).not.toContain('cogs');
});

it('draws nothing for a plugin whose files are all taken', async () => {
  const { container } = render(<ViewFilesCard files={() => files} plugins={plugins} id="fine" />);
  await vi.waitFor(() => {
    expect(files.getSnapshot()).toBeDefined();
  });
  expect(container.textContent).toBe('');
});
