import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen } from '@testing-library/react';
import type { ReactElement } from 'react';
import { afterEach, expect, it } from 'vitest';
import { ConnectionNames } from '../connectionName';
import { ActionPlace } from './ActionPlace';
import type { ActionItemV1 } from './types';

const show = (element: ReactElement) => {
  const client = new QueryClient();
  client.setQueryData(['acme', 'resource-v2', 'catalog', { connection: 'north-1f2e' }, 3], { types: [{ type: 'gadgets', displayName: 'Gadget' }] });
  return render(<QueryClientProvider client={client}>{element}</QueryClientProvider>);
};

afterEach(cleanup);

const item = (zone: string, id: string): ActionItemV1 => ({
  descriptor: { id: 'resize', label: 'Resize', description: '', icon: '', scope: 'instance', streaming: false, effect: 'write' },
  ref: {
    action: 'resize',
    target: { pluginID: 'acme', route: { connection: 'north-1f2e' }, reference: { address: { provider: 'acme', authority: 'a', type: 'gadgets', scope: [{ dimension: 'zone', value: zone }], id }, incarnation: '1' } },
  },
});

function named() {
  const names = new ConnectionNames();
  names.learn('acme', 'north-1f2e', 'North lab');
  return names;
}

it('says the type, the scope and the connection by name, never by key', () => {
  show(<ActionPlace items={[item('east', 'a')]} names={named()} />);
  for (const text of ['Gadget', 'zone: east', 'North lab']) {
    expect(screen.getByText(text)).toBeVisible();
  }

  expect(screen.queryByText('north-1f2e', { exact: false })).toBeNull();
});

it('says every scope that a batch reaches, and no connection it has no name for', () => {
  show(<ActionPlace items={[item('east', 'a'), item('west', 'b'), item('east', 'c')]} names={new ConnectionNames()} />);
  expect(screen.getByText('zone: east')).toBeVisible();
  expect(screen.getByText('zone: west')).toBeVisible();
  expect(screen.queryByText('north-1f2e', { exact: false })).toBeNull();
});
