import { readFile } from 'node:fs/promises';
import { resolve } from 'node:path';
import { TINT_PERCENTAGES } from '../src/theme/deriveColors.ts';
import { COLOR_DERIVATIONS, COLOR_ROLE_DEFAULTS, COLOR_ROLE_GROUPS, COLOR_ROLES, CONTRACT_VERSION, type ColorRole } from '../tokens/manifest.ts';
import { ROLE_REFERENCE } from '../tokens/roleReference.ts';
import { THEME_FAMILY_ROLE_ALIASES } from '../tokens/upgrades.ts';
import { writeIfChanged } from './writeIfChanged.ts';

const command = 'node packages/kit/scripts/generateThemeRoleReference.ts SDK_CHECKOUT';
const [sdk, flag, ...extra] = process.argv.slice(2);
if (!sdk || sdk.startsWith('-') || (flag !== undefined && flag !== '--check') || extra.length) {
  throw new Error(`Usage: ${command} [--check]`);
}

const derivations = new Map(COLOR_DERIVATIONS.map(([role, source, operation]) => [
  role,
  operation === 'tint' ? `Mix \`${source}\` over \`bg-island\`.` : `Copy \`${source}\`.`,
]));
const defaults: Partial<Record<ColorRole, string>> = COLOR_ROLE_DEFAULTS;
const groups = Object.entries(COLOR_ROLE_GROUPS).map(([group, roles]) => [
  `## ${group.charAt(0).toUpperCase()}${group.slice(1)}`,
  '',
  '| Role | Description | Derivation | Example consumers |',
  '| --- | --- | --- | --- |',
  ...roles.map(role => {
    const [description, consumers] = ROLE_REFERENCE[role];
    const fallback = defaults[role];
    const derivation = fallback === undefined ? derivations.get(role) ?? 'None; inherit or set explicitly.' : `Defaults to \`${fallback}\` when no base or override sets it.`;
    return `| \`${role}\` | ${description.replaceAll('|', '\\|')} | ${derivation} | ${consumers.replaceAll('|', '\\|')} |`;
  }),
].join('\n')).join('\n\n');
const aliases = Object.entries(THEME_FAMILY_ROLE_ALIASES).map(([old, current]) => `\`${old}\` → \`${current}\``).join(', ');
const { default: defaultTint, ...builtinTints } = TINT_PERCENTAGES;
const tintExceptions = Object.entries(builtinTints).map(([id, percent]) => `${percent}% for \`builtin:${id}\``).join(', ');
const expected = `<!-- Generated from the kit role manifest. See the theme authoring guide to regenerate. -->
# Theme color roles

Use these ${COLOR_ROLES.length} canonical roles as keys in a theme variant's \`colors\` map (contract ${CONTRACT_VERSION}). See the [theme authoring guide](themes.md) for examples and lint instructions. The consumers below are representative; a role can affect more than one screen or component.

If a variant extends a base, the listed derivation applies when neither the variant nor an ancestor variant set the role explicitly. For a role with no derivation, the variant inherits its base value. Tint mixes use sRGB, with ${defaultTint}% of the named hue by default (${tintExceptions}). A variant with no base must set all roles without a listed default, including derived roles.

Legacy input names are ${aliases}. Use the canonical names in new themes. Do not set both names for the same role in a variant.

${groups}
`;

const target = resolve(sdk, 'docs/theme-roles.md');
if (flag === '--check') {
  const actual = await readFile(target, 'utf8').catch((error) => {
    if (error.code !== 'ENOENT') {
      throw error;
    }

    return undefined;
  });
  if (actual !== expected) {
    console.error(`Stale theme role reference: ${target}\nRun ${command} without --check.`);
    process.exitCode = 1;
  }
} else {
  await writeIfChanged(target, expected);
}
