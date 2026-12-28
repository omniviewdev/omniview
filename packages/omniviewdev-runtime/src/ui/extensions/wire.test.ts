import { Buffer } from 'node:buffer';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { OFFER_ORDER, PLACEMENTS, PLACEMENTS_BY_KIND } from './placements.js';
import {
  commandExportOf,
  decodeExtensionManifest,
  extensionOfferRole,
  offerExports,
} from './wire.js';
import * as outlet from './outletTests.js';

const locator = { package: '@owner/points', version: '2.0.0-rc.1+build.003', export: 'inspectTab' };
const factDefinition = {
  kind: 'section',
  protocol: 'owner/fact@1',
  fields: { used: 'number', capacity: 'number' },
  schema: { label: 'string', value: 'string' },
};
const factPoint = {
  ...factDefinition,
  id: 'fact',
  label: 'Fact',
  placement: 'overview-section',
  contract: { ...locator, export: 'fact' },
};
const factOffer = { ...factDefinition, id: 'fact', label: 'Fact', requests: ['used'] };
const view = {
  kind: 'view',
  protocol: 'owner/inspect@2',
  fields: { kind: 'string', count: 'number', tag: 'string' },
  optional: ['tag', 'count'],
};
const tab = {
  ...view,
  id: 'inspect',
  label: 'Inspector',
  placement: 'detail-tab',
  contract: locator,
};
const inspect = {
  ...view,
  id: 'inspect',
  label: 'Inspector',
  requests: ['count', 'kind'],
  linked: { kinds: ['groups', 'vpc::v1::SecurityGroup'] },
};
const tabEdge = { offer: 'inspect', target: 'owner/inspect' };
const menu = {
  kind: 'menu',
  protocol: 'owner/commands@3',
  fields: { tag: 'string', count: 'number' },
  optional: ['tag'],
};
const menuPoint = {
  ...menu,
  id: 'tools',
  label: 'Tools',
  placement: 'context-menu',
  contract: { ...locator, export: 'tools' },
};
const open = {
  ...menu,
  id: 'open',
  label: 'Inspect',
  requests: ['tag', 'count'],
  action: { kind: 'openView', point: 'owner/inspect', offer: 'inspect' },
};
const openEdge = { offer: 'open', target: 'owner/tools' };

function document(changes: Record<string, unknown> = {}) {
  return { schemaVersion: 2, id: 'owner', points: [], offers: [], bindings: [], ...changes };
}
function decode(changes: Record<string, unknown>, installedId = 'owner') {
  return decodeExtensionManifest(installedId, JSON.stringify(document(changes)), outlet);
}

const linked = { points: [tab, menuPoint], offers: [open, inspect], bindings: [openEdge, tabEdge] };

describe('extension manifest decoder', () => {
  it('returns plain wire data, without materializing published shapes, defaults or discovery state', () => {
    const section = {
      kind: 'section',
      protocol: 'owner/other@8',
      fields: { count: 'number' },
      schema: { label: 'string', value: 'string' },
    };
    const emptyView = { kind: 'view', protocol: 'owner/empty@1', fields: {} };
    const status = {
      id: 'status',
      label: 'Status',
      kind: 'item',
      protocol: 'host/status-item@1',
      requests: ['plugin'],
    };
    const data = {
      points: [
        tab,
        menuPoint,
        factPoint,
        { ...factPoint, ...section, id: 'another', contract: { ...locator, export: 'another' } },
        {
          ...tab,
          ...emptyView,
          id: 'empty',
          optional: undefined,
          placement: 'sidebar',
          contract: { ...locator, export: 'empty' },
        },
      ],
      offers: [
        { ...open, id: 'default' }, // No executable lookup for openView.
        {
          ...inspect,
          fields: { tag: 'string', count: 'number', kind: 'string' },
          optional: ['count', 'tag'],
          linked: { kinds: ['certificates'], relationships: ['uses'], includeWeak: true },
        },
        { ...factOffer, id: 'fact-1' },
        { ...section, id: 'another', label: 'Inspector', requests: [] },
        { ...open, id: 'info', action: { kind: 'info' } },
        { ...emptyView, id: 'empty', label: 'Inspector', requests: [] },
        status,
      ],
      bindings: [
        {
          ...openEdge,
          offer: 'default',
          when: [
            { field: 'tag', equals: '' },
            { field: 'count', equals: 0 },
          ],
        },
        { ...tabEdge, when: [{ field: 'count', equals: -12.5 }] },
        { offer: 'fact-1', target: 'owner/fact' },
        { offer: 'another', target: 'owner/another' },
        { ...openEdge, offer: 'info' },
        { offer: 'empty', target: 'owner/empty' },
        { offer: 'status', target: 'host/status-bar' },
      ],
    };
    const text = JSON.stringify(document(data));
    const decoded = decodeExtensionManifest('owner', text, outlet);
    expect(JSON.stringify(decoded)).toBe(text);
    expect(decoded.offers[6]).not.toHaveProperty('fields');
  });

  it('admits external edges without installing their target or evaluating any code', () => {
    expect(decode({ ...linked, id: 'peer', points: [] }, 'peer').bindings).toEqual([
      openEdge,
      tabEdge,
    ]);
    expect(decode({})).toEqual(document());
  });

  it('accepts declared own keys, not properties inherited by published maps', () => {
    const own = {
      ...view,
      fields: { toString: 'string', hasOwnProperty: 'number' },
      optional: ['hasOwnProperty'],
    };
    expect(
      decode({
        points: [{ ...tab, ...own }],
        offers: [{ ...inspect, ...own, requests: ['toString'] }],
        bindings: [tabEdge],
      }).offers,
    ).toHaveLength(1);
    expect(() =>
      decode({
        offers: [{ ...factOffer, requests: ['toString'] }],
        bindings: [{ offer: 'fact', target: 'other/fact' }],
      }),
    ).toThrow(/requests/);
  });

  it.each([
    ['wrong schema version', { schemaVersion: 1 }],
    ['missing points', { points: undefined }],
    ['wrong source', { id: 'different' }],
    ['injected grant', { grants: [] }],
    ['null offers', { offers: null }],
    ['map-shaped bindings', { bindings: { 0: tabEdge } }],
    ['null declaration', { points: [null] }],
  ])('rejects %s', (_name, changes) => {
    expect(() => decode(changes as Record<string, unknown>)).toThrow(/Extension manifest/);
  });
});

describe('backend action offers', () => {
  const offer = { ...menu, id: 'default', label: 'Restart', requests: [] };
  const decodeAction = (action: unknown) =>
    decode(
      {
        id: 'peer',
        offers: [{ ...offer, action }],
        bindings: [{ offer: offer.id, target: 'owner/tools' }],
      },
      'peer',
    );

  it('preserves the exact SDK action ID without requiring a named executable export', () => {
    const action = { kind: 'action', id: 'maintenance/Redémarrer' };
    expect(decodeAction(action).offers[0]).toEqual({ ...offer, action });
  });

  it.each([undefined, '', 1, {}, '\uD800'])('rejects invalid SDK action ID %j', (id) => {
    expect(() => decodeAction({ kind: 'action', id })).toThrow(/action\.id|well-formed Unicode/);
  });

  it.each([
    ['callback', 'run'],
    ['input', {}],
    ['params', {}],
    ['approved', false],
    ['confirm', null],
    ['provider', 'owner'],
    ['target', 'owner/tools'],
    ['point', 'owner/tools'],
    ['offer', 'restart'],
  ])('rejects injected %s', (member, value) => {
    expect(() =>
      decodeAction({ kind: 'action', id: 'restart', [member as string]: value }),
    ).toThrow(/action: expected only these members/);
  });
});

describe('menu offers that open what is linked', () => {
  const offer = {
    ...menu,
    id: 'open-linked',
    label: 'Open',
    requests: ['tag'],
    action: { kind: 'openLinked' },
  };
  const bound = (changes: Record<string, unknown>) =>
    decode(
      {
        id: 'peer',
        offers: [offer],
        bindings: [{ offer: offer.id, target: 'owner/tools', ...changes }],
      },
      'peer',
    );

  it('says of a condition that names the plugin itself that `of` is what may be omitted', () => {
    expect(() => bound({ when: [{ linked: 'widgets', of: 'peer' }] })).toThrow(
      'expected the ID of another plugin, or `of` to be omitted',
    );
  });

  it('takes a binding that names what is linked, and needs no export', () => {
    expect(bound({ when: [{ linked: 'widgets' }] }).offers[0]).toEqual(offer);
    expect(extensionOfferRole(bound({ when: [{ linked: 'widgets' }] }).offers[0]!)).toBeUndefined();
  });

  it.each([
    ['no condition', {}],
    ['a condition on a fact alone', { when: [{ field: 'tag', equals: 'a' }] }],
  ])('refuses a binding with %s: it says which types to open', (_name, changes) => {
    expect(() => bound(changes)).toThrow(/linked/);
  });

  it('refuses the action on an item, which has no resource to read links of', () => {
    const item = {
      id: 'status',
      label: 'Status',
      kind: 'item',
      protocol: 'host/status-item@1',
      requests: [],
      action: { kind: 'openLinked' },
    };
    expect(() =>
      decode(
        { id: 'peer', offers: [item], bindings: [{ offer: 'status', target: 'host/status-bar' }] },
        'peer',
      ),
    ).toThrow(/action of offer "status"/);
  });
});

describe('bounded duplicate-aware JSON', () => {
  it.each([
    ['duplicate root member', '{"id":"owner","\\u0069d":"owner"}', /unique object members/],
    [
      'duplicate nested member',
      '{"points":[{"fields":{"count":"number","co\\u0075nt":"string"}}]}',
      /unique object members/,
    ],
    [
      'escaped unsafe member',
      '{"points":[{"fields":{"\\u005f_proto__":"number"}}]}',
      /safe member name/,
    ],
    ['unsafe constructor', '{"x":{"constructor":1}}', /safe member name/],
    ['unsafe prototype', '{"x":{"prototype":1}}', /safe member name/],
    ['array hole', '{"points":[,]}', /JSON/],
    ['trailing array comma', '{"a":[0,]}', /JSON/],
    ['trailing object comma', '{"a":1,}', /JSON/],
    ['missing colon', '{"a" 0}', /JSON/],
    ['unterminated member', '{"a', /JSON/],
    ['foreign escape', '{"a":"\\x41"}', /JSON/],
    ['unescaped control', '{"a":"\n"}', /JSON/],
    ['leading zero', '{"x":01}', /JSON/],
    ['trailing decimal point', '{"x":1.}', /JSON/],
    ['missing exponent', '{"x":1e+}', /JSON/],
    ['nonfinite number', '{"x":1e500}', /finite number/],
    ['JavaScript expression', '{"x":NaN}', /JSON/],
    ['invalid whitespace', '\u00a0{}', /JSON/],
    ['concatenated documents', '{} {}', /end of input/],
    ['comment', '/* not JSON */ {}', /JSON/],
    ['raw lone surrogate', '{"a":"\uD800"}', /Unicode/],
    ['escaped lone surrogate', '{"a":"\\uDC00"}', /Unicode/],
    ['trailing high surrogate', '\uD800', /Unicode/],
    ['excessive nesting', '['.repeat(10_000) + ']'.repeat(10_000), /nested containers/],
  ] as const)('rejects %s before semantic admission', (_name, json, expected) => {
    expect(() => decodeExtensionManifest('owner', json, outlet)).toThrow(expected);
  });

  it('checks the inclusive byte boundary before parsing, not just the JS string length', () => {
    const json = JSON.stringify(document({ points: [{ ...tab, label: 'Aé漢😀' }] }));
    const atLimit = ' '.repeat(256 * 1024 - Buffer.byteLength(json, 'utf8')) + json;
    expect(decodeExtensionManifest('owner', atLimit, outlet).points).toHaveLength(1);
    expect(() => decodeExtensionManifest('owner', atLimit + '\n', outlet)).toThrow(/256 KiB/);
  });

  it('decodes escaped surrogate pairs, quotes and newlines without changing strings', () => {
    const json = JSON.stringify(document({ points: [{ ...tab, label: 'PLACEHOLDER' }] })).replace(
      'PLACEHOLDER',
      'a\\uD83D\\uDE0A\\"\\n',
    );
    expect(decodeExtensionManifest('owner', '\n\t' + json + '\r', outlet).points[0]?.label).toBe(
      'a😊"\n',
    );
  });

  it('never echoes unknown members, label text or string parser input in diagnostics', () => {
    const privateText = 'private-value-that-must-not-be-logged';
    for (const text of [
      JSON.stringify(document({ [privateText]: true })),
      `{"a":"${privateText}\\z"}`,
      JSON.stringify(document({ points: [{ ...tab, label: { text: privateText } }] })),
    ]) {
      expect(() => decodeExtensionManifest('owner', text, outlet)).toThrow(/expected/);
      expect(() => decodeExtensionManifest('owner', text, outlet)).not.toThrow(privateText);
    }
  });
});

describe('closed wire vocabulary', () => {
  it.each([
    ['point ID', { ...tab, id: 'owner/other' }],
    ['unsafe ID', { ...tab, id: 'constructor' }],
    ['foreign kind', { ...tab, kind: 'page' }],
    ['non-ASCII ID', { ...tab, id: 'détail' }],
    ['long ID', { ...tab, id: 'a'.repeat(129) }],
    ['blank label', { ...tab, label: ' \t\n' }],
    ['long label', { ...tab, label: '😀'.repeat(128) + 'a' }],
    ['foreign member', { ...tab, load: 'file.js' }],
    ['incompatible placement', { ...menuPoint, placement: 'detail-tab' }],
    ['implicit placement', { ...tab, placement: undefined }],
    ['the warmOnPage hint, which no point has', { ...factPoint, warmOnPage: 'overview' }],
    [
      'a read, which no protocol declares',
      { ...tab, read: { id: 'owner/neighbors@1', row: { name: 'string' } } },
    ],
    ['linked on a point', { ...tab, linked: { kinds: ['groups'] } }],
    [
      'list in a section schema',
      {
        ...factPoint,
        protocol: 'owner/fact@1',
        fields: {},
        schema: { label: 'list', value: 'string' },
      },
    ],
    ['incomplete private definition', { ...tab, fields: undefined }],
    ['unsupported type tag', { ...tab, fields: { value: 'boolean' } }],
    ['field path', { ...menuPoint, fields: { 'invalid key': 'string' } }],
    ['optional null', { ...tab, optional: null }],
    ['empty optional tuple', { ...tab, optional: [] }],
    ['undeclared optional', { ...tab, optional: ['absent'] }],
    ['duplicate optional', { ...tab, optional: ['tag', 'tag'] }],
    ['menu schema', { ...menuPoint, schema: {} }],
    ['foreign point protocol', { ...tab, protocol: 'other/view@1' }],
    ['reserved protocol', { ...tab, protocol: 'navigation/view@1' }],
    ['protocol of another reserved owner', { ...factPoint, protocol: 'visuals/utilization@1' }],
    ['a protocol the host publishes', { ...tab, protocol: 'host/status-item@1' }],
    [
      'a point of the host',
      { ...factPoint, kind: 'item', placement: 'status-bar', protocol: 'host/status-item@1' },
    ],
    ['private section without a schema', { ...factPoint, schema: undefined }],
    [
      'extra result tag',
      { ...factPoint, schema: { label: 'string', value: 'string', unit: 'string' } },
    ],
    ['wrong result tag', { ...factPoint, schema: { label: 'string', value: 'number' } }],
    ['private item', { ...factPoint, kind: 'item', placement: 'status-bar' }],
  ] as const)('rejects %s', (_name, bad) => {
    expect(() => decode({ points: [bad] })).toThrow();
  });

  it.each(['host', 'visuals', 'navigation', 'bad/source', ''])(
    'rejects reserved or malformed installed source %j',
    (id) => {
      expect(() => decode({ id }, id)).toThrow(/installed source/);
    },
  );

  it.each([
    'owner',
    'owner/tabs',
    'owner/tabs@0',
    'owner/tabs@01',
    'owner/tabs@-1',
    'owner/tabs@1000000000',
    'owner/tabs@1.0',
    'owner/tabs@1/2',
  ])('rejects protocol ID %j', (protocol) => {
    expect(() => decode({ points: [{ ...tab, protocol }] })).toThrow(/protocol/);
  });

  it('accepts inclusive identifier and UTF-16 bounds', () => {
    const id = 'A'.repeat(128);
    const protocol = `${id}/${id}@999999999`;
    const p = { ...tab, id, protocol, label: '😀'.repeat(128) };
    expect(decode({ id, points: [p] }, id).points[0]?.id).toBe(id);
  });

  it.each([
    ['package', 'UPPER'],
    ['package', 'file:somewhere'],
    ['package', 'pkg@2'],
    ['package', 'pkg/subpath'],
    ['package', '@org/pkg/deep'],
    ['package', '@scope/..'],
    ['package', '@../pkg'],
    ['package', '_private'],
    ['package', 'node_modules'],
    ['package', 'a'.repeat(215)],
    ['version', '1.2'],
    ['version', '^1.0.0'],
    ['version', 'latest'],
    ['version', 'v1.2.3'],
    ['version', '01.2.3'],
    ['version', '1.2.3-01'],
    ['version', '1.2.3+a..b'],
    ['version', '1.2.3+' + 'x'.repeat(123)],
    ['export', 'default'],
    ['export', 'await'],
    ['export', 'class'],
    ['export', 'has-dash'],
    ['export', 'élan'],
    ['export', 'a'.repeat(129)],
    ['export', '__proto__'],
    ['subpath', '.'],
  ])('refuses invalid contract.%s locator %j', (key, value) => {
    expect(() => decode({ points: [{ ...tab, contract: { ...locator, [key]: value } }] })).toThrow(
      /contract/,
    );
  });

  it('accepts exact SemVer with numeric build leading zeroes and alphanumeric prerelease identifiers', () => {
    for (const version of ['0.0.0', '1.2.3-0.012beta.a---z+001.02', '1.2.3+' + 'x'.repeat(122)]) {
      const contract = { package: 'a'.repeat(214), version, export: '$' + '_'.repeat(127) };
      expect(decode({ points: [{ ...tab, contract }] }).points[0]?.contract).toEqual(contract);
    }
  });

  it.each([
    ['unknown request', { ...inspect, requests: ['absent'] }],
    ['repeated request', { ...inspect, requests: ['kind', 'kind'] }],
    ['linked without a kind', { ...inspect, linked: { kinds: [] } }],
    ['linked without kinds', { ...inspect, linked: {} }],
    ['a blank kind', { ...inspect, linked: { kinds: [''] } }],
    ['a repeated kind', { ...inspect, linked: { kinds: ['groups', 'groups'] } }],
    [
      'too many kinds',
      { ...inspect, linked: { kinds: Array.from({ length: 17 }, (_, i) => `k${i}`) } },
    ],
    ['no relationship', { ...inspect, linked: { kinds: ['groups'], relationships: [] } }],
    [
      'weak links refused by name',
      { ...inspect, linked: { kinds: ['groups'], includeWeak: false } },
    ],
    ['an unknown member of linked', { ...inspect, linked: { kinds: ['groups'], query: 'all' } }],
    ['linked on a menu', { ...open, action: { kind: 'info' }, linked: { kinds: ['groups'] } }],
    ['view action', { ...inspect, action: { kind: 'info' } }],
    ['export path', { ...inspect, id: 'assets/views.js' }],
    ['default view export', { ...inspect, id: 'default' }],
    ['default section export', { ...factOffer, id: 'default' }],
    ['default feature export', { ...open, id: 'default', action: { kind: 'info' } }],
    ['missing action', { ...open, action: undefined }],
    ['null action', { ...open, action: null }],
    ['new action', { ...open, action: { kind: 'execute' } }],
    ['mixed info action', { ...open, action: { ...open.action, kind: 'info' } }],
    ['surplus action field', { ...open, action: { ...open.action, params: {} } }],
    [
      'qualified destination offer',
      { ...open, action: { ...open.action, offer: 'owner/inspect' } },
    ],
    ['unqualified destination point', { ...open, action: { ...open.action, point: 'inspect' } }],
    ['fields that do not hold what is requested', { ...factOffer, fields: {} }],
  ] as const)('refuses %s before checking edges', (_name, bad) => {
    expect(() => decode({ offers: [bad] })).toThrow(/offers\[0\]|of offer "/);
  });
});

describe('protocol and edge consistency within a source', () => {
  it.each([
    ['changed kind', { ...inspect, kind: 'menu', linked: undefined, action: { kind: 'info' } }],
    ['changed field set', { ...inspect, fields: { ...view.fields, extra: 'string' } }],
    ['changed field type', { ...inspect, fields: { ...view.fields, count: 'string' } }],
    ['changed optionality', { ...inspect, optional: ['count'] }],
  ] as const)('refuses %s for the same protocol major', (_name, bad) => {
    expect(() => decode({ points: [tab], offers: [bad], bindings: [tabEdge] })).toThrow(
      /one .*definition/,
    );
  });

  it.each([
    ['duplicate point', { points: [tab, tab] }],
    ['duplicate root export', { points: [tab, { ...tab, id: 'second' }] }],
    ['duplicate offer', { offers: [inspect, inspect] }],
    ['unbound offer', { offers: [inspect] }],
    ['undeclared offer', { bindings: [tabEdge] }],
    ['same-source typo', { offers: [inspect], bindings: [tabEdge] }],
    [
      'wrong private owner',
      { ...linked, bindings: [openEdge, { ...tabEdge, target: 'other/inspect' }] },
    ],
    [
      'different protocol major',
      { points: [tab], offers: [{ ...inspect, protocol: 'owner/inspect@1' }], bindings: [tabEdge] },
    ],
    [
      'different protocol ID',
      { points: [tab], offers: [{ ...inspect, protocol: 'owner/other@2' }], bindings: [tabEdge] },
    ],
    [
      'malformed target',
      { ...linked, bindings: [{ ...openEdge, target: 'owner/../tools' }, tabEdge] },
    ],
    [
      'reserved target',
      { offers: [factOffer], bindings: [{ offer: 'fact', target: 'host/fact' }] },
    ],
    ['surplus binding member', { ...linked, bindings: [{ ...openEdge, navigate: true }, tabEdge] }],
    [
      'duplicate conditional edge',
      {
        ...linked,
        bindings: [openEdge, { ...openEdge, when: [{ field: 'tag', equals: '' }] }, tabEdge],
      },
    ],
  ] as const)('refuses %s', (_name, changes) => {
    expect(() => decode(changes)).toThrow();
  });

  it.each([
    ['empty conjunction', []],
    ['wrong scalar type', [{ field: 'count', equals: '1' }]],
    ['unsupported scalar', [{ field: 'count', equals: null }]],
    ['unrequested comparison', [{ field: 'tag', equals: '' }]],
    [
      'repeated field',
      [
        { field: 'count', equals: 1 },
        { field: 'count', equals: 2 },
      ],
    ],
    ['missing equals', [{ field: 'kind' }]],
    ['surplus operator', [{ field: 'kind', equals: 'x', regex: true }]],
    ['long string', [{ field: 'kind', equals: '😀'.repeat(128) + 'x' }]],
    ['a link compared', [{ linked: 'groups', equals: 'x' }]],
    ['a link and a field in one', [{ linked: 'groups', field: 'kind' }]],
    ['a blank linked kind', [{ linked: '' }]],
    ['one link asked twice', [{ linked: 'groups' }, { linked: 'groups' }]],
    ['five comparisons', Array.from({ length: 5 }, () => ({ field: 'count', equals: 1 }))],
  ])('refuses %s without dropping or broadening the predicate', (_name, when) => {
    expect(() => decode({ ...linked, bindings: [openEdge, { ...tabEdge, when }] })).toThrow(
      /condition/,
    );
  });

  it('resolves openView to a local view offer at the exact point under the invoking owner', () => {
    const bad = (action: unknown) => () =>
      decode({ ...linked, offers: [{ ...open, action }, inspect] });
    expect(bad({ ...open.action, offer: 'open' })).toThrow(/local view offer/);
    expect(bad({ ...open.action, offer: 'absent' })).toThrow(/local view offer/);
    expect(bad({ ...open.action, point: 'owner/not-bound' })).toThrow(/explicit binding/);
    const other = { ...inspect, protocol: 'other/inspect@2' };
    expect(() =>
      decode({
        points: [menuPoint],
        offers: [other, { ...open, action: { ...open.action, point: 'other/inspect' } }],
        bindings: [{ ...tabEdge, target: 'other/inspect' }, openEdge],
      }),
    ).toThrow(/same owner/);
  });
});

describe('declaration budgets', () => {
  it('enforces N and N+1 for each declaration list, independent of bytes and duplicate IDs', () => {
    // The smallest declarations there are, so that it is the count and not the bytes that a list of 1,025 breaks.
    const lean = { kind: 'section', fields: {}, schema: factDefinition.schema };
    const points = Array.from({ length: 1024 }, (_, i) => ({
      ...lean,
      protocol: 'owner/f@1',
      id: `p${i}`,
      label: 'F',
      placement: 'overview-section',
      contract: { ...locator, package: 'p', version: '0.0.0', export: `p${i}` },
    }));
    const offers = Array.from({ length: 1024 }, (_, i) => ({
      ...lean,
      protocol: 'external/f@1',
      id: `o${i}`,
      label: 'F',
      requests: [],
    }));
    const bindings = offers.map(({ id }) => ({ offer: id, target: 'external/fact' }));
    expect(decode({ points }).points).toHaveLength(1024);
    expect(decode({ offers, bindings }).bindings).toHaveLength(1024);
    expect(() => decode({ points: [...points, points[0]] })).toThrow(/1024/);
    expect(() => decode({ offers: [...offers, offers[0]], bindings })).toThrow(/1024/);
    expect(() => decode({ offers, bindings: [...bindings, bindings[0]] })).toThrow(/1024/);
  });

  it('bounds maps and tuples independently and admits four distinct granted-type comparisons', () => {
    const keys = Array.from({ length: 64 }, (_, i) => `f${i}`);
    const fields = Object.fromEntries(keys.map((k) => [k, 'string']));
    const shape = { fields, optional: keys };
    const p = { ...tab, ...shape };
    const o = { ...inspect, ...shape, requests: keys };
    const when = keys.slice(0, 4).map((field) => ({ field, equals: '😀'.repeat(128) }));
    expect(
      decode({ points: [p], offers: [o], bindings: [{ ...tabEdge, when }] }).bindings[0]?.when,
    ).toHaveLength(4);
    const extra = { ...fields, extra: 'number' };
    expect(() => decode({ points: [{ ...p, fields: extra }] })).toThrow(/64/);
    expect(() => decode({ points: [{ ...p, optional: [...keys, 'extra'] }] })).toThrow(/64/);
    expect(() => decode({ offers: [{ ...o, requests: [...keys, 'extra'] }] })).toThrow(/64/);
  });
});

describe('list facts and conditions on every kind of binding', () => {
  const labelled = {
    kind: 'view',
    protocol: 'owner/labelled@1',
    fields: { tags: 'list', count: 'number' },
    optional: ['tags'],
  };
  const labelledTab = {
    ...labelled,
    id: 'labelled',
    label: 'Labelled',
    placement: 'detail-tab',
    contract: { ...locator, export: 'labelled' },
  };
  const gatedTab = { ...labelled, id: 'gated', label: 'Gated', requests: ['tags', 'count'] };
  const gate = (when: unknown) => ({
    points: [labelledTab],
    offers: [gatedTab],
    bindings: [{ offer: 'gated', target: 'owner/labelled', when }],
  });

  it('decodes a test of a list, a string or a number on a section, a tab, a menu and a sidebar, unchanged', () => {
    const on = [{ field: 'tags', includes: 'on' }];
    const section = {
      kind: 'section',
      protocol: 'owner/tagged@1',
      fields: { tags: 'list' },
      schema: { label: 'string', value: 'string' },
    };
    const menu = { kind: 'menu', protocol: 'owner/tag-actions@1', fields: { tags: 'list' } };
    const sidebar = { kind: 'view', protocol: 'owner/capable@1', fields: { capabilities: 'list' } };
    const place = (id: string, shape: object, placement: string) => ({
      ...shape,
      id,
      label: id,
      placement,
      contract: { ...locator, export: id },
    });
    const data = {
      points: [
        place('tagged', section, 'overview-section'),
        place('actions', menu, 'context-menu'),
        place('capable', sidebar, 'sidebar'),
        labelledTab,
        factPoint,
      ],
      offers: [
        { ...section, id: 'card', label: 'Card', requests: ['tags'] },
        { ...menu, id: 'act', label: 'Act', requests: ['tags'], action: { kind: 'info' } },
        { ...sidebar, id: 'tool', label: 'Tool', requests: ['capabilities'] },
        gatedTab,
        { ...factOffer, id: 'used' },
      ],
      bindings: [
        { offer: 'card', target: 'owner/tagged', when: on },
        { offer: 'act', target: 'owner/actions', when: on },
        {
          offer: 'tool',
          target: 'owner/capable',
          when: [{ field: 'capabilities', includes: 'logs' }],
        },
        { offer: 'gated', target: 'owner/labelled', when: [...on, { field: 'count', equals: 0 }] },
        { offer: 'used', target: 'owner/fact', when: [{ field: 'used', equals: 0 }] },
      ],
    };
    const text = JSON.stringify(document(data));
    expect(JSON.stringify(decodeExtensionManifest('owner', text, outlet))).toBe(text);
  });

  it.each(['', 'x'.repeat(256), '😀'.repeat(128)])(
    'accepts a member to find of at most 256 UTF-16 units: case %#',
    (includes) => {
      expect(decode(gate([{ field: 'tags', includes }])).bindings[0]?.when).toEqual([
        { field: 'tags', includes },
      ]);
    },
  );

  it.each([
    [
      'a list tested with equals',
      [{ field: 'tags', equals: 'on' }],
      /condition on "tags" of offer "gated": expected includes, not equals, for a list field/,
    ],
    [
      'a number tested with includes',
      [{ field: 'count', includes: '1' }],
      /condition on "count" of offer "gated": expected equals, not includes, for a string or number field/,
    ],
    [
      'both operators on a list',
      [{ field: 'tags', includes: 'on', equals: 'on' }],
      /expected includes, not equals/,
    ],
    [
      'both operators on a number',
      [{ field: 'count', equals: 1, includes: '1' }],
      /expected equals, not includes/,
    ],
    [
      'no operator on a list',
      [{ field: 'tags' }],
      /condition on "tags" of offer "gated": expected includes to be a string/,
    ],
    ['a number to find', [{ field: 'tags', includes: 1 }], /expected includes to be a string/],
    [
      'a list to find',
      [{ field: 'tags', includes: ['on'] }],
      /condition on "tags" of offer "gated": expected includes to be a string/,
    ],
    [
      'a member of 257 units',
      [{ field: 'tags', includes: 'x'.repeat(257) }],
      /expected includes to be a string of at most 256 UTF-16 units/,
    ],
    [
      'a member of 128 emoji and one unit',
      [{ field: 'tags', includes: '😀'.repeat(128) + 'x' }],
      /expected includes to be a string of at most 256 UTF-16 units/,
    ],
    [
      'five tests',
      Array.from({ length: 5 }, () => ({ field: 'count', equals: 1 })),
      /conditions of offer "gated": expected an array of 1–4 entries/,
    ],
  ])('refuses %s with the sentence that says what to write', (_name, when, sentence) => {
    expect(() => decode(gate(when))).toThrow(sentence);
  });
});

describe('optional facts of a section', () => {
  const measured = {
    kind: 'section',
    protocol: 'owner/measured@1',
    fields: { name: 'string', node: 'string', restarts: 'number' },
    optional: ['restarts', 'node'],
    schema: { label: 'string', value: 'string' },
  };
  const measuredPoint = {
    ...measured,
    id: 'measured',
    label: 'Measured',
    placement: 'overview-section',
    contract: { ...locator, export: 'measured' },
  };
  const card = { ...measured, id: 'card', label: 'Card', requests: ['name', 'node'] };
  const bound = (changes: Record<string, unknown> = {}) => ({
    points: [measuredPoint],
    offers: [card],
    bindings: [
      { offer: 'card', target: 'owner/measured', when: [{ field: 'node', equals: 'n1' }] },
    ],
    ...changes,
  });

  it('decodes the facts a private section may leave out, as a tab and a menu have them, and a test of one of them, unchanged', () => {
    const text = JSON.stringify(document(bound()));
    expect(JSON.stringify(decodeExtensionManifest('owner', text, outlet))).toBe(text);
  });

  it.each([
    ['an empty tuple', []],
    ['null', null],
    ['a fact that is not declared', ['absent']],
    ['a fact twice', ['node', 'node']],
    ['a name that is not a segment', ['no de']],
  ])('refuses %s as the facts a section may leave out', (_name, optional) => {
    expect(() => decode(bound({ points: [{ ...measuredPoint, optional }] }))).toThrow(
      /points\[0\]\.optional/,
    );
  });

  it('holds a point and every offer of its protocol to the one set of optional facts, so that one offer cannot take for always known what its owner may not know', () => {
    expect(() => decode(bound({ offers: [{ ...card, optional: ['restarts'] }] }))).toThrow(
      /offers\[0\]\.protocol: expected one complete definition per versioned protocol ID/,
    );
    expect(() => decode(bound({ offers: [{ ...card, optional: undefined }] }))).toThrow(
      /offers\[0\]\.protocol: expected one complete definition per versioned protocol ID/,
    );
    expect(
      decode(bound({ offers: [{ ...card, optional: ['node', 'restarts'] }] })).offers,
    ).toHaveLength(1); // The order of the tuple is no part of the definition.
  });
});

// What the host publishes is the catalogue's alone: each of these is checked for every point the catalogue gives the host, so that a point added to it is covered without a new test.
describe('offers at the points the host declares', () => {
  const hostEntries = Object.values(PLACEMENTS).filter((entry) => 'hostPoint' in entry);
  type HostEntry = (typeof hostEntries)[number];
  const targetOf = (entry: HostEntry) => `host/${entry.hostPoint.id}`;
  // A menu item says what it does, a column where its value comes from and the types it is for, a panel its size and one of a resource its types, and no other offer must.
  const typedAt = (entry: HostEntry) =>
    entry.kind === 'cell' || entry.placement === 'resource-panel';
  const offerAt = (entry: HostEntry, changes: Record<string, unknown> = {}) => ({
    id: 'cost',
    label: 'Cost',
    kind: entry.kind,
    protocol: entry.hostPoint.protocol,
    requests: Object.keys(entry.facts),
    ...(entry.kind === 'menu' ? { action: { kind: 'info' } } : {}),
    ...(entry.kind === 'cell' ? { value: { label: 'tier' } } : {}),
    ...(entry.placement.endsWith('-panel') ? { size: 'small' } : {}),
    ...changes,
  });
  const typed = { type: [{ provider: 'acme', type: 'widgets:/cogs' }] };
  const bindAt = (entry: HostEntry, offer: object, edge: Record<string, unknown> = {}) => ({
    id: 'peer',
    offers: [offer],
    bindings: [
      {
        offer: 'cost',
        target: targetOf(entry),
        ...(typedAt(entry)
          ? { when: [typed] }
          : entry.placement === 'connection-panel'
            ? { when: [{ serves: typed.type }] }
            : {}),
        ...edge,
      },
    ],
  });
  const decodePeer = (changes: Record<string, unknown>) => decode(changes, 'peer');

  it("says which placements a plugin's point of that kind may have, and none of the host's", () => {
    const point = {
      id: 'own',
      label: 'Own',
      kind: 'view',
      placement: 'resource-tab',
      protocol: 'owner/own@1',
      fields: {},
      contract: { package: '@unit/points', version: '1.0.0', export: 'own' },
    };
    expect(() => decode({ points: [point] })).toThrow(
      /points\[0\]\.placement: expected (?!.*resource-).*for a view$/,
    );
  });

  it('has host points to hold these to', () => {
    expect(hostEntries.length).toBeGreaterThan(0);
  });

  it.each(hostEntries)(
    'decodes an offer at $placement that requests every fact, has a condition, an order at either end of the range and each action the placement takes, unchanged',
    (entry) => {
      const facts = Object.entries(entry.facts);
      const tag: string | undefined = facts[0]?.[1];
      const test =
        facts[0] === undefined
          ? []
          : [
              {
                field: facts[0][0],
                ...(tag === 'list' ? { includes: 'x' } : { equals: tag === 'number' ? 1 : 'x' }),
              },
            ];
      // What opens a view names one: a local view offer of the contributor, bound to the point it names, which is another plugin's for an item and the host's tab for a menu item of the host, whose own it must be.
      const [view, shown] =
        entry.kind === 'menu'
          ? [
              {
                id: 'tools',
                label: 'Tools',
                kind: 'view',
                protocol: 'host/resource-tab@1',
                requests: [],
              },
              'host/resource-tab',
            ]
          : [
              {
                id: 'tools',
                label: 'Tools',
                kind: 'view',
                protocol: 'other/tools@1',
                fields: {},
                requests: [],
              },
              'other/sidebar',
            ];
      const none = entry.kind === 'menu' ? [] : [undefined];
      for (const order of [OFFER_ORDER.min, OFFER_ORDER.max, undefined]) {
        for (const action of [
          ...none,
          ...entry.actions.map((kind) =>
            kind === 'openView'
              ? { kind, point: shown, offer: 'tools' }
              : kind === 'action'
                ? { kind, id: 'restart' }
                : { kind },
          ),
        ]) {
          // What opens what is linked names it in a condition.
          const when =
            action?.kind === 'openLinked'
              ? [...test, { linked: 'cogs' }]
              : typedAt(entry)
                ? [...test, typed]
                : test;
          const bound = bindAt(
            entry,
            offerAt(entry, { order, action }),
            when.length === 0 ? {} : { when },
          );
          const data =
            action?.kind === 'openView'
              ? {
                  ...bound,
                  offers: [...bound.offers, view],
                  bindings: [...bound.bindings, { offer: 'tools', target: shown }],
                }
              : bound;
          const text = JSON.stringify(document(data));
          expect(JSON.stringify(decodeExtensionManifest('peer', text, outlet))).toBe(text);
        }
      }
    },
  );

  it.each(hostEntries)(
    'carries nothing the catalogue defines for $placement: the decoded offer has no fields, optional facts or schema',
    (entry) => {
      const [offer] = decodePeer(bindAt(entry, offerAt(entry))).offers;
      for (const member of ['fields', 'optional', 'schema', 'linked']) {
        expect(offer).not.toHaveProperty(member);
      }
    },
  );

  it.each(
    hostEntries.flatMap((entry) =>
      ['fields', 'optional', 'schema'].map((member) => [entry, member] as const),
    ),
  )('refuses a definition of its own on the protocol of $0.placement: %#', (entry, member) => {
    const own = { fields: {}, optional: [], schema: { label: 'string', value: 'string' } }[member];
    expect(() => decodePeer(bindAt(entry, offerAt(entry, { [member]: own })))).toThrow(
      `Extension manifest ${member} of offer "cost": expected this member to be omitted`,
    );
  });

  it.each(hostEntries)(
    'refuses a request outside the facts of $placement, and a fact asked for twice',
    (entry) => {
      expect(() => decodePeer(bindAt(entry, offerAt(entry, { requests: ['absent'] })))).toThrow(
        'Extension manifest requests of offer "cost": expected distinct keys declared in fields',
      );
      expect(() =>
        decodePeer(
          bindAt(
            entry,
            offerAt(entry, { requests: ['a', 'a'].map(() => Object.keys(entry.facts)[0]) }),
          ),
        ),
      ).toThrow('Extension manifest requests of offer "cost"');
    },
  );

  it.each(
    hostEntries.flatMap((entry) =>
      [OFFER_ORDER.min - 1, OFFER_ORDER.max + 1, 1.5, '10', null, [], {}].map(
        (order) => [entry, order] as const,
      ),
    ),
  )(
    "refuses the order %#, which is not a whole number of the catalogue's range, at $0.placement",
    (entry, order) => {
      expect(() => decodePeer(bindAt(entry, offerAt(entry, { order })))).toThrow(
        `Extension manifest order of offer "cost": expected a whole number from ${OFFER_ORDER.min} to ${OFFER_ORDER.max}`,
      );
    },
  );

  it.each(hostEntries)(
    'refuses an action that $placement does not take, whatever its shape',
    (entry) => {
      const actions = [
        { kind: 'info' },
        { kind: 'openView', point: 'peer/tabs', offer: 'view' },
        { kind: 'command' },
        { kind: 'action', id: 'restart' },
      ];
      for (const action of actions.filter(
        ({ kind }) => !(entry.actions as readonly string[]).includes(kind),
      )) {
        expect(() => decodePeer(bindAt(entry, offerAt(entry, { action })))).toThrow(
          `Extension manifest action of offer "cost": expected ${entry.actions.length ? 'a kind that' : 'this member to be omitted'}`,
        );
      }
    },
  );

  it.each(hostEntries.filter((entry) => entry.actions.length))(
    'refuses an action that is not one: $placement',
    (entry) => {
      expect(() =>
        decodePeer(bindAt(entry, offerAt(entry, { action: { kind: 'execute' } }))),
      ).toThrow(/action\.kind: expected info, openView, openLinked, command or action/);
      expect(() => decodePeer(bindAt(entry, offerAt(entry, { action: null })))).toThrow(
        /action: expected an object/,
      );
    },
  );

  it.each(
    hostEntries.flatMap((entry) =>
      ['absent/point', 'host/absent', 'owner/fact', `${targetOf(entry)}/x`]
        .concat(hostEntries.filter((other) => other !== entry).map(targetOf))
        .map((target) => [entry, target] as const),
    ),
  )('refuses the protocol of $0.placement at any point but its own: %#', (entry, target) => {
    expect(() =>
      decodePeer({ ...bindAt(entry, offerAt(entry)), bindings: [{ offer: 'cost', target }] }),
    ).toThrow(/target of the binding of offer "cost"/);
  });

  it.each(hostEntries)('refuses the same offer bound twice to $placement', (entry) => {
    const bound = bindAt(entry, offerAt(entry));
    expect(() =>
      decodePeer({ ...bound, bindings: [...bound.bindings, { ...bound.bindings[0], when: [] }] }),
    ).toThrow(
      `Extension manifest binding of offer "cost" to ${targetOf(entry)}: expected a unique (target, offer) pair`,
    );
  });

  it.each(hostEntries)(
    'refuses a condition at $placement on a fact the offer does not request',
    (entry) => {
      const [fact] = Object.keys(entry.facts);
      expect(() =>
        decodePeer(
          bindAt(entry, offerAt(entry, { requests: [] }), { when: [{ field: fact, equals: 'x' }] }),
        ),
      ).toThrow(/condition 1 of offer "cost"/);
    },
  );

  it.each(hostEntries)(
    "refuses a protocol of the host that it does not publish and a kind that is not $placement's",
    (entry) => {
      expect(() =>
        decodePeer(
          bindAt(
            entry,
            offerAt(entry, { protocol: entry.hostPoint.protocol.replace(/@\d+$/, '@9') }),
          ),
        ),
      ).toThrow('Extension manifest protocol of offer "cost"');
      const other =
        entry.kind === 'menu'
          ? { kind: 'view', action: undefined }
          : { kind: 'menu', action: { kind: 'info' } };
      expect(() => decodePeer(bindAt(entry, offerAt(entry, other)))).toThrow(
        `Extension manifest kind of offer "cost": expected ${entry.kind}, the kind of ${entry.hostPoint.protocol}`,
      );
    },
  );

  it("takes no column of a protocol that a plugin defines: a cell is the host's alone", () => {
    const own = {
      id: 'cost',
      label: 'Cost',
      kind: 'cell',
      protocol: 'peer/mine@1',
      fields: {},
      requests: [],
      value: { label: 'tier' },
    };
    expect(() =>
      decodePeer({
        id: 'peer',
        offers: [own],
        bindings: [{ offer: 'cost', target: 'host/list-column', when: [typed] }],
      }),
    ).toThrow('Extension manifest offers[0].kind: expected one of section, menu, view');
  });

  it('loads no code of the plugin for a column: it has no role module and no command', () => {
    for (const entry of hostEntries.filter((held) => held.kind === 'cell')) {
      const [offer] = decodePeer(bindAt(entry, offerAt(entry))).offers;
      expect(extensionOfferRole(offer!)).toBeUndefined();
      expect(commandExportOf(offer!)).toBeUndefined();
    }
  });

  it('refuses an offer a plugin defines, of any kind, at a point of the host, and an order or a definition of the host that it makes its own', () => {
    const [entry] = hostEntries;
    const own = { id: 'cost', label: 'Cost', protocol: 'peer/mine@1', requests: [] };
    const where = { target: targetOf(entry as HostEntry) };
    for (const offer of [
      { ...own, kind: 'menu', fields: {}, action: { kind: 'info' } },
      { ...own, kind: 'view', fields: {} },
      { ...own, kind: 'section', fields: {}, schema: { label: 'string', value: 'string' } },
    ]) {
      expect(() =>
        decodePeer({ id: 'peer', offers: [offer], bindings: [{ offer: 'cost', ...where }] }),
      ).toThrow(
        `Extension manifest target of the binding of offer "cost": expected a point of peer, the owner of its protocol`,
      );
    }

    const section = {
      ...own,
      kind: 'section',
      fields: {},
      schema: { label: 'string', value: 'string' },
      order: 5,
    };
    expect(() =>
      decodePeer({
        id: 'peer',
        offers: [section],
        bindings: [{ offer: 'cost', target: 'peer/other' }],
      }),
    ).toThrow('Extension manifest order of offer "cost": expected this member to be omitted');
    expect(() =>
      decodePeer({
        id: 'peer',
        offers: [{ ...own, kind: 'item', fields: {} }],
        bindings: [{ offer: 'cost', ...where }],
      }),
    ).toThrow(/offers\[0\]\.kind: expected one of section, menu, view/);
  });

  it.each(hostEntries)(
    'refuses a plugin that declares a point or a protocol of the host: $placement',
    (entry) => {
      const point = {
        id: 'bar',
        label: 'Bar',
        kind: entry.kind,
        protocol: entry.hostPoint.protocol,
        placement: entry.placement,
        contract: locator,
      };
      expect(() => decodePeer({ id: 'peer', points: [point] })).toThrow(
        'Extension manifest protocol of point "bar"',
      );
      expect(() =>
        decodePeer({ id: 'peer', points: [{ ...tab, id: 'bar', protocol: 'host/mine@1' }] }),
      ).toThrow('Extension manifest protocol of point "bar"');
      expect(() =>
        decodePeer({
          id: 'peer',
          offers: [{ ...inspect, protocol: 'host/mine@1' }],
          bindings: [{ offer: 'inspect', target: 'host/status-bar' }],
        }),
      ).toThrow('Extension manifest protocol of offer "inspect"');
    },
  );
});

describe('a command and the confirmation it declares', () => {
  const confirm = {
    title: 'Wipe the cache',
    body: 'Everything it holds is lost.',
    verb: 'Wipe',
    destructive: true,
  };
  const command = (action: unknown, id = 'wipe') => ({
    ...menu,
    id,
    label: 'Wipe',
    requests: ['tag'],
    action,
  });
  const bound = (offer: object) => ({
    points: [menuPoint],
    offers: [offer],
    bindings: [{ offer: 'wipe', target: 'owner/tools' }],
  });

  it('decodes a command with a confirmation, one without and one with a plain confirmation, unchanged', () => {
    const data = {
      points: [menuPoint],
      offers: [
        command({ kind: 'command' }, 'run'),
        command({ kind: 'command', confirm }),
        command({ kind: 'command', confirm: { ...confirm, destructive: undefined } }, 'ask'),
      ],
      bindings: ['run', 'wipe', 'ask'].map((offer) => ({ offer, target: 'owner/tools' })),
    };
    const text = JSON.stringify(document(data));
    expect(JSON.stringify(decodeExtensionManifest('owner', text, outlet))).toBe(text);
  });

  it('is an executable export, as information is, and so has no export named default', () => {
    expect(() => decode(bound(command({ kind: 'command' }, 'default')))).toThrow(/offers\[0\]\.id/);
  });

  it.each([
    [
      'a blank title',
      { ...confirm, title: ' \n\t' },
      /title of the confirmation of offer "wipe": expected a nonblank string of at most 120 UTF-16 units/,
    ],
    [
      'a title of 121 units',
      { ...confirm, title: 'x'.repeat(121) },
      /title of the confirmation of offer "wipe": expected a nonblank string of at most 120/,
    ],
    [
      'a body of 1,025 units',
      { ...confirm, body: 'x'.repeat(1025) },
      /body of the confirmation of offer "wipe": expected a nonblank string of at most 1024/,
    ],
    [
      'a verb of 33 units',
      { ...confirm, verb: 'x'.repeat(33) },
      /verb of the confirmation of offer "wipe": expected a nonblank string of at most 32/,
    ],
    [
      'a missing verb',
      { title: confirm.title, body: confirm.body },
      /verb of the confirmation of offer "wipe": expected a nonblank string/,
    ],
    [
      'a body that is not text',
      { ...confirm, body: ['Everything it holds is lost.'] },
      /body of the confirmation of offer "wipe": expected a nonblank string/,
    ],
    [
      'a number for a title',
      { ...confirm, title: 7 },
      /title of the confirmation of offer "wipe": expected a nonblank string/,
    ],
    [
      'destructive that is false',
      { ...confirm, destructive: false },
      /destructive of the confirmation of offer "wipe": expected true, or to be omitted/,
    ],
    [
      'destructive that is a word',
      { ...confirm, destructive: 'yes' },
      /destructive of the confirmation of offer "wipe": expected true, or to be omitted/,
    ],
    [
      'a member it does not have',
      { ...confirm, icon: 'trash' },
      /the confirmation of offer "wipe": expected only these members: title, body, verb, destructive/,
    ],
    ['a confirmation that is null', null, /the confirmation of offer "wipe": expected an object/],
    [
      'an empty list for a confirmation',
      [],
      /the confirmation of offer "wipe": expected an object/,
    ],
  ] as const)('refuses %s with the sentence that names the offer', (_name, bad, sentence) => {
    expect(() => decode(bound(command({ kind: 'command', confirm: bad })))).toThrow(sentence);
  });

  it.each([
    [120, 1024, 32],
    [1, 1, 1],
  ])('accepts the words at their limits, %i, %i and %i units', (title, body, verb) => {
    const words = { title: 'x'.repeat(title), body: 'x'.repeat(body), verb: 'x'.repeat(verb) };
    expect(decode(bound(command({ kind: 'command', confirm: words }))).offers).toHaveLength(1);
  });

  it('refuses a confirmation on a view that opens, whose destination is there: the sentence is about the action and not about the view', () => {
    expect(() =>
      decode({ ...linked, offers: [{ ...open, action: { ...open.action, confirm } }, inspect] }),
    ).toThrow(/offers\[0\]\.action/);
    expect(decode(linked).offers).toHaveLength(2);
  });

  it.each([
    ['information', { kind: 'info', confirm }],
    ['a command that names a destination', { kind: 'command', point: 'owner/inspect' }],
  ] as const)("refuses what is not a command's: %s", (_name, action) => {
    expect(() => decode(bound(command(action)))).toThrow(/offers\[0\]\.action/);
  });
});

describe('where the catalogue lets an offer read links', () => {
  // Those a plugin can have a point at.
  const viewPlacements = Object.values(PLACEMENTS).filter(
    (entry) => entry.kind === 'view' && !('hostPoint' in entry),
  );

  // Whether an offer at a placement reads what the page's resource is linked to is the catalogue's: the same offer, with linked, bound to a point at each placement of the view kind.
  it.each(viewPlacements)(
    'decodes an offer that reads links at $placement exactly where the catalogue gives the placement it',
    ({ placement, linked: allowed }) => {
      const bound = () =>
        decode({ points: [{ ...tab, placement }], offers: [inspect], bindings: [tabEdge] });
      if (allowed) {
        expect(bound().offers).toHaveLength(1);
      } else {
        expect(bound).toThrow(
          `Extension manifest target of the binding of offer "inspect": expected a point whose placement reads links, which a ${placement} does not`,
        );
      }
    },
  );

  it('holds a condition on a link at a placement that reads none', () => {
    const bound = decode({
      points: [menuPoint],
      offers: [{ ...open, action: { kind: 'info' } }],
      bindings: [{ ...openEdge, when: [{ linked: 'groups' }, { field: 'tag', equals: '' }] }],
    });
    expect(bound.bindings[0]?.when).toEqual([{ linked: 'groups' }, { field: 'tag', equals: '' }]);
  });
});

// What a role module exports for an offer is one rule that the packager, the host and this decoder share: an offer is exported under its id, and an item whose action is a command has a second export for it, which no other offer may be named.
describe('what an offer exports', () => {
  const asking = { title: 'Sweep the cache', body: 'Everything it holds is lost.', verb: 'Sweep' };
  const itemAt = (
    placement: (typeof PLACEMENTS_BY_KIND.item)[number],
    id: string,
    extra: Record<string, unknown> = {},
  ) => ({
    id,
    label: id,
    kind: 'item',
    protocol: PLACEMENTS[placement].hostPoint.protocol,
    requests: [],
    ...extra,
  });
  const targetAt = (placement: (typeof PLACEMENTS_BY_KIND.item)[number]) =>
    `host/${PLACEMENTS[placement].hostPoint.id}`;

  it.each(PLACEMENTS_BY_KIND.item)(
    'are the id of an item at %s, and the id and the name of its command for an item whose action is a command, and no other',
    (placement) => {
      const offers = [
        itemAt(placement, 'plain'),
        itemAt(placement, 'told', { action: { kind: 'info' } }),
        itemAt(placement, 'runs', { action: { kind: 'command' } }),
        itemAt(placement, 'asks', { action: { kind: 'command', confirm: asking } }),
      ];
      const decoded = decode({
        offers,
        bindings: offers.map(({ id }) => ({ offer: id, target: targetAt(placement) })),
      }).offers;
      expect(decoded.map((offer) => offerExports(offer))).toEqual([
        ['plain'],
        ['told'],
        ['runs', 'runsCommand'],
        ['asks', 'asksCommand'],
      ]);
      expect(decoded.map((offer) => commandExportOf(offer))).toEqual([
        undefined,
        undefined,
        'runsCommand',
        'asksCommand',
      ]);
    },
  );

  it('are the id alone for a menu offer, whose one export is its command, for a card and for a view', () => {
    const command = { ...menu, id: 'run', label: 'Run', requests: [], action: { kind: 'command' } };
    const info = { ...menu, id: 'note', label: 'Note', requests: [], action: { kind: 'info' } };
    const decoded = decode({
      points: [tab, menuPoint, factPoint],
      offers: [command, info, factOffer, inspect],
      bindings: [
        { offer: 'run', target: 'owner/tools' },
        { offer: 'note', target: 'owner/tools' },
        { offer: 'fact', target: 'owner/fact' },
        tabEdge,
      ],
    });
    expect(
      decoded.offers.map((offer) => [offer.id, offerExports(offer), commandExportOf(offer)]),
    ).toEqual([
      ['run', ['run'], 'run'],
      ['note', ['note'], undefined],
      ['fact', ['fact'], undefined],
      ['inspect', ['inspect'], undefined],
    ]);
  });

  // The two exports of an item are one set of names with the other offers' ids: the sentence names the offer that has the id and the offer whose command it would be exported for, whatever kind the first is.
  it.each(PLACEMENTS_BY_KIND.item)(
    'refuses an offer whose id is the name the command of an item at %s is exported under, naming both, whatever it is',
    (placement) => {
      const sweep = itemAt(placement, 'sweep', { action: { kind: 'command' } });
      const refused =
        'Extension manifest id of offer "sweepCommand": expected an id that is not the export of the command of offer "sweep"';
      const other =
        PLACEMENTS_BY_KIND.item.find((candidate) => candidate !== placement) ?? placement;
      const rivals = [
        {
          points: [],
          offers: [sweep, itemAt(other, 'sweepCommand')],
          bindings: [
            { offer: 'sweep', target: targetAt(placement) },
            { offer: 'sweepCommand', target: targetAt(other) },
          ],
        },
        {
          points: [factPoint],
          offers: [sweep, { ...factOffer, id: 'sweepCommand' }],
          bindings: [
            { offer: 'sweep', target: targetAt(placement) },
            { offer: 'sweepCommand', target: 'owner/fact' },
          ],
        },
      ];
      for (const rival of rivals) {
        expect(() => decode(rival), JSON.stringify(rival.offers.map(({ kind }) => kind))).toThrow(
          refused,
        );
      }

      // An item that carries no command has no such export: its neighbour may have any id.
      const told = itemAt(placement, 'sweep', { action: { kind: 'info' } });
      expect(
        decode({
          offers: [told, itemAt(other, 'sweepCommand')],
          bindings: [
            { offer: 'sweep', target: targetAt(placement) },
            { offer: 'sweepCommand', target: targetAt(other) },
          ],
        }).offers,
      ).toHaveLength(2);
    },
  );
});

// An item that opens a view names it as a menu item does: a local view offer of its contributor, bound to the exact point the action names. Unlike a menu item's, the point is not its target's owner's: the target is the host's, and the view is a sidebar view of another plugin.
describe('where an item opens a view', () => {
  const sidebar = 'peer/sidebar';
  const tools = {
    id: 'tools',
    label: 'Tools',
    kind: 'view',
    protocol: 'peer/tools@1',
    fields: {},
    requests: [],
  };
  const itemAt = (placement: (typeof PLACEMENTS_BY_KIND.item)[number], action: unknown) => ({
    id: 'show',
    label: 'Show',
    kind: 'item',
    protocol: PLACEMENTS[placement].hostPoint.protocol,
    requests: [],
    action,
  });
  const open = { kind: 'openView', point: sidebar, offer: 'tools' };
  const targetAt = (placement: (typeof PLACEMENTS_BY_KIND.item)[number]) =>
    `host/${PLACEMENTS[placement].hostPoint.id}`;

  it.each(PLACEMENTS_BY_KIND.item)(
    "admits an item at %s whose view is its contributor's own offer, bound to the point of another plugin that it names, and exports only its watch",
    (placement) => {
      const { offers } = decode({
        offers: [itemAt(placement, open), tools],
        bindings: [
          { offer: 'show', target: targetAt(placement) },
          { offer: 'tools', target: sidebar },
        ],
      });
      expect(offers[0]).toMatchObject({ kind: 'item', action: open });
      expect(offerExports(offers[0])).toEqual(['show']);
      expect(commandExportOf(offers[0])).toBeUndefined();
    },
  );

  it.each(PLACEMENTS_BY_KIND.item)(
    'refuses an item at %s whose view is no view offer of its contributor, or is not bound to the point it names, naming the member',
    (placement) => {
      const bindings = [
        { offer: 'show', target: targetAt(placement) },
        { offer: 'tools', target: sidebar },
      ];
      const refused = (offers: readonly unknown[]) => expect(() => decode({ offers, bindings }));
      // No such offer, and an offer that is not a view: the item itself.
      refused([itemAt(placement, { ...open, offer: 'absent' }), tools]).toThrow(
        'Extension manifest offers[0].action.offer: expected a local view offer',
      );
      refused([itemAt(placement, { ...open, offer: 'show' }), tools]).toThrow(
        'Extension manifest offers[0].action.offer: expected a local view offer',
      );
      // A view that is bound to another point than the one the action names.
      refused([itemAt(placement, { ...open, point: 'peer/elsewhere' }), tools]).toThrow(
        'Extension manifest offers[0].action.point: expected an explicit binding of the destination view offer to this exact point',
      );
    },
  );
});

// The cases of `hostBindings.cases.json` are Go's as well (`backend/pkg/plugin/extplace/hostbindings_test.go`): a manifest that one language refuses and the other admits is a manifest that the host publishes and the window then refuses, or the other way round.
describe('the cases of host bindings that both languages decide alike', () => {
  const cases = JSON.parse(
    readFileSync(path.join(import.meta.dirname, 'hostBindings.cases.json'), 'utf8'),
  ) as ReadonlyArray<{
    readonly name: string;
    readonly manifest: { readonly id: string };
    readonly refused?: string;
    readonly words?: string;
  }>;

  it.each(cases)('$name', ({ manifest, refused, words = '' }) => {
    const text = JSON.stringify(manifest);
    if (refused === undefined) {
      expect(JSON.stringify(decodeExtensionManifest(manifest.id, text, outlet))).toBe(text);
    } else {
      expect(() => decodeExtensionManifest(manifest.id, text, outlet)).toThrow(
        `Extension manifest ${refused}: expected ${words}`,
      );
    }
  });
});

// Every placement of the real catalogue, and the tests of an outlet that an offer there may make: what was taken before the host had its own points of a resource is taken still.
describe('the tests of an outlet that each placement of the catalogue takes, by the table the host reads too', () => {
  type Entry = {
    readonly placement: string;
    readonly kind: 'section' | 'menu' | 'view' | 'item' | 'cell';
    readonly hostPoint?: { readonly id: string; readonly protocol: string };
    readonly panel?: object;
    readonly names?: string;
  };
  const read = <T>(name: string): T =>
    JSON.parse(readFileSync(path.join(import.meta.dirname, name), 'utf8')) as T;
  const table = read<{ readonly placements: Readonly<Record<string, readonly string[]>> }>(
    'conditionPoints.cases.json',
  ).placements;
  const entries = read<{ readonly placements: readonly Entry[] }>('placements.v2.json').placements;
  const selector = [{ provider: 'acme', type: 'widgets:/cogs' }];
  const TESTS = {
    type: { type: selector },
    label: { label: 'tier' },
    serves: { serves: selector },
  } as const;

  /** The offer of the plugin `peer` at the point of the host at this placement, or at a point of the plugin `owner` there. */
  const at = (entry: Entry, when: unknown) => {
    const { kind, hostPoint } = entry;
    const definition = hostPoint
      ? { protocol: hostPoint.protocol }
      : {
          protocol: 'owner/p@1',
          fields: {},
          ...(kind === 'section' ? { schema: { label: 'string', value: 'string' } } : {}),
        };
    // A cell says where its value comes from, and names a type whatever else it tests, as a panel of a resource does; a panel says its size.
    const cell =
      kind === 'cell' ? { value: { label: 'tier' } } : entry.panel ? { size: 'small' } : {};
    const typed =
      (kind === 'cell' || (entry.panel !== undefined && entry.names !== undefined)) &&
      !('type' in (when as object))
        ? [TESTS.type]
        : [];
    const offer = {
      id: 'x',
      label: 'X',
      kind,
      ...definition,
      requests: [],
      ...cell,
      ...(kind === 'menu' ? { action: { kind: 'info' } } : {}),
    };
    return JSON.stringify({
      schemaVersion: 2,
      id: 'peer',
      points: [],
      offers: [offer],
      bindings: [
        {
          offer: 'x',
          target: hostPoint ? `host/${hostPoint.id}` : 'owner/p',
          when: [when, ...typed],
        },
      ],
    });
  };
  /** The same at a point of the manifest's own plugin, whose placement is then known. */
  const own = (entry: Entry, when: unknown) => {
    const written = JSON.parse(at(entry, when)) as {
      offers: Array<Record<string, unknown>>;
      points: unknown[];
      id: string;
    };
    const { requests: _requests, action: _action, ...definition } = written.offers[0]!;
    written.id = 'owner';
    written.points = [{ ...definition, id: 'p', placement: entry.placement, contract: locator }];
    return JSON.stringify(written);
  };

  it('has a line for every placement and no other', () => {
    expect(Object.keys(table)).toEqual(entries.map((entry) => entry.placement));
  });

  it.each(
    entries.flatMap((entry) =>
      (['type', 'label', 'serves'] as const).map((test) => ({
        entry,
        test,
        placement: entry.placement,
      })),
    ),
  )('$test at $placement', ({ entry, test, placement }) => {
    const words =
      test === 'serves'
        ? `a point with a connection, not a ${placement}`
        : 'a point of the host that names a resource';
    for (const [id, text] of [
      ['peer', at(entry, TESTS[test])],
      ...(entry.hostPoint ? [] : [['owner', own(entry, TESTS[test])]]),
    ] as Array<[string, string]>) {
      const decoded = () => decodeExtensionManifest(id, text, outlet);
      // What is served is told of a point of another plugin by its kind alone.
      if (
        table[placement]!.includes(test) ||
        (test === 'serves' && !entry.hostPoint && id === 'peer')
      )
        expect(decoded).not.toThrow();
      else
        expect(decoded).toThrow(`Extension manifest condition 1 of offer "x": expected ${words}`);
    }
  });
});

describe('what the offers of a manifest read links of, together', () => {
  const reading = (id: string, kinds: readonly string[], relationships?: readonly string[]) => ({
    ...inspect,
    id,
    linked: { kinds, ...(relationships ? { relationships } : {}) },
  });
  const bound = (offers: ReadonlyArray<{ readonly id: string }>) => ({
    points: [tab],
    offers,
    bindings: offers.map((one) => ({ offer: one.id, target: `owner/${tab.id}` })),
  });
  const many = (offers: number, each: number) =>
    Array.from({ length: offers }, (_, i) =>
      reading(
        `o${i}`,
        Array.from({ length: each }, (_, k) => `k${i}-${k}`),
      ),
    );

  it('is refused at load over 64 kinds, so that no offer is lost to the others when the page reads', () => {
    expect(() => decode(bound(many(4, 16)))).not.toThrow();
    expect(() => decode(bound(many(5, 13)))).toThrow(/at most 64 types/);
  });

  it('is refused at load over 32 selections', () => {
    const selections = (count: number) =>
      Array.from({ length: count }, (_, i) => reading(`o${i}`, ['groups'], [`r${i}`]));
    expect(() => decode(bound(selections(32)))).not.toThrow();
    expect(() => decode(bound(selections(33)))).toThrow(/at most 32 selections/);
  });

  it('names types of the plugin, never of the host', () => {
    expect(() => decode(bound([reading('a', ['omniview/connection'])]))).toThrow(
      /a type of the plugin/,
    );
  });
});
