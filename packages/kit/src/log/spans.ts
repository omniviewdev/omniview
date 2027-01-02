// The places of a line that stand out, as a feed says them (`LogFeedLine.spans`) and as a row draws them. A feed's lines hold them as one short text, which is read for the rows that are drawn and for no other: a log of 100,000 lines keeps no object for a color.
//
// The text is numbers as source maps write them, each a run of the 64 digits of base64 of which the last is below 32: five bits to a digit, the lowest first. There are three for a place: how many characters lie between the place before it and it, how many it has, and its color.
import type { AnsiHue, PaintedRun } from './types';

const DIGITS = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
const DIGIT_OF = new Map([...DIGITS].map((digit, value) => [digit, value]));
const MORE = 32;
const BITS = 5;

/** What the host makes of a place, by the number of its color from 1. */
const SYNTAX = [
  undefined,
  'key',
  'string',
  'number',
  'keyword',
  'variable',
  'comment',
  'operator',
  'level',
] as const;

/** From this number on a color is what the writer of the line chose: 1 more when it is bold, and 2 more for each of `HUES` up to the one it is. */
const WRITER = 16;
const HUES: ReadonlyArray<AnsiHue | undefined> = [
  undefined,
  'red',
  'green',
  'amber',
  'blue',
  'purple',
  'cyan',
  'gray',
  'bright-red',
  'bright-green',
  'bright-amber',
  'bright-blue',
  'bright-purple',
  'bright-cyan',
];

type Paint = Omit<PaintedRun, 'text'>;

/** How a color is drawn; nothing for one that is not known. */
export function paintOf(color: number): Paint {
  if (color < WRITER) {
    return { syntax: SYNTAX[color] };
  }

  return { hue: HUES[(color - WRITER) >> 1], bold: (color & 1) === 1 ? true : undefined };
}

const PAINTS: readonly Paint[] = Array.from({ length: WRITER + HUES.length * 2 }, (_, color) =>
  paintOf(color),
);

/** The runs that the text is drawn in: one for each place, and one without paint for what lies between. They always add up to the text, which may be the start of the line that the places are of. */
export function paintedRuns(text: string, spans: string | undefined): readonly PaintedRun[] {
  const runs: PaintedRun[] = [];
  let at = 0;
  const add = (length: number, paint: Paint | undefined): void => {
    if (length > 0 && at < text.length) {
      runs.push({ ...paint, text: text.slice(at, at + length) });
      at += length;
    }
  };

  let value = 0;
  let shift = 0;
  const place: number[] = [];
  for (const digit of spans ?? '') {
    const bits = DIGIT_OF.get(digit) ?? 0;
    value |= (bits % MORE) << shift;
    shift += BITS;
    if (bits >= MORE) {
      continue;
    }

    place.push(value);
    value = 0;
    shift = 0;
    if (place.length === 3) {
      const [gap = 0, length = 0, color = 0] = place.splice(0);
      add(gap, undefined);
      add(length, PAINTS[color]);
    }
  }

  add(text.length - at, undefined);
  return runs;
}

const written = (value: number): string =>
  value < MORE
    ? DIGITS.charAt(value)
    : DIGITS.charAt((value % MORE) + MORE) + written(Math.floor(value / MORE));

/** The number of a color that a writer chose: bold, and one of the sixteen of a terminal (black, red, green, yellow, blue, magenta, cyan, white, and the bright ones), of which black and the whites are the color that the text has anyway. 0 when there is nothing to draw. */
export function writerColor(bold: boolean, terminal: number | undefined): number {
  const hue =
    terminal === undefined || terminal % 8 === 7 || terminal === 0
      ? 0
      : terminal < 8
        ? terminal
        : terminal - 1;
  return hue === 0 && !bold ? 0 : WRITER + Number(bold) + 2 * hue;
}

/** Writes the places of a line in their order. A color of 0 is no place. */
export class SpanWriter {
  private gap = 0;
  private length = 0;
  private color = 0;
  private text = '';

  add(length: number, color: number): void {
    if (length === 0) {
      return;
    }

    if (color !== this.color) {
      this.close();
      this.color = color;
    }

    if (color === 0) {
      this.gap += length;
    } else {
      this.length += length;
    }
  }

  /** The places that were written; undefined for none. */
  end(): string | undefined {
    this.close();
    return this.text === '' ? undefined : this.text;
  }

  private close(): void {
    if (this.length > 0) {
      this.text += written(this.gap) + written(this.length) + written(this.color);
      this.gap = 0;
      this.length = 0;
    }
  }
}
