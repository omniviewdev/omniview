import postgresqlBlue from './artwork/PostgreSQL_logo.1color_blue.svg?raw';
import postgresqlWhite from './artwork/PostgreSQL_logo.1color_white.svg?raw';

// The brand marks the kit draws. Each is the brand's own artwork, byte for byte as the owner publishes it (the files in `artwork/`, pinned by a hash in the
// tests), in the one-colour versions the owner provides: a mark is never recoloured, redrawn, cropped or combined here. A brand is on this list only when its
// published guidelines allow a product to show its mark to say that it works with the brand, without asking for approval; `docs/ui-next/brand-marks/` has the
// source, the guideline and the rules followed for each mark, and the packaged `NOTICE` names the owner. Adding one starts there, with the guideline.

/** A mark's artwork as images: the owner's version for a light surface and the one for a dark surface. */
type BrandMarkArtwork = {
  /** The name the owner writes. */
  readonly name: string;
  /** The version for a light surface, as a data URL of the file. */
  readonly onLight: string;
  /** The version for a dark surface, as a data URL of the file. */
  readonly onDark: string;
};

const dataUrl = (svg: string): string => `data:image/svg+xml,${encodeURIComponent(svg)}`;

/** The id of a brand mark: the lower-case name of the brand. */
export type BrandMarkId = 'postgresql';

export const BRAND_MARKS: Readonly<Record<BrandMarkId, BrandMarkArtwork>> = {
  postgresql: { name: 'PostgreSQL', onLight: dataUrl(postgresqlBlue), onDark: dataUrl(postgresqlWhite) },
};

/** Every brand mark the kit draws. */
export const BRAND_MARK_IDS = Object.keys(BRAND_MARKS) as readonly BrandMarkId[];

/** Whether `id` names a brand mark the kit draws. */
export function isBrandMarkId(id: unknown): id is BrandMarkId {
  return typeof id === 'string' && Object.hasOwn(BRAND_MARKS, id);
}

/** The artwork of a mark. Kit-internal. */
export const brandMarkArtwork = (id: BrandMarkId): BrandMarkArtwork => BRAND_MARKS[id];
