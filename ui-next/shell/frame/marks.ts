import type { Place, PlaceMark } from './types';

/** From the worst. */
const ORDER: ReadonlyArray<PlaceMark['kind']> = ['failed', 'moved', 'signIn', 'unsaved', 'shell'];

export const worseMark = (
  a: PlaceMark | undefined,
  b: PlaceMark | undefined,
): PlaceMark | undefined =>
  a === undefined || (b !== undefined && ORDER.indexOf(b.kind) < ORDER.indexOf(a.kind)) ? b : a;

/** The place that needs a look the most, with what it says. */
export const worstOf = (
  places: readonly Place[],
): (Place & { readonly mark: PlaceMark }) | undefined =>
  places.reduce<(Place & { readonly mark: PlaceMark }) | undefined>((worst, place) => {
    const { mark } = place;
    return mark === undefined || worseMark(worst?.mark, mark) === worst?.mark
      ? worst
      : { ...place, mark };
  }, undefined);
