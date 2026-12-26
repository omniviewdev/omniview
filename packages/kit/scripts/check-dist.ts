/**
 * Run after the build: what the package ships must be what the package says it ships. It reads the directory the build wrote to, which is `dist` unless a
 * managed workspace stages it elsewhere (`outputDirectory`); the messages name the path the package ships.
 *
 *   - `exports` holds exactly `.`, `./examples`, `./theme`, `./tree`, `./splitter`, `./cells` and `./styles.css`, and every target exists
 *   - the published package (`publishConfig.exports`, `files`) is the same minus the examples entry: no example script or declaration ships
 *   - shipped JavaScript uses the React Compiler for JSX and imports only internal chunks and React; the examples entry may also import the kit
 *     itself, the root holds no example, and the theme tools need no browser or React
 *   - no source maps ship
 *   - the stylesheet keeps the layer contract (see `checkStylesheet`) and defines exactly the generated token names
 *   - the fonts the stylesheet names are the files of `fonts/manifest.json`, shipped beside it in `dist/fonts/`, byte for byte
 */
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { createHash, hash } from 'node:crypto';
import { constants, cpSync } from 'node:fs';
import { copyFile, mkdtemp, readdir, readFile, rm, stat } from 'node:fs/promises';
import { promisify } from 'node:util';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import postcss from 'postcss';
import type * as ModuleImports from './moduleImports.ts';
import { buildCache } from './buildCache.ts';
import type * as ThemeCompiler from '../src/themeCompiler.ts';
import { TOKEN_NAMES } from '../src/generated/tokenNames.ts';
import { outputDirectory } from './outputDirectory.ts';
import { EDITOR_CORE_FILE, EDITOR_CSS_NAME, EDITOR_DIRECTORY, EDITOR_RUNTIME_FILE } from './editorAssets.ts';
import { checkPublished, type PublishedManifest } from './published.ts';
import { checkStylesheet, declaredLayerOrder, definedTokens, fontFiles } from './stylesheet.ts';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const dist = outputDirectory(root);
/** `dist/x`, or `./dist/x` as the manifest names it, is `x` in the directory this build wrote to. */
const inDist = (target: string): string => path.join(dist, target.replace(/^(?:\.\/)?dist\//, ''));
const problems: string[] = [];

async function packedFiles(cwd: string): Promise<ReadonlySet<string>> {
  const { stdout: result } = await promisify(execFile)('pnpm', ['pack', '--dry-run', '--json', '--ignore-scripts'], { cwd, encoding: 'utf8' });
  const { files } = JSON.parse(result) as { readonly files: ReadonlyArray<{ readonly path: string }> };
  const paths = new Set<string>();
  for (const { path: file } of files) {
    paths.add(file);
  }

  return paths;
}

async function packedOutput(): Promise<ReadonlySet<string>> {
  if (dist === path.join(root, 'dist')) {
    return packedFiles(root);
  }

  // Pack staged output under its published name without replacing the workspace's current dist.
  const staging = await mkdtemp(path.join(tmpdir(), 'ov-kit-pack-'));
  try {
    await copyFile(path.join(root, 'package.json'), path.join(staging, 'package.json'));
    cpSync(dist, path.join(staging, 'dist'), { recursive: true, mode: constants.COPYFILE_FICLONE, verbatimSymlinks: true });
    return await packedFiles(staging);
  } finally {
    await rm(staging, { recursive: true, force: true });
  }
}

const manifest = JSON.parse(await readFile(path.join(root, 'package.json'), 'utf8')) as PublishedManifest;
assert.deepEqual(
  Object.keys(manifest.exports).sort(),
  ['.', './cells', './examples', './splitter', './styles.css', './theme', './tree'],
  'exports must hold exactly ".", "./examples", "./theme", "./tree", "./splitter", "./cells" and "./styles.css"',
);
problems.push(...checkPublished(manifest));

const themeExport = manifest.exports['./theme'] as { types: string; import: string };
const treeExport = manifest.exports['./tree'] as { types: string; import: string };
const splitterExport = manifest.exports['./splitter'] as { types: string; import: string };
const cellsExport = manifest.exports['./cells'] as { types: string; import: string };

async function checkOutput() {
  const targets = [
    manifest.exports['./styles.css'],
    ...Object.values(manifest.exports['.'] as Record<string, string>),
    ...Object.values(manifest.exports['./examples'] as Record<string, string>),
    ...Object.values(manifest.exports['./theme'] as Record<string, string>),
    ...Object.values(manifest.exports['./tree'] as Record<string, string>),
    ...Object.values(splitterExport),
    ...Object.values(cellsExport),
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
  const importsByScript = new Map<string, string[]>();
  const cache = buildCache<string[]>(root, 'imports', ['scripts/check-dist.ts', 'scripts/moduleImports.ts', 'node_modules/vite/package.json']);
  let parser: typeof ModuleImports | undefined;
  let rootScript: string | undefined;
  for (const entry of scripts) {
    const file = `dist/${entry}`;
    const external = entry === 'examples.js' ? '@omniviewdev/kit' : 'react-dom';
    const script = await readFile(inDist(file), 'utf8');
    if (entry === 'index.js') {
      rootScript = script;
    }

    // Any script that renders JSX went through the React Compiler (an empty registry has no component to compile).
    if (script.includes('react/jsx-runtime') && !script.includes('react/compiler-runtime')) {
      problems.push(`${file} was not compiled by the React Compiler`);
    }

    // Read imports and re-exports as syntax: a CSS URL, a theme token or a JSDoc type is not a module dependency.
    const directory = path.posix.dirname(entry);
    const key = cache && hash('sha256', script);
    let imports = key && cache?.get(key);
    if (!imports) {
      parser ??= await import('./moduleImports.ts');
      imports = parser.moduleImports(file, script);
      if (key) {
        cache?.set(key, imports);
      }
    }

    importsByScript.set(entry, imports);
    for (const specifier of imports) {
      if (specifier.endsWith('.css')) {
        problems.push(`${file} imports CSS directly (${specifier}); load stylesheets as assets`);
      } else if (specifier !== 'react' && !specifier.startsWith('react/') && specifier !== external && !(external === '@omniviewdev/kit' && specifier === '@omniviewdev/kit/cells')) {
        const target = specifier.startsWith('.') ? path.posix.join(directory, specifier) : undefined;
        if (target === undefined || !scripts.has(target)) {
          problems.push(`${file} imports ${specifier}; expected a shipped chunk, React or ${external}`);
        }
      }
    }
  }

  cache?.save();

  // A model may sit in a chunk its entry shares with the root entry (the `Tree` and the `PaneStack` part draw with one); that chunk and every chunk it reaches must import nothing from outside.
  for (const [name, target] of [['Tree model', treeExport.import], ['Splitter', splitterExport.import]] as const) {
    const modelScripts = new Set([target.replace(/^\.\/dist\//, '')]);
    for (const script of modelScripts) {
      for (const specifier of importsByScript.get(script) ?? []) {
        if (!specifier.startsWith('.')) {
          problems.push(`${name} imports ${specifier}; it must stay free of React`);
        } else {
          modelScripts.add(path.posix.join(path.posix.dirname(script), specifier));
        }
      }
    }
  }

  const themeScripts = new Set([themeExport.import.replace(/^\.\/dist\//, '')]);
  for (const script of themeScripts) {
    for (const specifier of importsByScript.get(script) ?? []) {
      if (!specifier.startsWith('.')) {
        problems.push(`Theme compiler imports ${specifier}; it must run without React or the browser`);
      } else {
        themeScripts.add(path.posix.join(path.posix.dirname(script), specifier));
      }
    }
  }

  const declarationPath = (manifest.exports['.'] as { types: string }).types;
  const declarations = await readFile(inDist(declarationPath), 'utf8');
  if (/\.css['"]/.test(declarations)) {
    problems.push(`${declarationPath} imports CSS; declarations must be plain TypeScript`);
  }

  // The plugin-facing entry carries no example: plugins load it as a singleton, and an example is never API.
  assert(rootScript !== undefined, 'dist/index.js is missing');
  const rootExports = (/^export \{([^}]*)\};?\s*$/m.exec(rootScript)?.[1] ?? '').split(',').map((entry) => entry.trim().split(/\s+as\s+/).at(-1));
  if (rootExports.includes('examples') || /^export[^;]*\bexamples\b[^;]*;/m.test(declarations) || /kit\/examples|\.examples/.test(rootScript)) {
    problems.push('the root entry carries an example; examples belong to the "./examples" entry only');
  }

  // The editor uses a separate lazy script and stylesheet. An eager asset would charge every kit consumer.
  const editorPath = `dist/${EDITOR_DIRECTORY}`;
  const editorCSS = await readFile(inDist(`${editorPath}/${EDITOR_CSS_NAME}.css`), 'utf8');
  // The root entry is its own file and the ones it imports statically (the core; scripts/registry.ts), all beside it in dist/.
  const rootScripts = new Set(['index.js']);
  for (const script of rootScripts) {
    for (const [, specifier] of (await readFile(inDist(`dist/${script}`), 'utf8')).matchAll(/^(?:import|export)\b[^'"\n]*['"]\.\/([^'"]+)['"];/gm)) {
      rootScripts.add(specifier!);
    }
  }

  const rootCode = (await Promise.all([...rootScripts].map(async script => readFile(inDist(`dist/${script}`), 'utf8')))).join('\n');
  for (const file of [EDITOR_CORE_FILE, EDITOR_RUNTIME_FILE]) {
    await stat(inDist(`${editorPath}/${file}`));
    if (!rootCode.includes(`import("./${EDITOR_DIRECTORY}/${file}")`)) {
      problems.push(`the root must dynamically import ${file}`);
    }
  }

  if (!editorCSS.includes('@layer ov.components') || /monaco-editor\/esm|function configureMonacoYaml\b/.test(rootCode)) {
    problems.push('vendor editor styles must stay in the separate editor stylesheet');
  }

  const css = await readFile(inDist('dist/styles.css'), 'utf8');
  if (/\.monaco-editor\b/.test(css)) {
    problems.push('Monaco styles are in the eager kit stylesheet');
  }

  const order = declaredLayerOrder(await readFile(path.join(root, 'src/styles/layers.css'), 'utf8'));
  const stylesheet = postcss.parse(css);
  problems.push(...checkStylesheet(stylesheet, order));
  const defined = definedTokens(stylesheet);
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
  const named = fontFiles(stylesheet);
  assert.deepEqual(named, fontManifest.faces.map((face) => face.file).sort(), 'the stylesheet must name exactly the fonts of fonts/manifest.json');
  for (const face of fontManifest.faces) {
    const shipped = await readFile(inDist(`dist/fonts/${face.file}`)).catch(() => undefined);
    if (shipped === undefined) {
      problems.push(`dist/fonts/${face.file} does not exist`);
    } else if (createHash('sha256').update(shipped).digest('hex') !== face.sha256) {
      problems.push(`dist/fonts/${face.file} is not the file of fonts/manifest.json`);
    }
  }

  return { importsByScript, defined, order };
}

// Join both branches even on failure: the pack subprocess must finish before its staging directory goes away.
const [pack, output] = await Promise.allSettled([packedOutput(), checkOutput()]);
if (output.status === 'rejected') {
  throw output.reason instanceof Error ? output.reason : new Error(String(output.reason));
}

if (pack.status === 'rejected') {
  throw pack.reason instanceof Error ? pack.reason : new Error(String(pack.reason));
}

const packed = pack.value;
const { importsByScript, defined, order } = output.value;
for (const target of Object.values(themeExport)) {
  if (!packed.has(target.slice(2))) {
    problems.push(`Theme compiler export ${target} is missing from the packed kit`);
  }
}

for (const target of [...Object.values(treeExport), ...Object.values(splitterExport), ...Object.values(cellsExport)]) {
  if (!packed.has(target.slice(2))) {
    problems.push(`Export ${target} is missing from the packed kit`);
  }
}

for (const [entry, imports] of importsByScript) {
  if (!packed.has(`dist/${entry}`)) {
    continue;
  }

  for (const specifier of imports) {
    if (!specifier.startsWith('.')) {
      continue;
    }

    const target = path.posix.join(path.posix.dirname(entry), specifier);
    if (!packed.has(`dist/${target}`)) {
      problems.push(`dist/${entry} imports unpublished dist/${target}`);
    }
  }
}

if (!problems.length) {
  // Exercise the actual built entry from its selected output directory, with no DOM.
  const { compileThemeVariant } = await import(pathToFileURL(inDist(themeExport.import)).href) as typeof ThemeCompiler;
  const result = compileThemeVariant({
    schema: 'omniview.theme/v1', contract: 3, id: 'broken', name: 'Broken',
    variants: [{ id: 'dark', name: 'Dark', scheme: 'dark', extends: 'builtin:void', colors: { fg: '#000000', 'bg-window': '#000000' } }],
  }, 'dark', { owner: 'pack-check' });
  assert(!result.ok && result.errors.some(error => error.code === 'contrast_failed' && error.finding.background === 'bg-window'));
}

if (problems.length > 0) {
  process.stderr.write(`dist check failed:\n${problems.map((problem) => `  - ${problem}`).join('\n')}\n`);
  process.exit(1);
}

process.stdout.write(`dist check passed: ${defined.size} tokens, layers ${order.join(' > ')}\n`);
