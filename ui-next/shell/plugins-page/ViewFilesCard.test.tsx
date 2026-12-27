import { render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { createViewFiles } from '../../plugins/host/viewFiles';
import { ViewFilesCard } from './ViewFilesCard';

const refused = [
  { plugin: 'acme', file: 'views/pump.yaml', line: 9, path: '/sections/0/rows/0/label', message: 'A label is at most 3 words.', hint: 'Shorten it.' },
  { plugin: 'other', file: 'views/cog.yaml', message: 'The file could not be read.' },
];
const files = createViewFiles({ list: async () => ({ revision: 1, views: [], refused, pending: [] }), subscribe: () => undefined });

it('names the file, the line and the place of what is refused of this plugin alone', async () => {
  render(<ViewFilesCard files={() => files} id="acme" />);
  const card = await screen.findByRole('region', { name: 'View files' });
  expect(card.textContent).toContain('views/pump.yaml:9');
  expect(card.textContent).toContain('/sections/0/rows/0/label');
  expect(card.textContent).toContain('A label is at most 3 words.');
  expect(card.textContent).not.toContain('views/cog.yaml');
});

it('draws nothing for a plugin whose files are all taken', async () => {
  const { container } = render(<ViewFilesCard files={() => files} id="fine" />);
  await vi.waitFor(() => {
    expect(files.getSnapshot()).toBeDefined();
  });
  expect(container.textContent).toBe('');
});
