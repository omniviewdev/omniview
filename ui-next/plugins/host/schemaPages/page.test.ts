import type { TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';

import { treeFields } from './fields';
import { COVERED } from './conceal';
import { derivedSections } from './view/derived.corpus';
import { nameWords } from './words';

const text = (value: string): Value => ({ kind: 'string', value });
const map = (value: Record<string, Value>): Value => ({ kind: 'map', value });
const list = (value: Value[]): Value => ({ kind: 'list', value });

const presentation: TypePresentation = {
  createdField: ['meta', 'made'],
  columns: [
    { id: 'issuer', title: 'Issuer', path: ['spec', 'issuer'], cell: 'text', priority: 0 },
    { id: 'wide', title: 'Wide', path: ['spec', 'wide'], cell: 'text', priority: 1 },
  ],
  readOnlyPaths: [['api'], ['state'], ['meta', 'journal'], ['meta', 'stamp']],
};
const body = map({
  api: text('acme/v1'),
  meta: map({
    made: text('2026-11-17T02:08:43Z'),
    name: text('alpha'),
    journal: list([text('who wrote what')]),
    stamp: text('472'),
    tags: map({ tier: text('one') }),
  }),
  note: text('plain'),
  spec: map({ issuer: text('selfsigned'), dnsNames: list([text('a.example')]) }),
  state: map({ since: text('today') }),
});

describe('the overview of an object of a type nobody knows in advance', () => {
  it('says the columns of the type with the identity, and not those shown only wide', () => {
    const [identity] = derivedSections(
      {
        provider: 'acme',
        authority: 'a1',
        type: 'pumps',
        scope: [{ dimension: 'storeRoom', value: 'shop' }],
        id: 'alpha',
      },
      undefined,
      body,
      presentation,
    );
    expect(identity).toMatchObject({
      rows: [
        { label: 'Name' },
        { label: 'Store room' },
        { label: 'Age' },
        { label: 'Issuer', cell: { kind: 'text', text: 'selfsigned' } },
      ],
    });
  });

  it('draws what a person writes first and the bookkeeping last, without what the server keeps for itself', () => {
    const fields = treeFields(body, presentation, [], [['name', 'alpha']]);
    expect(fields.map(({ name, aside }) => [name, aside])).toEqual([
      ['spec', false],
      ['fields', false],
      ['state', false],
      ['meta', true],
    ]);
    const meta = fields.at(-1)!.value;
    expect(meta.kind === 'map' && Object.keys(meta.value)).toEqual(['made', 'tags']);
    expect(fields[1]?.value).toEqual(map({ note: text('plain') }));
  });

  it('draws the conditions in their own section alone, unless one of them is covered', () => {
    const typed: TypePresentation = {
      ...presentation,
      conditionsField: { path: ['state', 'checks'], type: 'name', status: 'ok' },
    };
    const told = map({
      state: map({ since: text('today'), checks: list([map({ name: text('Ready') })]) }),
    });
    const members = (covered: string[][]) => {
      const state = treeFields(told, typed, covered)[0].value;
      return state.kind === 'map' ? Object.keys(state.value) : [];
    };

    expect(members([])).toEqual(['since']);
    expect(members([['state', 'checks', '0', 'name']])).toEqual(['since', 'checks']);
  });

  it('keeps a covered value wherever it lies, so that it can be revealed', () => {
    const meta = treeFields(body, presentation, [['meta', 'journal', '0']], [['name', 'alpha']]).at(
      -1,
    )!.value;
    expect(meta.kind === 'map' && Object.keys(meta.value)).toContain('journal');
  });

  it('draws no card for an empty value and does not repeat a column the identity says', () => {
    const typed: TypePresentation = {
      ...presentation,
      columns: [{ id: 'size', title: 'Size', path: ['config', 'size'], cell: 'text', priority: 0 }],
    };
    const told = map({
      config: map({ size: text('small'), hosts: list([]) }),
      targets: list([]),
      extra: map({ inner: map({ gone: list([]) }) }),
    });
    const fields = treeFields(told, typed);
    expect(fields.map(({ name }) => name)).toEqual(['config', 'extra']);
    expect(fields[0]?.value).toEqual(map({ hosts: list([]) }));
  });

  it('leaves a covered column to its tree, where it can be revealed', () => {
    const typed: TypePresentation = {
      ...presentation,
      columns: [{ id: 'link', title: 'Link', path: ['config', 'link'], cell: 'text', priority: 0 }],
    };
    const address = { provider: 'acme', authority: 'a1', type: 'cogs', id: 'beta', scope: [] };
    const ids = (body: Value) => derivedSections(address, 'beta', body, typed)[0];
    expect(JSON.stringify(ids(map({ config: map({ link: text('plain') }) })))).toContain(
      'field:link',
    );
    expect(JSON.stringify(ids(map({ config: map({ link: COVERED }) })))).not.toContain(
      'field:link',
    );
  });

  it('keeps a value in its tree that no cell can draw, and one that only reads like the name', () => {
    const typed: TypePresentation = {
      ...presentation,
      columns: [{ id: 'next', title: 'Next', path: ['config', 'next'], cell: 'time', priority: 0 }],
    };
    const [config] = treeFields(map({ config: map({ next: text('Never') }) }), typed);
    expect(config?.value).toEqual(map({ next: text('Never') }));
    const meta = treeFields(
      map({
        meta: map({ made: text('2026-12-20T00:00:00Z'), note: text('alpha'), name: text('alpha') }),
      }),
      presentation,
      [],
      [['name', 'alpha']],
    ).at(-1)!.value;
    expect(meta.kind === 'map' && Object.keys(meta.value)).toEqual(['made', 'note']);
  });

  it('says a name in words, with its abbreviations in capitals', () => {
    expect(
      [
        'spec',
        'dnsNames',
        'caURL',
        'hostIPs',
        'externalURLs',
        'allowedCIDRs',
        'subnetIDs',
        'maxCPUs',
        'urlPath',
        'caBundle',
        'tls',
        'issuerRef',
        'myVMs',
      ].map(nameWords),
    ).toEqual([
      'Spec',
      'DNS names',
      'CA URL',
      'Host IPs',
      'External URLs',
      'Allowed CIDRs',
      'Subnet IDs',
      'Max CPUs',
      'URL path',
      'CA bundle',
      'TLS',
      'Issuer ref',
      'My VMs',
    ]);
  });

  it('leaves a name that does not split cleanly into words as it is written', () => {
    for (const name of [
      'eBPF',
      'IPv6',
      'ipv6Address',
      's3Bucket',
      'example.com/key',
      'Kept',
      'snake_case',
    ]) {
      expect(nameWords(name)).toBe(name);
    }
  });
});
