// What reading a value that came over the wire needs: its members are `unknown` until the reader has looked at each it uses. The guards of the page are these, defined once.

/** An object, not a list: its members are `unknown`. */
export const isRecord = (value: unknown): value is Readonly<Record<string, unknown>> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

/** A list of text. */
export const isStrings = (value: unknown): value is string[] =>
  Array.isArray(value) && value.every((item) => typeof item === 'string');
