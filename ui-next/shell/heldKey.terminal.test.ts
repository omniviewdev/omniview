import { fireEvent } from '@testing-library/react';
import { Terminal } from '@xterm/xterm';
import { afterEach, expect, it } from 'vitest';
import { guardHeldKeys } from './heldKey';
import './panel/terminal/canvasStandIn';

const stops: Array<() => void> = [];
afterEach(() => {
  for (const stop of stops.splice(0)) {
    stop();
  }
});

it('sends every repeat of a held key to a program in the terminal', () => {
  stops.push(guardHeldKeys(window));
  const box = document.createElement('div');
  document.body.append(box);
  const terminal = new Terminal();
  stops.push(() => {
    terminal.dispose();
    box.remove();
  });
  terminal.open(box);
  const sent: string[] = [];
  terminal.onData((data) => sent.push(data));
  for (const [key, code] of [
    ['Enter', 13],
    ['Backspace', 8],
    ['Delete', 46],
  ] as const) {
    for (const repeat of [false, true, true]) {
      fireEvent.keyDown(terminal.textarea!, { key, code: key, keyCode: code, repeat });
    }
  }

  expect(sent).toEqual([
    ...Array(3).fill('\r'),
    ...Array(3).fill('\x7f'),
    ...Array(3).fill('\x1b[3~'),
  ]);
});
