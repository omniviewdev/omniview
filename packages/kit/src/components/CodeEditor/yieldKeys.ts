import {
  editor,
  KeyCode,
  KeyMod,
  type IDisposable,
} from 'monaco-editor/esm/vs/editor/editor.api.js';

/** The keys of a chord's notation that are no letter or digit, as the engine names them. */
const NAMED: Readonly<Record<string, KeyCode | undefined>> = {
  '[': KeyCode.BracketLeft,
  ']': KeyCode.BracketRight,
  ',': KeyCode.Comma,
  '.': KeyCode.Period,
  '/': KeyCode.Slash,
  '`': KeyCode.Backquote,
  '-': KeyCode.Minus,
  '=': KeyCode.Equal,
  Plus: KeyCode.Equal,
  ';': KeyCode.Semicolon,
  "'": KeyCode.Quote,
  '\\': KeyCode.Backslash,
  ArrowUp: KeyCode.UpArrow,
  ArrowDown: KeyCode.DownArrow,
  ArrowLeft: KeyCode.LeftArrow,
  ArrowRight: KeyCode.RightArrow,
  Tab: KeyCode.Tab,
  Enter: KeyCode.Enter,
  Escape: KeyCode.Escape,
  Space: KeyCode.Space,
  Backspace: KeyCode.Backspace,
  Delete: KeyCode.Delete,
  Home: KeyCode.Home,
  End: KeyCode.End,
  PageUp: KeyCode.PageUp,
  PageDown: KeyCode.PageDown,
};

function keyOf(name: string): KeyCode | undefined {
  if (/^[A-Z]$/i.test(name)) {
    return KeyCode.KeyA + (name.toUpperCase().charCodeAt(0) - 65);
  }

  if (/^[0-9]$/.test(name)) {
    return KeyCode.Digit0 + Number(name);
  }

  const fn = /^F([1-9]|1[0-2])$/.exec(name);
  return fn === null ? NAMED[name] : KeyCode.F1 + (Number(fn[1]) - 1);
}

/** A chord as the engine binds it. `Mod` is its own word for Command on a Mac and Control elsewhere, and its `WinCtrl` the Mac's Control. */
export function keybindingOf(chord: string, mac: boolean): number | undefined {
  const parts = chord.split('+');
  const name = parts.pop() ?? '';
  const key = keyOf(name);
  if (key === undefined) {
    return undefined;
  }

  // The plus sign is typed with Shift on the key of `=`.
  let binding: number = name === 'Plus' ? key | KeyMod.Shift : key;
  for (const part of parts) {
    if (part === 'Mod' || (part === 'Meta' && mac) || (part === 'Control' && !mac)) {
      binding |= KeyMod.CtrlCmd;
    } else if (part === 'Control' || part === 'Meta') {
      binding |= KeyMod.WinCtrl;
    } else if (part === 'Alt') {
      binding |= KeyMod.Alt;
    } else if (part === 'Shift') {
      binding |= KeyMod.Shift;
    }
  }

  return binding;
}

let yielded: IDisposable | undefined;

/**
 * Takes the engine's own commands off the application's chords, for every editor of the window. Each call replaces the last. A rule with no command is the last word on its first stroke: the engine then neither runs a command of its own on it,
 * nor waits for a second stroke, nor takes the event. The application's list is told to this by the entry (`useEditorSurface.ts`): the runtime is a build of its own and shares no state with it.
 */
export function yieldKeys(chords: readonly string[]): void {
  yielded?.dispose();
  const mac = typeof navigator !== 'undefined' && navigator.userAgent.includes('Macintosh');
  yielded =
    chords.length === 0
      ? undefined
      : editor.addKeybindingRules(
          chords.flatMap((chord) => {
            const keybinding = keybindingOf(chord, mac);
            return keybinding === undefined ? [] : [{ keybinding, command: null }];
          }),
        );
}
