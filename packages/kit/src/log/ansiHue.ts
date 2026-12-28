// Map SGR foregrounds to the same theme palette as the terminal, once per line at ingest.
// Standard black and both whites keep the default text colour, as do extended foregrounds
// even when they resolve to the same hex as a standard or bright colour.
import { BRIGHT_COLORS, STANDARD_COLORS, type AnsiSegment } from './parseAnsi';
import type { AnsiHue, PaintedRun } from './types';

const HUES = new Map<string, AnsiHue>([
  [STANDARD_COLORS[1], 'red'],
  [STANDARD_COLORS[2], 'green'],
  [STANDARD_COLORS[3], 'amber'],
  [STANDARD_COLORS[4], 'blue'],
  [STANDARD_COLORS[5], 'purple'],
  [STANDARD_COLORS[6], 'cyan'],
  [BRIGHT_COLORS[0], 'gray'],
  [BRIGHT_COLORS[1], 'bright-red'],
  [BRIGHT_COLORS[2], 'bright-green'],
  [BRIGHT_COLORS[3], 'bright-amber'],
  [BRIGHT_COLORS[4], 'bright-blue'],
  [BRIGHT_COLORS[5], 'bright-purple'],
  [BRIGHT_COLORS[6], 'bright-cyan'],
]);

/**
 * The hue of a colour the parser resolved, or undefined when the design leaves the line's own colour alone. It knows hex, not how the colour was written:
 * `paintedRuns` reads it for the standard and bright foregrounds only.
 */
export function hueOfColor(color: string | undefined): AnsiHue | undefined {
  return color === undefined ? undefined : HUES.get(color);
}

/**
 * The painted runs of a line from its parsed segments, or undefined when no run is painted (the common case, so a plain string renders). The runs
 * cover the whole text: a stretch between two painted ones is a run with no paint. Neighbours that came out alike are one run.
 */
export function paintedRuns(segments: readonly AnsiSegment[]): readonly PaintedRun[] | undefined {
  let painted = false;
  const runs: PaintedRun[] = [];
  for (const segment of segments) {
    // A 256 or 24-bit foreground has no hue, whatever hex it resolved to: only SGR 30-37 and 90-97 are the 16 colours the design paints.
    const hue = segment.fgExtended === true ? undefined : hueOfColor(segment.fg);
    const bold = segment.bold === true;
    const last = runs.at(-1);
    if (last !== undefined && last.hue === hue && (last.bold === true) === bold) {
      runs[runs.length - 1] = { ...last, text: last.text + segment.text };
      continue;
    }

    painted ||= hue !== undefined || bold;
    runs.push({
      text: segment.text,
      ...(hue === undefined ? {} : { hue }),
      ...(bold ? { bold: true } : {}),
    });
  }

  return painted ? runs : undefined;
}
