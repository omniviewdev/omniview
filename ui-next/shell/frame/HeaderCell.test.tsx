import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { ShellLaneFace } from '../registration';
import { HeaderCell } from './HeaderCell';
import type { PlacesSource, ShellPlaces, SwitcherRow } from './types';

afterEach(cleanup);

const row = (name: string): SwitcherRow => ({
  id: name,
  key: name,
  name,
  identity: { visual: `conn:cloud/${name}`, name },
  app: 'Cloud',
  state: { role: 'healthy', word: 'Connected' },
  open: false,
});

/** The cell at the place of the connection `eu`, over a page that is read in `current`. */
function mount(current: string | undefined) {
  const identity = { visual: 'conn:cloud/eu', name: 'eu' };
  const said: ShellPlaces = {
    units: [],
    chosen: { id: 'eu', name: 'eu', app: 'Cloud', identity, kept: false },
  };
  const choose = vi.fn<PlacesSource['choose']>();
  const onChoose = vi.fn<(id: string) => void>();
  const places: PlacesSource = {
    getSnapshot: () => said,
    subscribe: () => () => undefined,
    of: () => '',
    here: () => 'eu',
    choose,
    switcher: () => [{ id: 'app', label: 'Cloud', rows: [row('us')] }],
    home: () => undefined,
    itemsOf: () => [],
  };
  const face: ShellLaneFace = {
    label: 'Connection',
    icon: 'server',
    text: 'Choose connection',
    picker: {
      title: 'Connections',
      icon: 'server',
      placeholder: 'Search connections',
      empty: 'None to choose from',
      options: [{ id: 'us', label: 'us', state: { role: 'healthy', word: 'Connected' } }],
      current,
      onChoose,
    },
  };
  render(<HeaderCell places={places} face={face} />);
  fireEvent.click(screen.getByRole('button', { name: /^Switch from/ }));
  fireEvent.click(screen.getByRole('option', { name: /^us,/, hidden: true }));
  return { choose, onChoose };
}

it('fills a page whose connection is not in the list any more with the one that is chosen', () => {
  const { choose, onChoose } = mount(undefined);
  expect(onChoose).toHaveBeenCalledExactlyOnceWith('us');
  expect(choose).not.toHaveBeenCalled();
});

it('goes to the place that is chosen from a page that is read in its own', () => {
  const { choose, onChoose } = mount('eu');
  expect(choose).toHaveBeenCalledExactlyOnceWith('us', false);
  expect(onChoose).not.toHaveBeenCalled();
});

it.each([
  [undefined, 'Switch from eu, Connecting to us', 'Connecting to us'],
  // Beside a plate there is room for the name alone.
  [{ word: 'Production', production: true }, 'Switch from eu, Production, Connecting to us', 'us…'],
])(
  'says what a choice in its list waits for, with the environment %o',
  (environment, spoken, drawn) => {
    const identity = { visual: 'conn:cloud/eu', name: 'eu' };
    const said: ShellPlaces = {
      units: [],
      chosen: { id: 'eu', name: 'eu', app: 'Cloud', identity, environment, kept: false },
      starting: 'us',
    };
    const places: PlacesSource = {
      getSnapshot: () => said,
      subscribe: () => () => undefined,
      of: () => '',
      here: () => 'eu',
      choose: () => undefined,
      switcher: () => [],
      home: () => undefined,
      itemsOf: () => [],
    };
    render(<HeaderCell places={places} face={undefined} />);
    const cell = screen.getByRole('button', { name: spoken });
    expect(cell.querySelector('[data-shell-part="headerState"]')).toHaveTextContent(drawn);
  },
);
