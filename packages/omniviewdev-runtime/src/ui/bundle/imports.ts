// What a `System.register` bundle needs, read from its text without running any of it. The module states its dependencies where it registers
// (`System.register(["react", "./chunk.js"], …)`). The text is a plugin's: what is read from it is capped as it is read, and a list this does not
// cover is refused rather than read in part.

const MAX_NAMES = 256;

/** A registration and the `[` that opens its list. A name, if the module has one, comes first. */
const REGISTRATION = /System\.register\(\s*(?:(['"])(?:(?!\1).)*\1\s*,\s*)?\[/;
/**
 * The next thing in a list: the `]` that closes it, or one quoted name of at most 512 characters and the comma or `]` that follows it. A name holds no
 * backslash: an escaped name is another name once the bundle runs, and nothing here decodes it.
 */
const ITEM = /\s*(?:\]|(['"])((?:(?!\1)[^\\]){0,512})\1\s*(?:,|(?=\])))/y;
const HIDDEN = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u;

const UNREADABLE = 'The bundle\'s dependency list cannot be read.';

/**
 * The dependency list of the first registration in `source`, or undefined when the text registers nothing. Throws when the list holds anything but
 * quoted names, more than 256 of them, a name over 512 characters, or a name with a control or format character.
 */
export function readDependencies(source: string): readonly string[] | undefined {
  const registration = REGISTRATION.exec(source);
  if (registration === null) {
    return undefined;
  }

  const names: string[] = [];
  ITEM.lastIndex = registration.index + registration[0].length;
  for (;;) {
    const item = ITEM.exec(source);
    if (item === null) {
      throw new Error(UNREADABLE);
    }

    const name = item[2];
    if (name === undefined) {
      return names;
    }

    if (names.length === MAX_NAMES || HIDDEN.test(name)) {
      throw new Error(UNREADABLE);
    }

    names.push(name);
  }
}
