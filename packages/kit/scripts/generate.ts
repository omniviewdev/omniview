/**
 * Writes the stylesheet, typed token names, palettes, theme family schema and paint vocabulary from the manifest, and the two
 * registries from the part directories (the public entry `src/index.ts` with its halves `src/core.ts` and `src/onDemand.ts`, and the examples registry `src/generated/examples.ts`, see
 * registry.ts).
 *
 *   node scripts/generate.ts                  write the kit and host paint files
 *   node scripts/generate.ts --check          check the kit and host paint files
 *   node scripts/generate.ts --check-sdk      also check the pinned Go SDK's theme assets, without modifying the module
 *   node scripts/generate.ts --sdk-assets DIR write the kit files and emit the generated SDK theme assets to DIR
 *
 * The generated files are committed so that the type-check and the build need no step before them; CI runs `--check`. A file that is already what the
 * generator produces is not written again (see writeIfChanged.ts).
 */
import { execFileSync } from 'node:child_process';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { renderBarrel, renderCore, renderExamplesRegistry, renderOnDemand, scanLayout } from './registry.ts';
import { renderLintCompiler } from './renderLintCompiler.ts';
import { writeIfChanged } from './writeIfChanged.ts';
import { renderFamilySchema, renderThemeVocabulary } from '../tokens/familySchema.ts';
import { renderThemePaintVocabulary, renderThemePalettes, renderTokenNames, renderTokensCss } from '../tokens/render.ts';
import { DEFAULT_THEME_ID, THEME_DEFINITIONS } from '../tokens/themes.ts';
import { validateThemeDefinitions } from '../tokens/validate.ts';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const [mode, destination, ...extra] = process.argv.slice(2);
const checkSDK = mode === '--check-sdk';
const check = checkSDK || mode === '--check';
const sdkOutput = mode === '--sdk-assets' && destination && !destination.startsWith('--') ? path.resolve(destination) : undefined;
if (extra.length || (mode !== undefined && !check && !sdkOutput) || (destination !== undefined && !sdkOutput)) {
  throw new Error('Usage: node packages/kit/scripts/generate.ts [--check | --check-sdk | --sdk-assets DIR]');
}

const themes = validateThemeDefinitions(THEME_DEFINITIONS, DEFAULT_THEME_ID);
const schema = renderFamilySchema(themes);
const layout = await scanLayout(path.join(root, 'src'));
const outputs: ReadonlyArray<readonly [string, string]> = [
  ['src/generated/tokens.css', renderTokensCss(themes, DEFAULT_THEME_ID)],
  ['src/generated/tokenNames.ts', renderTokenNames(themes, DEFAULT_THEME_ID)],
  ['src/generated/themePalettes.ts', renderThemePalettes(themes)],
  ['schema/theme/v1.json', schema],
  ['../../internal/themepack/paint_vocabulary.json', renderThemePaintVocabulary(themes)],
  ['src/generated/examples.ts', renderExamplesRegistry(layout)],
  ['src/index.ts', renderBarrel()],
  ['src/core.ts', renderCore(layout)],
  ['src/onDemand.ts', renderOnDemand(layout)],
];

const stale: string[] = [];
async function generate(relative: string, content: string) {
  const file = path.join(root, relative);
  if (check) {
    const current = await readFile(file, 'utf8').catch(() => undefined);
    if (current !== content) {
      stale.push(relative);
    }
  } else {
    await writeIfChanged(file, content);
  }
}

for (const [relative, content] of outputs) {
  await generate(relative, content);
}

if (stale.length > 0) {
  process.stderr.write(
    `Generated files are stale: ${stale.join(', ')}\nRun \`pnpm --filter @omniviewdev/kit run generate\` and commit the result.\n`,
  );
  process.exit(1);
}

if (checkSDK || sdkOutput) {
  const repo = path.resolve(root, '../..');
  // Vite labels the sources in the compiler relative to the working directory.
  process.chdir(repo);
  const directory = sdkOutput ?? execFileSync('go', ['list', '-f', '{{.Module.Dir}}', 'github.com/omniviewdev/plugin-sdk/pkg/theme'], {
    env: { ...process.env, GOWORK: 'off' },
    encoding: 'utf8',
  }).trim();

  async function sdkAsset(released: string, name: string, content: string) {
    const file = path.join(directory, checkSDK ? released : name);
    if (!checkSDK) {
      await writeIfChanged(file, content);
    } else if (await readFile(file, 'utf8') !== content) {
      throw new Error(`Released SDK asset differs from kit source: ${released}`);
    }
  }

  await sdkAsset('schema/theme/v1.json', 'v1.json', schema);
  await sdkAsset('pkg/theme/vocabulary.json', 'vocabulary.json', renderThemeVocabulary(themes));
  // Bundle only after the generated palettes and token names are current.
  await sdkAsset('pkg/theme/cli/compiler.js.txt', 'compiler.js.txt', await renderLintCompiler(root));

  const gallery = checkSDK ? 'pkg/theme/cli/internal/preview/assets/gallery.html.gz' : 'gallery.html.gz';
  execFileSync(process.execPath, [
    path.join(root, 'scripts/render-theme-preview.mjs'), path.join(directory, gallery), ...(checkSDK ? ['--check'] : []),
  ], { stdio: 'inherit' });
}
