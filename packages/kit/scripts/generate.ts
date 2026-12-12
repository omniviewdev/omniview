/**
 * Writes the stylesheet, typed token names, palettes, theme family schema and admission vocabulary from the manifest, and the two
 * registries from the part directories (the public entry `src/index.ts` and the examples registry `src/generated/examples.ts`, see
 * registry.ts).
 *
 *   node scripts/generate.ts           write the generated files
 *   node scripts/generate.ts --check   fail when a generated file differs from what the manifest and the directories produce
 *
 * The generated files are committed so that the type-check and the build need no step before them; CI runs `--check`. A file that is already what the
 * generator produces is not written again (see writeIfChanged.ts).
 */
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { renderBarrel, renderExamplesRegistry, scanLayout } from './registry.ts';
import { renderLintCompiler } from './renderLintCompiler.ts';
import { writeIfChanged } from './writeIfChanged.ts';
import { renderFamilySchema, renderThemeVocabulary } from '../tokens/familySchema.ts';
import { renderThemePaintVocabulary, renderThemePalettes, renderTokenNames, renderTokensCss } from '../tokens/render.ts';
import { DEFAULT_THEME_ID, THEME_DEFINITIONS } from '../tokens/themes.ts';
import { validateThemeDefinitions } from '../tokens/validate.ts';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const check = process.argv.includes('--check');

const themes = validateThemeDefinitions(THEME_DEFINITIONS, DEFAULT_THEME_ID);
const layout = await scanLayout(path.join(root, 'src'));
const outputs: ReadonlyArray<readonly [string, string]> = [
  ['src/generated/tokens.css', renderTokensCss(themes, DEFAULT_THEME_ID)],
  ['src/generated/tokenNames.ts', renderTokenNames(themes, DEFAULT_THEME_ID)],
  ['src/generated/themePalettes.ts', renderThemePalettes(themes)],
  ['schema/theme/v1.json', renderFamilySchema(themes)],
  ['../../internal/themecontract/vocabulary.json', renderThemeVocabulary(themes)],
  ['../../internal/themepack/paint_vocabulary.json', renderThemePaintVocabulary(themes)],
  ['src/generated/examples.ts', renderExamplesRegistry(layout)],
  ['src/index.ts', renderBarrel(layout)],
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

// The compiler imports the generated palettes and token names, so bundle it after those are current.
if (!stale.length) {
  await generate('../../internal/themeauthor/cli/compiler.js.txt', await renderLintCompiler(root));
}

if (stale.length > 0) {
  process.stderr.write(
    `Generated files are stale: ${stale.join(', ')}\nRun \`pnpm --filter @omniviewdev/kit run generate\` and commit the result.\n`,
  );
  process.exit(1);
}
