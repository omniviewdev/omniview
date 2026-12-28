import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { addressKey, addressOfKey } from './addressKey';
import type { ResourceAddress, ScopeEntry } from './domain';

// The SDK's golden file of address keys (`pkg/resource/v2/testdata/address_key.json`) is the test: every valid address with the exact bytes `resourcev2.AddressKey` writes for it, and every address Go refuses. `testdata/address_key.json` is a copy of
// it, and a Go test of the host (`backend/internal/goldens`) checks that the copy is the file of the SDK the host is built with, so this test reads what Go writes.
type Golden = {
  readonly version: string;
  readonly valid: ReadonlyArray<{
    readonly name: string;
    readonly address: ResourceAddress;
    readonly key: string;
  }>;
  readonly invalid: ReadonlyArray<{ readonly name: string; readonly address: ResourceAddress }>;
};

const golden = JSON.parse(
  readFileSync(resolve(__dirname, 'testdata/address_key.json'), 'utf8'),
) as Golden;

const scopeOf = (...pairs: ReadonlyArray<readonly [string, string]>): ScopeEntry[] =>
  pairs.map(([dimension, value]) => ({ dimension, value }));
const addressOf = (scope: ScopeEntry[], id = 'i'): ResourceAddress => ({
  provider: 'p',
  authority: 'a',
  type: 't',
  scope,
  id,
});

/** Every order of the items. */
function orders<T>(items: readonly T[]): T[][] {
  return items.length <= 1
    ? [[...items]]
    : items.flatMap((item, at) =>
        orders([...items.slice(0, at), ...items.slice(at + 1)]).map((rest) => [item, ...rest]),
      );
}

describe('addressKey, against the golden file of the SDK', () => {
  it('holds the cases it is read from', () => {
    expect(golden.version).toBe('omniview.address.v1');
    expect(golden.valid.length).toBeGreaterThan(20);
    expect(golden.invalid.map((entry) => entry.name)).toEqual(
      expect.arrayContaining([
        'empty provider',
        'empty authority',
        'empty type',
        'empty ID',
        'empty dimension',
        'repeated dimension',
      ]),
    );
  });

  it('writes the exact bytes of every valid address', () => {
    for (const { name, address, key } of golden.valid) {
      expect(addressKey(address), name).toBe(key);
    }
  });

  it('refuses every invalid address', () => {
    for (const { name, address } of golden.invalid) {
      expect(addressKey(address), name).toBeUndefined();
    }
  });

  it('writes one key for an address whatever order its scope is in, and leaves the scope it was given as it was', () => {
    for (const { name, address, key } of golden.valid) {
      for (const scope of orders(address.scope)) {
        expect(addressKey({ ...address, scope }), name).toBe(key);
      }
    }

    const scope = scopeOf(['d', '4'], ['b', '2'], ['c', '3'], ['a', '1']);
    const first = addressKey(addressOf(scope));
    expect(first).toBe(
      '["omniview.address.v1","p","a","t",[["a","1"],["b","2"],["c","3"],["d","4"]],"i"]',
    );
    expect(scope.map((entry) => entry.dimension)).toEqual(['d', 'b', 'c', 'a']);
    for (const order of orders(scope)) {
      expect(addressKey(addressOf(order))).toBe(first);
    }
  });
});

describe('addressKey, beyond the golden file', () => {
  // Each key below is what `resourcev2.AddressKey` writes for the address: they were taken from the SDK at the version the host is built with. The golden file has no case that orders a character above U+FFFF against one between U+E000 and U+FFFF (UTF-16
  // puts the first before the second, UTF-8 the second before the first), and none for the bytes that are written as they are.
  const CASES: ReadonlyArray<{
    readonly name: string;
    readonly address: ResourceAddress;
    readonly key: string;
  }> = [
    {
      name: 'a character above U+FFFF is after U+FF5E',
      address: addressOf(scopeOf(['\u{10000}', '1'], ['\uff5e', '2'])),
      key: '["omniview.address.v1","p","a","t",[["\uff5e","2"],["\u{10000}","1"]],"i"]',
    },
    {
      name: 'a character above U+FFFF is after U+E000, and U+E000 after ASCII',
      address: addressOf(scopeOf(['\u{1f680}', '1'], ['\ue000', '2'], ['z', '3'])),
      key: '["omniview.address.v1","p","a","t",[["z","3"],["\ue000","2"],["\u{1f680}","1"]],"i"]',
    },
    {
      name: 'characters above U+FFFF are in order of their code points, and a name that is the start of another is first',
      address: addressOf(scopeOf(['\u{1f680}b', '1'], ['\u{1f680}a', '2'], ['\u{10000}', '3'])),
      key: '["omniview.address.v1","p","a","t",[["\u{10000}","3"],["\u{1f680}a","2"],["\u{1f680}b","1"]],"i"]',
    },
    {
      name: 'dimensions are ordered by bytes: capitals first, and a prefix before its longer name',
      address: addressOf(scopeOf(['ab', '1'], ['a', '2'], ['B', '3'])),
      key: '["omniview.address.v1","p","a","t",[["B","3"],["a","2"],["ab","1"]],"i"]',
    },
    {
      name: 'DEL, a C1 control, the byte order mark and the noncharacters are written as they are',
      address: {
        provider: 'p\u007f',
        authority: 'a\u0085',
        type: 't\ufeff',
        scope: [],
        id: 'i\u00a0\ufffe\uffff',
      },
      key: '["omniview.address.v1","p\u007f","a\u0085","t\ufeff",[],"i\u00a0\ufffe\uffff"]',
    },
    {
      name: 'the separators are escaped in every part and the rest of the HTML-safe text is not',
      address: {
        provider: 'p',
        authority: 'a',
        type: 't',
        scope: scopeOf(['d\u2028', 'v\u2029\u0007\u001b\u007f']),
        id: '</script>&\u2028',
      },
      key: '["omniview.address.v1","p","a","t",[["d\\u2028","v\\u2029\\u0007\\u001b\u007f"]],"</script>&\\u2028"]',
    },
  ];

  it('writes what Go writes', () => {
    for (const { name, address, key } of CASES) {
      expect(addressKey(address), name).toBe(key);
      expect(addressKey({ ...address, scope: [...address.scope].reverse() }), name).toBe(key);
    }
  });

  it('refuses text that has no UTF-8 form: a surrogate that is not half of a pair, in any part', () => {
    const LONE = ['\ud800', 'a\udc00', '\udbff\ud800', 'x\ud83d', '\ude80y'];
    for (const lone of LONE) {
      const where: Array<[string, ResourceAddress]> = [
        ['provider', { ...addressOf([]), provider: lone }],
        ['authority', { ...addressOf([]), authority: lone }],
        ['type', { ...addressOf([]), type: lone }],
        ['id', addressOf([], lone)],
        ['dimension', addressOf(scopeOf([lone, 'v']))],
        ['value', addressOf(scopeOf(['d', lone]))],
      ];
      for (const [part, address] of where) {
        expect(addressKey(address), `${part}: ${JSON.stringify(lone)}`).toBeUndefined();
      }
    }

    expect(
      addressKey(addressOf(scopeOf(['d', 'a\u{1f680}b']), '\u{1f680}')),
      'a pair is a character',
    ).toBeDefined();
  });

  it('refuses an empty part and keeps an empty value', () => {
    expect(addressKey(addressOf(scopeOf(['d', ''])))).toBe(
      '["omniview.address.v1","p","a","t",[["d",""]],"i"]',
    );
    expect(addressKey({ ...addressOf([]), provider: '' })).toBeUndefined();
    expect(addressKey(addressOf(scopeOf(['', 'v'])))).toBeUndefined();
    expect(addressKey(addressOf(scopeOf(['', 'v'], ['d', 'w'])))).toBeUndefined();
    expect(addressKey(addressOf(scopeOf(['d', '1'], ['e', '2'], ['d', '3'])))).toBeUndefined();
    expect(addressKey(addressOf(scopeOf(['d', '1'], ['d', '1'])))).toBeUndefined();
  });

  it('writes, for a spread of awkward text, what the JSON of the sorted tuple is with the two line separators escaped', () => {
    // The oracle shares nothing with the writer but `JSON.stringify` of one string: it orders by code points and escapes the separators itself. A fixed generator, so a failure is the same failure every run.
    const POOL = [
      'a',
      'B',
      'z',
      '0',
      '/',
      ':',
      '|',
      '"',
      '\\',
      '<',
      '>',
      '&',
      '\n',
      '\t',
      '\u0000',
      '\u001f',
      '\u007f',
      '\u00e9',
      '\u2028',
      '\u2029',
      '\ue000',
      '\uffff',
      '\u{1f680}',
      '\u{10000}',
      '\u{10ffff}',
      '雪',
    ];
    let seed = 20_261_215;
    const next = (below: number): number => {
      seed = (Math.imul(seed, 1_103_515_245) + 12_345) >>> 0;
      return seed % below;
    };

    const text = (): string =>
      Array.from({ length: 1 + next(4) }, () => POOL[next(POOL.length)] ?? '').join('');
    const literal = (value: string): string =>
      JSON.stringify(value)
        .replace(/\u2028/g, '\\u2028')
        .replace(/\u2029/g, '\\u2029');
    const points = (value: string): number[] =>
      Array.from(value, (char) => char.codePointAt(0) ?? 0);
    const before = (a: string, b: string): number => {
      const [x, y] = [points(a), points(b)];
      const at = x.findIndex((point, index) => point !== y[index]);
      return at === -1 ? x.length - y.length : (x[at] ?? 0) - (y[at] ?? -1);
    };

    let refused = 0;
    for (let round = 0; round < 400; round += 1) {
      // One round in six names a dimension twice: the pool is large, so a repeat would not come by chance.
      const scope = Array.from({ length: next(4) }, () => ({
        dimension: text(),
        value: next(5) === 0 ? '' : text(),
      }));
      if (scope.length > 1 && next(6) === 0) {
        scope[scope.length - 1] = {
          dimension: scope[next(scope.length - 1)]?.dimension ?? 'd',
          value: text(),
        };
      }

      const address: ResourceAddress = {
        provider: text(),
        authority: text(),
        type: text(),
        scope,
        id: text(),
      };
      const repeated = new Set(scope.map((entry) => entry.dimension)).size !== scope.length;
      const ordered = [...scope].sort((a, b) => before(a.dimension, b.dimension));
      const expected = repeated
        ? undefined
        : `["omniview.address.v1",${literal(address.provider)},${literal(address.authority)},${literal(address.type)},[${ordered.map((entry) => `[${literal(entry.dimension)},${literal(entry.value)}]`).join(',')}],${literal(address.id)}]`;
      refused += repeated ? 1 : 0;
      expect(addressKey(address)).toBe(expected);
    }

    // The spread holds both kinds of address, so that neither check is idle.
    expect(refused).toBeGreaterThan(0);
    expect(refused).toBeLessThan(400);
  });
});

describe('addressOfKey', () => {
  it('reads every key of the golden file back to the address it names, with its scope in order of dimension', () => {
    for (const { name, address, key } of golden.valid) {
      const read = addressOfKey(key);
      expect(read, name).toEqual({
        ...address,
        scope: [...address.scope].sort((a, b) => (a.dimension < b.dimension ? -1 : 1)),
      });
      expect(read && addressKey(read), name).toBe(key);
    }
  });

  it('refuses text that is not a key the host writes: another version, another shape, an empty part, a repeated dimension', () => {
    const refused = [
      '',
      'not json',
      '{}',
      'null',
      '["omniview.address.v2","acme","a","widgets",[],"w"]',
      '["omniview.address.v1","acme","a","widgets",[]]',
      '["omniview.address.v1","acme","a","widgets",[],"w","x"]',
      '["omniview.address.v1","","a","widgets",[],"w"]',
      '["omniview.address.v1","acme","","widgets",[],"w"]',
      '["omniview.address.v1","acme","a","","[]","w"]',
      '["omniview.address.v1","acme","a","widgets",[],""]',
      '["omniview.address.v1","acme","a","widgets",[["","1"]],"w"]',
      '["omniview.address.v1","acme","a","widgets",[["ns","1"],["ns","2"]],"w"]',
      '["omniview.address.v1","acme","a","widgets",[["ns"]],"w"]',
      '["omniview.address.v1","acme","a","widgets",[["ns",1]],"w"]',
      '["omniview.address.v1","acme","a",7,[],"w"]',
    ];
    for (const text of refused) {
      expect(addressOfKey(text), text).toBeUndefined();
    }
  });

  it('reads the exact bytes of a key and no other text for the same address', () => {
    const key = '["omniview.address.v1","acme","a","widgets",[["ns","1"],["zone","2"]],"w"]';
    expect(addressOfKey(key)).toEqual({
      provider: 'acme',
      authority: 'a',
      type: 'widgets',
      scope: scopeOf(['ns', '1'], ['zone', '2']),
      id: 'w',
    });
    const other = [
      // The scope is not in order of dimension.
      '["omniview.address.v1","acme","a","widgets",[["zone","2"],["ns","1"]],"w"]',
      // A space, a newline, another way to write a letter.
      ` ${key}`,
      `${key}\n`,
      key.replace('"acme"', '"acme" '),
      key.replace('"w"]', '"\\u0077"]'),
      // The line separators as the writer of before this change left them, and as Go writes them.
      '["omniview.address.v1","acme","a","widgets",[],"a\u2028b"]',
    ];
    for (const text of other) {
      expect(addressOfKey(text), text).toBeUndefined();
    }

    expect(
      addressOfKey('["omniview.address.v1","acme","a","widgets",[],"a\\u2028b\\u2029"]')?.id,
    ).toBe('a\u2028b\u2029');
  });

  it('reads no text of a surrogate that is not half of a pair', () => {
    expect(
      addressOfKey('["omniview.address.v1","acme","a","widgets",[],"\\ud800"]'),
    ).toBeUndefined();
    // A pair is a character, which Go writes as it is: the escapes of its two halves are another way to write it.
    expect(
      addressOfKey('["omniview.address.v1","acme","a","widgets",[],"\\ud83d\\ude80"]'),
    ).toBeUndefined();
    expect(addressOfKey('["omniview.address.v1","acme","a","widgets",[],"\u{1f680}"]')?.id).toBe(
      '\u{1f680}',
    );
  });

  it('keeps to the limits of a route: a part of at most 512 characters and a key of at most 8 KiB', () => {
    const at = (id: string) => addressKey({ ...addressOf([]), id });
    expect(addressOfKey(at('x'.repeat(512)) ?? '')?.id).toHaveLength(512);
    expect(addressOfKey(at('x'.repeat(513)) ?? '')).toBeUndefined();

    const wide = addressOf(
      Array.from({ length: 20 }, (_, index) => ({
        dimension: `d${String(index).padStart(2, '0')}`,
        value: 'v'.repeat(500),
      })),
    );
    const text = addressKey(wide) ?? '';
    expect(text.length).toBeGreaterThan(8 * 1024);
    expect(addressOfKey(text)).toBeUndefined();
    expect(
      addressOfKey(addressKey({ ...wide, scope: wide.scope.slice(0, 10) }) ?? '')?.scope,
    ).toHaveLength(10);
  });
});
