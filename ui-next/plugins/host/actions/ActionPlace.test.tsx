import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen } from '@testing-library/react';
import type { ReactElement } from 'react';
import { afterEach, expect, it } from 'vitest';
import { ConnectionNames } from '../../../shell/connections/connectionName';
import { ActionPlace } from './ActionPlace';
import { actionTitle } from './title';
import type { ActionItemV1 } from './types';

const show = (element: ReactElement) => {
  const client = new QueryClient();
  client.setQueryData(['acme', 'resource-v2', 'catalog', { connection: 'north-1f2e' }, 3], {
    types: [{ type: 'gadgets', displayName: 'Gadget' }],
  });
  return render(<QueryClientProvider client={client}>{element}</QueryClientProvider>);
};

afterEach(cleanup);

const item = (zone: string, id: string): ActionItemV1 => ({
  descriptor: {
    id: 'resize',
    label: 'Resize',
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'write',
  },
  ref: {
    action: 'resize',
    target: {
      pluginID: 'acme',
      route: { connection: 'north-1f2e' },
      reference: {
        address: {
          provider: 'acme',
          authority: 'a',
          type: 'gadgets',
          scope: [{ dimension: 'zone', value: zone }],
          id,
        },
        incarnation: '1',
      },
    },
  },
});

function named() {
  const names = new ConnectionNames();
  names.learn('acme', 'north-1f2e', 'North lab');
  return names;
}

/** The chips as drawn, in order. */
const chips = () =>
  [...document.querySelector('[data-ov-action-place]')!.children].map(
    (chip) =>
      chip.textContent || chip.querySelector('[data-ov-full]')?.getAttribute('data-ov-full'),
  );

it('says the connection first, then the type and the scope as bare values, never a key', () => {
  show(<ActionPlace items={[item('east', 'a')]} names={named()} />);
  expect(chips()).toEqual(['North lab', 'Gadget', 'east']);
  expect(screen.queryByText('north-1f2e', { exact: false })).toBeNull();
});

it.each(['payments-production-eu', 'payments-production-us'])(
  'keeps the end of the connection %s, which is what tells it from its sibling, and folds nothing away',
  (name) => {
    const names = new ConnectionNames();
    names.learn('acme', 'north-1f2e', name);
    show(
      <div style={{ width: 640 }}>
        <ActionPlace items={[item('a'.repeat(63), 'a')]} names={names} />
      </div>,
    );
    const connection = document.querySelector(
      '[data-ov-action-place] > :first-child [data-ov-full]',
    )!;
    expect(connection.getAttribute('data-ov-full')).toBe(name);
    expect(
      connection.lastElementChild?.previousElementSibling?.getAttribute('data-ov-text'),
    ).toContain(name.slice(-3));
    expect(screen.queryByRole('button', { name: /more/ })).toBeNull();
  },
);

it('counts the values of a scope that a batch spreads over, with all of them on the count, and says that a connection is not known', () => {
  show(
    <ActionPlace
      items={[item('east', 'a'), item('west', 'b'), item('east', 'c')]}
      names={new ConnectionNames()}
    />,
  );
  expect(screen.getByRole('button', { name: '2 zones: east, west' })).toHaveAttribute(
    'data-ov-tip',
    'east\nwest',
  );
  expect(screen.getByText('Connection not known')).toBeVisible();
  expect(screen.queryByText('north-1f2e', { exact: false })).toBeNull();
});

it('says which objects a run on chosen ones is about: one by its kind and name, several as their number with the names on it', () => {
  const chosen = (id: string): ActionItemV1 => ({
    ...item('east', id),
    descriptor: {
      ...item('east', id).descriptor,
      accepts: { types: ['gadgets'], selection: 'many' },
      connectionOwner: 'acme',
    },
  });
  show(<ActionPlace items={[chosen('a')]} names={named()} />);
  expect(chips()).toEqual(['North lab', 'Gadget a', 'east']);
  cleanup();
  show(<ActionPlace items={[chosen('a'), chosen('b')]} names={named()} />);
  expect(screen.getByRole('button', { name: '2 Gadgets: a, b' })).toHaveAttribute(
    'data-ov-tip',
    'a\nb',
  );
  cleanup();
  // One name in two places is told apart, and every chosen name is listed, as many as can be chosen.
  const many = Array.from({ length: 62 }, (_, at) => chosen(`g${String(at)}`));
  const twice = (zone: string): ActionItemV1 => ({ ...chosen('web'), ref: item(zone, 'web').ref });
  show(<ActionPlace items={[twice('east'), twice('west'), ...many]} names={named()} />);
  const tip = screen
    .getByRole('button', { name: /^64 Gadgets: / })
    .getAttribute('data-ov-tip')!
    .split('\n');
  expect(tip).toHaveLength(64);
  expect(tip.slice(0, 3)).toEqual(['web (east)', 'web (west)', 'g0']);
});

it('titles a run on chosen objects with a colon before what it is about, and says the kind of several of one kind', () => {
  const chosen: ActionItemV1 = {
    ...item('east', 'a'),
    descriptor: {
      ...item('east', 'a').descriptor,
      accepts: { types: ['gadgets'], selection: 'many' },
    },
  };
  expect(actionTitle(chosen, 1, 'default')).toBe('Resize: default');
  expect(actionTitle(chosen, 3, undefined, 'Gadget')).toBe('Resize: 3 Gadgets');
  expect(actionTitle(chosen, 3)).toBe('Resize: 3 resources');
  expect(actionTitle(item('east', 'a'), 1)).toBe('Resize a');
});
