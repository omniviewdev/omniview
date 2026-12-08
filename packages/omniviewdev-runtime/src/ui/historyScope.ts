import type { ResourceAddress, ScopeEntry } from '../resource/v2/domain';
import type { GraphHistoryPopulation, GraphHistoryUnit } from '../resource/v2/graph-history';

// The names a resource has in the history: its address in the host's terms, and its population, which is what the history observes (one type in one scope). The host writes a scope as a canonical key
// (`graphhistory.ScopeKey`: the entries in order of dimension, `dimension=value` with both parts escaped as in a URL query, joined by `&`), and a read says which populations it could not observe by that key, so a view
// writes the same text for a resource it holds to tell which of them are in such a population. Go's `url.QueryEscape` leaves letters, digits and `-_.~` and turns a space into `+`; `URLSearchParams` differs for `~` and `*`, so
// the escape is written out here. Pure.

const encoder = new TextEncoder();

const UNESCAPED = /[A-Za-z0-9\-_.~]/;

/** One part of a scope entry as Go's `url.QueryEscape` writes it. */
function escapePart(text: string): string {
  let out = '';
  for (const char of text) {
    if (UNESCAPED.test(char)) {
      out += char;
    } else if (char === ' ') {
      out += '+';
    } else {
      for (const byte of encoder.encode(char)) {
        out += `%${byte.toString(16).toUpperCase().padStart(2, '0')}`;
      }
    }
  }

  return out;
}

/** The entries in order of dimension (by bytes, as Go sorts). The entries given are not reordered. */
export function sortedScope(scope: readonly ScopeEntry[]): readonly ScopeEntry[] {
  return [...scope].sort((a, b) => (a.dimension < b.dimension ? -1 : a.dimension > b.dimension ? 1 : 0));
}

/** The scope key of a resource's identity dimensions, as the host writes it: empty for none. */
export function scopeKeyOf(scope: readonly ScopeEntry[]): string {
  return sortedScope(scope).map(({ dimension, value }) => `${escapePart(dimension)}=${escapePart(value)}`).join('&');
}

/** The key of a resource in a view's maps: stable across reads, the same for the same address whatever order its scope was written in, and different in any part. */
export const resourceKeyOf = ({ provider, authority, type, scope, id }: ResourceAddress): string => JSON.stringify([provider, authority, type, sortedScope(scope).map(({ dimension, value }) => [dimension, value]), id]);

/** The population a resource belongs to, as a key: its type and its scope key. The environment is the same for every resource of one read. */
export const populationOf = (address: ResourceAddress): string => JSON.stringify([address.type, scopeKeyOf(address.scope)]);

/** The populations a read could not observe, as a set that tests a resource against them. */
export type UnobservedPopulations = {
  /** True when the resource's population is among them. */
  readonly holds: (address: ResourceAddress) => boolean;
  /** How many populations there are. */
  readonly size: number;
};

/** The populations a read could not observe (`coverage.unobserved`), as keys that `holds` tests a resource against: an empty scope in a population is every scope of its type, as the history's own `Population.Covers` says. */
export function unobservedSet(populations: readonly GraphHistoryPopulation[]): UnobservedPopulations {
  const whole = new Set<string>();
  const exact = new Set<string>();
  for (const { type, scope } of populations) {
    (scope === '' ? whole : exact).add(scope === '' ? type : JSON.stringify([type, scope]));
  }

  return {
    size: whole.size + exact.size,
    holds: (address) => whole.has(address.type) || exact.has(populationOf(address)),
  };
}

/** The populations a read names, for a coverage read: each distinct type and scope among the addresses given, at most `limit` (256 by default), and whether more were left out. */
export function coverageUnitsOf(addresses: readonly ResourceAddress[], limit = 256): { readonly units: readonly GraphHistoryUnit[]; readonly cut: boolean } {
  const seen = new Map<string, GraphHistoryUnit>();
  for (const address of addresses) {
    const scope = sortedScope(address.scope).map((entry) => ({ ...entry }));
    const key = JSON.stringify([address.type, scope.map((entry) => [entry.dimension, entry.value])]);
    if (!seen.has(key)) {
      seen.set(key, { type: address.type, scope });
    }
  }

  const units = [...seen.values()];
  return { units: units.slice(0, limit), cut: units.length > limit };
}
