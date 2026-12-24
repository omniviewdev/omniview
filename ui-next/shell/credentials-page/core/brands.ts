// Which kind of credential, and which type, is a brand's product, for the kit's brand marks (`BrandMark`, docs/ui-next/brand-marks/): the official mark of the brand where the kit has one, in the gallery's cards and in the rows of the list. A kind is listed only when it is clearly
// that brand's product: a login for one database, not the generic login a database also uses. The value is the id of a mark the kit has; a kind with no brand of its own (a generic login, a token, an SSH key) is not listed and is drawn with its category's glyph and hue. The
// core imports no kit: that every value is a mark the kit draws is held by `brands.test.ts`.

const KIND_BRANDS: Readonly<Record<string, string>> = {
  'aws.access-keys': 'amazonwebservices',
  'aws.session': 'amazonwebservices',
  'cloud.digitalocean': 'digitalocean',
  'cloud.linode': 'linode',
  'cloud.cloudflare': 'cloudflare',
  'cloud.heroku': 'heroku',
  // The built-in Kubernetes kinds (a bearer token, a client certificate): a credential for that product, not the generic bearer or certificate type they are made of.
  'k8s.token': 'kubernetes',
  'k8s.client-cert': 'kubernetes',
  'db.postgres': 'postgresql',
  'db.mysql': 'mysql',
  'db.mongodb': 'mongodb',
  'db.redis': 'redis',
  'db.sqlserver': 'microsoftsqlserver',
  'git.github-token': 'github',
  'git.gitlab-token': 'gitlab',
  'git.bitbucket': 'bitbucket',
  'git.https': 'git',
};

/** The types the SDK defines that are one brand's product: a credential of the type is a credential for it, whichever kind entered it. A credential keeps its type and not the kind it was entered by, so only a type that says the brand has a mark. */
const TYPE_BRANDS: Readonly<Record<string, string>> = {
  'core.aws-credentials/v1': 'amazonwebservices',
};

/** The id of the brand mark of a kind, or `undefined` for a kind that is not one brand's (it keeps its category's glyph). */
export function brandOf(kind: string): string | undefined {
  return Object.hasOwn(KIND_BRANDS, kind) ? KIND_BRANDS[kind] : undefined;
}

/** The kinds that have a brand mark, for the test that holds this table to the kit. */
export const BRANDED_KINDS: readonly string[] = Object.keys(KIND_BRANDS);

/** The id of the brand mark of a type, or `undefined` for a type that is not one brand's. */
export function brandOfType(type: string): string | undefined {
  return Object.hasOwn(TYPE_BRANDS, type) ? TYPE_BRANDS[type] : undefined;
}

/** The types that have a brand mark, for the test that holds this table to the kit. */
export const BRANDED_TYPES: readonly string[] = Object.keys(TYPE_BRANDS);
