// The words of a name a schema or a type wrote as an identifier.

/** The technical abbreviations that are written in capitals. */
const ABBREVIATIONS = new Set([
  'acme',
  'api',
  'ca',
  'cidr',
  'cpu',
  'dns',
  'gpu',
  'http',
  'https',
  'id',
  'ip',
  'json',
  'os',
  'ssh',
  'ssl',
  'tcp',
  'tls',
  'udp',
  'ui',
  'uid',
  'uri',
  'url',
  'yaml',
]);

/** A run of capitals with the `s` of its plural, a run of capitals before a word, a number or the end, a word, or a number. */
const PARTS = /[A-Z]+s(?![a-z])|[A-Z]+(?=[A-Z][a-z]|[0-9]|$)|[A-Z]?[a-z]+|[0-9]+/g;

function abbreviation(word: string): string | undefined {
  const lower = word.toLowerCase();
  if (ABBREVIATIONS.has(lower)) {
    return lower.toUpperCase();
  }

  return lower.endsWith('s') && ABBREVIATIONS.has(lower.slice(0, -1))
    ? `${lower.slice(0, -1).toUpperCase()}s`
    : undefined;
}

/** `dnsNames` as `DNS names`. A name that does not split cleanly into words, as `eBPF`, or that is no identifier, as the key of a label is, stays as it is written. */
export function nameWords(name: string): string {
  const parts = /^[a-z][a-zA-Z0-9]*$/.test(name) ? name.match(PARTS) : null;
  if (parts === null || parts.join('') !== name || parts.some((part) => part.length === 1)) {
    return name;
  }

  return parts
    .map((part, at) => {
      const short = abbreviation(part);
      if (short !== undefined) {
        return short;
      }

      // Capitals the list does not name, as those of a plural abbreviation, are not put into lower case.
      if (/^[A-Z]+s?$/.test(part)) {
        return part;
      }

      return at === 0 ? part.charAt(0).toUpperCase() + part.slice(1) : part.toLowerCase();
    })
    .join(' ');
}
