import type { ColorRole } from '../generated/tokenNames';

export type ColorDerivation<Role extends string> = readonly [
  target: Role,
  source: Role,
  operation?: 'tint',
];

type Colors = Record<ColorRole, string>;

export const TINT_PERCENTAGES = {
  default: 24,
  'solarized-dark': 18,
  'solarized-light': 22,
} as const;

export function tintPercentage(baseId: string): number {
  return Object.hasOwn(TINT_PERCENTAGES, baseId)
    ? TINT_PERCENTAGES[baseId as keyof typeof TINT_PERCENTAGES]
    : TINT_PERCENTAGES.default;
}

const byte = (color: string, at: number) => Number.parseInt(color.slice(at, at + 2), 16);
const hexByte = (value: number) => Math.round(value).toString(16).padStart(2, '0').toUpperCase();

// Match color-mix(in srgb, hue N%, surface), including premultiplied alpha.
export function mixTint(hue: string, surface: string, percent: number): string {
  const h = percent * (hue.length === 9 ? byte(hue, 7) : 255);
  const s = (100 - percent) * (surface.length === 9 ? byte(surface, 7) : 255);
  const total = h + s;
  if (total === 0) {
    return '#00000000';
  }

  let color = '#';
  for (let at = 1; at <= 5; at += 2) {
    color += hexByte((h * byte(hue, at) + s * byte(surface, at)) / total);
  }

  return total === 25500 ? color : color + hexByte(total / 100);
}

/** Fill derived paint in place. Rules are already in dependency order. */
export function fillDerivedColors(
  resolved: Partial<Colors>,
  derivations: ReadonlyArray<ColorDerivation<ColorRole>>,
  baseId: string,
  explicit: Readonly<Partial<Colors>>,
  base?: Readonly<Colors>,
): Colors {
  // Non-derived roles are complete before the palette is resolved.
  const colors = resolved as Colors;
  const island = colors['bg-island'];
  const islandChanged = island !== base?.['bg-island'];
  const percent = tintPercentage(baseId);
  for (const [target, source, operation] of derivations) {
    if (explicit[target] !== undefined) {
      continue;
    }

    const value = colors[source];
    // Retain the base swatch unless a dependency changed.
    if (value === base?.[source] && (operation !== 'tint' || !islandChanged)) {
      continue;
    }

    colors[target] = operation === 'tint' ? mixTint(value, island, percent) : value;
  }

  return colors;
}
