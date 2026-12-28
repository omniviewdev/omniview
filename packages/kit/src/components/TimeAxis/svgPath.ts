/** A coordinate as short text: two decimals at most, no trailing zeros. */
export const fmt = (value: number): string => String(Math.round(value * 100) / 100);

/** One closed rectangle as a path segment, so thousands of them can be drawn by one `<path>`. */
export const rectPath = (x: number, y: number, width: number, height: number): string =>
  `M${fmt(x)} ${fmt(y)}h${fmt(width)}v${fmt(height)}h${fmt(-width)}z`;
