import { cleanup, fireEvent, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { useChordRoute } from './router';
import { customDocument, memoryBindings, memoryHost, useWindowKeymap } from './testing';
import { provideKeymapBindings } from './windowBindings';

afterEach(() => {
  cleanup();
  provideKeymapBindings(window, undefined);
  document.body.replaceChildren();
});

/** What runs when the chord a person gave the sidebar's toggle is pressed with the focus on an element of `markup`. */
async function ran(markup: string): Promise<readonly string[]> {
  const { bindings } = await memoryBindings({
    host: memoryHost(
      customDocument({ kind: 'command', command: 'host.sidebar.toggle', chord: 'Mod+Shift+Y' }),
    ),
  });
  const commands: string[] = [];
  renderHook(() => {
    useWindowKeymap(bindings);
    useChordRoute('panel', (event, { keymap }) => {
      const hit = keymap.route('panel', event);
      if (hit !== undefined) {
        event.preventDefault();
        commands.push(hit.command);
      }
    });
  });
  document.body.innerHTML = markup;
  const focus = document.body.querySelector<HTMLElement>('textarea')!;
  focus.focus();
  fireEvent.keyDown(focus, { key: 'y', code: 'KeyY', metaKey: true, shiftKey: true });
  return commands;
}

describe('a chord of the application that no one reserves', () => {
  it('runs in a code editor', async () => {
    expect(await ran('<div class="monaco-editor"><textarea></textarea></div>')).toEqual([
      'host.sidebar.toggle',
    ]);
  });

  it('is left to a plain text field', async () => {
    expect(await ran('<div><textarea></textarea></div>')).toEqual([]);
  });
});
