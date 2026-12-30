/**
 * The foundations of the reference as data: the tokens with their values in every theme, the scales, the glyphs and the themes with
 * their contrast. Kit is the source: its token manifest, its theme definitions, its glyph registry and the CSS of `Text`. Pure builders:
 * `generate.ts` hands over the facts it reads (which parts use a token, the source of a file) and writes what comes back as
 * `foundations/*.json`, which the pages load; the values also go to `revisions/<revision>/tokens.json`, for agents.
 */
import postcss from 'postcss';
import ts from 'typescript';
import { contrastRatio, inspectContrastPair } from '../../kit/tokens/contrast.ts';
import { contrastPairs } from '../../kit/tokens/contrastPairs.ts';
import {
  COLOR_ROLE_GROUPS,
  CONTROL_HEIGHT,
  DENSITIES,
  DENSITY_TOKENS,
  DEFAULT_DENSITY,
  DEFAULT_TEXT_SIZE,
  DURATIONS,
  EASINGS,
  FIELD_WIDTHS,
  LAYOUT_TOKENS,
  FONT_SIZES,
  FONTS,
  GROUND_TOKENS,
  HEIGHTS,
  LEAVING_FILLS,
  LINE_HEIGHTS,
  NESTED_RADII,
  RADII,
  radiiOf,
  SHADOWS,
  SPACING,
  TEXT_SIZES,
  TOKEN_PREFIX,
} from '../../kit/tokens/manifest.ts';
import { THEME_DEFINITIONS } from '../../kit/tokens/themes.ts';
import { groundProperties } from '../../kit/src/theme/grounds.ts';
import { restingBorder } from '../../kit/src/theme/renderThemeRule.ts';
import { DEFAULT_THEME_ID, TOKEN_NAMES } from '../../kit/src/generated/tokenNames.ts';
import type { TokenUse } from './tokenUsage.ts';

export type ThemeSummary = { id: string; name: string; scheme: 'dark' | 'light' };

/** What a token is set to. A colour role differs by theme and a row token by density; everything else is one value. */
export type TokenValues =
  | { by: 'theme'; values: Record<string, string> }
  | { by: 'density'; values: Record<string, string> }
  | { by: 'none'; value: string };

/** The contrast ratio of a text role over the surface it is drawn on, in each theme. */
export type TokenContrast = { against: string; ratios: Record<string, number> };

export type FoundationToken = {
  name: string;
  /** The parts whose styles read it, those that set it themselves first. */ usedBy: string[];
  contrast?: TokenContrast;
} & TokenValues;

export type TokenGroup = {
  id: string;
  label: string;
  /** `color` for a colour role (`--ov-accent`); `scale` for everything else. */
  kind: 'color' | 'scale';
  description: string;
  tokens: FoundationToken[];
};

export type TokensFile = {
  revision: string;
  themes: ThemeSummary[];
  densities: string[];
  groups: TokenGroup[];
};

const prefixed = (suffix: string) => `${TOKEN_PREFIX}${suffix}`;
const px = (value: number) => `${value}px`;

const themes: ThemeSummary[] = THEME_DEFINITIONS.map(({ id, name, scheme }) => ({
  id,
  name,
  scheme,
}));

/** The groups of tokens that are not colour roles, in the groups a person would look for them in. */
export const SCALE_GROUPS: readonly {
  id: string;
  label: string;
  pattern: RegExp;
  description: string;
}[] = [
  {
    id: 'typography',
    label: 'Typography',
    pattern: /^--ov-(?:font|text-scale)/,
    description: 'Font families, font features and the text scale.',
  },
  {
    id: 'type-scale',
    label: 'Type scale',
    pattern: /^--ov-(?:fs|lh)-/,
    description: 'Font sizes and line heights of the closed type scale.',
  },
  {
    id: 'spacing',
    label: 'Spacing',
    pattern: /^--ov-spacing-/,
    description: 'The closed spacing scale: padding, margins and gaps.',
  },
  {
    id: 'radii',
    label: 'Radii',
    pattern: /^--ov-radius-/,
    description:
      'Corner radii by what the corner belongs to: a mark, a control, a group, what floats, a sheet, a window. `row` and `inner` follow from the area.',
  },
  {
    id: 'field-widths',
    label: 'Field widths',
    pattern: /^--ov-field-width-/,
    description:
      'The widths of a field of a settings row. A part declares one for its whole box, the buttons that belong to it inside, so two fields of one width are one width and a column lines up on both edges.',
  },
  {
    id: 'shadows',
    label: 'Shadows',
    pattern: /^--ov-shadow-/,
    description: 'Elevation shadows of tooltips and popups.',
  },
  {
    id: 'motion',
    label: 'Motion',
    pattern: /^--ov-(?:duration|easing)-/,
    description: 'How long a part takes to move and how it eases.',
  },
  {
    id: 'layout',
    label: 'Layout',
    pattern: /^--ov-(?:indent-|disclosure-size|row-inset|glyph-size|settings-|page-pad)/,
    description:
      'The one indentation scale and the measures of a settings page: a row of a hierarchical list starts at the row inset plus its depth times the indent step.',
  },
  {
    id: 'density',
    label: 'Density',
    pattern: /^--ov-(?:row-(?!alternate)|table-|control-)/,
    description: 'Row, table and control heights, which the density setting changes.',
  },
  {
    id: 'grounds',
    label: 'Grounds and states',
    pattern:
      /^--ov-(?:fill|hover$|selection(?:$|-fg|-quiet)|chosen-fill|icon-mark|edge$|scrim$|fg-faint|link-text|row-alternate|focus-ring-width)/,
    description:
      'What follows the area a part stands on (`data-ov-area`): its ground, the fills on it, and the look of what is under the pointer or chosen.',
  },
  {
    id: 'heights',
    label: 'Heights',
    pattern: /^--ov-height-/,
    description: 'The one scale of heights for controls and bars.',
  },
  {
    id: 'surfaces',
    label: 'Surface fills, leaving',
    pattern: /^--ov-surface-/,
    description: 'The former names of the grounds. Read `--ov-fill` in an area instead.',
  },
];

/** What the manifest says of each group of colour roles, from the JSDoc above the group. */
export function groupDescriptions(manifest: string): Map<string, string> {
  const found = new Map<string, string>();
  const file = ts.createSourceFile('manifest.ts', manifest, ts.ScriptTarget.Latest, true);
  for (const statement of file.statements) {
    if (!ts.isVariableStatement(statement)) continue;
    for (const { name, initializer } of statement.declarationList.declarations) {
      if (
        !ts.isIdentifier(name) ||
        !['coreColorRoleGroups', 'colorSources'].includes(name.text) ||
        !initializer
      )
        continue;
      const object = ts.isAsExpression(initializer) ? initializer.expression : initializer;
      if (!ts.isObjectLiteralExpression(object)) continue;
      for (const property of object.properties) {
        if (!ts.isPropertyAssignment(property) || !ts.isIdentifier(property.name)) continue;
        const text = ts
          .getJSDocCommentsAndTags(property)
          .filter(ts.isJSDoc)
          .map((doc) => ts.getTextOfJSDocComment(doc.comment)?.trim())
          .filter(Boolean)
          .join(' ');
        if (text) found.set(property.name.text, text.replace(/\s+/g, ' '));
      }
    }
  }
  return found;
}

/** The parts that read each token, those whose own styles set it first. */
export function tokenUsers(
  usage: Readonly<Record<string, readonly TokenUse[]>>,
): Map<string, string[]> {
  const direct = new Map<string, string[]>();
  const indirect = new Map<string, string[]>();
  for (const [part, uses] of Object.entries(usage)) {
    const kinds = new Map<string, boolean>();
    for (const { name, kind } of uses)
      kinds.set(name, (kinds.get(name) ?? false) || kind === 'direct');
    for (const [name, isDirect] of kinds) {
      const list = isDirect ? direct : indirect;
      list.set(name, [...(list.get(name) ?? []), part]);
    }
  }
  return new Map(
    TOKEN_NAMES.map((name) => [name, [...(direct.get(name) ?? []), ...(indirect.get(name) ?? [])]]),
  );
}

/** The value of every token that is not a colour role, at the default text size, density and material. */
function scaleValues(): Map<string, TokenValues> {
  const values = new Map<string, TokenValues>();
  const constant = (suffix: string, value: string) =>
    values.set(prefixed(suffix), { by: 'none', value });
  constant('font-ui', FONTS.ui);
  constant('font-code', FONTS.code);
  constant('font-features', FONTS.features);
  constant('text-scale', '1');
  for (const size of FONT_SIZES) constant(`fs-${size}`, px(size));
  for (const size of LINE_HEIGHTS) constant(`lh-${size}`, px(size));
  for (const step of SPACING) constant(`spacing-${step}`, px(step));
  for (const [role, size] of radiiOf('default')) constant(`radius-${role}`, size);
  // What follows from the area an element stands in, as it is where no area is set.
  for (const role of NESTED_RADII) constant(`radius-${role}`, px(RADII.default.control));
  for (const height of HEIGHTS) constant(`height-${height}`, px(height));
  constant('control-height', px(CONTROL_HEIGHT));
  // The width a field names is the width of its box, so the scale is what a column of fields is made of.
  for (const [role, size] of Object.entries(FIELD_WIDTHS))
    constant(`field-width-${role}`, px(size));
  for (const [role, size] of Object.entries(LAYOUT_TOKENS)) constant(role, px(size));
  for (const [role, ms] of Object.entries(DURATIONS)) constant(`duration-${role}`, `${ms}ms`);
  for (const [role, curve] of Object.entries(EASINGS)) constant(`easing-${role}`, curve);
  for (const [role, shadow] of Object.entries(SHADOWS)) constant(`shadow-${role}`, shadow);
  for (const [token, byDensity] of Object.entries(DENSITY_TOKENS)) {
    values.set(prefixed(token), {
      by: 'density',
      values: Object.fromEntries(
        Object.entries(byDensity).map(([density, size]) => [density, px(size)]),
      ),
    });
  }
  return values;
}

/** What a text role is read against: the surface it is drawn on. Roles drawn on fills (`fg-on-data`) have no one surface. */
const CONTRAST_AGAINST: Readonly<Record<string, string>> = {
  fg: 'bg-island',
  'fg-muted': 'bg-island',
  'fg-secondary': 'bg-island',
  'fg-disabled': 'bg-island',
  'fg-editor': 'bg-editor',
  'fg-over-accent': 'accent',
};

const round = (ratio: number) => Math.round(ratio * 100) / 100;

export type TokensInput = {
  revision: string;
  /** `tokens/manifest.ts`, for the JSDoc of each group of colour roles. */
  manifest: string;
  /** `tokenUsers`. */
  users: ReadonlyMap<string, readonly string[]>;
  /** For a group whose manifest says nothing. The build fails for a group that has neither. */
  fallbackDescriptions: Readonly<Record<string, string>>;
};

export function buildTokens({
  revision,
  manifest,
  users,
  fallbackDescriptions,
}: TokensInput): TokensFile {
  const described = groupDescriptions(manifest);
  const values = scaleValues();

  // A colour role is a literal in every theme. A surface fill is the plane it paints, which is opaque unless the host asks for a material.
  for (const roles of Object.values(COLOR_ROLE_GROUPS)) {
    for (const role of roles) {
      values.set(prefixed(role), {
        by: 'theme',
        values: Object.fromEntries(
          THEME_DEFINITIONS.map((definition) => [definition.id, definition.colors[role]]),
        ),
      });
    }
  }
  values.set(prefixed('border-rest'), {
    by: 'theme',
    values: Object.fromEntries(
      THEME_DEFINITIONS.map(({ id, colors, scheme }) => [
        id,
        restingBorder(
          colors['border-control'],
          colors['bg-island'],
          scheme,
          id.startsWith('high-contrast-'),
        ),
      ]),
    ),
  });
  // What a theme's grounds are, as they are on a sheet.
  const grounds = new Map(
    THEME_DEFINITIONS.map((definition) => [
      definition.id,
      new Map(
        groundProperties({
          ...definition,
          contrast: definition.id.startsWith('high-contrast-') ? 'high' : 'normal',
        }),
      ),
    ]),
  );
  const ground = (name: string): TokenValues => ({
    by: 'theme',
    values: Object.fromEntries([...grounds].map(([id, of]) => [id, of.get(name) ?? ''])),
  });
  for (const token of [...GROUND_TOKENS, 'border-subtle', 'focus-ring']) {
    values.set(prefixed(token), ground(token));
  }
  for (const [token, plane] of Object.entries(LEAVING_FILLS)) {
    values.set(prefixed(token), ground(`--_${plane}`));
  }

  const unknown = [...values.keys()].filter(
    (name) => !(TOKEN_NAMES as readonly string[]).includes(name),
  );
  if (unknown.length) throw new Error(`Kit's manifest has no token ${unknown.join(', ')}`);
  const missing = TOKEN_NAMES.filter((name) => !values.has(name));
  if (missing.length)
    throw new Error(`scripts/foundations.ts does not know the value of ${missing.join(', ')}`);

  const entry = (name: string): FoundationToken => {
    const given = values.get(name)!;
    const role = name.slice(TOKEN_PREFIX.length);
    const against = CONTRAST_AGAINST[role];
    const contrast: TokenContrast | undefined =
      against === undefined
        ? undefined
        : {
            against,
            ratios: Object.fromEntries(
              THEME_DEFINITIONS.map((definition) => [
                definition.id,
                round(
                  contrastRatio(
                    definition.colors[role as keyof typeof definition.colors],
                    definition.colors[against as keyof typeof definition.colors],
                    definition.colors['bg-window'],
                  ),
                ),
              ]),
            ),
          };
    return {
      name,
      ...given,
      usedBy: [...(users.get(name) ?? [])],
      ...(contrast ? { contrast } : {}),
    };
  };

  const placed = new Set<string>();
  const groups: TokenGroup[] = [];
  for (const [id, roles] of Object.entries(COLOR_ROLE_GROUPS)) {
    const description = described.get(id) ?? fallbackDescriptions[id];
    if (!description)
      throw new Error(
        `The token group "${id}" has no description: add a JSDoc comment above it in tokens/manifest.ts or a line to content/tokens.ts`,
      );
    const names = roles.map(prefixed);
    if (id === 'border') names.push(prefixed('border-rest'));
    names.forEach((name) => placed.add(name));
    groups.push({
      id,
      label: id[0]!.toUpperCase() + id.slice(1),
      kind: 'color',
      description,
      tokens: names.map(entry),
    });
  }
  for (const { id, label, pattern, description } of SCALE_GROUPS) {
    const names = TOKEN_NAMES.filter((name) => !placed.has(name) && pattern.test(name));
    names.forEach((name) => placed.add(name));
    groups.push({ id, label, kind: 'scale', description, tokens: names.map(entry) });
  }
  const loose = TOKEN_NAMES.filter((name) => !placed.has(name));
  if (loose.length)
    throw new Error(
      `No group of tokens takes ${loose.join(', ')}: add one to SCALE_GROUPS in scripts/foundations.ts`,
    );
  return { revision, themes, densities: [...DENSITIES], groups };
}

/** The values of every token, which is what an agent asks of the token index. */
export function tokenValuesOf(file: TokensFile): Record<string, TokenValues> {
  return Object.fromEntries(
    file.groups.flatMap(({ tokens }) =>
      tokens.map((token): [string, TokenValues] => [
        token.name,
        token.by === 'none'
          ? { by: 'none', value: token.value }
          : { by: token.by, values: token.values },
      ]),
    ),
  );
}

// ---------------------------------------------------------------------------------------------------------------------------------
// Scales

export type TextVariant = { name: string; size: number; lineHeight: number; weight: number };

/** What `Text` sets for each of its variants: a size and a line height of the closed scale, and a weight. */
export function readTextVariants(css: string): TextVariant[] {
  const variants: TextVariant[] = [];
  postcss.parse(css).walkRules((rule) => {
    const name = /^\.root\[data-ov-variant=['"]([\w-]+)['"]\]$/.exec(rule.selector)?.[1];
    if (!name) return;
    const read = (property: string, pattern: RegExp) => {
      let found: number | undefined;
      rule.walkDecls(property, ({ value }) => {
        const match = pattern.exec(value);
        if (match) found = Number(match[1]);
      });
      return found;
    };
    const size = read('font-size', /^var\(--ov-fs-(\d+)\)$/);
    const lineHeight = read('line-height', /^var\(--ov-lh-(\d+)\)$/);
    const weight = read('font-weight', /^(\d+)$/);
    if (size === undefined || lineHeight === undefined || weight === undefined) {
      throw new Error(
        `Text's variant "${name}" does not set a font-size and a line-height of the type scale and a weight`,
      );
    }
    variants.push({ name, size, lineHeight, weight });
  });
  if (variants.length === 0) throw new Error('Text has no variants in its stylesheet');
  return variants;
}

export type ScalesFile = {
  revision: string;
  fonts: { ui: string; code: string; features: string };
  /** The text size axis: the percentages and the number each multiplies the type scale by. */
  textSizes: { id: string; scale: number }[];
  defaultTextSize: string;
  fontSizes: number[];
  lineHeights: number[];
  variants: TextVariant[];
  spacing: { step: number; token: string; note: string }[];
  radii: { role: string; value: string; token: string }[];
  shadows: { role: string; token: string; value: string }[];
  durations: { role: string; ms: number; token: string }[];
  easings: { role: string; value: string; token: string }[];
  controlHeight: number;
  densities: string[];
  defaultDensity: string;
  /** Row, table and control heights, in pixels at each density. */
  rows: { token: string; values: Record<string, number> }[];
};

export type ScalesInput = {
  revision: string;
  /** `src/components/Text/Text.module.css`. */
  textCss: string;
  /** What each spacing step is for, by step. */
  spacingNotes: Readonly<Record<number, string>>;
};

export function buildScales({ revision, textCss, spacingNotes }: ScalesInput): ScalesFile {
  const unnoted = SPACING.filter((step) => !spacingNotes[step]);
  if (unnoted.length)
    throw new Error(`content/tokens.ts has no note for the spacing step ${unnoted.join(', ')}`);
  return {
    revision,
    fonts: { ui: FONTS.ui, code: FONTS.code, features: FONTS.features },
    textSizes: Object.entries(TEXT_SIZES).map(([id, scale]) => ({ id, scale })),
    defaultTextSize: DEFAULT_TEXT_SIZE,
    fontSizes: [...FONT_SIZES],
    lineHeights: [...LINE_HEIGHTS],
    variants: readTextVariants(textCss),
    spacing: SPACING.map((step) => ({
      step,
      token: prefixed(`spacing-${step}`),
      note: spacingNotes[step]!,
    })),
    radii: Array.from(radiiOf('default'))
      .filter(([role]) => role in RADII.default)
      .map(([role, value]) => ({ role, value, token: prefixed(`radius-${role}`) })),
    shadows: Object.entries(SHADOWS).map(([role, value]) => ({
      role,
      token: prefixed(`shadow-${role}`),
      value,
    })),
    durations: Object.entries(DURATIONS).map(([role, ms]) => ({
      role,
      ms,
      token: prefixed(`duration-${role}`),
    })),
    easings: Object.entries(EASINGS).map(([role, value]) => ({
      role,
      value,
      token: prefixed(`easing-${role}`),
    })),
    controlHeight: CONTROL_HEIGHT,
    densities: [...DENSITIES],
    defaultDensity: DEFAULT_DENSITY,
    rows: Object.entries(DENSITY_TOKENS).map(([token, values]) => ({
      token: prefixed(token),
      values: { ...values },
    })),
  };
}

// ---------------------------------------------------------------------------------------------------------------------------------
// Icons

export type IconSource = 'Lucide' | 'Kit';

/** Where each source's glyphs come from, and under what licence: the header of `glyphs.ts` says it. */
export const ICON_SOURCES: Readonly<Record<IconSource, { label: string; license: string }>> = {
  Lucide: { label: 'Lucide', license: 'ISC' },
  Kit: { label: 'Drawn for Kit', license: 'Apache-2.0' },
};

export type Glyph = {
  name: string;
  /** The artboard, in the units of the glyph's path data. */
  box: number;
  source: IconSource;
  /** The glyph's name in Lucide. Absent for a glyph drawn for Kit. */
  origin?: string;
  /** The glyph has paint of its own (a chevron's grey, a status glyph's colour): it does not follow the colour of its context. */
  fixed?: true;
  /** Other words for it (`content/icon-tags.ts`). */
  tags?: string[];
};

export type IconsFile = {
  revision: string;
  sources: { id: IconSource; label: string; license: string; count: number }[];
  icons: Glyph[];
};

const text = (node: ts.PropertyName) =>
  ts.isIdentifier(node) || ts.isStringLiteral(node) ? node.text : undefined;

/**
 * The glyphs of `src/components/Icon/glyphs.ts`: each entry of `GLYPHS` with the comment above it, which says where it comes from. An entry
 * with no comment of its own (`star-filled`) is a variant of the one above it.
 */
export function readGlyphs(source: string): Omit<Glyph, 'tags'>[] {
  const file = ts.createSourceFile('glyphs.ts', source, ts.ScriptTarget.Latest, true);
  const registry = file.statements
    .flatMap((statement) =>
      ts.isVariableStatement(statement) ? statement.declarationList.declarations : [],
    )
    .find(({ name }) => ts.isIdentifier(name) && name.text === 'GLYPHS')?.initializer;
  if (!registry || !ts.isObjectLiteralExpression(registry))
    throw new Error('Cannot find the GLYPHS registry in src/components/Icon/glyphs.ts');

  const glyphs: Omit<Glyph, 'tags'>[] = [];
  let provenance: Pick<Glyph, 'source' | 'origin'> | undefined;
  for (const property of registry.properties) {
    const name = ts.isPropertyAssignment(property) ? text(property.name) : undefined;
    if (
      !name ||
      !ts.isPropertyAssignment(property) ||
      !ts.isObjectLiteralExpression(property.initializer)
    ) {
      throw new Error(`Unsupported entry in GLYPHS: ${property.getText(file)}`);
    }
    const comment = ts.getLeadingCommentRanges(source, property.getFullStart())?.at(-1);
    if (comment) {
      const line = source
        .slice(comment.pos, comment.end)
        .replace(/^\/\*\s*|\s*\*\/$/g, '')
        .replace(/\s+/g, ' ');
      const lucide = /^Lucide ([\w-]+)/.exec(line);
      if (lucide) provenance = { source: 'Lucide', origin: lucide[1]! };
      else if (/drawn for the kit/i.test(line)) provenance = { source: 'Kit' };
      else
        throw new Error(`Cannot tell where the glyph "${name}" comes from: ${line.slice(0, 80)}`);
    }
    if (!provenance)
      throw new Error(`The glyph "${name}" has no comment that says where it comes from`);

    let box: number | undefined;
    const paints = new Set<string>();
    for (const member of property.initializer.properties) {
      if (!ts.isPropertyAssignment(member)) continue;
      if (text(member.name) === 'box' && ts.isNumericLiteral(member.initializer))
        box = Number(member.initializer.text);
      if (text(member.name) === 'layers' && ts.isArrayLiteralExpression(member.initializer)) {
        for (const layer of member.initializer.elements) {
          if (!ts.isObjectLiteralExpression(layer)) continue;
          for (const paint of layer.properties) {
            if (
              ts.isPropertyAssignment(paint) &&
              ['fill', 'stroke'].includes(text(paint.name) ?? '') &&
              ts.isStringLiteralLike(paint.initializer)
            )
              paints.add(paint.initializer.text);
          }
        }
      }
    }
    if (box === undefined) throw new Error(`The glyph "${name}" has no artboard`);
    glyphs.push({
      name,
      box,
      ...provenance,
      ...(paints.size && [...paints].some((paint) => paint !== 'ink')
        ? { fixed: true as const }
        : {}),
    });
  }
  return glyphs;
}

export type IconsInput = {
  revision: string;
  /** `src/components/Icon/glyphs.ts`. */
  glyphs: string;
  tags: Readonly<Record<string, readonly string[] | undefined>>;
};

export function buildIcons({ revision, glyphs, tags }: IconsInput): IconsFile {
  const icons = readGlyphs(glyphs);
  const unknown = Object.keys(tags).filter((name) => !icons.some((icon) => icon.name === name));
  if (unknown.length)
    throw new Error(
      `content/icon-tags.ts names ${unknown.map((name) => `"${name}"`).join(', ')}, which is not a glyph`,
    );
  return {
    revision,
    sources: (Object.keys(ICON_SOURCES) as IconSource[]).map((id) => ({
      id,
      ...ICON_SOURCES[id],
      count: icons.filter((icon) => icon.source === id).length,
    })),
    icons: icons.map((icon) => ({
      ...icon,
      ...(tags[icon.name]?.length ? { tags: [...tags[icon.name]!] } : {}),
    })),
  };
}

// ---------------------------------------------------------------------------------------------------------------------------------
// Themes

export type ThemeFacts = ThemeSummary & {
  /** `high`: the two high-contrast themes, whose audit has the stricter minimums. */
  contrast: 'normal' | 'high';
  stats: {
    /** The audit of Kit's reviewed pairs of paint (`tokens/contrastPairs.ts`) in this theme: those with a minimum, and those that meet it. */
    checks: number;
    passing: number;
    /** Pairs the audit exempts (disabled text). */
    exempt: number;
    /** `--ov-fg`, `--ov-fg-muted` and `--ov-fg-over-accent` over the surfaces they are drawn on, as WCAG contrast ratios. */
    text: number;
    muted: number;
    onAccent: number;
  };
};

export type ThemesFile = { revision: string; default: string; themes: ThemeFacts[] };

export function buildThemes(revision: string): ThemesFile {
  return {
    revision,
    default: DEFAULT_THEME_ID,
    themes: THEME_DEFINITIONS.map(({ id, name, scheme, colors }): ThemeFacts => {
      const contrast = id.startsWith('high-contrast-') ? 'high' : 'normal';
      const audited = { colors, scheme, contrast } as const;
      let checks = 0,
        passing = 0,
        exempt = 0;
      for (const pair of contrastPairs) {
        const inspected = inspectContrastPair(audited, pair, false);
        if (!inspected) continue;
        if (inspected.policy.level === 'info') exempt++;
        else {
          checks++;
          if (inspected.measured !== null && inspected.measured >= inspected.policy.min) passing++;
        }
      }
      const ratio = (foreground: keyof typeof colors, background: keyof typeof colors) =>
        round(contrastRatio(colors[foreground], colors[background], colors['bg-window']));
      return {
        id,
        name,
        scheme,
        contrast,
        stats: {
          checks,
          passing,
          exempt,
          text: ratio('fg', 'bg-island'),
          muted: ratio('fg-muted', 'bg-island'),
          onAccent: ratio('fg-over-accent', 'accent'),
        },
      };
    }),
  };
}
