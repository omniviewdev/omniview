import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { addressKey } from '../../../../packages/omniviewdev-runtime/src/resource/v2/addressKey';
import type { SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { derivePageContext } from './derive';
import type { PageContextV1, PageInput } from './types';

// The corpus that the Go decoder of the record reads too (`backend/pkg/agentcontext`): this test holds that the deriver makes every record in it from its input, and the Go test that the host takes each of them.

type Case = {
  readonly name: string;
  readonly input: PageInput;
  readonly record: PageContextV1;
  readonly addressKeys: Readonly<Record<string, string>>;
};

const corpus = JSON.parse(
  readFileSync(
    path.join(
      path.dirname(fileURLToPath(import.meta.url)),
      '../../../../backend/pkg/agentcontext/testdata/pagecontext.json',
    ),
    'utf8',
  ),
) as readonly Case[];

/** The address keys of a record's resources, by the place each is held in. */
function addressKeys(record: PageContextV1): Record<string, string | undefined> {
  const places: Array<[string, SubjectV1 | undefined]> = [
    ['subject', record.subject],
    ['focus', record.focus],
    ['panel', record.panel?.subject],
    ...(record.selection?.subjects ?? []).map((subject, at): [string, SubjectV1] => [
      `selection.${at}`,
      subject,
    ]),
  ];
  return Object.fromEntries(
    places.flatMap(([place, subject]) =>
      subject?.kind === 'resource' ? [[place, addressKey(subject.reference.address)]] : [],
    ),
  );
}

describe('the page context corpus', () => {
  it('holds a record of every page kind and every arm of a subject', () => {
    expect(new Set(corpus.map((item) => item.record.page.kind))).toEqual(
      new Set([
        'list',
        'filter-list',
        'detail',
        'overview',
        'custom',
        'graph',
        'extension-view',
        'host',
      ]),
    );
    expect(
      new Set(
        corpus.flatMap((item) => [
          item.record.subject?.kind,
          item.record.focus?.kind,
          item.record.panel?.subject?.kind,
        ]),
      ),
    ).toEqual(new Set(['resource', 'connection', 'type', undefined]));
  });

  it.each(corpus)('is what the deriver makes: $name', ({ input, record, addressKeys: keys }) => {
    const derived = derivePageContext(input, undefined);

    expect(JSON.parse(JSON.stringify(derived ?? null))).toEqual(record);
    expect(addressKeys(record)).toEqual(keys);
  });
});
