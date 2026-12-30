// @vitest-environment jsdom
import { MenuHost } from '@omniviewdev/kit';
import { act, render, screen } from '@testing-library/react';
import { useRef } from 'react';
import { expect, it } from 'vitest';
import { StatusItems } from './kinds';
import { standInSeat } from './testing';
import type { ChromeBar, ChromeEntry } from './types';

const FIRST: ChromeEntry = {
  id: 'one',
  label: 'First',
  face: { text: 'First' },
  failed: false,
  press: 'none',
};

function Bar({ bar }: { readonly bar: ChromeBar }) {
  const region = useRef<HTMLDivElement>(null);
  return (
    <div ref={region} data-testid="region">
      <StatusItems bar={bar} region={region} yields={region} />
    </div>
  );
}

it('has its menu once there is something to arrange, also when that comes after the bar was drawn', () => {
  const listeners = new Set<() => void>();
  let ids: readonly string[] = [];
  const bar: ChromeBar = {
    ...standInSeat('none', '').bar,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    ids: () => ids,
    entry: () => FIRST,
    arrangeable: () => ids.length > 0,
  };
  render(
    <MenuHost>
      <Bar bar={bar} />
    </MenuHost>,
  );
  const region = screen.getByTestId('region');
  expect(region).not.toHaveAttribute('data-ov-menu-label');

  act(() => {
    ids = ['one'];
    for (const listener of listeners) {
      listener();
    }
  });

  expect(region).toHaveAttribute('data-ov-menu-label');
});
