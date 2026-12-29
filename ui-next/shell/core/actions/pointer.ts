/** The JSON pointer (RFC 6901) of a path into a value: a member name for each object it goes through, an index for each list. */
export const pointerOf = (path: ReadonlyArray<string | number>): string =>
  path.map((name) => `/${String(name).replaceAll('~', '~0').replaceAll('/', '~1')}`).join('');

/** Whether the pointer names the value at `root` or one inside it. */
export const isWithin = (pointer: string, root: string): boolean =>
  pointer === root || pointer.startsWith(`${root}/`);
