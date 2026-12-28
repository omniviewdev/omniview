import { isThemeColor } from '../src/theme/pluginColor.ts';
import type { ColorRole } from './manifest.ts';
import type { ThemeScheme } from './schema.ts';

export type ContrastPolicy =
  | { readonly level: 'error' | 'warning'; readonly min: number }
  | { readonly level: 'info' };

export type ContrastPair = {
  /** Unique within the pair list and independent of the theme or measurement. */
  readonly id: string;
  readonly foreground: ColorRole;
  readonly background: ColorRole;
  /** Layers below the background, closest first. Distance pairs also paint the foreground here. */
  readonly backdrop?: readonly ColorRole[];
  readonly excludeScheme?: ThemeScheme;
  /** Some marks are painted only in one contrast mode: measure what is actually drawn. */
  readonly onlyContrast?: 'normal' | 'high';
  readonly normal: ContrastPolicy;
  readonly high: ContrastPolicy;
} & (
  | {
      readonly kind: 'ratio';
      /** For independently resolved paints: layers below the foreground instead of the painted background. */
      readonly foregroundBackdrop?: readonly ColorRole[];
    }
  | { readonly kind: 'distance'; readonly foregroundBackdrop?: never }
);

export type ContrastTheme = {
  readonly colors: Readonly<Record<ColorRole, string>>;
  readonly scheme: ThemeScheme;
  readonly contrast?: 'normal' | 'high';
};

export type ContrastFinding = Pick<
  ContrastPair,
  'id' | 'kind' | 'foreground' | 'background' | 'backdrop' | 'foregroundBackdrop'
> & {
  readonly level: ContrastPolicy['level'];
  /** The unrounded ratio or CIE76 distance; null if exempt or if the paint cannot be measured. */
  readonly measured: number | null;
  readonly min: number | null;
  readonly message: string;
};

type Rgb = { readonly r: number; readonly g: number; readonly b: number };
type Srgba = Rgb & { readonly alpha: number };
type Kind = ContrastPair['kind'];

function parseColor(hex: string): Srgba {
  if (!isThemeColor(hex)) {
    throw new TypeError('Expected an sRGB hex color (#RRGGBB or #RRGGBBAA).');
  }

  const bytes = Number.parseInt(hex.slice(1), 16);
  const hasAlpha = hex.length === 9;
  const rgb = hasAlpha ? bytes >>> 8 : bytes;
  return {
    r: (rgb >>> 16) / 255,
    g: ((rgb >>> 8) & 255) / 255,
    b: (rgb & 255) / 255,
    alpha: hasAlpha ? (bytes & 255) / 255 : 1,
  };
}

/** Paint in encoded sRGB, without rounding channels, before converting to linear light. */
function paint(color: Srgba, backdrop: Rgb | undefined): Rgb | undefined {
  const { alpha } = color;
  if (alpha === 1) {
    return color;
  }

  if (backdrop === undefined || alpha === 0) {
    return backdrop;
  }

  const through = 1 - alpha;
  return {
    r: color.r * alpha + backdrop.r * through,
    g: color.g * alpha + backdrop.g * through,
    b: color.b * alpha + backdrop.b * through,
  };
}

function resolveBackdrop(
  layers: readonly ColorRole[] | undefined,
  colorFor: (role: ColorRole) => Srgba,
): Rgb | undefined {
  if (!layers) {
    return undefined;
  }

  let r = 0,
    g = 0,
    b = 0;
  let through = 1;
  // Accumulate visible contributions front to back until an opaque layer closes the stack.
  for (const role of layers) {
    const color = colorFor(role);
    if (color.alpha === 0) {
      continue;
    }

    if (color.alpha === 1 && through === 1) {
      return color;
    }

    const share = through * color.alpha;
    r += color.r * share;
    g += color.g * share;
    b += color.b * share;
    if (color.alpha === 1) {
      return { r, g, b };
    }

    through *= 1 - color.alpha;
  }

  return undefined;
}

function linear(channel: number): number {
  return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
}

function luminance(color: Rgb): number {
  return 0.2126 * linear(color.r) + 0.7152 * linear(color.g) + 0.0722 * linear(color.b);
}

function labAxis(value: number): number {
  return value > 216 / 24389 ? Math.cbrt(value) : ((24389 / 27) * value + 16) / 116;
}

function lab(color: Rgb, simulation?: ColorVision): readonly [number, number, number] {
  let r = linear(color.r),
    g = linear(color.g),
    b = linear(color.b);
  if (simulation) {
    const [x, y, z] = SIMULATIONS[simulation];
    const channel = ([a, c, d]: readonly [number, number, number]) =>
      Math.max(0, Math.min(1, a * r + c * g + d * b));
    [r, g, b] = [channel(x), channel(y), channel(z)];
  }

  // Linear sRGB to XYZ, normalized by the D65 reference white, then to CIELAB.
  const x = labAxis((0.4124564 * r + 0.3575761 * g + 0.1804375 * b) / 0.95047);
  const y = labAxis(0.2126729 * r + 0.7151522 * g + 0.072175 * b);
  const z = labAxis((0.0193339 * r + 0.119192 * g + 0.9503041 * b) / 1.08883);
  return [116 * y - 16, 500 * (x - y), 200 * (y - z)];
}

// Machado, Oliveira & Fernandes (2009), severity 1.0, linear sRGB.
// Clip the simulated result to display gamut before conversion to CIELAB.
const SIMULATIONS = {
  protanopia: [
    [0.152286, 1.052583, -0.204868],
    [0.114503, 0.786281, 0.099216],
    [-0.003882, -0.048116, 1.051998],
  ],
  deuteranopia: [
    [0.367322, 0.860646, -0.227968],
    [0.280085, 0.672501, 0.047413],
    [-0.01182, 0.04294, 0.968881],
  ],
  tritanopia: [
    [1.255528, -0.076749, -0.178779],
    [-0.078411, 0.930809, 0.147602],
    [0.004733, 0.691367, 0.3039],
  ],
} as const;
type ColorVision = keyof typeof SIMULATIONS;
const colorVisions = Object.keys(SIMULATIONS) as ColorVision[];

function measure(kind: Kind, foreground: Rgb, background: Rgb, simulation?: ColorVision): number {
  if (kind === 'ratio') {
    const a = luminance(foreground),
      b = luminance(background);
    return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
  }

  const [l1, a1, b1] = lab(foreground, simulation);
  const [l2, a2, b2] = lab(background, simulation);
  return Math.hypot(l1 - l2, a1 - a2, b1 - b2);
}

function needsBackdrop(kind: Kind, foreground: Srgba, background: Srgba): boolean {
  return background.alpha < 1 || (kind === 'distance' && foreground.alpha < 1);
}

function measureHex(kind: Kind, foreground: string, background: string, backdrop?: string): number {
  const fg = parseColor(foreground),
    bg = parseColor(background);
  const surface =
    backdrop !== undefined && needsBackdrop(kind, fg, bg)
      ? paint(parseColor(backdrop), undefined)
      : undefined;
  const paintedBackground = paint(bg, surface);
  const paintedForeground = paint(fg, kind === 'ratio' ? paintedBackground : surface);
  if (!paintedBackground || !paintedForeground) {
    throw new RangeError('Contrast measurement requires an opaque backdrop.');
  }

  return measure(kind, paintedForeground, paintedBackground);
}

/** WCAG 2.x ratio: foreground over background, and a translucent background over the supplied opaque backdrop. */
export function contrastRatio(foreground: string, background: string, backdrop?: string): number {
  return measureHex('ratio', foreground, background, backdrop);
}

/** CIE76 distance: paint each translucent color independently over the same opaque backdrop. */
export function deltaE(first: string, second: string, backdrop?: string): number {
  return measureHex('distance', first, second, backdrop);
}

function measurePair(
  pair: ContrastPair,
  colorFor: (role: ColorRole) => Srgba,
  simulation?: ColorVision,
  inspect?: (foreground: Rgb, background: Rgb) => void,
): number | undefined {
  const foreground = colorFor(pair.foreground),
    background = colorFor(pair.background);
  const backdrop = needsBackdrop(pair.kind, foreground, background)
    ? resolveBackdrop(pair.backdrop, colorFor)
    : undefined;
  const paintedBackground = paint(background, backdrop);
  if (!paintedBackground) {
    return undefined;
  }

  let beneathForeground: Rgb | undefined = paintedBackground;
  if (pair.kind === 'distance') {
    beneathForeground = backdrop;
  } else if (foreground.alpha < 1 && pair.foregroundBackdrop !== undefined) {
    beneathForeground = resolveBackdrop(pair.foregroundBackdrop, colorFor);
  }

  const paintedForeground = paint(foreground, beneathForeground);
  if (!paintedForeground) {
    return undefined;
  }

  inspect?.(paintedForeground, paintedBackground);
  return measure(pair.kind, paintedForeground, paintedBackground, simulation);
}

function apcaLuminance({ r, g, b }: Rgb): number {
  const y = 0.2126729 * r ** 2.4 + 0.7151522 * g ** 2.4 + 0.072175 * b ** 2.4;
  return y >= 0.022 ? y : y + (0.022 - y) ** 1.414;
}

/** APCA 0.0.98G-4g advisory Lc, with positive polarity for dark text on a light surface. */
function apcaContrast(foreground: Rgb, background: Rgb): number {
  const text = apcaLuminance(foreground),
    surface = apcaLuminance(background);
  if (Math.abs(surface - text) < 0.0005) {
    return 0;
  }

  if (surface > text) {
    const contrast = 1.14 * (surface ** 0.56 - text ** 0.57);
    return contrast < 0.1 ? 0 : (contrast - 0.027) * 100;
  }

  const contrast = 1.14 * (surface ** 0.65 - text ** 0.62);
  return contrast > -0.1 ? 0 : (contrast + 0.027) * 100;
}

function paintsPair(pair: ContrastPair, scheme: ThemeScheme, mode: 'normal' | 'high'): boolean {
  return (
    pair.excludeScheme !== scheme && (pair.onlyContrast === undefined || pair.onlyContrast === mode)
  );
}

/** Inspect a visible pair, even when it passes. APCA uses the same resolved paint as WCAG and never sets policy. */
export function inspectContrastPair(
  theme: ContrastTheme,
  pair: ContrastPair,
  advice = true,
):
  | {
      readonly measured: number | null;
      readonly apca: number | null;
      readonly policy: ContrastPolicy;
    }
  | undefined {
  const mode = theme.contrast ?? 'normal';
  if (!paintsPair(pair, theme.scheme, mode)) {
    return undefined;
  }

  let apca: number | null = null;
  const measured = measurePair(
    pair,
    (role) => parseColor(theme.colors[role]),
    undefined,
    advice && pair.kind === 'ratio'
      ? (fg, bg) => {
          apca = apcaContrast(fg, bg);
        }
      : undefined,
  );
  return { measured: measured ?? null, apca, policy: pair[mode] };
}

function finding(
  pair: ContrastPair,
  level: ContrastFinding['level'],
  measured: number | null,
  min: number | null,
  message: string,
): ContrastFinding {
  const { id, kind, foreground, background, backdrop, foregroundBackdrop } = pair;
  return {
    id,
    kind,
    foreground,
    background,
    ...(backdrop && { backdrop }),
    ...(foregroundBackdrop && { foregroundBackdrop }),
    level,
    measured,
    min,
    message,
  };
}

/** Advisory simulated separation; the underlying contrast audit owns unmeasurable paint errors. */
export function checkColorVision(
  theme: ContrastTheme,
  pairs: readonly ContrastPair[],
): ContrastFinding[] {
  const findings: ContrastFinding[] = [];
  const paints = new Map<ColorRole, Srgba>();
  const colorFor = (role: ColorRole) => {
    let paint = paints.get(role);
    if (!paint) {
      paint = parseColor(theme.colors[role]);
      paints.set(role, paint);
    }

    return paint;
  };

  const mode = theme.contrast ?? 'normal';
  for (const pair of pairs) {
    if (pair.kind !== 'distance' || !paintsPair(pair, theme.scheme, mode)) {
      continue;
    }

    const policy = pair[mode];
    if (policy.level === 'info') {
      continue;
    }

    for (const simulation of colorVisions) {
      const measured = measurePair(pair, colorFor, simulation);
      if (measured !== undefined && measured < policy.min) {
        findings.push({
          ...finding(
            pair,
            'warning',
            measured,
            policy.min,
            `${simulation}: simulated CIE76 ΔE ${measured} is below ${policy.min}.`,
          ),
          id: `${pair.id}@${simulation}`,
        });
      }
    }
  }

  return findings;
}

/** Report unmet policies and exemptions for a resolved palette. Unmeasurable paint stacks are errors. */
export function checkContrast(
  theme: ContrastTheme,
  pairs: readonly ContrastPair[],
): ContrastFinding[] {
  const ids = new Set<string>();
  const literals = new Map<string, Srgba>();
  const colorFor = (role: ColorRole): Srgba => {
    const hex = theme.colors[role];
    const cached = literals.get(hex);
    if (cached) {
      return cached;
    }

    const color = parseColor(hex);
    literals.set(hex, color);
    return color;
  };

  const mode = theme.contrast ?? 'normal';
  const findings: ContrastFinding[] = [];
  for (const pair of pairs) {
    if (ids.has(pair.id)) {
      throw new Error(`Duplicate contrast pair ID: ${pair.id}`);
    }

    ids.add(pair.id);
    if (!paintsPair(pair, theme.scheme, mode)) {
      continue;
    }

    const policy = pair[mode];
    if (policy.level === 'info') {
      findings.push(finding(pair, 'info', null, null, 'Exempt from contrast requirements.'));
      continue;
    }

    const measured = measurePair(pair, colorFor);
    if (measured === undefined) {
      findings.push(
        finding(
          pair,
          'error',
          null,
          policy.min,
          'Contrast measurement requires an opaque backdrop.',
        ),
      );
    } else if (measured < policy.min) {
      const unit = pair.kind === 'ratio' ? ':1' : '';
      const metric = pair.kind === 'ratio' ? 'Contrast ratio' : 'CIE76 ΔE';
      findings.push(
        finding(
          pair,
          policy.level,
          measured,
          policy.min,
          `${metric} ${measured}${unit} is below ${policy.min}${unit}.`,
        ),
      );
    }
  }

  return findings;
}
