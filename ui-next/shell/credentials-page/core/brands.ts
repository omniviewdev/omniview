// Which kind of credential is a brand's product, for the kit's brand marks (`BrandMark`, docs/ui-next/brand-marks/). A kind is listed only when it is clearly that brand's product: a login for one database, not the generic login a database also
// uses. The value is the id of a mark the kit has; a brand the kit has no mark for (its guideline does not allow one) is not listed, and its kind is drawn with its category's glyph and hue, as every other kind is. The core imports no kit: that every value
// is a mark the kit draws is held by `brands.test.ts`.

const KIND_BRANDS: Readonly<Record<string, string>> = {
  'db.postgres': 'postgresql',
  // The built-in Kubernetes kinds (a bearer token, a client certificate): a credential for that product, not the generic bearer or certificate type they are made of.
  'k8s.token': 'kubernetes',
  'k8s.client-cert': 'kubernetes',
};

/** The id of the brand mark of a kind, or `undefined` for a kind that is not one brand's (it keeps its category's glyph). */
export function brandOf(kind: string): string | undefined {
  return Object.hasOwn(KIND_BRANDS, kind) ? KIND_BRANDS[kind] : undefined;
}

/** The kinds that have a brand mark, for the test that holds this table to the kit. */
export const BRANDED_KINDS: readonly string[] = Object.keys(KIND_BRANDS);
