import { describe, expect, it } from 'vitest';
import {
  codeOf,
  cutNames,
  cutAlike,
  drawnText,
  placeEnds,
  shortNames,
  tabEnds,
  cutPlaces,
  SESSION_RULE,
  splitName,
  splitTitle,
} from './title';

describe('splitTitle', () => {
  it('keeps a title of 12 graphemes or fewer whole', () => {
    expect(splitTitle('')).toEqual(['', '']);
    expect(splitTitle('Widgets')).toEqual(['Widgets', '']);
    expect(splitTitle('abcdefghijkl')).toEqual(['abcdefghijkl', '']);
  });

  it('cuts at the last slash when the tail from it is 18 characters or fewer, and the separator stays in the tail', () => {
    expect(splitTitle('widget-store/north/alpha-01')).toEqual(['widget-store/north', '/alpha-01']);
    expect(splitTitle('some-long-prefix/abcdefghijklmnopq')).toEqual([
      'some-long-prefix',
      '/abcdefghijklmnopq',
    ]);
  });

  it('cuts at a colon the same way', () => {
    expect(splitTitle('gadget-controller-one: Gizmo')).toEqual([
      'gadget-controller-one',
      ': Gizmo',
    ]);
  });

  it('prefers the slash to a colon', () => {
    expect(splitTitle('first:part/second-part-here')).toEqual(['first:part', '/second-part-here']);
  });

  it('falls back to the midpoint when the tail from the separator is longer than 18', () => {
    const text = 'abcdefghijklm/abcdefghijklmnopqrst';
    const parts = splitTitle(text);
    expect(parts).toEqual([text.slice(0, -10), text.slice(-10)]);
    expect(parts[1]).toHaveLength(10);
  });

  it('falls back to the midpoint when the separator is the first or last character', () => {
    expect(splitTitle('/abcdefghijklmnopqrstuvwxyz')).toEqual(['/abcdefghijklmnop', 'qrstuvwxyz']);
    expect(splitTitle('abcdefghijklmnopqrstuvwxyz:')).toEqual(['abcdefghijklmnopq', 'rstuvwxyz:']);
  });

  it('cuts a title with no separator at the midpoint with a tail of at most ten graphemes', () => {
    expect(splitTitle('abcdefghijklmnopqrstuvwxyz')).toEqual(['abcdefghijklmnop', 'qrstuvwxyz']);
    // 13 graphemes: ceil(13 / 2) = 7 is under the ten.
    expect(splitTitle('abcdefghijklm')).toEqual(['abcdef', 'ghijklm']);
  });

  it('never splits an emoji or a letter with its accent', () => {
    const family = '👨‍👩‍👧';
    const text = `abc${family.repeat(11)}`;
    const [head, tail] = splitTitle(text);
    expect(`${head}${tail}`).toBe(text);
    expect(head).toBe(`abc${family.repeat(4)}`);
    expect(tail).toBe(family.repeat(7));

    const accents = 'e\u0301'.repeat(14);
    const [first, second] = splitTitle(accents);
    expect(first + second).toBe(accents);
    expect(second).toBe('e\u0301'.repeat(7));
  });

  it('counts graphemes, not code units, for the whole-title rule', () => {
    expect(splitTitle('👍'.repeat(12))).toEqual(['👍'.repeat(12), '']);
    expect(splitTitle('👍'.repeat(13))[1]).toBe('👍'.repeat(7));
  });
});

describe("splitTitle for a session tab (the mock's `splitEnd`, shell-panel.js)", () => {
  const split = (text: string) => splitTitle(text, SESSION_RULE);

  it('keeps a generated suffix whole: the last hyphen when the tail from it is 12 characters or fewer', () => {
    expect(split('build-runner-7d8c6f49b-f8q4m')).toEqual(['build-runner-7d8c6f49b', '-f8q4m']);
    expect(split('abcdefghijklm-abcdefghijk')).toEqual(['abcdefghijklm', '-abcdefghijk']);
  });

  it('cuts at the midpoint when the tail from the last hyphen is longer than 12', () => {
    const text = 'abcdefghijklm-abcdefghijkl';
    expect(split(text)).toEqual([text.slice(0, -10), text.slice(-10)]);
  });

  it('takes a separator only past the fourth character', () => {
    expect(split('ab-cdefghijklmnopqrstuvwxyz')).toEqual(['ab-cdefghijklmnop', 'qrstuvwxyz']);
    expect(split('abcd-efghijklmnopqrstuvwxyz')).toEqual(['abcd-efghijklmnop', 'qrstuvwxyz']);
    expect(split('abcde-fghijkl')).toEqual(['abcde', '-fghijkl']);
  });

  it('prefers a slash, then a colon, to a hyphen, as the document tab does', () => {
    expect(split('widget-store/north/alpha-01')).toEqual(['widget-store/north', '/alpha-01']);
    expect(split('gadget-controller-one: Gizmo')).toEqual(['gadget-controller-one', ': Gizmo']);
  });

  it('keeps a short title whole', () => {
    expect(split('abcdefghijkl')).toEqual(['abcdefghijkl', '']);
  });

  it("leaves the document tab's rule as it was: no hyphen, a separator from the second character", () => {
    expect(splitTitle('build-runner-7d8c6f49b-f8q4m')).toEqual([
      'build-runner-7d8c6',
      'f49b-f8q4m',
    ]);
    expect(splitTitle('ab/cdefghijklmnopqr')).toEqual(['ab', '/cdefghijklmnopqr']);
  });
});

describe('splitName', () => {
  it('keeps four characters of a long end and no more, so that the beginning, which says which app it is, has the rest of the room', () => {
    expect(splitName('cart-669569fd-2zw55')).toEqual(['cart-669569fd-2', 'zw55']);
    expect(splitName('payment-5c8b9d7f4-hx8tn')).toEqual(['payment-5c8b9d7f4-h', 'x8tn']);
  });

  it('keeps as the end a short last part, and a generated one, and no last word', () => {
    expect(splitName('checkout-worker-x2kqp')).toEqual(['checkout-worker-x', '2kqp']);
    expect(splitName('checkout-worker-7d9f8b6c5')).toEqual(['checkout-worker-7d9f8', 'b6c5']);
    expect(splitName('data-store-0')).toEqual(['data-store', '-0']);
    expect(splitName('payments/checkout-api')).toEqual(['payments/checkout', '-api']);
    expect(splitName('payments-production')).toEqual(['payments-production', '']);
    expect(splitName('shop/orders-checkout-staging')).toEqual(['shop/orders-checkout-staging', '']);
  });

  it('never leaves a head of under three characters', () => {
    expect(splitName('db-0')).toEqual(['db-0', '']);
    expect(splitName('web-1')).toEqual(['web', '-1']);
  });
});

describe('cutNames', () => {
  /** Each name is its own key. */
  const keyed = (names: readonly string[]) => new Map(names.map((name) => [name, name]));
  const drawn = (names: readonly string[], max = 24, least?: number) => {
    const cut = cutNames(keyed(names), max, least);
    return names.map((name) => drawnText(cut.get(name) ?? [name]));
  };

  const arn = (region: string, account: string, cluster: string) =>
    `arn:aws:eks:${region}:${account}:cluster/${cluster}`;

  it('leaves a name that fits whole, and cuts one alone in its middle', () => {
    expect(
      cutNames(keyed(['eks-prod-eu', 'eks-prod-us', 'abcdefghijklmnopqrstuvwx']), 24).size,
    ).toBe(0);
    expect(drawn([arn('us-east-1', '123456789012', 'payments')])).toEqual([
      'arn:aws:eks:us-…payments',
    ]);
  });

  it('drops the beginning that names share, up to the word in which they differ', () => {
    expect(
      drawn([
        arn('us-east-1', '123456789012', 'prod-eu-1'),
        arn('us-east-1', '123456789012', 'prod-eu-2'),
      ]),
    ).toEqual(['…prod-eu-1', '…prod-eu-2']);
  });

  it('keeps the part in the middle where that is all that differs, with the end', () => {
    expect(
      drawn([
        arn('us-east-1', '123456789012', 'payments'),
        arn('eu-west-1', '123456789012', 'payments'),
      ]),
    ).toEqual(['…us-east-1:1234…payments', '…eu-west-1:1234…payments']);
  });

  it('tells names apart that differ in one place from one and in another place from the next', () => {
    const names = ['us-east-1', 'eu-west-1'].flatMap((region) =>
      ['111111111111', '222222222222'].map((account) =>
        arn(region, account, 'payments-production'),
      ),
    );
    expect(new Set(drawn(names)).size).toBe(4);
  });

  it('keeps the last word alone where that is all that differs and as little as two characters may stand', () => {
    const cut = cutNames(keyed(['eks-prod-eu', 'eks-prod-us', 'north']), 8, 2);
    expect([...cut.values()]).toEqual([
      ['', 'eks-prod-', 'eu'],
      ['', 'eks-prod-', 'us'],
    ]);
  });

  it('tells names apart by their beginning and their end where one alone does not', () => {
    const names = ['acme-east-cluster', 'beta-west-cluster'].flatMap((start) =>
      ['web', 'api'].map((end) => `${start}/${end}`),
    );
    expect(drawn(names, 7, 2)).toEqual(['acme…eb', 'acme…pi', 'beta…eb', 'beta…pi']);
  });

  it('draws the word that differs alone where there is little room, and no end that says nothing', () => {
    expect(
      drawn(
        ['us-east-1', 'eu-west-1', 'eu-west-2'].map((region) =>
          arn(region, '123456789012', 'payments'),
        ),
        8,
        2,
      ),
    ).toEqual(['…us-eas…', '…west-1…', '…west-2…']);
  });

  it('begins at the word before a digit that differs, with the end too', () => {
    expect(
      drawn(
        ['us-east-1', 'eu-west-1', 'eu-west-2'].map((region) =>
          arn(region, '123456789012', 'payments'),
        ),
      ),
    ).toEqual(['…us-east-1:1234…payments', '…west-1:1234567…payments', '…west-2:1234567…payments']);
  });

  it('gives each name of a group that its parts do not tell apart the code of its key, eight characters where four are the same, and leaves none plain', () => {
    const names = ['east', 'west'].flatMap((zone) =>
      ['a', 'b'].map((end) => `cluster-${zone}-0123456789-${end}-0123456789`),
    );
    const texts = drawn(names, 8, 2);
    expect(texts).toEqual(names.map((name) => `…(${codeOf(name).slice(0, 4)})`));
    // Two keys whose codes begin alike.
    const [one, two] = ['k-107', 'k-358'];
    expect(codeOf(one).slice(0, 4)).toBe(codeOf(two).slice(0, 4));
    const cut = cutNames(
      new Map([
        [names[0], one],
        [names[1], two],
        [names[2], 'x'],
        [names[3], 'y'],
      ]),
      8,
      2,
    );
    expect(names.slice(0, 2).map((name) => drawnText(cut.get(name) ?? []))).toEqual([
      `…(${codeOf(one)})`,
      `…(${codeOf(two)})`,
    ]);
  });

  it('gives a longer code to a name whose code is what another is called', () => {
    const names = ['east', 'west'].flatMap((zone) =>
      ['a', 'b'].map((end) => `cluster-${zone}-0123456789-${end}-0123456789`),
    );
    const called = `…(${codeOf(names[0]).slice(0, 4)})`;
    const cut = cutNames(keyed([...names, called]), 8, 2);
    expect(drawnText(cut.get(names[0]) ?? [])).toBe(`…(${codeOf(names[0])})`);
    expect(cut.has(called)).toBe(false);
  });

  it('never cuts the code that a label ends with', () => {
    for (const code of [codeOf('k').slice(0, 4), codeOf('k')]) {
      const label = `payments-production-europe (${code})`;
      expect(drawnText(cutNames(new Map([[label, 'k']]), 24).get(label) ?? [])).toMatch(
        new RegExp(`^payments.*…\\(${code}\\)$`),
      );
      expect(drawnText(cutNames(new Map([[label, 'k']]), 8, 2).get(label) ?? [])).toBe(
        `…(${code})`,
      );
    }
  });

  // Invariants: two names are never drawn alike, and what is drawn of one is never drawn of another that was open with it, whatever order they are in and whichever have closed.
  it('never draws two names alike, and never one as it drew another that was there', () => {
    let seed = 4242;
    const next = (below: number): number => {
      seed = (Math.imul(seed, 1_103_515_245) + 12_345) & 0x7f_ff_ff_ff;
      return (seed >>> 8) % below;
    };

    const word = (letters: string, length: number): string =>
      Array.from({ length }, () => letters[next(letters.length)]).join('');
    for (let round = 0; round < 400; round += 1) {
      const letters = ['ab', 'a', 'a-/', 'abcdefgh-:/. ', '…a', '(2) a'][next(6)];
      const starts = [word(letters, next(40)), word(letters, next(40))];
      const ends = [word(letters, next(40)), word(letters, next(12))];
      let names = [
        ...new Set(
          Array.from(
            { length: 1 + next(12) },
            () =>
              `${starts[next(2)]}${word(letters, next(6))}${starts[next(2)]}${word(letters, next(4))}${ends[next(2)]}`,
          ),
        ),
      ];
      const [max, least] = [
        [8, 2],
        [18, 4],
        [24, 4],
      ][next(3)];
      const stood = new Map<
        string,
        Array<{ readonly name: string; readonly beside: ReadonlySet<string> }>
      >();
      while (names.length > 0) {
        const texts = drawn(names, max, least);
        expect(new Set(texts).size, JSON.stringify(names)).toBe(names.length);
        const beside = new Set(names);
        names.forEach((name, at) => {
          expect(texts[at].replace(/\([\da-f]{4,8}\)$/, '').length).toBeLessThanOrEqual(max);
          const before = stood.get(texts[at]) ?? [];
          expect(
            before.filter((one) => one.name !== name && one.beside.has(name)),
            texts[at],
          ).toEqual([]);
          stood.set(texts[at], [...before, { name, beside }]);
        });
        names = names
          .map((name) => [next(1000), name] as const)
          .sort(([a], [b]) => a - b)
          .map(([, name]) => name)
          .slice(next(3));
      }
    }
  });
});

describe('cutAlike and shortNames', () => {
  const west = 'harbor-production-payments-west-primary';
  const east = 'harbor-production-payments-east-primary';
  const keyed = (...names: string[]) => new Map(names.map((name) => [name, name]));

  it('cuts two that the usual cut would draw alike by what differs, and leaves one alone to it', () => {
    expect(cutAlike(keyed(west, 'lab'), 20, placeEnds).size).toBe(0);
    const cut = cutAlike(keyed(west, east, 'analytics-of-the-north-region', 'lab'), 20, placeEnds);
    expect([...cut.keys()]).toEqual([west, east]);
    expect(drawnText(cut.get(west) ?? [])).toContain('west');
    expect(drawnText(cut.get(east) ?? [])).toContain('east');
    expect(cut.get(west)?.join('')).toBe(west);
  });

  it('says names as a text that are told apart', () => {
    const said = shortNames(keyed(west, east, 'lab'), 20);
    expect(said.get('lab')).toBe('lab');
    expect(new Set(said.values()).size).toBe(3);
    expect([...said.values()].every((text) => text.length <= 20)).toBe(true);
    expect(shortNames(keyed(west), 20).get(west)).toBe('harbor-pr…st-primary');
  });

  it('gives no two names of a list one text', () => {
    let seed = 7;
    const next = (below: number): number => {
      seed = (seed * 48_271) % 2_147_483_647;
      return seed % below;
    };

    for (let round = 0; round < 3000; round += 1) {
      const names = new Set(
        Array.from({ length: 2 + next(5) }, () =>
          Array.from({ length: 8 + next(24) }, () => 'ab-1'[next(4)]).join(''),
        ),
      );
      const said = shortNames(keyed(...names), 12);
      expect(new Set(said.values()).size, [...names].join(' ')).toBe(names.size);
    }
  });

  it('knows which names a tab would draw alike', () => {
    const worker = (where: string) => `checkout-service-production-${where}`;
    expect(tabEnds(worker('westerly-1'))).not.toBe(tabEnds(worker('westerly-2')));
    const names = keyed(`${worker('west')}-reconciler`, `${worker('east')}-reconciler`);
    expect(cutAlike(names, 18, tabEnds).size).toBe(2);
  });
});

describe('cutPlaces', () => {
  const arn = (account: string) =>
    `arn:aws:eks:us-east-1:${account}:cluster/payments-production-main`;
  const connection = (id: string, name: string) => ({ id, names: [name] });
  const limit = (count: number, own: boolean) => (own || count === 1 ? 8 : 11);

  it('cuts a place part by part, codes the connection by its own key wherever it stands, and leaves the group beside it', () => {
    const owns = ['east', 'west'].flatMap((zone) =>
      ['a', 'b'].map((end) =>
        connection(`k-${zone}-${end}`, `cluster-${zone}-0123456789-${end}-0123456789-production`),
      ),
    );
    const places = owns.flatMap((own) =>
      ['checkout', 'payments'].map((group) => ({
        text: `${group} · ${own.names[0]}`,
        connection: own,
      })),
    );
    const cut = cutPlaces(places, limit, 2);
    expect(places.map(({ text }) => drawnText(cut.get(text) ?? [text]))).toEqual(
      owns.flatMap(({ id }) =>
        ['checkout', 'payments'].map((group) => `${group} · …(${codeOf(id).slice(0, 4)})`),
      ),
    );
  });

  it('tells two apps apart whose connections have one name and one key', () => {
    const places = ['Acme', 'Beta'].map((app) => ({
      text: `${arn('111122223333')} · ${app}`,
      connection: connection('k', `${arn('111122223333')} · ${app}`),
    }));
    const cut = cutPlaces(places, limit, 2);
    expect(places.map(({ text }) => drawnText(cut.get(text) ?? [text]).split(' · ')[1])).toEqual([
      'Acme',
      'Beta',
    ]);
  });

  it('leaves a place that fits as it is', () => {
    expect(cutPlaces([{ text: 'shop' }, { text: 'a · b' }], limit, 2).size).toBe(0);
  });
});
