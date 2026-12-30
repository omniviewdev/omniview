import { MenuHost } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { GraphMeasureChoice, type GraphMeasures } from './GraphMeasureChoice';
import type { GraphSignalChoice } from './GraphSignalObserver';

afterEach(cleanup);

function mount(initial: GraphMeasures, choices: readonly GraphSignalChoice[] = []) {
  const onChange = vi.fn<(value: GraphMeasures) => void>();
  const draw = (measures: GraphMeasures, offered: readonly GraphSignalChoice[]) => (
    <MenuHost>
      <GraphMeasureChoice measures={measures} choices={offered} onChange={onChange} />
    </MenuHost>
  );
  const { rerender } = render(draw(initial, choices));
  return {
    onChange,
    update: (measures: GraphMeasures, offered: readonly GraphSignalChoice[]) => {
      rerender(draw(measures, offered));
    },
  };
}

const option = (name: string) => screen.getByRole('menuitemradio', { name, hidden: true });

it('leaves demand off until a person chooses, and starts and stops discovery by the choice alone', () => {
  const { onChange, update } = mount([]);
  const trigger = screen.getByRole('button', { name: 'Live measures: Off' });
  fireEvent.click(trigger);
  expect(option('Off').getAttribute('aria-checked')).toBe('true');
  expect(option('From catalog').getAttribute('aria-checked')).toBe('false');
  fireEvent.click(trigger);
  expect(screen.queryByRole('menu', { hidden: true }), 'the same press closes the list').toBeNull();
  expect(onChange, 'and opening and closing it chooses nothing').not.toHaveBeenCalled();

  fireEvent.click(trigger);
  fireEvent.click(option('From catalog'));
  expect(onChange).toHaveBeenCalledExactlyOnceWith('catalog');
  update('catalog', []);
  fireEvent.click(screen.getByRole('button', { name: 'Live measures: From catalog' }));
  expect(option('From catalog').getAttribute('aria-checked')).toBe('true');
  expect(option('From catalog').getAttribute('aria-description')).toBe('None listed');
  fireEvent.click(option('Off'));
  expect(onChange).toHaveBeenLastCalledWith([]);
});

it('keeps long names intact and treats measure IDs that match the commands as individual measures', () => {
  const name = 'Duration of the longest request over the last reporting interval';
  const choices = [
    { id: 'catalog', name },
    { id: 'off', name: 'Rate' },
  ];
  const { onChange, update } = mount('catalog', choices);
  fireEvent.click(screen.getByRole('button'));
  fireEvent.click(option(name));
  expect(onChange).toHaveBeenCalledExactlyOnceWith(['catalog']);
  update(['catalog'], choices);
  fireEvent.click(screen.getByRole('button', { name: `Live measures: ${name}` }));
  expect(option(name).getAttribute('aria-checked')).toBe('true');
  expect(option('From catalog').getAttribute('aria-checked')).toBe('false');
  fireEvent.click(option('Rate'));
  expect(onChange).toHaveBeenLastCalledWith(['off']);
});

it('drops an open list when the viewport changes without substituting another measure for a missing selection', () => {
  const { onChange, update } = mount(['duration'], [{ id: 'duration', name: 'Elapsed time' }]);
  fireEvent.click(screen.getByRole('button'));
  expect(option('Elapsed time').getAttribute('aria-checked')).toBe('true');
  update(['duration'], [{ id: 'size', name: 'Size' }]);
  expect(screen.queryByRole('menu', { hidden: true })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Live measures: duration (not listed)' }));
  const missing = option('duration');
  expect(missing.getAttribute('aria-disabled')).toBe('true');
  expect(missing.getAttribute('aria-checked')).toBe('true');
  expect(missing.getAttribute('aria-description')).toBe('Not listed');
  fireEvent.click(missing);
  expect(onChange).not.toHaveBeenCalled();
  fireEvent.click(option('Size'));
  expect(onChange).toHaveBeenCalledExactlyOnceWith(['size']);
});
