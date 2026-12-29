import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import { createTabsStore, type Description } from '../core/tabs';
import { TabCard } from './TabCard';

afterEach(cleanup);

it.each([
  ['the name the host gave', 'North', 'North'],
  ['what the tab says, where only its page has a name', '', 'north'],
])('says the connection: %s', (_, name, said) => {
  const describe = (): Description => ({
    title: 'Items',
    icon: 'box',
    pluginName: 'Acme',
    path: ['Acme', 'north', 'Items'],
    scope: { id: 'n1', label: 'north' },
    context: { plugin: { id: 'acme', name: 'Acme' }, connection: { id: 'n1', name } },
  });
  const store = createTabsStore({ contributions: { describe } });
  store.open(
    { route: { plugin: 'acme', contribution: 'items', params: { connection: 'n1' } } },
    { how: 'new' },
  );
  render(<TabCard store={store} id={store.getSnapshot().order[0] ?? ''} />);
  expect(screen.getByText(said)).toBeInTheDocument();
});
