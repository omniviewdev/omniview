import { act, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { RovingGroup } from './RovingGroup';

// A list that is reordered while a person is in it (the rail with `useSortable`, the Columns chooser): the items change places and the focus goes with the item, so the group's one Tab stop must too. The group used to
// remember the stop as an index, and after a move the index named a neighbour: Shift+Tab from the item that was moved went to that neighbour instead of leaving the list.
const Items = ({ order }: { readonly order: readonly string[] }) => (
  <>
    <button type="button">Before</button>
    <RovingGroup label="Items" kind="column">
      {order.map((name) => (
        <button key={name} type="button">
          {name}
        </button>
      ))}
    </RovingGroup>
    <button type="button">After</button>
  </>
);

const button = (name: string) => screen.getByRole('button', { name });
/** The Tab stops of the group: the items that are in the tab order. */
const stops = () =>
  ['A', 'B', 'C', 'D'].filter((name) => button(name).getAttribute('tabindex') === '0');

afterEach(() => {
  // The tests focus elements of a document that outlives them.
  (document.activeElement as HTMLElement | null)?.blur();
});

describe('RovingGroup: items that change places', () => {
  it('keeps the Tab stop on the item that has the focus when the items around it change places', () => {
    const { rerender } = render(<Items order={['A', 'B', 'C', 'D']} />);
    act(() => {
      button('C').focus();
    });
    expect(stops()).toEqual(['C']);

    // C moves to the front: it is the stop that was at index 2, and index 2 is B now.
    rerender(<Items order={['C', 'A', 'B', 'D']} />);

    expect(document.activeElement).toBe(button('C'));
    expect(stops()).toEqual(['C']);
  });

  it('keeps it on the item that was moved, which the DOM took the focus from and the page gave back', () => {
    const { rerender } = render(<Items order={['A', 'B', 'C', 'D']} />);
    act(() => {
      button('B').focus();
    });
    expect(stops()).toEqual(['B']);

    // B moves down one place, and the DOM moves its node: React puts the focus back on it after the commit, without the group hearing an event.
    rerender(<Items order={['A', 'C', 'B', 'D']} />);

    expect(document.activeElement).toBe(button('B'));
    expect(stops()).toEqual(['B']);
  });

  it('remembers the item after the focus has left, so that the group is entered again where the person was', () => {
    const { rerender } = render(<Items order={['A', 'B', 'C', 'D']} />);
    act(() => {
      button('C').focus();
    });
    rerender(<Items order={['C', 'A', 'B', 'D']} />);

    // The focus leaves, and the group renders again for another reason.
    act(() => {
      button('After').focus();
    });
    rerender(<Items order={['C', 'A', 'B', 'D']} />);

    expect(stops()).toEqual(['C']);
  });

  it('leaves the stop where the group remembered it when the focus is not in the group', () => {
    const { rerender } = render(<Items order={['A', 'B', 'C', 'D']} />);
    act(() => {
      button('B').focus();
    });
    act(() => {
      button('Before').focus();
    });

    rerender(<Items order={['A', 'B', 'C', 'D']} />);

    expect(stops()).toEqual(['B']);
  });
});
