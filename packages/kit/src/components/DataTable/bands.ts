/** The place of each row since the last heading, for a table that has headings: the rows under each start anew. Undefined for any other table, whose index says it. */
export type BandPlaces = Uint32Array | undefined;

export function bandPlaces(
  rows: number,
  isHeading: ((index: number) => boolean) | undefined,
): BandPlaces {
  if (isHeading === undefined) {
    return undefined;
  }

  const places = new Uint32Array(rows);
  let place = 0;
  for (let index = 0; index < rows; index++) {
    // A heading has no band, and the rows after it count from it.
    if (isHeading(index)) {
      place = 0;
    } else {
      places[index] = place++;
    }
  }

  return places;
}

/** Whether a row has the band: every second one of the list, from the second, by its place in the data and never by what is mounted. */
export const isBand = (places: BandPlaces, index: number): boolean =>
  ((places === undefined ? index : (places[index] ?? 0)) & 1) === 1;

/** The bands that run on below the last row to the end of the region, by their offset in rows. */
export function bandsAfter(
  places: BandPlaces,
  rows: number,
  rowHeight: number,
  viewHeight: number,
): readonly number[] {
  if (rows === 0 || rowHeight <= 0) {
    return [];
  }

  const room = Math.ceil(viewHeight / rowHeight) - rows;
  const first = isBand(places, rows - 1) ? 1 : 0;
  const bands: number[] = [];
  for (let at = first; at < room; at += 2) {
    bands.push(at);
  }

  return bands;
}
