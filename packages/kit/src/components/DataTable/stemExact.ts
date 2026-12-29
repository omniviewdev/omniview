import { canvasContext, measureText, type Measuring } from '../SourceChips/measure';

// The estimate a column's stems are judged by is never under the drawn width, and often a little over it. Where it says "cut" by little,
// the few names it says are too wide are measured with a canvas, which reads no layout: a stem stays whose names all fit.

/** The most names measured for a column: with more that the estimate calls too wide, the cut stands. */
const MOST = 64;
/** The share of an estimate that may be its error: a room further under the widest estimate than this is not worth asking about. */
const ERROR = 0.25;
/** What a canvas and drawn text may differ by, and more: a name is never clipped by a stem that was kept. */
const MARGIN = 3;

/** A column's text as a canvas can be told of it. */
export type Face = { readonly font: string; readonly spacing: number };

/** The face of a name, from its computed style; undefined for one a canvas cannot be told of. */
export function faceOf(style: CSSStyleDeclaration): Face | undefined {
  const figures = `${style.fontVariantNumeric} ${style.fontFeatureSettings}`;
  if (/mono/iu.test(style.fontFamily) || /tabular|tnum/u.test(figures)) {
    return undefined;
  }

  if (style.textTransform !== undefined && !['', 'none'].includes(style.textTransform)) {
    return undefined;
  }

  return {
    font: `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`,
    spacing: Number.parseFloat(style.letterSpacing) || 0,
  };
}

/** A name the estimate calls too wide, and the levels of indent before it. */
export type Over = { readonly name: string; readonly under: number };

// One canvas for all tables, made for the first name that is asked about. Its widths are kept by font and name, up to a bound.
let pen: Measuring | undefined;

/**
 * Whether every name of `over` fits, as a canvas measures it. `widest` is the most any of them was estimated at, in px, and `room` what a
 * name of no indent has. False, the estimate's own answer, where it cannot be told: no canvas, too many names, or a room far too small.
 */
export function allFit(
  over: (most: number) => readonly Over[] | undefined,
  widest: number,
  room: number,
  step: number,
  face: Face,
): boolean {
  if (widest - room > widest * ERROR) {
    return false;
  }

  const names = over(MOST);
  if (names === undefined) {
    return false;
  }

  pen ??= canvasContext(document) ?? undefined;
  const context = pen;
  return (
    context !== undefined &&
    names.every(
      ({ name, under }) =>
        measureText(context, face.font, name) + name.length * face.spacing + under * step <=
        room - MARGIN,
    )
  );
}
