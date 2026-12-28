/** The two ways the kit writes keys: the Mac's glyphs, or words for Windows and Linux. */
export type KeyboardPlatform = 'mac' | 'other';

// The one place a chord is written for a person. The SDK's grammar (`Mod+Shift+T`; `Mod` is Command on a Mac and Control elsewhere) is the input; a part that has no grammar passes the text
// another platform wrote (`⌘⇧T`, `Ctrl+Shift+T`), and the tables below still give each key its cap and its spoken word.

const MODIFIERS = ['Mod', 'Control', 'Alt', 'Shift', 'Meta'] as const;
const MODIFIER_SET = new Set<string>(MODIFIERS);

// The words another platform wrote. `Ctrl` is no word of the grammar; a chord carrying one is already spelled for a person, so its words pass through unremapped and keep their pluses. A key the grammar lacks that is no such word (`F5`) is just a key, not written text.
const WRITTEN_WORDS: Record<string, true> = {
  Ctrl: true,
  Win: true,
  Super: true,
  Command: true,
  Option: true,
};
const WRITTEN_SPOKEN: Readonly<Record<string, string>> = {
  Ctrl: 'Control',
  Win: 'Windows',
  Super: 'Super',
  Command: 'Command',
  Option: 'Option',
};
const WRITTEN_KEYS: Readonly<Record<string, string>> = {
  Ctrl: 'Control',
  Win: 'Meta',
  Super: 'Meta',
  Command: 'Meta',
  Option: 'Alt',
};
const written = (parts: readonly string[]): boolean => parts.some((part) => part in WRITTEN_WORDS);

const GLYPHS: Readonly<Record<KeyboardPlatform, Readonly<Record<string, string>>>> = {
  mac: {
    Mod: '⌘',
    Control: '⌃',
    Alt: '⌥',
    Shift: '⇧',
    Meta: '⌘',
    Enter: '↵',
    ArrowRight: '→',
    ArrowLeft: '←',
    ArrowUp: '↑',
    ArrowDown: '↓',
    Escape: 'Esc',
    Plus: '+',
    PageUp: 'Page Up',
    PageDown: 'Page Down',
  },
  other: {
    Mod: 'Ctrl',
    Control: 'Ctrl',
    Alt: 'Alt',
    Shift: 'Shift',
    Meta: 'Meta',
    Enter: 'Enter',
    ArrowRight: '→',
    ArrowLeft: '←',
    ArrowUp: '↑',
    ArrowDown: '↓',
    Escape: 'Esc',
    Plus: '+',
    PageUp: 'Page Up',
    PageDown: 'Page Down',
  },
};
const NAMES: Readonly<Record<KeyboardPlatform, Readonly<Record<string, string>>>> = {
  mac: {
    Mod: 'Command',
    Control: 'Control',
    Alt: 'Option',
    Shift: 'Shift',
    Meta: 'Command',
    ArrowRight: 'Right Arrow',
    ArrowLeft: 'Left Arrow',
    ArrowUp: 'Up Arrow',
    ArrowDown: 'Down Arrow',
    Plus: 'Plus',
    PageUp: 'Page Up',
    PageDown: 'Page Down',
  },
  other: {
    Mod: 'Control',
    Control: 'Control',
    Alt: 'Alt',
    Shift: 'Shift',
    Meta: 'Meta',
    ArrowRight: 'Right Arrow',
    ArrowLeft: 'Left Arrow',
    ArrowUp: 'Up Arrow',
    ArrowDown: 'Down Arrow',
    Plus: 'Plus',
    PageUp: 'Page Up',
    PageDown: 'Page Down',
  },
};

/** The names of the single glyphs the tables above draw, for text that arrives already written in glyphs (`⌘⇧T`). */
const GLYPH_NAMES: Readonly<Record<string, string>> = {
  '⌘': 'Command',
  '⌥': 'Option',
  '⇧': 'Shift',
  '⌃': 'Control',
  '↵': 'Enter',
  '→': 'Right Arrow',
  '←': 'Left Arrow',
  '↑': 'Up Arrow',
  '↓': 'Down Arrow',
  '+': 'Plus',
};

let userAgentValue: string | undefined;
let detected: KeyboardPlatform = 'other';

/** The platform this window writes keys for, from the user agent. The value is re-read, so a host that states another platform (a test, a mocked runner) gets that platform's keys; a string compare on an unchanged string is the whole cost. */
export function keyboardPlatform(): KeyboardPlatform {
  const scope =
    typeof navigator === 'undefined'
      ? undefined
      : (navigator as unknown as {
          readonly platform?: string | undefined;
          readonly userAgent?: string | undefined;
        });
  const value = scope?.platform ?? scope?.userAgent ?? '';
  if (value !== userAgentValue) {
    userAgentValue = value;
    // Apple's tablets and phones write the Command key too, as the old `isApple` of the docs site knew.
    detected = /mac|iPad|iPhone/i.test(value) ? 'mac' : 'other';
  }

  return detected;
}

const GRAMMAR_KEYS = new Set<string>(Object.keys(GLYPHS.mac));

/** A plus between two keys divides them; a plus at an edge or against another plus is the key itself: `Alt++` is Alt and the Plus key, not a chord with a hole in it. */
const splitChord = (chord: string): string[] =>
  chord.split(/(?<=\S)\+(?=\S)/).filter((part) => part !== '');

/** The parts of a chord: its modifiers in the order of the grammar, then its keys. A hint that is no chord (`Esc`) is its keys alone. Text that is not the grammar keeps its own order: `Ctrl+Alt+,` is already written, and `Ctrl` is not a word of the grammar to move. */
function partsOf(chord: string): string[] {
  const parts = splitChord(chord);
  if (
    !parts.some((part) => MODIFIER_SET.has(part)) ||
    !parts.every((part) => MODIFIER_SET.has(part) || GRAMMAR_KEYS.has(part) || part.length === 1)
  ) {
    return parts;
  }

  return [
    ...MODIFIERS.filter((modifier) => parts.includes(modifier)),
    ...parts.filter((part) => !MODIFIER_SET.has(part)),
  ];
}

/** The plus that stands between the caps of a chord: pluses between words off a Mac, none between a Mac's glyphs. Text already written for another platform keeps its pluses (`Ctrl+Alt+O` keeps them on a Mac too); a key the grammar lacks that is no written word (`F5`) is just a key. */
export function keyJoiner(input: string, platform: KeyboardPlatform): string {
  const parts = splitChord(input);
  if (parts.length < 2) {
    return '';
  }

  return platform !== 'mac' || written(parts) ? '+' : '';
}

/** A chord as it is drawn: glyphs joined with nothing on a Mac (`⌘⇧↵`), words joined with a plus elsewhere (`Ctrl+Shift+Enter`). A key the tables do not know is itself. */
export function chordGlyphs(chord: string, platform: KeyboardPlatform): string {
  const parts = partsOf(chord);
  if (written(parts)) {
    return parts.join('+');
  }

  const table = GLYPHS[platform];
  return parts.map((part) => table[part] ?? part).join(platform === 'mac' ? '' : '+');
}

/** The same chord as a screen reader says it: in words, never in glyphs (`Command Shift Enter`). */
export function chordName(chord: string, platform: KeyboardPlatform): string {
  const table = NAMES[platform];
  return partsOf(chord)
    .map((part) => WRITTEN_SPOKEN[part] ?? table[part] ?? part)
    .join(' ');
}

/** The chord as `aria-keyshortcuts` writes it: `Meta+K`, `Control+K`. */
export function chordKeys(chord: string, platform: KeyboardPlatform): string {
  return partsOf(chord)
    .map((part) =>
      part === 'Mod' ? (platform === 'mac' ? 'Meta' : 'Control') : (WRITTEN_KEYS[part] ?? part),
    )
    .join('+');
}

/** One key of a hint: the glyphs it shows, and the word a screen reader says for it. */
export type KeyCap = { readonly glyph: string; readonly name: string };

const joiner = (platform: KeyboardPlatform): string => (platform === 'mac' ? '' : '+');

function capOf(word: string): KeyCap {
  return {
    glyph: word,
    name: word.length === 1 ? (GLYPH_NAMES[word] ?? word.toUpperCase()) : word,
  };
}

/**
 * The keys of a hint, one cap each: the parts of a chord, split further when the input is written text rather than the grammar (`⌘⇧T` becomes ⌘, ⇧ and T; `Page Up` stays one key).
 * The glyphs joined back with the platform's joiner give `chordGlyphs` for any chord the grammar has.
 */
export function keyCaps(input: string, platform: KeyboardPlatform): KeyCap[] {
  const parts = partsOf(input);
  if (written(parts)) {
    return parts.map((part) => ({
      glyph: part,
      name: WRITTEN_SPOKEN[part] ?? NAMES[platform][part] ?? GLYPH_NAMES[part] ?? part,
    }));
  }

  const table = GLYPHS[platform];
  const names = NAMES[platform];
  const caps: KeyCap[] = [];
  for (const part of parts) {
    const glyph = table[part];
    if (glyph !== undefined) {
      caps.push({ glyph, name: names[part] ?? part });
      continue;
    }

    let word = '';
    for (const character of part) {
      if (character in GLYPH_NAMES) {
        if (word !== '') {
          caps.push(capOf(word));
          word = '';
        }

        caps.push(capOf(character));
      } else {
        word += character;
      }
    }

    if (word !== '') {
      caps.push(capOf(word));
    }
  }

  return caps;
}

/** The text `keyCaps` of a chord draw in one run: the very glyphs `chordGlyphs` writes, so a part that draws caps says what a part that draws text says. */
export const capsText = (caps: readonly KeyCap[], platform: KeyboardPlatform): string =>
  caps.map((cap) => cap.glyph).join(written(caps.map((cap) => cap.glyph)) ? '+' : joiner(platform));

/** The words `keyCaps` of a chord name, for a screen reader. */
export const capsName = (caps: readonly KeyCap[]): string => caps.map((cap) => cap.name).join(' ');

/** What a recorder reads of a key event: the physical `code`, the character it made, and the modifiers held. */
export type KeyPress = {
  readonly code: string;
  readonly key?: string | undefined;
  readonly metaKey: boolean;
  readonly ctrlKey: boolean;
  readonly altKey: boolean;
  readonly shiftKey: boolean;
  readonly isComposing?: boolean | undefined;
  readonly keyCode?: number | undefined;
  readonly getModifierState?: ((key: string) => boolean) | undefined;
};

const CODE_KEYS: Readonly<Record<string, string>> = {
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
const NAMED_KEYS = new Set([
  'ArrowDown',
  'ArrowLeft',
  'ArrowRight',
  'ArrowUp',
  'Backspace',
  'Delete',
  'End',
  'Enter',
  'Escape',
  'Home',
  'Insert',
  'PageDown',
  'PageUp',
  'Plus',
  'Space',
  'Tab',
]);
const SIMPLE_KEY = /^[A-Z0-9`=[\]\\;',./-]$/;
/** A function key is a chord on its own: F1 to F24. */
const FUNCTION_KEY = /^F(?:[1-9]|1[0-9]|2[0-4])$/;

function keyNameOf(code: string, key: string | undefined): string | undefined {
  let name: string;
  if (/^Key[A-Z]$/.test(code) || /^Digit[0-9]$/.test(code)) {
    name = code.slice(-1);
  } else {
    name = CODE_KEYS[code] ?? code;
    // A remote desktop or an input method sends no usable `code`: what the key made is all there is to read.
    if ((code === '' || code === 'Unidentified' || code === 'Unknown') && key !== undefined) {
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

  return SIMPLE_KEY.test(name) || FUNCTION_KEY.test(name) || NAMED_KEYS.has(name)
    ? name
    : undefined;
}

/**
 * A key press as the SDK's chord grammar writes it (`Mod+Shift+T`), or `undefined` for a press that is no chord's: a modifier alone, a dead key, a composition, AltGr. The physical key is read, not the
 * character, since Option turns a letter into another character on a Mac. The platform's primary modifier is `Mod`.
 */
export function chordFromKeyPress(press: KeyPress, platform: KeyboardPlatform): string | undefined {
  if (
    press.isComposing === true ||
    press.keyCode === 229 ||
    press.getModifierState?.('AltGraph') === true ||
    press.key === 'Dead' ||
    press.key === 'Process' ||
    press.key === 'Unidentified'
  ) {
    return undefined;
  }

  const key = keyNameOf(press.code, press.key);
  if (key === undefined) {
    return undefined;
  }

  const primaryHeld =
    platform === 'mac' ? press.metaKey && !press.ctrlKey : press.ctrlKey && !press.metaKey;
  const parts: string[] = [];
  if (primaryHeld) {
    parts.push('Mod');
  } else if (press.ctrlKey) {
    parts.push('Control');
  }

  if (press.altKey) {
    parts.push('Alt');
  }

  if (press.shiftKey) {
    parts.push('Shift');
  }

  if (press.metaKey && !primaryHeld) {
    parts.push('Meta');
  }

  parts.push(key);
  return parts.join('+');
}

/** Whether a chord of the grammar may stand alone as a shortcut: it carries a modifier, or it is a function key. */
export function chordHasModifier(chord: string): boolean {
  const parts = splitChord(chord);
  return parts.length > 1 || FUNCTION_KEY.test(chord);
}
