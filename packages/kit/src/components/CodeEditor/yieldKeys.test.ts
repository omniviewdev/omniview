// @vitest-environment jsdom
import { describe, expect, it, vi } from 'vitest';
import type * as Engine from 'monaco-editor/esm/vs/editor/editor.api.js';
import { followEditorAppChords, setEditorAppChords } from './appChords';

const engine = vi.hoisted(() => ({ added: [] as Array<{ rules: unknown; dispose: () => void }> }));
vi.mock('monaco-editor/esm/vs/editor/editor.api.js', async (original) => {
  const actual = await original<typeof Engine>();
  return {
    ...actual,
    editor: {
      addKeybindingRules: (rules: unknown) => {
        const held = { rules, dispose: vi.fn() };
        engine.added.push(held);
        return held;
      },
    },
  };
});

const { KeyCode, KeyMod } = await import('monaco-editor/esm/vs/editor/editor.api.js');
const { keybindingOf, yieldKeys } = await import('./yieldKeys');

describe("the application's chords in the editors", () => {
  it('are written as the engine binds them, on a Mac and elsewhere', () => {
    expect(keybindingOf('Mod+K', true)).toBe(KeyMod.CtrlCmd | KeyCode.KeyK);
    expect(keybindingOf('Control+Tab', true)).toBe(KeyMod.WinCtrl | KeyCode.Tab);
    expect(keybindingOf('Control+Tab', false)).toBe(KeyMod.CtrlCmd | KeyCode.Tab);
    expect(keybindingOf('Mod+Shift+]', true)).toBe(
      KeyMod.CtrlCmd | KeyMod.Shift | KeyCode.BracketRight,
    );
    expect(keybindingOf('Control+Alt+1', false)).toBe(KeyMod.CtrlCmd | KeyMod.Alt | KeyCode.Digit1);
    expect(keybindingOf('Mod+Plus', true)).toBe(KeyMod.CtrlCmd | KeyMod.Shift | KeyCode.Equal);
    expect(keybindingOf('Mod+F12', true)).toBe(KeyMod.CtrlCmd | KeyCode.F12);
  });

  it('are taken off the engine as they are said, each telling replacing the last', () => {
    const stop = followEditorAppChords(yieldKeys);
    setEditorAppChords(['Mod+K', 'Mod+J']);
    expect(engine.added.at(-1)?.rules).toEqual([
      { keybinding: keybindingOf('Mod+K', false), command: null },
      { keybinding: keybindingOf('Mod+J', false), command: null },
    ]);
    const first = engine.added.at(-1)!;
    setEditorAppChords(['Mod+P']);
    expect(first.dispose).toHaveBeenCalled();
    expect(engine.added.at(-1)?.rules).toEqual([
      { keybinding: keybindingOf('Mod+P', false), command: null },
    ]);
    stop();
    setEditorAppChords([]);
    expect(engine.added.at(-1)?.rules).toEqual([
      { keybinding: keybindingOf('Mod+P', false), command: null },
    ]);
  });
});
