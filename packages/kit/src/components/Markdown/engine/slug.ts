// The ids GitHub gives the headings of a document, so that the links an author wrote for it work here.

import { LONGEST_NAME } from './limits';

/** What GitHub drops from a heading: everything that is no letter, mark, decimal digit, connector, space or hyphen. */
const DROPPED = /[^\p{Alphabetic}\p{Mark}\p{Decimal_Number}\p{Connector_Punctuation}\- ]/gu;

export const cutName = (name: string) =>
  name.length > LONGEST_NAME ? name.slice(0, LONGEST_NAME).replace(/[\uD800-\uDBFF]$/, '') : name;

export const slugOf = (text: string) =>
  cutName(text.toLowerCase().replace(DROPPED, '').replaceAll(' ', '-'));

/** Numbers equal ids as GitHub does: `usage`, `usage-1`, `usage-2`. One on a `base` sees the ids of the base and adds none to them. */
export class Slugs {
  readonly #base: Slugs | undefined;
  readonly #seen = new Map<string, number>();

  constructor(base?: Slugs) {
    this.#base = base;
  }

  /** How often a name was numbered, or undefined for one that is free. */
  countOf(slug: string): number | undefined {
    return this.#seen.get(slug) ?? this.#base?.countOf(slug);
  }

  next(text: string): string {
    const first = slugOf(text);
    let slug = first;
    let count = this.countOf(first);
    while (this.countOf(slug) !== undefined) {
      count = (count ?? 0) + 1;
      slug = `${first}-${count}`;
    }

    if (count !== undefined) {
      this.#seen.set(first, count);
    }

    this.#seen.set(slug, 0);
    return slug;
  }
}
