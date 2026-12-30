import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { PluginHost } from './PluginHost';
import { NO_ROUTE } from './pages/route';

// The first-start states are a chunk of their own. A window that cannot load it still says where it is.

vi.mock('./pages/FirstStart', () => {
  throw new Error('the chunk did not load');
});

afterEach(cleanup);

it('says that there are no plugins where the first-start page cannot be loaded', async () => {
  const entries: readonly never[] = [];
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  render(
    <PluginHost
      plugins={plugins}
      inventory="ready"
      link={NO_ROUTE}
      onRetry={vi.fn()}
      onRetryInventory={vi.fn()}
    />,
  );

  expect(await screen.findByText('No Plugins')).toBeInTheDocument();
});
