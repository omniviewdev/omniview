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

const make = (tag: string, into: Node = page) => {
  const element = document.createElement(tag);
  const heard = vi.fn();
  element.addEventListener('keydown', () => {
    heard();
  });
  into.appendChild(element);
  return { element, heard };
};

const down = (on: Element, key: string, repeat = false, more: KeyboardEventInit = {}) =>
  fireEvent.keyDown(on, { key, code: key === ' ' ? 'Space' : key, repeat, ...more });

it.each(['Enter', ' ', 'Delete', 'Backspace'])(
  'keeps a held %j from what has the focus after it, until it is let go',
  (key) => {
    const { element, heard } = make('button');
    const next = make('button');
    down(element, key);
    expect(down(next.element, key, true)).toBe(false);
    expect([heard.mock.calls.length, next.heard.mock.calls.length]).toEqual([1, 0]);
    fireEvent.keyUp(next.element, { key, code: key === ' ' ? 'Space' : key });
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

it.each(['metaKey', 'ctrlKey'])('sends a text once with a held Enter and %s', (modifier) => {
  const { element, heard } = make('textarea');
  for (const repeat of [false, true, true]) {
    down(element, 'Enter', repeat, { [modifier]: true });
  }

  // The modifier is let go first, and Enter is still down.
  down(element, 'Enter', true);
  expect(heard).toHaveBeenCalledTimes(1);
  fireEvent.keyUp(element, { key: 'Enter', code: 'Enter' });
  down(element, 'Enter');
  down(element, 'Enter', true);
  expect(heard).toHaveBeenCalledTimes(3);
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

const shadow = () => {
  const host = document.createElement('div');
  page.append(host);
  return host.attachShadow({ mode: 'open' });
};
const FIELDS: ReadonlyArray<readonly [string, () => ReturnType<typeof make>]> = [
  ['a field', () => make('input')],
  ['a text', () => make('textarea')],
  [
    'an editor of a plugin',
    () => {
      const made = make('div');
      made.element.setAttribute('contenteditable', 'true');
      return made;
    },
  ],
  ['a field in a shadow tree of a plugin', () => make('input', shadow())],
  ['a text in a shadow tree of a plugin', () => make('textarea', shadow())],
];

it.each(FIELDS)('leaves the keys that are held in %s to repeat', (name, field) => {
  const { element, heard } = field();
  const keys = ['Backspace', 'Delete', ' ', 'a', ...(name.includes('field') ? [] : ['Enter'])];
  for (const key of keys) {
    heard.mockClear();
    const went = [false, true, true, true].map((repeat) =>
      down(element, key, repeat, { composed: true }),
    );
    expect(went).toEqual([true, true, true, true]);
    expect(heard).toHaveBeenCalledTimes(4);
  }
});

it('leaves a Backspace that goes on after the word of an input method is gone', () => {
  const { element, heard } = make('input');
  down(element, 'Backspace', false, { keyCode: 229 });
  down(element, 'Backspace', true, { keyCode: 229 });
  expect(down(element, 'Backspace', true)).toBe(true);
  expect(heard).toHaveBeenCalledTimes(3);
});

it('gives a plugin that takes its own keys each press, the repeats of Space and of any other key, and one Enter', () => {
  const { element, heard } = make('div');
  for (const [key, times] of [
    ['Enter', 1],
    [' ', 3],
    ['ArrowDown', 3],
    ['w', 3],
    ['Escape', 3],
  ] as const) {
    heard.mockClear();
    for (const repeat of [false, true, true]) {
      down(element, key, repeat);
    }

    expect(heard).toHaveBeenCalledTimes(times);
  }
});

it('hears every press of a key whose end nobody told, here or on something else', () => {
  const { element, heard } = make('button');
  const next = make('button');
  down(element, 'Enter');
  down(element, 'Enter');
  down(next.element, 'Enter');
  fireEvent.blur(window);
  down(element, 'Enter');
  expect(down(next.element, 'Enter')).toBe(true);
  expect([heard.mock.calls.length, next.heard.mock.calls.length]).toEqual([3, 2]);
});
