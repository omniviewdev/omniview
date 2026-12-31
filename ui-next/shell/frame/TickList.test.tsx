import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';
import { TickList } from './TickList';
import { useState } from 'react';
import type { TickList as Ticks, TickRow } from './types';

const row = (name: string): TickRow => ({
  id: name,
  name,
  identity: { visual: name, name },
  state: { role: 'healthy', word: 'Connected' },
  down: false,
});

function mount(over: Partial<Ticks> = {}) {
  const apply = vi.fn<Ticks['apply']>();
  const onClose = vi.fn<() => void>();
  const list: Ticks = {
    title: 'Clusters in this list',
    find: 'Find a cluster',
    empty: 'No cluster has this name.',
    sections: [{ id: 'one', label: 'Storefront', whole: true, rows: ['eu', 'us', 'qa'].map(row) }],
    ticked: ['eu'],
    most: 2,
    full: 'A list takes up to 2 clusters.',
    button: (chosen) => ({
      label: `Show ${String(chosen.length)} clusters`,
      off: chosen.length < 2 ? 'Tick one more cluster' : undefined,
    }),
    apply,
    ...over,
  };
  function Held() {
    const [ticked, setTicked] = useState(list.ticked);
    return (
      <TickList
        list={list}
        listId="ticks"
        typed=""
        ticked={ticked}
        onTicked={setTicked}
        onClose={onClose}
      />
    );
  }
  render(<Held />);
  return { apply, onClose, user: userEvent.setup() };
}

it('starts on the first that is not ticked, and gives the ticks to nobody before the button', async () => {
  const { apply, onClose, user } = mount();
  await user.click(screen.getByRole('combobox'));
  await user.keyboard('{Enter}');
  expect(screen.getByRole('option', { name: /^us,.* ticked$/ })).toHaveAttribute(
    'aria-selected',
    'true',
  );
  expect(apply).not.toHaveBeenCalled();
  await user.click(screen.getByRole('button', { name: 'Show 2 clusters' }));
  expect(apply).toHaveBeenCalledExactlyOnceWith(['eu', 'us']);
  expect(onClose).toHaveBeenCalledTimes(1);
});

it('says why it takes no more, and takes the next once one is given up', async () => {
  const { user } = mount();
  await user.click(screen.getByRole('option', { name: /^us/ }));
  const last = screen.getByRole('option', { name: /^qa/ });
  expect(last).toHaveAttribute('aria-disabled', 'true');
  expect(last).toHaveAccessibleName(/A list takes up to 2 clusters\.$/);
  await user.click(last);
  expect(last).toHaveAttribute('aria-selected', 'false');
  await user.click(screen.getByRole('option', { name: /^eu/ }));
  await user.click(last);
  expect(last).toHaveAttribute('aria-selected', 'true');
});

it('keeps the keys in its field when a row is pressed', async () => {
  const { apply, user } = mount();
  await user.click(screen.getByRole('combobox'));
  await user.click(screen.getByRole('option', { name: /^us/ }));
  expect(screen.getByRole('combobox')).toHaveFocus();
  await user.keyboard('{Control>}{Enter}{/Control}');
  expect(apply).toHaveBeenCalledExactlyOnceWith(['eu', 'us']);
});

it('applies nothing where the button is off', async () => {
  const { apply, user } = mount();
  await user.click(screen.getByRole('combobox'));
  await user.keyboard('{Control>}{Enter}{/Control}');
  expect(apply).not.toHaveBeenCalled();
  expect(document.querySelector('[aria-live="polite"]')).toHaveTextContent('Tick one more cluster');
});
