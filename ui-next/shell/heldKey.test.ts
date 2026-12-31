import { fireEvent } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { guardHeldKeys } from './heldKey';

const page = document.createElement('main');
let stop: () => void;
beforeEach(() => {
  document.body.append(page);
  stop = guardHeldKeys(window);
});
afterEach(() => {
  stop();
  page.replaceChildren();
});

const make = (tag: 'button' | 'input' | 'textarea') => {
  const element = document.createElement(tag);
  const heard = vi.fn();
  element.addEventListener('keydown', () => {
    heard();
  });
  page.append(element);
  return { element, heard };
};

const down = (on: Element, key: string, repeat = false) => fireEvent.keyDown(on, { key, repeat });

it.each(['Enter', ' ', 'Delete', 'Backspace'])(
  'keeps a held %j from what has the focus after it, until it is let go',
  (key) => {
    const { element, heard } = make('button');
    const next = make('button');
    down(element, key);
    expect(down(next.element, key, true)).toBe(false);
    expect([heard.mock.calls.length, next.heard.mock.calls.length]).toEqual([1, 0]);
    fireEvent.keyUp(next.element, { key });
    expect(down(next.element, key)).toBe(true);
    expect(next.heard).toHaveBeenCalledTimes(1);
  },
);

it('does not hear a key that was held already as the window came to the front', () => {
  const { element, heard } = make('button');
  expect(down(element, 'Enter', true)).toBe(false);
  expect(heard).not.toHaveBeenCalled();
});

it('hears one Enter of a held one on a button and in a field of one line, and each where it writes lines', () => {
  for (const [tag, times] of [
    ['button', 1],
    ['input', 1],
    ['textarea', 3],
  ] as const) {
    const { element, heard } = make(tag);
    down(element, 'Enter');
    down(element, 'Enter', true);
    down(element, 'Enter', true);
    expect(heard).toHaveBeenCalledTimes(times);
  }
});

it('leaves a held Backspace in its field, the arrows, and two quick presses', () => {
  const { element, heard } = make('input');
  const next = make('button');
  down(element, 'Backspace');
  down(element, 'Backspace', true);
  down(element, 'ArrowDown');
  down(next.element, 'ArrowDown', true);
  down(element, 'Enter');
  down(next.element, 'Enter');
  expect([heard.mock.calls.length, next.heard.mock.calls.length]).toEqual([4, 2]);
});

it('keeps the Enter that takes the word of an input method from a field of one line, and from no editor', () => {
  const field = make('input');
  const editor = make('textarea');
  fireEvent.keyDown(field.element, { key: 'Enter', keyCode: 229 });
  fireEvent.keyDown(editor.element, { key: 'Enter', keyCode: 229 });
  expect([field.heard.mock.calls.length, editor.heard.mock.calls.length]).toEqual([0, 1]);
});
