import { readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';

// Run the kit's TypeScript sources without a frontend build or node_modules in
// the Go test job. Its relative .js imports name the modules after emission.
registerHooks({
  resolve(specifier, context, nextResolve) {
    const source = specifier.startsWith('.') && specifier.endsWith('.js') ? `${specifier.slice(0, -3)}.ts` : specifier;
    return nextResolve(source, context);
  },
});
const { compileThemeVariant } = await import('../../../packages/kit/src/theme/compiler.ts');
const [owner, personal, ...files] = process.argv.slice(2);
const palettes = {};
const parents = new Map();
for (const file of [...files, personal]) {
  const family = JSON.parse(readFileSync(file, 'utf8'));
  for (const { id } of family.variants) {
    const result = compileThemeVariant(family, id, {
      owner: file === personal ? { kind: 'user' } : owner,
      resolveParent: parent => parents.get(parent),
    });
    if (!result.ok) throw new Error(`${file}/${id}: ${JSON.stringify(result.errors)}`);
    const theme = result.definition;
    parents.set(theme.id, theme);
    palettes[theme.id] = { ...theme.colors, ...theme.pluginColors };
  }
}
process.stdout.write(JSON.stringify(palettes));
