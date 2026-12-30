import {
  compileThemeVariant,
  THEME_FAMILY_CONTRACT,
  THEME_FAMILY_FORMAT,
  THEME_FAMILY_SCHEMA_ID,
  isThemeColorRole,
  type ColorRole,
  type CompiledThemeDefinition,
  type CompileThemeFamily,
  type ThemeCompileContext,
  type ThemeCompileError,
  type ThemeFamilyInput,
} from '@omniviewdev/kit/theme';
import { ExportUserTheme } from '../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/themeservice';

type Hex = `#${string}`;
type ParentLookup = NonNullable<ThemeCompileContext['resolveParent']>;
type PortableThemeFamily = Extract<ThemeFamilyInput, { contract: typeof THEME_FAMILY_CONTRACT }>;

export class ThemeExportError extends Error {}

function describeExportError(variant: string, issue: ThemeCompileError): string {
  const pair =
    issue.code === 'contrast_failed'
      ? ` (${issue.finding.foreground} / ${issue.finding.background})`
      : '';
  return `${variant}${pair}: ${issue.message}`;
}

function compileForExport(
  family: CompileThemeFamily,
  context: ThemeCompileContext,
  accept?: (id: string, definition: CompiledThemeDefinition) => void,
): void {
  let errors: string[] | undefined;
  for (const { id } of family.variants) {
    const result = compileThemeVariant(family, id, context);
    if (result.ok) {
      accept?.(id, result.definition);
    } else {
      errors ??= [];
      for (const issue of result.errors) {
        errors.push(describeExportError(id, issue));
      }
    }
  }

  if (errors) {
    throw new ThemeExportError(`Cannot export this theme:\n${errors.join('\n')}`);
  }
}

function splitPluginColors(colors: CompiledThemeDefinition['pluginColors']) {
  const owners = Object.create(null) as Record<string, Record<string, Hex>>;
  for (const [key, value] of Object.entries(colors)) {
    const dot = key.indexOf('.');
    const roles = (owners[key.slice(0, dot)] ??= {});
    roles[key.slice(dot + 1)] = value as Hex;
  }

  return owners;
}

/** Freeze every effective palette, including inherited and derived values, into a dependency-free family. */
export function portableThemeFamily(
  family: CompileThemeFamily,
  resolveParent: ParentLookup,
): PortableThemeFamily {
  const variants: Array<PortableThemeFamily['variants'][number]> = [];
  compileForExport(family, { owner: { kind: 'user' }, resolveParent }, (id, definition) => {
    variants.push({
      id,
      name: definition.name,
      scheme: definition.scheme,
      contrast: definition.contrast,
      material: definition.material,
      presets: definition.presets,
      colors: Object.fromEntries(
        Object.entries(definition.colors).filter(([role]) => isThemeColorRole(role as ColorRole)),
      ) as Readonly<Record<ColorRole, Hex>>,
      syntaxStyle: definition.syntaxStyle,
      pluginColors: splitPluginColors(definition.pluginColors),
    });
  });
  const portable = {
    $schema: THEME_FAMILY_SCHEMA_ID,
    schema: THEME_FAMILY_FORMAT,
    contract: THEME_FAMILY_CONTRACT,
    id: family.id,
    name: family.name,
    ...(family.description !== undefined && { description: family.description }),
    ...(family.author !== undefined && { author: family.author }),
    variants,
  } satisfies PortableThemeFamily;
  compileForExport(portable, { owner: `theme-${family.id}` });
  return portable;
}

export async function exportUserTheme(
  family: CompileThemeFamily,
  sourceRevision: string,
  resolveParent: ParentLookup,
): Promise<string> {
  return ExportUserTheme(family.id, sourceRevision, portableThemeFamily(family, resolveParent));
}
