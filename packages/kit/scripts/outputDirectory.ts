import path from 'node:path';

/**
 * Where the build writes: `dist` of the package, or the directory a managed workspace names with `OMNIVIEW_BUILD_OUTPUT_DIRECTORY`, so that it can check
 * what was built before it publishes it as `dist`. The Vite build, the declarations and the dist check all take their answer from here.
 */
export function outputDirectory(root: string): string {
  const staged = process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY;
  return path.resolve(root, staged === undefined || staged === '' ? 'dist' : staged);
}
