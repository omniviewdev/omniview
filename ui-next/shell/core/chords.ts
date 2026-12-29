// The grammar of a chord and what a key event says, shared by every route of the window's chord router (`../chords/router.ts`) and by the keymap (`./keymap`). Framework-free.
// A chord is written as the SDK writes it (plugin-sdk/pkg/action/chord.go): `Mod` is Command on a Mac and Control elsewhere, and the modifiers come in the order Mod, Control, Alt, Shift, Meta.
// What answers a chord is the keymap; this file only says what a chord is, which ones the host keeps, and how a key event is read.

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

/** A key event as the keymap reads it: the physical key and the character it made, which only a layout tells apart. */
export type KeyEventLike = KeyLike & { readonly key?: string | undefined };

/** Keyboard input that belongs to a composition or a handler that got it first. The router calls this once for every key: it is the only IME, `defaultPrevented` and AltGraph check of the window's chords. */
export function ignoresChord(event: KeyLike): boolean {
  return (
    event.defaultPrevented === true ||
    event.isComposing === true ||
    event.keyCode === 229 ||
    event.getModifierState?.('AltGraph') === true
  );
}

const MOD = 1;
const CONTROL = 2;
const ALT = 4;
const SHIFT = 8;
const META = 16;
const MODIFIER_NAMES: readonly string[] = ['Mod', 'Control', 'Alt', 'Shift', 'Meta'];

const NAMED_KEYS = {
  ArrowDown: true,
  ArrowLeft: true,
  ArrowRight: true,
  ArrowUp: true,
  Backspace: true,
  Delete: true,
  End: true,
  Enter: true,
  Escape: true,
  Home: true,
  Insert: true,
  PageDown: true,
  PageUp: true,
  Plus: true,
  Space: true,
  Tab: true,
};
const SIMPLE_KEY = /^[A-Z0-9`=[\]\\;',./-]$/;
const FUNCTION_KEY = /^F(?:[1-9]|1[0-9]|2[0-4])$/;
const CODE_KEYS: Readonly<Record<string, string | undefined>> = {
  Backquote: '`',
  Minus: '-',
  Equal: '=',
  BracketLeft: '[',
  BracketRight: ']',
  Backslash: '\\',
  Semicolon: ';',
  Quote: "'",
  Comma: ',',
  Period: '.',
  Slash: '/',
  NumpadAdd: 'Plus',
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

function spellChord(
  modifiers: number,
  key: string,
  names: readonly string[],
  separator: string,
): string {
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

  const modifiers =
    (parsed.modifiers & MOD) === 0
      ? parsed.modifiers
      : (parsed.modifiers & ~MOD) | (platform === 'mac' ? META : CONTROL);
  return spellChord(modifiers, parsed.key, MODIFIER_NAMES, '+');
}

/** A press whose `code` says no key: a remote desktop and some input methods send none, or say `Unidentified`, and a synthetic event says `Unknown`. What the key made is all there is to read. */
const UNKNOWN_CODES = { Unidentified: true, Unknown: true };

/** The name of the physical key as a chord spells it, or `undefined` for a key that is no chord's (a modifier alone, a dead key). */
function keyNameOf(code: string, key: string | undefined): string | undefined {
  let name: string;
  if (/^Key[A-Z]$/.test(code) || /^Digit[0-9]$/.test(code)) {
    name = code.slice(-1);
  } else {
    name = Object.hasOwn(CODE_KEYS, code) ? (CODE_KEYS[code] ?? code) : code;
    if ((code === '' || Object.hasOwn(UNKNOWN_CODES, code)) && key !== undefined) {
      name =
        key === ' '
          ? 'Space'
          : key === '+'
            ? 'Plus'
            : /^[a-z]$/.test(key)
              ? key.toUpperCase()
              : key;
    }
  }

  return SIMPLE_KEY.test(name) || FUNCTION_KEY.test(name) || Object.hasOwn(NAMED_KEYS, name)
    ? name
    : undefined;
}

/** Read a physical key as SDK notation. The focused shortcut recorder can read a press it already prevented. */
export function chordFromEvent(event: KeyEventLike, platform: Platform): string | undefined {
  if (
    event.isComposing === true ||
    event.keyCode === 229 ||
    event.getModifierState?.('AltGraph') === true ||
    event.key === 'Dead' ||
    event.key === 'Process' ||
    event.key === 'Unidentified'
  ) {
    return undefined;
  }

  const key = keyNameOf(event.code, event.key);
  if (key === undefined) {
    return undefined;
  }

  let modifiers =
    (event.ctrlKey ? CONTROL : 0) |
    (event.altKey ? ALT : 0) |
    (event.shiftKey ? SHIFT : 0) |
    (event.metaKey ? META : 0);
  const primary = platform === 'mac' ? META : CONTROL;
  if ((modifiers & (CONTROL | META)) === primary) {
    modifiers = (modifiers & ~primary) | MOD;
  }

  return spellChord(modifiers, key, MODIFIER_NAMES, '+');
}

/**
 * The chord a key event is, spelled as `resolveChord` spells a chord on the platform it was pressed on (no `Mod`), or `undefined` for a key that is no chord's. This is what the keymap's index is keyed by,
 * so that a keydown is one lookup. With `character`, a key that made a Latin letter is that letter and not the physical key (a Dvorak layout moves the K; the person means the K they read), and a key
 * with no Latin letter on it (a Cyrillic layout) is its physical key. A bracket is one only where the key made it: on a German keyboard its place makes `+`, which is Zoom In.
 */
export function physicalChord(event: KeyEventLike, character = false): string | undefined {
  const drawn =
    character && event.key !== undefined && /^[a-z[\]]$/iu.test(event.key)
      ? event.key.toUpperCase()
      : undefined;
  const key = drawn ?? keyNameOf(event.code, event.key);
  if (key === undefined || (character && drawn === undefined && (key === '[' || key === ']'))) {
    return undefined;
  }

  return spellChord(
    (event.ctrlKey ? CONTROL : 0) |
      (event.altKey ? ALT : 0) |
      (event.shiftKey ? SHIFT : 0) |
      (event.metaKey ? META : 0),
    key,
    MODIFIER_NAMES,
    '+',
  );
}

// The chords the host keeps, in two lists. `host` is the list the SDK reserves against a plugin's suggestion (plugin-sdk/pkg/action/chord.go, `reservedHostChord`): the keys of the window's own
// shell commands and of its native menus, which the host's defaults bind. `owners` is what the host also keeps for the thing that owns the key: editing, browser accelerators, the platform's own keys
// and unmodified navigation keys. An action may take neither (a person accepting a suggestion is held to both); a person may move a host command to any chord that is not in `owners`, so the host's own
// defaults are not reserved against them.

const ACCESS_KEYS = {
  ArrowDown: true,
  ArrowLeft: true,
  ArrowRight: true,
  ArrowUp: true,
  Backspace: true,
  Delete: true,
  End: true,
  Enter: true,
  Home: true,
  Insert: true,
  PageDown: true,
  PageUp: true,
  Space: true,
  F1: true,
  F3: true,
  F5: true,
  F6: true,
  F7: true,
  F10: true,
  F11: true,
  F12: true,
};
/** Editing and browser accelerators: select all, copy, find, address bar, new, print, save, new tab, paste, cut and undo. */
const EDITING_KEYS = {
  A: true,
  C: true,
  F: true,
  L: true,
  N: true,
  P: true,
  S: true,
  T: true,
  V: true,
  X: true,
  Z: true,
};
const MAC_PANE_KEYS = {
  ArrowDown: true,
  ArrowLeft: true,
  ArrowRight: true,
  ArrowUp: true,
  '[': true,
  ']': true,
  H: true,
};

/** The SDK's `reservedHostChord`, written for one platform's physical modifiers, and New tab (`Mod+T`), which the SDK's list does not hold. */
function hostPhysicalChord(modifiers: number, key: string): boolean {
  switch (modifiers) {
    case 0:
      return key === 'Escape' || key === 'Tab' || key === 'F6' || key === 'Backspace';
    case SHIFT:
      return key === 'Tab' || key === 'F6';
    case CONTROL:
    case META:
      if (/^[0-9]$/.test(key)) {
        return true;
      }

      switch (key) {
        case 'Tab':
        case 'T':
        case 'W':
        case 'K':
        case 'J':
        case 'B':
        case ',':
        case 'R':
        case 'Plus':
        case '=':
        case '-':
          return true;
        case 'A':
        case 'C':
        case 'H':
        case 'M':
        case 'Q':
        case 'V':
        case 'X':
        case 'Z':
          return modifiers === META;
        default:
          return false;
      }

    case CONTROL | SHIFT:
    case META | SHIFT:
      switch (key) {
        case 'E':
        case 'F':
        case 'T':
        case 'W':
        case '[':
        case ']':
          return true;
        case 'Tab':
        case '`':
        case 'ArrowLeft':
        case 'ArrowRight':
          return (modifiers & CONTROL) !== 0;
        case 'J':
        case 'Z':
          return (modifiers & META) !== 0;
        default:
          return false;
      }

    case CONTROL | ALT:
      return (
        /^[1-9]$/.test(key) ||
        key === 'ArrowLeft' ||
        key === 'ArrowRight' ||
        key === 'J' ||
        key === 'W' ||
        key === ','
      );
    case CONTROL | ALT | SHIFT:
      return key === 'J' || key === 'T';
    case ALT | META:
      return Object.hasOwn(MAC_PANE_KEYS, key);
    case ALT | SHIFT | META:
      return key === 'V' || key === '.' || key === ',';
    default:
      return false;
  }
}

/**
 * What the host keeps for editing, browsers, the platform and navigation, on top of its own list: with the chords the system takes before the page is asked, which are one system's each (Spotlight, the
 * screenshots, Lock Screen and Full Screen on a Mac; the window menu of Windows).
 */
function ownersPhysicalChord(modifiers: number, key: string, platform: Platform): boolean {
  if (key === 'Tab' || key === 'Escape') {
    return true;
  }

  switch (modifiers) {
    case 0:
    case SHIFT:
      return Object.hasOwn(ACCESS_KEYS, key);
    case CONTROL:
    case META:
      return (
        Object.hasOwn(EDITING_KEYS, key) ||
        (modifiers === META
          ? key === 'H' ||
            key === 'M' ||
            key === 'Q' ||
            (platform === 'mac' && (key === 'Space' || key === '`'))
          : key === 'Y')
      );
    case CONTROL | SHIFT:
      return (
        key === '=' || key === 'Plus' || key === 'J' || key === 'ArrowLeft' || key === 'ArrowRight'
      );
    case META | SHIFT:
      return (
        key === '=' ||
        key === 'Plus' ||
        key === 'Z' ||
        (platform === 'mac' && (key === '3' || key === '4' || key === '5'))
      );
    case CONTROL | META:
      return platform === 'mac' && (key === 'Q' || key === 'F');
    case CONTROL | ALT:
      return key === 'Delete';
    case ALT:
      return (
        key === 'F4' ||
        key === 'F2' ||
        key === 'ArrowLeft' ||
        key === 'ArrowRight' ||
        (platform === 'other' && key === 'Space')
      );
    case ALT | META:
      return key === 'H';
    case ALT | SHIFT | META:
      return key === 'V';
    default:
      return false;
  }
}

/** Whether a predicate over physical chords holds for a chord on either platform: a `Mod` chord is held to Control and to Command alike. */
function onEitherPlatform(
  chord: string,
  reserved: (modifiers: number, key: string) => boolean,
): boolean {
  const parsed = parseChord(chord);
  if (parsed === undefined) {
    return false;
  }

  const { modifiers, key } = parsed;
  return (modifiers & MOD) === 0
    ? reserved(modifiers, key)
    : reserved((modifiers & ~MOD) | CONTROL, key) || reserved((modifiers & ~MOD) | META, key);
}

/** The chords the SDK reserves against a plugin's suggestion: the host's own shell and menu keys. A person may move a host command onto one, if no binding that overlaps holds it. */
export const isHostChord = (chord: string): boolean => onEitherPlatform(chord, hostPhysicalChord);

/**
 * The chords the host keeps for editing, browsers, the platform and navigation: no binding takes one. A host command is held to the platform it is pressed on (Command Shift J is Maximize on a Mac; Control Shift J
 * is a browser's console, and the one that is not a Mac's is refused there).
 */
export function isOwnersChord(chord: string, platform: Platform): boolean {
  const parsed = parseChord(chord);
  if (parsed === undefined) {
    return false;
  }

  const modifiers =
    (parsed.modifiers & MOD) === 0
      ? parsed.modifiers
      : (parsed.modifiers & ~MOD) | (platform === 'mac' ? META : CONTROL);
  return ownersPhysicalChord(modifiers, parsed.key, platform);
}

/** Mod bindings may not mask a reserved key on either platform. An action may take no chord of either list. */
export const isReservedChord = (chord: string): boolean =>
  onEitherPlatform(
    chord,
    (modifiers, key) =>
      hostPhysicalChord(modifiers, key) ||
      ownersPhysicalChord(modifiers, key, 'mac') ||
      ownersPhysicalChord(modifiers, key, 'other'),
  );

/** The platform a user agent string names: the one place the shell tells a Mac from the rest. */
export function platformOf(
  scope:
    | { readonly platform?: string | undefined; readonly userAgent?: string | undefined }
    | undefined,
): Platform {
  return /mac/i.test(scope?.platform ?? scope?.userAgent ?? '') ? 'mac' : 'other';
}
