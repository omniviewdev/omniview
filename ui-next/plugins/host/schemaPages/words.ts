// The words of a name a schema or a type wrote as an identifier.

/** `dnsNames` as `Dns names`. A name that is no identifier, as the key of a label or of an annotation is, stays as it is written. */
export function nameWords(name: string): string {
  if (!/^[a-z][a-zA-Z0-9]*$/.test(name)) {
    return name;
  }

  const words = name.replace(/([a-z0-9])([A-Z])/g, '$1 $2').replace(/([A-Z])([A-Z][a-z])/g, '$1 $2').split(' ');
  return words.map((word, at) => (at === 0 ? word.charAt(0).toUpperCase() + word.slice(1) : /^[A-Z0-9]+$/.test(word) ? word : word.toLowerCase())).join(' ');
}

/** The plural of a type's name, which the catalog does not give. A name that already ends in one `s` is left as it is. */
export function pluralOf(name: string): string {
  if (/(?:ss|x|ch|sh)$/i.test(name)) {
    return `${name}es`;
  }

  if (/[^aeiou]y$/i.test(name)) {
    return `${name.slice(0, -1)}ies`;
  }

  return /s$/i.test(name) ? name : `${name}s`;
}
