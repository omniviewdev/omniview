// What reading a value that came over the wire needs: its members are `unknown` until the reader has looked at each it uses. The guards of the page are these, defined once.

/** A list of text. */
export const isStrings = (value: unknown): value is string[] =>
  Array.isArray(value) && value.every((item) => typeof item === 'string');
