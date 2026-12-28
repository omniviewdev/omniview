import { entryOf, TYPE_WORDS } from './words';

// What a person calls a credential's type and the fields of a type. The SDK's declaration carries an id for a type (`core.aws-credentials/v1`) and a name for a field (`access_key_id`), and neither a title nor a label (a gap,
// studied apart), so the page derives them, in this one place. The host's own types have a word in `TYPE_WORDS` (the single table, until a catalog says them); every other id, and every field name, is read as words: split at the
// separators and at the changes of case, in sentence case, with the words that are always written in capitals (an id, a URL, AWS). The id is never lost (a type's tip says it) and nothing here is sent to the host, which is asked by ids and
// names only.

/** The words that are written in capitals, or in their own case, by their lower-case spelling. A whole word only: `identity` and `cache` are not in it. */
const ACRONYMS: Readonly<Record<string, string>> = {
  id: 'ID',
  ids: 'IDs',
  uid: 'UID',
  uuid: 'UUID',
  url: 'URL',
  uri: 'URI',
  urn: 'URN',
  api: 'API',
  aws: 'AWS',
  gcp: 'GCP',
  iam: 'IAM',
  sso: 'SSO',
  ssh: 'SSH',
  ssl: 'SSL',
  tls: 'TLS',
  pem: 'PEM',
  jwt: 'JWT',
  oidc: 'OIDC',
  oauth: 'OAuth',
  saml: 'SAML',
  ldap: 'LDAP',
  mfa: 'MFA',
  otp: 'OTP',
  totp: 'TOTP',
  hmac: 'HMAC',
  ca: 'CA',
  csr: 'CSR',
  dns: 'DNS',
  ip: 'IP',
  tcp: 'TCP',
  udp: 'UDP',
  http: 'HTTP',
  https: 'HTTPS',
  sql: 'SQL',
  db: 'DB',
  cli: 'CLI',
  sdk: 'SDK',
  kms: 'KMS',
  pat: 'PAT',
  pgp: 'PGP',
  gpg: 'GPG',
  rsa: 'RSA',
  ecdsa: 'ECDSA',
  ed25519: 'Ed25519',
  x509: 'X.509',
};

/** A name as its words: split at separators and at a change of case (`accessKeyId`, `HTTPServer`), without a lookbehind, which an older WebKit does not have. */
function wordsOf(name: string): string[] {
  return name
    .replace(/([\p{Ll}\p{N}])(\p{Lu})/gu, '$1 $2')
    .replace(/(\p{Lu}+)(\p{Lu}\p{Ll})/gu, '$1 $2')
    .split(/[\s_\-./:]+/u)
    .filter((word) => word !== '');
}

/** Words in sentence case: the first word capitalised, the rest in lower case, and the acronyms in theirs. */
function sentence(words: readonly string[]): string {
  return words
    .map((word, index) => {
      const lower = word.toLowerCase();
      const acronym = entryOf(ACRONYMS, lower);
      if (acronym !== undefined) {
        return acronym;
      }

      const [first = '', ...rest] = Array.from(lower);
      return index === 0 ? `${first.toUpperCase()}${rest.join('')}` : lower;
    })
    .join(' ');
}

/** `prefix.name/vN`: the name and the version of a type's id (the prefix says who defines it: `core` for the SDK's own types). */
const TYPE_ID = /^(?:[^/]*\.)?([^./]+)\/v(\d+)$/u;

/**
 * What a person calls a type: the host's word where the table has one (`core.aws-credentials/v1` is "AWS credentials"), else the name part of its id read as words, with its version where it is not the first ("Custom v2"). Never empty for
 * an id: an id that has no word in it is its own title.
 */
export function typeTitle(id: string): string {
  const known = entryOf(TYPE_WORDS, id);
  if (known !== undefined) {
    return known;
  }

  const match = TYPE_ID.exec(id);
  const title = sentence(wordsOf(match?.[1] ?? id));
  if (title === '') {
    return id;
  }

  const version = match?.[2];
  return version === undefined || version === '1' ? title : `${title} v${version}`;
}

/** What a person calls a field of a type: its name read as words (`access_key_id` is "Access key ID"). Never empty for a name: a name that has no word in it is its own label. */
export function fieldLabel(name: string): string {
  const label = sentence(wordsOf(name));
  return label === '' ? name : label;
}

/** A label inside a sentence: its first letter in lower case, unless it begins an acronym or is one ("Access key ID" is "access key ID"; "AWS region" and "ID token" stay). */
export function inSentence(label: string): string {
  const [first = '', second = '', ...rest] = Array.from(label);
  return /\p{Ll}/u.test(second) && first !== first.toLowerCase()
    ? `${first.toLowerCase()}${second}${rest.join('')}`
    : label;
}
