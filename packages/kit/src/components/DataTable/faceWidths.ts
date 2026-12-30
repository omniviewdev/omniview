import { canvasContext } from '../SourceChips/measure';

// The width of a name as the sum of its characters' widths in the kit's UI face, each read once from a canvas: no layout is read, no
// name is measured, and the answer is the names' alone. It holds for that face only, loaded, and for the characters below.

export const NAME_CHARACTERS = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._-';

/** The pairs of them the shipped faces set further apart than their two widths (`scripts/kernPairs.test.ts` reads the files). */
export const KERNED: readonly string[] = (
  '77 Ai Cv Cy Gi Gj H_ I_ Ki LA M_ N_ YT _i _j _m _n _p _r d_ fY g_ gj iV iW i_ jV jW j_ kv ky l_ q_ qj ' +
  'rf rt rv rw rx ry tB tD tE tF tH tI tK tL tM tN tP tR tb th tk tl'
).split(' ');

/** The same for the Mac's own face, at 400 and 600 in every size of text (read in WebKit on macOS 27; the widest is 0.08 em). */
export const SYSTEM_KERNED: readonly string[] =
  'Pf Pt Pv Py Rf Rt cf ct fY ff ft gj g_ qj q_ rf rm rn rp rr rt rv rw ry tf tt uf vf wf xf yf 77 _j _p _v _y'.split(
    ' ',
  );

/** The families the lists are true for (`tokens/manifest.ts`). */
const FAMILY = 'Int UI Inter';
const SYSTEM_FAMILY = '-apple-system';
/** Only WebKit on a Mac knows the system's text styles, and its face by that name; to every other engine the name is no font. */
const systemFace = (): boolean =>
  typeof CSS !== 'undefined' && (CSS.supports?.('font', '-apple-system-body') ?? false);
/** What a sum may fall short of the drawn name by (0.014 px measured), and a pixel. */
const MARGIN = 1.02;

export type Face = {
  readonly system: boolean;
  readonly font: string;
  readonly weight: number;
  readonly spacing: number;
};

/** A character's width by its code, `NaN` for one that is not summed; a pair's kerning by both codes. */
export type Advances = {
  readonly one: Float64Array;
  readonly pairs: ReadonlyMap<number, number>;
  readonly spacing: number;
};

const unquoted = (family: string) => family.trim().replace(/^(['"])(.*)\1$/u, '$2');

const weightOf = (weight: string) =>
  weight === 'normal' ? 400 : weight === 'bold' ? 700 : Number(weight);

/** The face of a name from its computed style; undefined where the sum would not hold. */
export function faceOf(style: CSSStyleDeclaration): Face | undefined {
  const figures = `${style.fontVariantNumeric} ${style.fontFeatureSettings}`;
  const families = style.fontFamily.split(',').map(unquoted);
  const system = families[0] === SYSTEM_FAMILY && systemFace();
  const drawn = families[0] === SYSTEM_FAMILY && !system ? families[1] : families[0];
  if (
    (!system && drawn !== FAMILY) ||
    style.fontStyle !== 'normal' ||
    /tabular|tnum/u.test(figures) ||
    !['', 'none', undefined].includes(style.textTransform)
  ) {
    return undefined;
  }

  return {
    system,
    font: `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`,
    weight: weightOf(style.fontWeight),
    spacing: Number.parseFloat(style.letterSpacing) || 0,
  };
}

// Not `document.fonts.check`: WebKit says yes while the fallback is shown.
function loaded(weight: number): boolean {
  for (const face of document.fonts ?? []) {
    if (
      face.status === 'loaded' &&
      face.style === 'normal' &&
      weightOf(face.weight) === weight &&
      unquoted(face.family) === FAMILY
    ) {
      return true;
    }
  }

  return false;
}

// By font and spacing: a handful, one for each size of text.
const known = new Map<string, Advances>();

/** The advances of `face`, read the first time it is asked for after it has arrived; undefined before, and where there is no canvas. */
export function advancesOf({ system, font, weight, spacing }: Face): Advances | undefined {
  const key = `${spacing} ${font}`;
  const held = known.get(key);
  if (held !== undefined || !(system || loaded(weight))) {
    return held;
  }

  const context = canvasContext(document);
  if (context === null) {
    return undefined;
  }

  context.font = font;
  const one = new Float64Array(128).fill(Number.NaN);
  for (const character of NAME_CHARACTERS) {
    one[character.charCodeAt(0)] = context.measureText(character).width;
  }

  const pairs = new Map<number, number>();
  for (const pair of system ? SYSTEM_KERNED : KERNED) {
    const first = pair.charCodeAt(0);
    const second = pair.charCodeAt(1);
    const kern = context.measureText(pair).width - one[first]! - one[second]!;
    if (kern > 0) {
      pairs.set(first * 128 + second, kern);
    }
  }

  const advances = { one, pairs, spacing };
  known.set(key, advances);
  return advances;
}

/** The width of `name` in px, its margin in it; undefined when it has a character that is not summed. */
export function summedWidth(name: string, { one, pairs, spacing }: Advances): number | undefined {
  let width = MARGIN + name.length * spacing;
  let before = 0;
  for (let index = 0; index < name.length; index += 1) {
    const code = name.charCodeAt(index);
    width += one[code] ?? Number.NaN;
    width += pairs.get(before * 128 + code) ?? 0;
    before = code;
  }

  return Number.isNaN(width) ? undefined : width;
}
