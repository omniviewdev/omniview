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
  fills: ReadonlyArray<readonly [string, { readonly colour: Colour; readonly opacity: string }]>,
  prefix: string,
  isDefault = false,
  forceOpaque = false,
  properties?: ReadonlyMap<string, string>,
  runtime = false,
): string {
  const selector = `${isDefault ? ':root,\n  ' : ''}${themeSelector(theme.id)}`;
  const lines = [`  ${selector} {`, `    color-scheme: ${theme.scheme};`];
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
      if (GROUND_ROLES.has(role)) {
        continue;
      }

      lines.push(`    ${prefix}${role}: ${theme.colors[role]};`);
    }
  }

  if (isDefault) {
    lines.push('    /* grounds */');
  }

  for (const [name, value] of groundProperties(theme, forceOpaque)) {
    lines.push(`    ${name.startsWith('--') ? name : prefix + name}: ${value};`);
  }

  const backdrop = `    ${prefix}surface-backdrop: var(--_opaque-window);`;
  lines.push(`    --_opaque-window: ${theme.colors['bg-window'].slice(0, 7)};`);
  const solidFills: string[] = [];
  const mixedCovers: string[] = [];
  if (!runtime || forceOpaque) {
    lines.push(backdrop);
  }

  for (const [role, { colour, opacity }] of fills) {
    const hex = theme.colors[colour];
    const channels = [1, 3, 5].map((offset) => Number.parseInt(hex.slice(offset, offset + 2), 16));
    const rgb = channels.join(' ');
    let solid = rgb;
    // A surface's cover is the opaque colour its fill composites to: what a sticky part paints
    // so that the content passing under it stays hidden. Chrome lies on the window backdrop; every other surface lies on chrome. Where the
    // backdrop is the desktop (glass, translucent) it is unknowable, and the opaque window colour stands in for it.
    const base =
      role === 'chrome'
        ? 'var(--_cover-backdrop, var(--_opaque-window))'
        : `var(${prefix}surface-chrome-cover)`;
    if (runtime && hex.length === 9) {
      // Opaque backing removes window transparency, not the author's color mix.
      // Paint against the same bg-window backdrop as the contrast checker.
      const alpha = Number.parseInt(hex.slice(7), 16) / 255;
      const windowColor = theme.colors['bg-window'];
      solid = channels
        .map((channel, index) => {
          const offset = 1 + 2 * index;
          const behind = Number.parseInt(windowColor.slice(offset, offset + 2), 16);
          return Math.round(channel * alpha + behind * (1 - alpha));
        })
        .join(' ');
      if (!forceOpaque) {
        solidFills.push(
          `    ${prefix}surface-${role}: rgb(${solid});`,
          `    ${prefix}surface-${role}-cover: rgb(${solid});`,
        );
      }
    }

    if (forceOpaque) {
      lines.push(
        `    ${prefix}surface-${role}: rgb(${solid});`,
        `    ${prefix}surface-${role}-cover: rgb(${solid});`,
      );
    } else {
      const materialAlpha = `var(--_${opacity}-opacity, 100%)`;
      const alpha =
        hex.length === 9
          ? `calc(${materialAlpha} * ${Number.parseInt(hex.slice(7), 16)} / 255)`
          : materialAlpha;
      const share = `max(var(--_material-floor, 100%), ${alpha})`;
      // Without color-mix() (Safari below 16.2, macOS 13.0) a mixed cover is invalid at computed-value time and paints nothing: the default is solid.
      lines.push(
        `    ${prefix}surface-${role}: rgb(${rgb} / ${share});`,
        `    ${prefix}surface-${role}-cover: rgb(${solid});`,
      );
      mixedCovers.push(
        `    ${prefix}surface-${role}-cover: color-mix(in srgb, rgb(${rgb}) ${share}, ${base});`,
      );
    }
  }

  // Every cover equals its surface here, so a sticky part has no reason to clear it, whatever the material.
  if (forceOpaque) {
    lines.push('    --_cover-at-rest: initial;');
  }

  for (const [property, value] of properties ?? []) {
    lines.push(`    ${property}: ${value};`);
  }

  lines.push('  }');
  if (mixedCovers.length) {
    // Ahead of the runtime's solid fills below, which must still win.
    lines.push(
      '  @supports (color: color-mix(in srgb, red, blue)) {',
      `  ${selector} {`,
      ...mixedCovers,
      '  }',
      '  }',
    );
  }

  if (runtime && !forceOpaque) {
    // A runtime sheet comes last, but must leave the root's material rules in charge of its backdrop.
    lines.push(
      `  ${selector}:where(:not(:root), :not([data-ov-material="glass"], [data-ov-material="translucent"], [data-ov-material="in-page"])) {`,
      backdrop,
      ...solidFills,
      '  }',
    );
    if (solidFills.length) {
      lines.push(
        '  @media (prefers-reduced-transparency: reduce), (prefers-contrast: more), (forced-colors: active) {',
        `  ${selector} {`,
        ...solidFills,
        '  }',
        '  }',
      );
    }
  }

  return lines.join('\n');
}
