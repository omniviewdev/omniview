/**
 * TypeScript and Vite write every path with `/`; `path.join`, `path.resolve` and `realpathSync` write `\` on Windows. Two paths from the two sides are compared, and a path is taken apart, only in the form made here.
 */
export const slashed = (file: string): string => file.replaceAll('\\', '/');

export const samePath = (a: string, b: string): boolean => slashed(a) === slashed(b);

/** Whether a file is inside an installed package. */
export const inNodeModules = (file: string): boolean =>
  slashed(file).split('/').includes('node_modules');
