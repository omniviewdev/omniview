import { cleanup, fireEvent, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { useQuitChord } from './useQuitChord';

function focused(tag: string, className = '') {
  const element = document.createElement(tag);
  element.className = className;
  element.tabIndex = 0;
  document.body.append(element);
  element.focus();
  return element;
}

afterEach(() => {
  cleanup();
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

describe('Control Q', () => {
  it('quits from a button, a text field and an editor, and belongs to a terminal that has the focus (XON)', () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('Linux x86_64');
    const quit = vi.fn();
    renderHook(() => {
      useQuitChord(quit);
    });

    for (const target of [focused('button'), focused('input'), focused('div', 'cm-editor')]) {
      fireEvent.keyDown(target, { key: 'q', code: 'KeyQ', ctrlKey: true });
    }

    expect(quit).toHaveBeenCalledTimes(3);

    const terminal = fireEvent.keyDown(focused('div', 'xterm'), {
      key: 'q',
      code: 'KeyQ',
      ctrlKey: true,
    });
    expect(terminal, 'the key is left to the terminal').toBe(true);
    expect(quit).toHaveBeenCalledTimes(3);
  });

  it("is Linux's alone: no quit on Windows or a Mac", () => {
    const quit = vi.fn();
    for (const platform of ['Win32', 'MacIntel']) {
      vi.spyOn(navigator, 'platform', 'get').mockReturnValue(platform);
      renderHook(() => {
        useQuitChord(quit);
      });

      fireEvent.keyDown(focused('button'), { key: 'q', code: 'KeyQ', ctrlKey: true });
    }

    expect(quit).not.toHaveBeenCalled();
  });
});
