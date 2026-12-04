/**
 * Run after the build: what the package ships must be what the package says it ships. It reads the directory the build wrote to, which is `dist` unless a
 * managed workspace stages it elsewhere (`outputDirectory`); the messages name the path the package ships.
 *
 *   - `exports` holds exactly `.`, `./examples` and `./styles.css`, and every target exists
 *   - the published package (`publishConfig.exports`, `files`) is the same minus the examples entry: no example script or declaration ships
 *   - shipped JavaScript uses the React Compiler for JSX and imports only internal chunks and React; the examples entry may also import the kit
 *     itself, and the root entry holds no example
 *   - no source maps ship
 *   - the stylesheet keeps the layer contract (see `checkStylesheet`) and defines exactly the generated token names
 *   - the fonts the stylesheet names are the files of `fonts/manifest.json`, shipped beside it in `dist/fonts/`, byte for byte
 */
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readdir, readFile, stat } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { TOKEN_NAMES } from '../src/generated/tokenNames.ts';
import { outputDirectory } from './outputDirectory.ts';
import { EDITOR_CSS_NAME, EDITOR_DIRECTORY, EDITOR_RUNTIME_FILE } from './editorAssets.ts';
import { checkPublished, type PublishedManifest } from './published.ts';
import { checkStylesheet, declaredLayerOrder, definedTokens, fontFiles } from './stylesheet.ts';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const dist = outputDirectory(root);
/** `dist/x`, or `./dist/x` as the manifest names it, is `x` in the directory this build wrote to. */
const inDist = (target: string): string => path.join(dist, target.replace(/^(?:\.\/)?dist\//, ''));
const problems: string[] = [];

const manifest = JSON.parse(await readFile(path.join(root, 'package.json'), 'utf8')) as PublishedManifest;
assert.deepEqual(
  Object.keys(manifest.exports).sort(),
  ['.', './examples', './styles.css'],
  'exports must hold exactly ".", "./examples" and "./styles.css"',
);
problems.push(...checkPublished(manifest));

const targets = [
  manifest.exports['./styles.css'],
  ...Object.values(manifest.exports['.'] as Record<string, string>),
  ...Object.values(manifest.exports['./examples'] as Record<string, string>),
];
for (const target of targets) {
  assert.equal(typeof target, 'string');
  await stat(inDist(target as string)).catch(() => problems.push(`exports target ${String(target)} does not exist`));
}

const entries = await readdir(dist, { recursive: true });
for (const entry of entries.filter((name) => name.endsWith('.map'))) {
  problems.push(`dist/${entry} ships a source map`);
}

// Check lazy and shared chunks too: only React is external. The example entry imports the kit as a consumer.
const scripts = new Set(entries.filter(name => name.endsWith('.js')).map(name => name.split(path.sep).join('/')));
for (const entry of scripts) {
  const file = `dist/${entry}`;
  const external = entry === 'examples.js' ? '@omniviewdev/kit' : 'react-dom';
  const script = await readFile(inDist(file), 'utf8');
  // Any script that renders JSX went through the React Compiler (an empty registry has no component to compile).
  if (script.includes('react/jsx-runtime') && !script.includes('react/compiler-runtime')) {
    problems.push(`${file} was not compiled by the React Compiler`);
  }

  for (const [, staticSource, dynamicSource] of script.matchAll(/^import (?:.* from )?"([^"]+)"|\bimport\("([^"]+)"\)/gm)) {
    const specifier = staticSource ?? dynamicSource;
    if (specifier === undefined || specifier === 'react' || specifier.startsWith('react/') || specifier === external) {
      continue;
    }

    if (specifier.startsWith('.') && scripts.has(path.posix.join(path.posix.dirname(entry), specifier))) {
      continue;
    }

    problems.push(`${file} imports ${specifier}; expected a shipped chunk, React or ${external}`);
  }

  if (/\.css["']/.test(script)) {
    problems.push(`${file} imports CSS; the host imports ./styles.css`);
  }
}

const declarations = await readFile(inDist('dist/index.d.ts'), 'utf8');
if (/\.css['"]/.test(declarations)) {
  problems.push('dist/index.d.ts imports CSS; declarations must be plain TypeScript');
}

// The plugin-facing entry carries no example: plugins load it as a singleton, and an example is never API.
const rootScript = await readFile(inDist('dist/index.js'), 'utf8');
const rootExports = (/^export \{([^}]*)\};?\s*$/m.exec(rootScript)?.[1] ?? '').split(',').map((entry) => entry.trim().split(/\s+as\s+/).at(-1));
if (rootExports.includes('examples') || /^export[^;]*\bexamples\b[^;]*;/m.test(declarations) || /kit\/examples|\.examples/.test(rootScript)) {
  problems.push('the root entry carries an example; examples belong to the "./examples" entry only');
}

// The editor uses a separate lazy script and stylesheet. An eager asset would charge every kit consumer.
const editorPath = `dist/${EDITOR_DIRECTORY}`;
const editorCSS = await readFile(inDist(`${editorPath}/${EDITOR_CSS_NAME}.css`), 'utf8');
await stat(inDist(`${editorPath}/${EDITOR_RUNTIME_FILE}`));
if (!rootScript.includes(`import("./${EDITOR_DIRECTORY}/${EDITOR_RUNTIME_FILE}")`)) {
  problems.push('the root must dynamically import the editor runtime');
}

if (!editorCSS.includes('@layer ov.components') || /monaco-editor\/esm|function configureMonacoYaml\b/.test(rootScript)) {
  problems.push('vendor editor styles must stay in the separate editor stylesheet');
}

const css = await readFile(inDist('dist/styles.css'), 'utf8');
if (/\.monaco-editor\b/.test(css)) {
  problems.push('Monaco styles are in the eager kit stylesheet');
}

const order = declaredLayerOrder(await readFile(path.join(root, 'src/styles/layers.css'), 'utf8'));
problems.push(...checkStylesheet(css, order));
const defined = definedTokens(css);
for (const name of TOKEN_NAMES) {
  if (!defined.has(name)) {
    problems.push(`${name} is a generated token name but dist/styles.css does not define it`);
  }
}

for (const name of defined) {
  if (!(TOKEN_NAMES as readonly string[]).includes(name)) {
    problems.push(`${name} is defined but is not a generated token name`);
  }
}

const fontManifest = JSON.parse(await readFile(path.join(root, 'fonts/manifest.json'), 'utf8')) as { faces: Array<{ file: string; sha256: string }> };
const named = fontFiles(css);
assert.deepEqual(named, fontManifest.faces.map((face) => face.file).sort(), 'the stylesheet must name exactly the fonts of fonts/manifest.json');
for (const face of fontManifest.faces) {
  const shipped = await readFile(inDist(`dist/fonts/${face.file}`)).catch(() => undefined);
  if (shipped === undefined) {
    problems.push(`dist/fonts/${face.file} does not exist`);
  } else if (createHash('sha256').update(shipped).digest('hex') !== face.sha256) {
    problems.push(`dist/fonts/${face.file} is not the file of fonts/manifest.json`);
  }
}

if (problems.length > 0) {
  process.stderr.write(`dist check failed:\n${problems.map((problem) => `  - ${problem}`).join('\n')}\n`);
  process.exit(1);
}

process.stdout.write(`dist check passed: ${defined.size} tokens, layers ${order.join(' > ')}\n`);
