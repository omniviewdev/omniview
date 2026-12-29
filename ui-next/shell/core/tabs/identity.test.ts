import { describe, expect, it } from 'vitest';
import { codeOf, drawnText } from '../title';
import { hostFacets, qualify, type QualifyItem } from './identity';
import { boot, cloudPage, dest, hostPage, stackPage, tabOf, type Harness } from './testing';
import type { Face } from './index';

// Tab identity (ch16 TI1, S17, S61): the title `{name} · {Kind}`, and the shortest qualifier that tells two tabs that read alike apart.
// `qualify` is the design lab's `Shell.tabs.qualify`; the cases follow its documented rules and the cases of the harness's view() and facets checks
// (tests/shell-model-harness/R2Store/unit.cjs), with the vocabulary of no real plugin.

const item = (
  id: string,
  title: string,
  facets: readonly string[],
  extra: Partial<QualifyItem> = {},
): QualifyItem => ({ id, icon: 'box', title, facets, ...extra });
const qualifiers = (items: readonly QualifyItem[]) =>
  Object.fromEntries([...qualify(items)].map(([id, parts]) => [id, parts.join(' · ')]));
const service = (name: string, group: string, connection: string) =>
  stackPage('service', { name, group, connection });
const identity = (h: Harness, id: string) => {
  const found = h.store.selectors.identity(h.state(), id);
  if (!found) {
    throw new Error(`no identity for ${id}`);
  }

  return found;
};

describe('qualify: the shortest text that tells tabs apart', () => {
  it('gives nothing to a tab that reads differently from every other', () => {
    expect(qualifiers([item('a', 'Lists', ['x']), item('b', 'Nodes', ['x'])])).toEqual({});
    expect(qualify([item('a', 'api', ['x'])]).size).toBe(0);
  });

  it('takes the first facet that tells them all apart', () => {
    expect(
      qualifiers([item('a', 'api', ['checkout', 'one']), item('b', 'api', ['payments', 'one'])]),
    ).toEqual({ a: 'checkout', b: 'payments' });
    // The first facet is the same: the next one does it, alone.
    expect(
      qualifiers([item('a', 'api', ['shop', 'one']), item('b', 'api', ['shop', 'two'])]),
    ).toEqual({ a: 'one', b: 'two' });
  });

  it('joins the first facets only when no single one does', () => {
    expect(
      qualifiers([
        item('a', 'api', ['g1', 'c1']),
        item('b', 'api', ['g1', 'c2']),
        item('c', 'api', ['g2', 'c1']),
      ]),
    ).toEqual({ a: 'g1 · c1', b: 'g1 · c2', c: 'g2 · c1' });
  });

  it('counts twins once: tabs identical in every facet need nothing, and share the text a third tab makes them need', () => {
    expect(qualifiers([item('a', 'api', ['shop']), item('b', 'api', ['shop'])])).toEqual({});
    expect(
      qualifiers([
        item('a', 'api', ['shop']),
        item('b', 'api', ['shop']),
        item('c', 'api', ['cart']),
      ]),
    ).toEqual({ a: 'shop', b: 'shop', c: 'cart' });
  });

  it('reads one title in any case and spacing, and keeps different icons apart', () => {
    expect(qualifiers([item('a', 'Api', ['x']), item('b', ' api ', ['y'])])).toEqual({
      a: 'x',
      b: 'y',
    });
    expect(
      qualifiers([item('a', 'api', ['x']), { ...item('b', 'api', ['y']), icon: 'other' }]),
    ).toEqual({});
  });

  it('never qualifies a singleton page', () => {
    expect(
      qualifiers([
        item('a', 'Settings', ['x'], { singleton: true }),
        item('b', 'Settings', ['y'], { singleton: true }),
      ]),
    ).toEqual({});
  });

  it('leaves a tab with no value for the chosen facet reading plain, and pads facets of unequal length', () => {
    expect(qualifiers([item('a', 'api', ['', 'x']), item('b', 'api', ['y'])])).toEqual({ b: 'y' });
    expect(qualifiers([item('a', 'api', ['a']), item('b', 'api', ['a', 'b'])])).toEqual({ b: 'b' });
  });
});

describe("the facets the host adds to a plugin's own: scope, the parent crumb, the plugin name (T1)", () => {
  const face = (overrides: Partial<Face>): Face => ({
    title: 'x',
    icon: '',
    path: [],
    facets: [],
    pluginName: '',
    singleton: false,
    identity: 'key',
    ...overrides,
  });
  const crumbs = (...labels: string[]) => labels.map((label) => ({ label }));

  it("takes the crumb before the page's own, leaving the plugin's name out of the path", () => {
    expect(
      hostFacets(
        face({
          pluginName: 'Cloud',
          path: crumbs('Cloud', 'Compute', 'Instances'),
          scope: { id: 'r', label: 'us-east-1' },
        }),
      ),
    ).toEqual(['us-east-1', 'Compute', 'Cloud']);
    // The leaf is the page's own even when its title says something else: an object page's leaf crumb is the object's id.
    expect(
      hostFacets(
        face({
          title: 'alice.chen',
          pluginName: 'Access plugin',
          path: crumbs('IAM', 'Users', 'u-9'),
        }),
      ),
    ).toEqual(['', 'Users', 'Access plugin']);
    expect(hostFacets(face({ pluginName: 'Cloud', path: crumbs('COMPUTE', 'Instances') }))).toEqual(
      ['', 'COMPUTE', 'Cloud'],
    );
  });

  it('is blank for a host page, which says no scope, no path and no plugin name', () => {
    expect(hostFacets(face({}))).toEqual(['', '', '']);
    expect(hostFacets(face({ path: crumbs('Settings') }))).toEqual(['', '', '']);
  });
});

describe('what every surface reads from a tab (ch16 TI1)', () => {
  it("appends the qualifier to the label, the accessible name, the tooltip's place and the path leaf, and nothing builds its own", () => {
    const h = boot({ home: false });
    const a = h.open(service('api', 'checkout', 'one'));
    const b = h.open(service('api', 'payments', 'one'), { how: 'new' });
    const c = h.open(service('worker', 'checkout', 'one'), { how: 'new' });

    const ia = identity(h, a);
    expect(ia.title).toBe('api · Service');
    expect(ia.qualifier).toBe('checkout');
    expect(ia.label).toBe('api · Service · checkout');
    expect(ia.name).toBe('api · Service, one, checkout');
    expect(ia.place).toEqual(['Services', 'api · checkout']);
    expect(ia.path.map((crumb) => crumb.label)).toEqual([
      'Stack',
      'one',
      'Services',
      'api · checkout',
    ]);
    expect(identity(h, b).label).toBe('api · Service · payments');
    // A tab that reads differently from every other carries no qualifier.
    expect(identity(h, c)).toMatchObject({
      qualifier: '',
      label: 'worker · Service',
      place: ['Services', 'worker'],
    });
  });

  it('cuts long qualifiers so that the part in which they differ is drawn, and says them whole everywhere else', () => {
    const h = boot({ home: false });
    const arn = (name: string) => `arn:aws:eks:us-east-1:123456789012:cluster/${name}`;
    const [a, b] = ['orders', 'payments'].map((name) =>
      h.open(service('api', 'shop', arn(name)), { how: 'new' }),
    );
    expect(identity(h, a)).toMatchObject({
      qualifier: arn('orders'),
      cut: ['', 'arn:aws:eks:us-east-1:123456789012:cluster/', 'orders'],
    });
    expect(identity(h, b)).toMatchObject({
      qualifier: arn('payments'),
      cut: ['', 'arn:aws:eks:us-east-1:123456789012:cluster/', 'paymen', 'ts'],
    });
    // The cut is of the names in the strip: it goes with the tab that shared the beginning.
    h.store.close(b);
    h.store.activate(a);
    expect(identity(h, a)).not.toHaveProperty('cut');
  });

  it('says one cluster by one code, that of its key, in every group, with the group beside it', () => {
    const h = boot({ home: false });
    const clusters = ['east', 'west'].flatMap((zone) =>
      ['a', 'b'].map((end) => `cluster-${zone}-0123456789-${end}-0123456789-production`),
    );
    const places = clusters.flatMap((cluster) =>
      ['checkout', 'payments'].map((group) => [group, cluster] as const),
    );
    const texts = places
      .map(([group, place]) => h.open(service('api', group, place), { how: 'new' }))
      .map((id) => drawnText(identity(h, id).cut ?? [identity(h, id).qualifier]));
    expect(texts.map((text) => /^(.*) · .*\((.*)\)$/.exec(text)?.slice(1))).toEqual(
      places.map(([group, place]) => [group, codeOf(place).slice(0, 4)]),
    );
  });

  // Invariant: what a tab draws of its place never passes to a tab of another connection that was open with it, whatever is moved, pinned or closed.
  it('never moves a drawn place from one connection to another', () => {
    let seed = 7;
    const next = (below: number): number => {
      seed = (Math.imul(seed, 1_103_515_245) + 12_345) & 0x7f_ff_ff_ff;
      return (seed >>> 8) % below;
    };

    const pick = (from: readonly string[]): string => from[next(from.length)];
    for (let round = 0; round < 60; round += 1) {
      const h = boot({ home: false });
      const places = new Set(
        Array.from(
          { length: 12 },
          () =>
            `arn:aws:eks:${pick(['us-east-1', 'eu-west-1', 'eu-west-2'])}:${pick(['123456789012', '123456789345', '998877665544'])}:cluster/${pick(['prod', 'payments-prod', 'staging'])}-${pick(['a', 'b'])}`,
        ),
      );
      const at = new Map(
        [...places].map((place) => [h.open(service('api', 'shop', place), { how: 'new' }), place]),
      );
      const stood = new Map<
        string,
        Array<{ readonly place: string; readonly beside: ReadonlySet<string> }>
      >();
      while (h.state().order.length > 1) {
        const { order } = h.state();
        const beside = new Set(order.map((id) => at.get(id) ?? ''));
        const texts = order.map((id) =>
          drawnText(identity(h, id).cut ?? [identity(h, id).qualifier]),
        );
        expect(new Set(texts).size).toBe(order.length);
        order.forEach((id, i) => {
          const place = at.get(id) ?? '';
          const before = stood.get(texts[i]) ?? [];
          expect(
            before.filter((one) => one.place !== place && one.beside.has(place)),
            texts[i],
          ).toEqual([]);
          stood.set(texts[i], [...before, { place, beside }]);
        });
        const id = pick(order);
        const what = next(3);
        if (what === 0) {
          h.store.close(id);
        } else if (what === 1) {
          h.store.pin(id, next(2) === 0);
        } else {
          h.store.reorder(id, next(order.length));
        }
      }
    }
  });

  it('tells two connections apart whose titles differ in what a narrow tab does not draw, and leaves titles of one connection as they are', () => {
    const h = boot({ home: false });
    const a = h.open(service('payments-worker-blue-api-0', 'shop', 'one'));
    const b = h.open(service('payments-worker-gray-api-0', 'shop', 'one'), { how: 'new' });
    expect([identity(h, a).qualifier, identity(h, b).qualifier]).toEqual(['', '']);
    const c = h.open(service('payments-worker-pink-api-0', 'shop', 'two'), { how: 'new' });
    expect([a, b, c].map((id) => identity(h, id).qualifier)).toEqual(['one', 'one', 'two']);
  });

  it('tells two objects of one name in two connections apart, by the connection', () => {
    const h = boot({ home: false });
    const a = h.open(service('api', 'shop', 'one'));
    const b = h.open(service('api', 'shop', 'two'), { how: 'new' });
    expect(identity(h, a).label).toBe('api · Service · one');
    expect(identity(h, b).label).toBe('api · Service · two');
    // The path already names the connection, so the leaf does not repeat it.
    expect(identity(h, a).path.map((crumb) => crumb.label)).toEqual([
      'Stack',
      'one',
      'Services',
      'api',
    ]);
    expect(identity(h, a).place).toEqual(['Services', 'api']);
  });

  it("gives two pages of one title the plugin's own section crumb, and drops the qualifier again when the twin closes", () => {
    const h = boot({ home: false });
    const a = h.open(dest('compute', 'instances'));
    const b = h.open(dest('database', 'instances'), { how: 'new' });
    expect(identity(h, a).label).toBe('Instances · COMPUTE');
    expect(identity(h, b).label).toBe('Instances · DATABASE');
    h.store.close(b);
    expect(identity(h, a).label).toBe('Instances');
  });

  it('does not qualify twins, a singleton, or a host page', () => {
    const h = boot();
    const home = h.current();
    const s = h.open(hostPage('settings'), { how: 'new' });
    const a = h.open(cloudPage('instances', { region: 'us-east-1' }));
    const b = h.open(cloudPage('instances', { region: 'us-east-1' }), { how: 'new' });
    expect([identity(h, a).qualifier, identity(h, b).qualifier]).toEqual(['', '']);
    expect(identity(h, s)).toMatchObject({
      label: 'Settings',
      place: [],
      name: 'Settings',
      qualifier: '',
    });
    expect(identity(h, home).label).toBe('Home');
  });

  it("leaves the plugin's name and the crumb that says the connection out of the tooltip's place, which the card has a line for each of, and touches no other crumb", () => {
    const h = boot({ home: false });
    const a = h.open(cloudPage('instances', { region: 'eu-1' }));
    expect(identity(h, a).place).toEqual(['Compute', 'Instances']);
    // A path that does not start with the plugin's name is untouched.
    const database = h.store.open(dest('database', 'instances'), { how: 'new' });
    expect(database.status).toBe('done');
    const id = database.status === 'done' ? database.id : '';
    expect(identity(h, id).place).toEqual(['DATABASE', 'Instances']);
  });

  it("says what a tab's accessible name holds: the title, the scope, and the qualifier unless the scope already is it", () => {
    const h = boot({ home: false });
    const a = h.open(cloudPage('instances', { region: 'us-east-1' }));
    const b = h.open(cloudPage('instances', { region: 'eu-west-1' }), { how: 'new' });
    expect(identity(h, a)).toMatchObject({ qualifier: 'us-east-1', name: 'Instances, us-east-1' });
    expect(identity(h, b)).toMatchObject({ qualifier: 'eu-west-1', name: 'Instances, eu-west-1' });
  });

  it("reads the scope's label and never its id (C1g): the id tells places apart, and no surface of a tab says it", () => {
    const h = boot({ home: false });
    const a = h.open(cloudPage('instances', { region: 'us-east-1' }));
    const b = h.open(cloudPage('instances', { region: 'eu-west-1' }), { how: 'new' });
    for (const id of [a, b]) {
      const { label, name, place, qualifier, path } = identity(h, id);
      // The harness's scope has the id `acme/<region>` and the label `<region>`.
      expect(
        JSON.stringify([label, name, place, qualifier, path.map((crumb) => crumb.label)]),
      ).not.toContain('acme/');
    }
  });

  it('keeps the identity object of a tab whose face and whose neighbours did not change', () => {
    const h = boot({ home: false });
    const a = h.open(service('api', 'shop', 'one'));
    const b = h.open(cloudPage('instances'), { how: 'new' });
    const before = identity(h, a);
    h.store.setPageState(b, { scroll: 1 });
    h.store.pin(b);
    expect(identity(h, a)).toBe(before);
    expect(tabOf(h, a).face.title).toBe('api · Service');
  });
});
