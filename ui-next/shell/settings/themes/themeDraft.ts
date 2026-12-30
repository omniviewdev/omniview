import {
  COLOR_ROLE_GROUPS,
  isSystemTheme,
  isThemeColorRole,
  THEME_FAMILY_CONTRACT,
  THEME_FAMILY_FORMAT,
  THEME_FAMILY_SCHEMA_ID,
  compileThemeVariant,
  contrastPairs,
  inspectContrastPair,
  type ColorRole,
  type CompileThemeFamily,
  type CompiledThemeDefinition,
  type ContrastPair,
  type EffectiveThemeDefinition,
  type ThemeColorInput,
  type ThemeCompileContext,
  type ThemeCompileResult,
  type ThemeFamilyVariantInput,
  type ThemeRoleProvenance,
} from '@omniviewdev/kit/theme';

export type HexColor = `#${string}`;
export type UserTheme = {
  readonly id: string;
  readonly revision: string;
  readonly family: CompileThemeFamily;
};

export type DraftEdits = {
  readonly disabledReason: string | undefined;
  readonly invalid: ReadonlyMap<string, string>;
  readonly change: (edit: (family: CompileThemeFamily) => CompileThemeFamily) => void;
  readonly color: (
    key: string,
    text: string,
    apply?: (family: CompileThemeFamily, color: HexColor) => CompileThemeFamily,
  ) => void;
};

type ParentLookup = NonNullable<ThemeCompileContext['resolveParent']>;

const paletteName = /^[a-z][a-z0-9-]{0,63}$/;

/** What a person can set: the groups that a theme may. */
export const roleGroups = Object.entries(COLOR_ROLE_GROUPS).filter(([, roles]) =>
  roles.every(isThemeColorRole),
);

const pairsByRole = new Map<ColorRole, ContrastPair[]>();
for (const pair of contrastPairs) {
  for (const role of [pair.foreground, pair.background]) {
    const pairs = pairsByRole.get(role);
    if (pairs) {
      pairs.push(pair);
    } else {
      pairsByRole.set(role, [pair]);
    }
  }
}

const noPairs: readonly ContrastPair[] = [];
export function rolePairs(role: ColorRole): readonly ContrastPair[] {
  return pairsByRole.get(role) ?? noPairs;
}

/** Only built-ins and installed variants are valid external parents; a personal theme can be copied. */
export function newFamily(
  base: EffectiveThemeDefinition,
  id: string,
  saved?: UserTheme,
): { family: CompileThemeFamily; variantID: string } {
  const name = `${Array.from(base.name).slice(0, 75).join('')} Copy`;
  if (saved && base.owner.kind === 'user' && 'family' in base && saved.id === base.family?.id) {
    const active = base.id.slice(base.id.lastIndexOf('/') + 1);
    const variantID =
      saved.family.variants.find((variant) => variant.id === active)?.id ??
      saved.family.variants[0].id;
    return { family: { ...saved.family, id, name }, variantID };
  }

  const variantID = base.contrast === 'high' ? `hc-${base.scheme}` : base.scheme;
  // A copy of the system's look has its colors written out over the first theme of its scheme.
  const system = isSystemTheme(base.id);
  const builtin = system ? (base.scheme === 'light' ? 'light' : 'void') : (base.base ?? base.id);
  const parent = base.owner.kind === 'plugin' ? `theme:${base.id}` : `builtin:${builtin}`;
  const variant = {
    id: variantID,
    name: base.name,
    scheme: base.scheme,
    contrast: base.contrast,
    extends: parent,
    ...((system || base.owner.kind === 'user') && {
      // The colors that a family may name: those of a connection's tile are the same in every theme.
      colors: Object.fromEntries(
        (Object.keys(base.colors) as ColorRole[])
          .filter((role) => isThemeColorRole(role))
          .map((role) => [role, base.colors[role]]),
      ),
      syntaxStyle: base.syntaxStyle,
      presets: base.presets,
      material: base.material,
    }),
  };
  // A compiled base already has validated colors and a same-scheme parent ID.
  const variants = [variant as ThemeFamilyVariantInput];
  return {
    family: {
      $schema: THEME_FAMILY_SCHEMA_ID,
      schema: THEME_FAMILY_FORMAT,
      contract: THEME_FAMILY_CONTRACT,
      id,
      name,
      variants,
    },
    variantID,
  };
}

export function compileDraft(
  family: CompileThemeFamily,
  variantID: string,
  resolveParent: ParentLookup,
) {
  return compileThemeVariant(family, variantID, { owner: { kind: 'user' }, resolveParent });
}

export function withRoleColor(
  family: CompileThemeFamily,
  variantID: string,
  role: ColorRole,
  input: ThemeColorInput | undefined,
): CompileThemeFamily {
  return {
    ...family,
    variants: family.variants.map((variant) => {
      if (variant.id !== variantID) {
        return variant;
      }

      if (input !== undefined) {
        return { ...variant, colors: { ...variant.colors, [role]: input } };
      }

      const { [role]: _removed, ...colors } = variant.colors ?? {};
      return { ...variant, colors };
    }),
  };
}

export function paletteReference(key: string): `{palette.${string}}` {
  return `{palette.${key}}`;
}

export function validPaletteName(name: string) {
  return paletteName.test(name) && name === name.trim();
}

export function usedPaletteColor(family: CompileThemeFamily, key: string) {
  const reference = paletteReference(key);
  return family.variants.some(
    ({ colors, pluginColors }) =>
      Object.values(colors ?? {}).includes(reference) ||
      Object.values(pluginColors ?? {}).some((entries) =>
        Object.values(entries).includes(reference),
      ),
  );
}

export function roleSource(provenance: ThemeRoleProvenance | undefined) {
  if (!provenance) {
    return 'Inherited';
  }

  switch (provenance.kind) {
    case 'authored':
      return provenance.paletteKey ? `This theme · ${provenance.paletteKey}` : 'This theme';
    case 'derived':
      return provenance.source === 'kit-default'
        ? 'Derived · kit default'
        : `Derived · ${provenance.source}`;
    case 'inherited':
      if (provenance.from === 'variant') {
        return `Inherited · ${provenance.variantId}`;
      }

      if (provenance.from === 'builtin') {
        return `Inherited · ${provenance.builtinId}`;
      }

      return 'Inherited';
  }
}

function blockingPairs(result: ThemeCompileResult) {
  return new Set(
    result.ok
      ? []
      : result.errors.flatMap((error) =>
          error.code === 'contrast_failed' ? [error.finding.id] : [],
        ),
  );
}

function hslLightness(hex: string) {
  const rgb = [1, 3, 5].map((offset) => Number.parseInt(hex.slice(offset, offset + 2), 16) / 255);
  const min = Math.min(...rgb),
    max = Math.max(...rgb);
  const lightness = (min + max) / 2;
  const chroma = max - min;
  const saturation = chroma === 0 ? 0 : chroma / (1 - Math.abs(2 * lightness - 1));
  const hueChannels = rgb.map((channel) => (chroma === 0 ? 0 : (channel - lightness) / chroma));
  const alpha = hex.slice(7);

  return {
    lightness,
    colorAt: (l: number): HexColor => {
      const spread = saturation * (1 - Math.abs(2 * l - 1));
      const channels = hueChannels.map((offset) =>
        Math.round((l + offset * spread) * 255)
          .toString(16)
          .padStart(2, '0'),
      );
      return `#${channels.join('')}${alpha}`;
    },
  };
}

/** Nudge the edited role, not its linked palette entry. Reject fixes that introduce blocking pairs. */
export function fixRoleLightness(
  family: CompileThemeFamily,
  variantID: string,
  role: ColorRole,
  pair: ContrastPair,
  current: ThemeCompileResult,
  definition: CompiledThemeDefinition,
  resolveParent: ParentLookup,
): HexColor | undefined {
  const policy = pair[definition.contrast];
  if (pair.kind !== 'ratio' || policy.level === 'info') {
    return undefined;
  }

  const original = definition.colors[role].toLowerCase();
  const { lightness, colorAt } = hslLightness(original);
  const baselineErrors = blockingPairs(current);
  const dependsOnRole = (paint: ColorRole): boolean => {
    if (paint === role) {
      return true;
    }

    const source = definition.report.roles[paint];
    return (
      source?.kind === 'derived' &&
      source.source !== 'kit-default' &&
      (dependsOnRole(source.source) ||
        (source.backdrop !== undefined && dependsOnRole(source.backdrop)))
    );
  };

  const affectsDerivedPaint = [
    pair.foreground,
    pair.background,
    ...(pair.backdrop ?? []),
    ...(pair.foregroundBackdrop ?? []),
  ].some((paint) => paint !== role && dependsOnRole(paint));
  const trialTheme = affectsDerivedPaint
    ? undefined
    : { ...definition, colors: { ...definition.colors } };
  const checked = new Map<string, boolean>();
  const passes = (color: HexColor) => {
    if (color === original) {
      return false;
    }

    const prior = checked.get(color);
    if (prior !== undefined) {
      return prior;
    }

    if (trialTheme) {
      trialTheme.colors[role] = color;
      const trial = inspectContrastPair(trialTheme, pair, false)?.measured;
      if (trial == null || trial < policy.min) {
        checked.set(color, false);
        return false;
      }
    }

    const result = compileDraft(
      withRoleColor(family, variantID, role, color),
      variantID,
      resolveParent,
    );
    const draft = result.ok ? result.definition : result.draft;
    const actual = draft && inspectContrastPair(draft, pair, false)?.measured;
    const works =
      actual != null &&
      actual >= policy.min &&
      (result.ok ||
        result.errors.every(
          (error) => error.code === 'contrast_failed' && baselineErrors.has(error.finding.id),
        ));
    checked.set(color, works);
    return works;
  };

  // Probe both polarities in order of increasing lightness change, then refine the first passing interval.
  const step = 1 / 64;
  for (let distance = step; distance <= 1; distance += step) {
    const candidates = [Math.max(0, lightness - distance), Math.min(1, lightness + distance)];
    for (const l of candidates) {
      let passed = l;
      if (!passes(colorAt(passed))) {
        continue;
      }

      let failed = lightness + Math.sign(l - lightness) * (distance - step);
      for (let i = 0; i < 8; i++) {
        const middle = (passed + failed) / 2;
        if (passes(colorAt(middle))) {
          passed = middle;
        } else {
          failed = middle;
        }
      }

      return colorAt(passed);
    }
  }

  return undefined;
}
