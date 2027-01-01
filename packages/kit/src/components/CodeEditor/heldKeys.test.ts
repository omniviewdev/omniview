// @vitest-environment jsdom
import { fireEvent } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { guardHeldKeys } from '../../../../../ui-next/shell/heldKey';

// jsdom draws nothing: the editor asks a canvas for the scale of its pixels, and paints its minimap on one.
const canvas = new Proxy(
  {},
  {
    get: (_canvas, name) =>
      name === 'measureText'
        ? () => ({ width: 7 })
        : name === 'getImageData' || name === 'createImageData'
          ? (_x: number, _y: number, width = 1, height = 1) => ({
              data: new Uint8ClampedArray(4 * width * height),
            })
          : () => undefined,
    set: () => true,
  },
);

it('writes a line for every repeat of a held Enter in the code editor, and takes a letter for every one of Backspace', async () => {
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(canvas as never);
  vi.stubGlobal('matchMedia', () => ({
    matches: false,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
  }));
  Object.assign(performance, { mark: () => undefined, measure: () => undefined });
  const { editor } = await import('monaco-editor/esm/vs/editor/editor.api.js');
  const box = document.createElement('div');
  document.body.append(box);
  const made = editor.create(box, { value: 'one two', dimension: { width: 400, height: 200 } });
  const stop = guardHeldKeys(window);
  made.focus();
  // The keys go to its own field. What it leaves to the engine, an Enter, the engine writes there and says so.
  const hold = (key: string, keyCode: number) => {
    for (const repeat of [false, true, true]) {
      const field = document.activeElement as HTMLTextAreaElement;
      if (fireEvent.keyDown(field, { key, code: key, keyCode, repeat }) && key === 'Enter') {
        field.setRangeText('\n', field.selectionStart, field.selectionEnd, 'end');
        fireEvent.input(field, { inputType: 'insertLineBreak' });
      }
    }
  };

  made.setPosition({ lineNumber: 1, column: 8 });
  expect(box.contains(document.activeElement)).toBe(true);
  hold('Backspace', 8);
  expect(made.getValue()).toBe('one ');
  hold('Enter', 13);
  expect(made.getModel()?.getLineCount()).toBe(4);
  stop();
  made.dispose();
  box.remove();
}, 60_000);
