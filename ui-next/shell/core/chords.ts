// The tab chords (ch16 S41, S47, S52) as a function from a key event to what it asks. Framework-free: the DOM adapter (../tabs/useTabChords.ts) reads the
// event and runs the answer. The native chord is Command on macOS and Control elsewhere (`mod`); a browser never receives it (it closes its own tab), so the mock binds
// a web alternate, Control and Option together, and the shell answers both: the one that is bound in the running mode is the one a user presses.
//
//   close  W        the tab on screen            (S41: Command W, web Control Option W)
//   jump   1 to 8   the Nth tab of the strip     (S47: Command 1 to 8, web Control Option 1 to 8)
//   last   9        the last tab, whatever N     (S47: Command 9)
//   reopen T        the tab closed last          (S43: Command Shift T, web Control Option Shift T; in the app's own window on Windows and Linux its menu owns Control Shift T, so there only Control Option Shift T)
//   next   Tab      the tab to the right         (S48: Control Tab, Command Shift ], web Control Option Right; previous is the mirror: Control Shift Tab, Command Shift [, Control Option Left)

export type Platform = 'mac' | 'other';

/** What a key event says. `code` is the physical key: Option turns a letter into another character on a Mac, and a layout moves the digits, but the key stays where it is. */
export type KeyLike = {
  readonly code: string;
  readonly metaKey: boolean;
  readonly ctrlKey: boolean;
  readonly altKey: boolean;
  readonly shiftKey: boolean;
  readonly isComposing?: boolean | undefined;
  readonly keyCode?: number | undefined;
  readonly defaultPrevented?: boolean | undefined;
  /** What the platform says of a modifier: the one thing that tells AltGr (Control and Alt together, typing a character) from the Control and Option chord. */
  readonly getModifierState?: ((key: string) => boolean) | undefined;
};

export type TabChord = { readonly action: 'close' | 'reopen' | 'next' | 'previous' | 'last' } | { readonly action: 'jump'; readonly n: number };

const DIGIT = /^Digit([1-9])$/;

/** Keyboard input that belongs to a composition or a handler that got it first. */
export function ignoresChord(event: KeyLike): boolean {
  return event.defaultPrevented === true || event.isComposing === true || event.keyCode === 229 || event.getModifierState?.('AltGraph') === true;
}

const MOD = 1;
const CONTROL = 2;
const ALT = 4;
const SHIFT = 8;
const META = 16;
const MODIFIER_NAMES: readonly string[] = ['Mod', 'Control', 'Alt', 'Shift', 'Meta'];
const OTHER_LABELS: readonly string[] = ['Ctrl', 'Ctrl', 'Alt', 'Shift', 'Meta'];
const MAC_LABELS: readonly string[] = ['⌘', '⌃', '⌥', '⇧', '⌘'];
const OTHER_WORDS: readonly string[] = ['Control', 'Control', 'Alt', 'Shift', 'Meta'];
const MAC_WORDS: readonly string[] = ['Command', 'Control', 'Option', 'Shift', 'Command'];

const NAMED_KEYS = {
  ArrowDown: true, ArrowLeft: true, ArrowRight: true, ArrowUp: true, Backspace: true, Delete: true, End: true, Enter: true, Escape: true,
  Home: true, Insert: true, PageDown: true, PageUp: true, Plus: true, Space: true, Tab: true,
};
const SIMPLE_KEY = /^[A-Z0-9`=[\]\\;',./-]$/;
const FUNCTION_KEY = /^F(?:[1-9]|1[0-9]|2[0-4])$/;
const CODE_KEYS: Readonly<Record<string, string | undefined>> = {
  Backquote: '`', Minus: '-', Equal: '=', BracketLeft: '[', BracketRight: ']',
  Backslash: '\\', Semicolon: ';', Quote: '\'', Comma: ',', Period: '.', Slash: '/', NumpadAdd: 'Plus',
};
const LABEL_KEYS: Readonly<Record<string, string | undefined>> = {
  ArrowLeft: '←', ArrowRight: '→', ArrowUp: '↑', ArrowDown: '↓', Plus: '+', PageUp: 'Page Up', PageDown: 'Page Down',
};
const WORD_KEYS: Readonly<Record<string, string | undefined>> = {
  ArrowLeft: 'Arrow Left', ArrowRight: 'Arrow Right', ArrowUp: 'Arrow Up', ArrowDown: 'Arrow Down', PageUp: 'Page Up', PageDown: 'Page Down',
};

type ParsedChord = { readonly modifiers: number; readonly key: string };

/** Match the SDK grammar in plugin-sdk/pkg/action/chord.go. Syntax alone never grants a binding. */
export function parseChord(chord: string): ParsedChord | undefined {
  let modifiers = 0;
  let previous = -1;
  const parts = chord.split('+');
  const key = parts.pop()!;
  for (const part of parts) {
    const index = MODIFIER_NAMES.indexOf(part);
    if (index <= previous) {
      return undefined;
    }

    modifiers |= 1 << index;
    previous = index;
  }

  if ((modifiers & MOD) !== 0 && (modifiers & (CONTROL | META)) !== 0) {
    return undefined;
  }

  if (!SIMPLE_KEY.test(key) && !FUNCTION_KEY.test(key) && !Object.hasOwn(NAMED_KEYS, key)) {
    return undefined;
  }

  return { modifiers, key };
}

function spellChord(modifiers: number, key: string, names: readonly string[], separator: string): string {
  let text = '';
  for (let i = 0; i < names.length; i += 1) {
    if ((modifiers & (1 << i)) !== 0) {
      text += names[i] + separator;
    }
  }

  return text + key;
}

/** The physical chord on this platform, for equality across explicit and Mod spellings. */
export function resolveChord(chord: string, platform: Platform): string | undefined {
  const parsed = parseChord(chord);
  if (parsed === undefined) {
    return undefined;
  }

  const modifiers = (parsed.modifiers & MOD) === 0
    ? parsed.modifiers
    : (parsed.modifiers & ~MOD) | (platform === 'mac' ? META : CONTROL);
  return spellChord(modifiers, parsed.key, MODIFIER_NAMES, '+');
}

export function formatChord(chord: string, platform: Platform, style: 'glyph' | 'words' = 'glyph'): string {
  const parsed = parseChord(chord);
  if (parsed === undefined) {
    return chord;
  }

  const mac = platform === 'mac';
  if (style === 'words') {
    return spellChord(parsed.modifiers, WORD_KEYS[parsed.key] ?? parsed.key, mac ? MAC_WORDS : OTHER_WORDS, '+');
  }

  return spellChord(parsed.modifiers, LABEL_KEYS[parsed.key] ?? parsed.key, mac ? MAC_LABELS : OTHER_LABELS, mac ? '' : '+');
}

/** Read a physical key as SDK notation. The focused shortcut recorder can read a press it already prevented. */
export function chordFromEvent(event: KeyLike & { readonly key?: string | undefined }, platform: Platform): string | undefined {
  if (event.isComposing === true || event.keyCode === 229 || event.getModifierState?.('AltGraph') === true ||
      event.key === 'Dead' || event.key === 'Process' || event.key === 'Unidentified') {
    return undefined;
  }

  const code = event.code;
  let key: string;
  if (/^Key[A-Z]$/.test(code) || /^Digit[0-9]$/.test(code)) {
    key = code.slice(-1);
  } else {
    key = Object.hasOwn(CODE_KEYS, code) ? CODE_KEYS[code] ?? code : code;
    if (code === '' && event.key !== undefined) {
      key = event.key === ' ' ? 'Space' : event.key === '+' ? 'Plus' : /^[a-z]$/.test(event.key) ? event.key.toUpperCase() : event.key;
    }
  }

  if (!SIMPLE_KEY.test(key) && !FUNCTION_KEY.test(key) && !Object.hasOwn(NAMED_KEYS, key)) {
    return undefined;
  }

  let modifiers = (event.ctrlKey ? CONTROL : 0) | (event.altKey ? ALT : 0) | (event.shiftKey ? SHIFT : 0) | (event.metaKey ? META : 0);
  const primary = platform === 'mac' ? META : CONTROL;
  if ((modifiers & (CONTROL | META)) === primary) {
    modifiers = (modifiers & ~primary) | MOD;
  }

  return spellChord(modifiers, key, MODIFIER_NAMES, '+');
}

const ACCESS_KEYS = {
  ArrowDown: true, ArrowLeft: true, ArrowRight: true, ArrowUp: true, Backspace: true, Delete: true, End: true, Enter: true,
  Home: true, Insert: true, PageDown: true, PageUp: true, Space: true, F1: true, F3: true, F5: true, F6: true, F7: true, F10: true, F11: true, F12: true,
};
const PRIMARY_KEYS = {
  A: true, C: true, F: true, J: true, K: true, L: true, N: true, P: true, R: true, S: true, T: true, V: true, W: true, X: true, Z: true,
  ',': true, Plus: true, '=': true, '-': true,
};
const SHIFT_PRIMARY_KEYS = { E: true, F: true, T: true, W: true, '[': true, ']': true, '=': true, Plus: true };
const WEB_KEYS = { ArrowLeft: true, ArrowRight: true, J: true, W: true, ',': true };
const MAC_PANE_KEYS = { ArrowDown: true, ArrowLeft: true, ArrowRight: true, ArrowUp: true, '[': true, ']': true, H: true };

function reservedPhysicalChord(modifiers: number, key: string): boolean {
  // The SDK's fixed list covers shell bindings and desktop menus. The host also keeps editing,
  // browser accelerators and unmodified navigation/activation keys available to their owners.
  if (key === 'Tab' || key === 'Escape') {
    return true;
  }

  switch (modifiers) {
    case 0:
    case SHIFT:
      return Object.hasOwn(ACCESS_KEYS, key);
    case CONTROL:
    case META:
      return /^[0-9]$/.test(key) || Object.hasOwn(PRIMARY_KEYS, key) ||
        (modifiers === META ? key === 'H' || key === 'M' || key === 'Q' : key === 'Y');
    case CONTROL | SHIFT:
      return Object.hasOwn(SHIFT_PRIMARY_KEYS, key) || key === 'J' || key === '`' || key === 'ArrowLeft' || key === 'ArrowRight';
    case META | SHIFT:
      return Object.hasOwn(SHIFT_PRIMARY_KEYS, key) || key === 'J' || key === 'Z';
    case CONTROL | ALT:
      return /^[1-9]$/.test(key) || Object.hasOwn(WEB_KEYS, key) || key === 'Delete';
    case CONTROL | ALT | SHIFT:
      return key === 'J' || key === 'T';
    case ALT:
      return key === 'F4' || key === 'F2' || key === 'ArrowLeft' || key === 'ArrowRight';
    case ALT | META:
      return Object.hasOwn(MAC_PANE_KEYS, key);
    case ALT | SHIFT | META:
      return key === 'V' || key === '.' || key === ',';
    default:
      return false;
  }
}

/** Mod bindings may not mask a reserved key on either platform. */
export function isReservedChord(chord: string): boolean {
  const parsed = parseChord(chord);
  if (parsed === undefined) {
    return false;
  }

  const { modifiers, key } = parsed;
  return (modifiers & MOD) === 0
    ? reservedPhysicalChord(modifiers, key)
    : reservedPhysicalChord((modifiers & ~MOD) | CONTROL, key) || reservedPhysicalChord((modifiers & ~MOD) | META, key);
}

/** The platform a user agent string names: the one place the shell tells a Mac from the rest. */
export function platformOf(scope: { readonly platform?: string | undefined; readonly userAgent?: string | undefined } | undefined): Platform {
  return /mac/i.test(scope?.platform ?? scope?.userAgent ?? '') ? 'mac' : 'other';
}

/**
 * The chord a key event is, or `undefined`. Shift with a chord is another chord (reopen, next, previous: close and the digits have none), and a key something else already took is theirs. `appWindow` is whether the page is in the app's own window and not
 * in a browser tab, which keeps every chord (the default).
 */
export function chordOf(event: KeyLike, platform: Platform, appWindow = false): TabChord | undefined {
  if (ignoresChord(event)) {
    return undefined;
  }

  // Control Tab is the same key on every platform (Command Tab is the system's), so it is neither the native chord nor the web alternate.
  if (event.code === 'Tab' && event.ctrlKey && !event.metaKey && !event.altKey) {
    return { action: event.shiftKey ? 'previous' : 'next' };
  }

  const native = platform === 'mac' ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey;
  const web = event.ctrlKey && event.altKey && !event.metaKey;
  if ((!native || event.altKey) && !web) {
    return undefined;
  }

  const mod = native && !event.altKey;
  if (event.shiftKey) {
    const mac = platform === 'mac';
    // The app's menu owns Control Shift T in its own window on Windows and Linux (New Terminal): there reopen is the alternate alone.
    if (event.code === 'KeyT') {
      return web || mac || !appWindow ? { action: 'reopen' } : undefined;
    }

    return mod && mac && event.code === 'BracketRight' ? { action: 'next' } : mod && mac && event.code === 'BracketLeft' ? { action: 'previous' } : undefined;
  }

  if (web && (event.code === 'ArrowRight' || event.code === 'ArrowLeft')) {
    return { action: event.code === 'ArrowRight' ? 'next' : 'previous' };
  }

  if (event.code === 'KeyW') {
    return { action: 'close' };
  }

  const digit = DIGIT.exec(event.code)?.[1];
  if (digit === undefined) {
    return undefined;
  }

  const n = Number(digit);
  return n === 9 ? { action: 'last' } : { action: 'jump', n };
}

export type PanelChord = { readonly action: 'toggle' | 'maximize' } | { readonly action: 'close-session' };

/**
 * The panel's chords (ch16 S106, S118) as a function from a key event to what it asks. Toggle is Command J on a Mac and Control J elsewhere, and Control Option J where a browser keeps the
 * first for itself, from anywhere in the window. Close session is Command W on a Mac and Control Shift W elsewhere (Control W stays Close tab: the page's chord applies outside the panel),
 * and Control Option W for the web, and only while the focus is in the panel: `inPanel`. Shift with Command J maximizes or restores the panel. A key something else already took,
 * a composition and AltGr are not chords.
 */
export function panelChordOf(event: KeyLike, platform: Platform, inPanel: boolean): PanelChord | undefined {
  if (ignoresChord(event)) {
    return undefined;
  }

  const web = event.ctrlKey && event.altKey && !event.metaKey && !event.shiftKey;
  const native = platform === 'mac' ? event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey : event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey;
  if (event.code === 'KeyJ') {
    if (event.shiftKey && ((platform === 'mac' && event.metaKey && !event.ctrlKey && !event.altKey) ||
      (event.ctrlKey && event.altKey && !event.metaKey))) {
      return { action: 'maximize' };
    }

    return native || web ? { action: 'toggle' } : undefined;
  }

  if (event.code !== 'KeyW' || !inPanel) {
    return undefined;
  }

  const close = platform === 'mac' ? native : event.ctrlKey && event.shiftKey && !event.metaKey && !event.altKey;
  return close || web ? { action: 'close-session' } : undefined;
}

/** What a pane chord asks: to move the keyboard to the next or previous pane of the tool on screen (wrapping), or to the pane to the left, right, above or below. */
export type PaneChord = { readonly action: 'next' | 'previous' | 'left' | 'right' | 'up' | 'down' };

export function paneChordOf(event: KeyLike, platform: Platform, inPanel: boolean): PaneChord | undefined {
  if (!inPanel || ignoresChord(event)) {
    return undefined;
  }

  // Command Option on a Mac (VS Code's). Elsewhere Alt and the arrows are the shell's (word movement) and Control without Shift is the terminal's, so the chord is Control Shift.
  const held = platform === 'mac' ? event.metaKey && event.altKey && !event.ctrlKey && !event.shiftKey : event.ctrlKey && event.shiftKey && !event.metaKey && !event.altKey;
  if (!held) {
    return undefined;
  }

  switch (event.code) {
    case 'ArrowLeft':
      return { action: 'left' };
    case 'ArrowRight':
      return { action: 'right' };
    // Control Shift Up and Down select the output of the previous and the next command in a terminal: not here.
    case 'ArrowUp':
      return platform === 'mac' ? { action: 'up' } : undefined;
    case 'ArrowDown':
      return platform === 'mac' ? { action: 'down' } : undefined;
    case 'BracketRight':
      return { action: 'next' };
    case 'BracketLeft':
      return { action: 'previous' };
    default:
      return undefined;
  }
}
