import { mixTint } from './deriveColors.ts';
import { GROUND_ROLES, groundProperties, type GroundTheme } from './grounds.ts';
import { PLUGIN_DEFAULT_DARK, PLUGIN_DEFAULT_LIGHT } from './pluginColor.ts';

// Resting edges repeat an affordance (a glyph, label or fill). Never use this
// paint as the sole cue that a field is editable. Match inherited palettes by
// paint rather than theme ID so a custom variant can change either input.
export function restingBorder(edge: string, island: string, scheme: string, high: boolean): string {
  if (high) {
    return edge;
  }

  if (edge === '#707378' && island === '#191A1C') {
    return '#40434A';
  }

  return mixTint(edge, island, scheme === 'light' ? 50 : 47);
}

/** Serialize a CSS string, not a selector fragment supplied by the theme. */
const themeSelector = (id: string): string =>
  `[data-ov-theme='${id.replace(/['\\\n\r\f]/g, (char) => `\\${char.charCodeAt(0).toString(16)} `)}']`;

/** Render a scoped palette from kit roles and already validated literal colors. */
export function renderThemeRule<Colour extends string>(
  theme: {
    readonly id: string;
    readonly scheme: string;
    readonly contrast?: 'normal' | 'high' | undefined;
    readonly colors: Readonly<Record<NoInfer<Colour>, string>> & GroundTheme['colors'];
  },
  groups: ReadonlyArray<readonly [string, readonly Colour[]]>,
  prefix: string,
  {
    isDefault = false,
    solid = false,
    properties,
  }: {
    readonly isDefault?: boolean;
    /** The theme asks for no material behind it. */
    readonly solid?: boolean;
    readonly properties?: ReadonlyMap<string, string> | undefined;
  } = {},
): string {
  const lines = [
    `  ${isDefault ? ':root,\n  ' : ''}${themeSelector(theme.id)} {`,
    `    color-scheme: ${theme.scheme};`,
  ];
  // A whitespace-only value suppresses that scheme's var() fallback without adding a color.
  lines.push(
    `    ${PLUGIN_DEFAULT_LIGHT}: ${theme.scheme === 'light' ? 'initial' : ''};`,
    `    ${PLUGIN_DEFAULT_DARK}: ${theme.scheme === 'dark' ? 'initial' : ''};`,
  );
  const high = theme.contrast === 'high';
  const edge = theme.colors['border-control'];
  lines.push(
    `    ${prefix}border-rest: ${restingBorder(edge, theme.colors['bg-island'], theme.scheme, high)};`,
  );
  // Leave the outer two pixels for the keyboard focus outline; both cues must remain visible.
  lines.push(
    `    --_ov-selection-indicator: ${high ? `linear-gradient(to bottom, transparent 2px, var(${prefix}border-control) 2px 4px, transparent 4px)` : 'none'};`,
  );
  for (const [group, roles] of groups) {
    if (isDefault) {
      lines.push(`    /* ${group} */`);
    }

    for (const role of roles) {
      if (!GROUND_ROLES.has(role)) {
        lines.push(`    ${prefix}${role}: ${theme.colors[role]};`);
      }
    }
  }

  if (isDefault) {
    lines.push('    /* grounds */');
  }

  for (const [name, value] of groundProperties(theme, { solid })) {
    lines.push(`    ${name.startsWith('--') ? name : prefix + name}: ${value};`);
  }

  for (const [property, value] of properties ?? []) {
    lines.push(`    ${property}: ${value};`);
  }

  lines.push('  }');
  return lines.join('\n');
}
