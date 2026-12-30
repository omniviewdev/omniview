import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { scoreCandidate, wordsOf, type Fields } from './match';

// The palette and the tool catalog search rank one thing alike: the queries of the catalog's relevance corpus that are marked `kitAgrees` get the same first result from the kit's scorer.

type Entry = {
  readonly id: string;
  readonly plugin: string;
  readonly lane: string;
  readonly title: string;
  readonly summary: string;
  readonly effect: string;
  readonly keywords: readonly string[] | null;
  readonly resource?: {
    readonly kind: string;
    readonly plural: string;
    readonly shortNames: readonly string[] | null;
    readonly categories: readonly string[] | null;
  } | null;
};

type Query = {
  readonly id: string;
  readonly query: string;
  readonly top1: string | null;
  readonly kitAgrees?: boolean;
};

const here = path.dirname(fileURLToPath(import.meta.url));
const corpus = JSON.parse(
  readFileSync(
    path.resolve(here, '../../../../../backend/pkg/toolcatalog/testdata/relevance.json'),
    'utf8',
  ),
) as { readonly entries: readonly Entry[]; readonly queries: readonly Query[] };

const fieldsOf = ({ title, summary, plugin, keywords, resource }: Entry): Fields => ({
  title,
  keywords: (keywords ?? []).join(' '),
  aliases: resource
    ? [resource.kind.toLowerCase(), resource.plural, ...(resource.shortNames ?? [])].join(' ')
    : '',
  context: [summary, ...(resource?.categories ?? []), plugin].join(' '),
});

/** Among equal scores the catalog puts the milder effect first, then an operation before anything else, then the smaller id. */
const EFFECTS = ['read', 'write', 'destructive', 'open-ui'];

const candidates = corpus.entries
  .map((entry) => ({
    id: entry.id,
    effect: EFFECTS.indexOf(entry.effect),
    lane: entry.lane === 'op' ? 0 : 1,
    fields: fieldsOf(entry),
  }))
  .sort((a, b) => a.effect - b.effect || a.lane - b.lane || (a.id < b.id ? -1 : 1));

function first(query: string): string | null {
  const words = wordsOf(query);
  // The candidates are in the order of the ties: only a higher score takes the place of the first.
  let best: { readonly id: string; readonly score: number } | undefined;
  for (const { id, fields } of candidates) {
    const score = scoreCandidate(words, fields);
    if (score !== undefined && (best === undefined || score > best.score)) {
      best = { id, score };
    }
  }

  return best?.id ?? null;
}

describe('the palette scorer over the tool catalog corpus', () => {
  const judged = corpus.queries.filter((query) => query.kitAgrees === true);

  it.each(judged)('$id "$query" ranks the judged entry first', ({ query, top1 }) => {
    expect(first(query)).toBe(top1);
  });
});
