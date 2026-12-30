// Keeps source maps out of the packaged app (plans/05 section 2.6): main.go embeds `all:dist`, so every file left in the build output ships.
//
//   node scripts/strip-sourcemaps.mjs [--dir <build output>] [--keep <directory>]     exit 0 when no *.map file is left in the output, 1 otherwise
//
// The production ui-next build writes hidden source maps (vite.config.ts: `sourcemap: 'hidden'`: the maps exist, the bundles do not point at them). This step moves each *.map file out of the
// output into the keep directory (default `<dir>-sourcemaps`, ignored by git) and removes the comment that ends a bundle and names a map (a dependency's prebuilt worker, copied as it is, has one),
// then checks that no map is left and that no bundle still carries a sourceMappingURL comment.
// Nothing uploads the kept maps. A release workflow that uploads build artifacts may add that directory as a private artifact.
import {
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  renameSync,
  statSync,
  writeFileSync,
} from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const BUNDLE = /\.(?:m?js|cjs|css)$/;
const MAP_COMMENT = /^\s*(?:\/\/|\/\*)[#@]\s*sourceMappingURL=/m;
// Only the comment that ends the file points a browser at a map: code that writes one (the TypeScript emitter in ts.worker) holds the same words further up.
const TRAILING_MAP_COMMENT =
  /(^|\n)[ \t]*(?:\/\/[#@][ \t]*sourceMappingURL=[^\n]*|\/\*[#@][ \t]*sourceMappingURL=(?:(?!\*\/)[^\n])*\*\/)\s*$/;

function* walk(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) yield* walk(full);
    else if (entry.isFile()) yield full;
  }
}

/** Moves every *.map out of `dir` into `keep` and unlinks the bundles from their maps. Returns the problems left in `dir`, one line each. */
export function stripSourceMaps(dir, keep) {
  if (!existsSync(dir) || !statSync(dir).isDirectory())
    return [`${dir}: build output directory is missing`];
  for (const file of [...walk(dir)]) {
    if (file.endsWith('.map')) {
      const target = path.join(keep, path.relative(dir, file));
      mkdirSync(path.dirname(target), { recursive: true });
      renameSync(file, target);
    } else if (BUNDLE.test(file)) {
      const source = readFileSync(file, 'utf8');
      const unlinked = source.replace(TRAILING_MAP_COMMENT, '$1');
      if (unlinked !== source) writeFileSync(file, unlinked);
    }
  }
  return checkNoSourceMaps(dir);
}

/** The problems that would ship a source map inside `dir`. */
export function checkNoSourceMaps(dir) {
  const problems = [];
  for (const file of walk(dir)) {
    if (file.endsWith('.map')) problems.push(`${file}: source map in the packaged output`);
    else if (BUNDLE.test(file) && MAP_COMMENT.test(readFileSync(file, 'utf8')))
      problems.push(`${file}: sourceMappingURL comment in the packaged output`);
  }
  return problems;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const args = process.argv.slice(2);
  const option = (name) => {
    const i = args.indexOf(name);
    return i >= 0 ? args[i + 1] : undefined;
  };
  const dir = path.resolve(
    option('--dir') ?? process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY ?? 'dist',
  );
  const keep = path.resolve(option('--keep') ?? `${dir}-sourcemaps`);
  const problems = stripSourceMaps(dir, keep);
  for (const line of problems) console.error(line);
  process.exit(problems.length === 0 ? 0 : 1);
}
