import type {
  ExtensionManifest,
  ExtensionOffer,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it } from 'vitest';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { servedNeeds, setServed } from './servedNeeds';

const item = {
  id: 'pulse',
  label: 'Pulse',
  kind: 'item',
  protocol: 'host/status-item@1',
  requests: [],
} as const satisfies ExtensionOffer;

function source(id: string, when: ReadonlyArray<Record<string, unknown>>): ExtensionSource {
  const manifest = {
    schemaVersion: 2,
    id,
    points: [],
    offers: [item],
    bindings: [{ offer: 'pulse', target: 'host/status-bar', when }],
  } as unknown as ExtensionManifest;
  return { id, generation: 'one', manifest: JSON.stringify(manifest), ordinaryReady: true };
}

const widgets = { serves: [{ provider: 'acme', type: 'acme:widgets/*' }] };
const catalog = (types: readonly string[], unread: readonly string[] = []) => ({
  provider: 'acme',
  types,
  unread,
});

async function rig(when: ReadonlyArray<Record<string, unknown>> = [widgets]) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([source('tested', when)]);
  const visit = {};
  const holder = {};
  let facts: Record<string, string> = { plugin: 'owner', connection: 'c1' };
  const place = () =>
    authority.setPlacement(holder, {
      point: 'host/status-bar',
      owner: 'host',
      placement: 'status-bar',
      ready: true,
      visible: true,
      visit,
      subject: 'host',
      context: facts,
    })!;
  let token = place();
  return {
    authority,
    visit,
    drawn: () => authority.eligible(token).map((binding) => binding.offer),
    at: (next: Record<string, string>) => {
      facts = next;
      token = place();
    },
  };
}

const C1 = JSON.stringify(['owner', 'c1']);
const C2 = JSON.stringify(['owner', 'c2']);

describe('a label of the resource an outlet is at', () => {
  const at = { plugin: 'owner', connection: 'c1', resourceKey: 'one' };
  const key = JSON.stringify(['owner', 'c1', 'one', 'tier', 'web']);

  it('draws an offer only where the host says yes, keeps it while the answer is not known, and follows the answer', async () => {
    const { authority, drawn, at: go } = await rig([{ label: 'tier', equals: 'web' }]);
    expect(servedNeeds(authority)).toEqual('');
    go(at);
    expect(servedNeeds(authority)).toEqual(key);
    expect(drawn()).toEqual([]);

    setServed(authority, key, null);
    expect(drawn()).toEqual([]);
    setServed(authority, key, true);
    expect(drawn()).toEqual(['tested/pulse']);
    setServed(authority, key, null);
    expect(drawn()).toEqual(['tested/pulse']);
    setServed(authority, key, false);
    expect(drawn()).toEqual([]);

    go({ ...at, resourceKey: 'two' });
    expect(drawn()).toEqual([]);
  });

  it('takes the tests of the plugins in turn, so that none takes the places of another', async () => {
    const offers = Array.from({ length: 4 }, (_, i) => ({ ...item, id: `pulse${i}` }));
    const many = (id: string, of: typeof offers): ExtensionSource => ({
      id,
      generation: 'one',
      ordinaryReady: true,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id,
        points: [],
        offers: of,
        bindings: of.map((offer, i) => ({
          offer: offer.id,
          target: 'host/status-bar',
          when: [{ label: `${id}${i}` }],
        })),
      }),
    });
    const authority = new ExtensionAuthority();
    await authority.replaceSources([many('aaa', offers), many('zzz', offers.slice(0, 1))]);
    authority.setPlacement(
      {},
      {
        point: 'host/status-bar',
        owner: 'host',
        placement: 'status-bar',
        ready: true,
        visible: true,
        visit: {},
        subject: 'host',
        context: at,
      },
    );
    const labels = servedNeeds(authority)
      .split('\n')
      .map((need) => (JSON.parse(need) as string[])[3]);
    expect(labels.slice(0, 2)).toEqual(['aaa0', 'zzz0']);
  });

  it('shares the tests of each resource out, whatever a plugin asks of other resources', async () => {
    const offers = Array.from({ length: 3 }, (_, i) => [
      { target: 'host/status-bar', at: i, offer: { ...item, id: `pulse${i}` } },
      {
        target: 'host/top-bar',
        at: i,
        offer: { ...item, id: `top${i}`, protocol: 'host/top-item@1' },
      },
    ]).flat();
    const many = (id: string, targets: readonly string[]): ExtensionSource => {
      const bound = offers.filter((entry) => targets.includes(entry.target));

      return {
        id,
        generation: 'one',
        ordinaryReady: true,
        manifest: JSON.stringify({
          schemaVersion: 2,
          id,
          points: [],
          offers: bound.map((entry) => entry.offer),
          bindings: bound.map(({ target, at: i, offer }) => ({
            offer: offer.id,
            target,
            when: [{ label: `${id}${i}` }],
          })),
        }),
      };
    };

    const authority = new ExtensionAuthority();
    // aaa asks of both resources, zzz only of the second.
    await authority.replaceSources([
      many('aaa', ['host/top-bar', 'host/status-bar']),
      many('zzz', ['host/status-bar']),
    ]);
    const put = (point: string, placement: 'top-bar' | 'status-bar', resourceKey: string) =>
      authority.setPlacement(
        {},
        {
          point,
          owner: 'host',
          placement,
          ready: true,
          visible: true,
          visit: {},
          subject: 'host',
          context: { ...at, resourceKey },
        },
      );
    put('host/top-bar', 'top-bar', 'one');
    put('host/status-bar', 'status-bar', 'two');
    const two = servedNeeds(authority)
      .split('\n')
      .map((need) => JSON.parse(need) as string[])
      .filter((need) => need[2] === 'two')
      .map((need) => need[3]);
    expect(two.slice(0, 4)).toEqual(['aaa0', 'zzz0', 'aaa1', 'zzz1']);
  });

  it('asks once for two offers of the same test', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([
      source('tested', [{ label: 'tier' }]),
      source('other', [{ label: 'tier' }]),
    ]);
    authority.setPlacement(
      {},
      {
        point: 'host/status-bar',
        owner: 'host',
        placement: 'status-bar',
        ready: true,
        visible: true,
        visit: {},
        subject: 'host',
        context: at,
      },
    );
    expect(servedNeeds(authority)).toEqual(JSON.stringify(['owner', 'c1', 'one', 'tier', null]));
  });
});

describe('what a connection serves', () => {
  it('draws an offer only where the answer is yes, and follows the catalog with the page open', async () => {
    const { authority, drawn } = await rig();
    expect(drawn()).toEqual([]);
    expect(servedNeeds(authority)).toEqual(C1);

    setServed(authority, C1, catalog(['acme:cogs/Cog']));
    expect(drawn()).toEqual([]);
    setServed(authority, C1, catalog(['acme:cogs/Cog', 'acme:widgets/Widget']));
    expect(drawn()).toEqual(['tested/pulse']);
    setServed(authority, C1, catalog(['acme:cogs/Cog']));
    expect(drawn()).toEqual([]);
  });

  it('takes no type of another provider for one it asks about, listed or unread', async () => {
    const { authority, drawn } = await rig();
    setServed(authority, C1, { provider: 'other', types: ['acme:widgets/Widget'], unread: ['*'] });
    expect(drawn()).toEqual([]);
  });

  it('takes more than 64 unread selectors to say nothing of any type', async () => {
    const { authority, drawn } = await rig();
    const unread = (count: number) => Array.from({ length: count }, (_, i) => `acme:other${i}/*`);
    setServed(authority, C1, catalog(['acme:widgets/Widget']));
    expect(drawn()).toEqual(['tested/pulse']);
    setServed(authority, C1, catalog([], unread(65)));
    expect(drawn()).toEqual(['tested/pulse']);
    setServed(authority, C1, catalog([], unread(64)));
    expect(drawn()).toEqual([]);
  });

  it('keeps what is drawn while the answer is not known, and draws nothing new then', async () => {
    const { authority, drawn } = await rig();
    setServed(authority, C1, catalog([], ['acme:widgets/*']));
    expect(drawn()).toEqual([]);
    setServed(authority, C1, catalog(['acme:widgets/Widget']));
    expect(drawn()).toEqual(['tested/pulse']);
    setServed(authority, C1, catalog([], ['acme:widgets/*']));
    expect(drawn()).toEqual(['tested/pulse']);
    setServed(authority, C1, catalog([]));
    expect(drawn()).toEqual([]);
  });

  it('keeps what is drawn for the placement that drew it, and draws nothing in a new one while the answer is not known', async () => {
    const { authority, drawn, visit } = await rig();
    setServed(authority, C1, catalog(['acme:widgets/Widget']));
    expect(drawn()).toEqual(['tested/pulse']);
    setServed(authority, C1, catalog([], ['acme:widgets/*']));
    expect(drawn()).toEqual(['tested/pulse']);
    const newer = authority.setPlacement(
      {},
      {
        point: 'host/status-bar',
        owner: 'host',
        placement: 'status-bar',
        ready: true,
        visible: true,
        visit,
        subject: 'host',
        context: { plugin: 'owner', connection: 'c1' },
      },
    )!;
    expect(authority.eligible(newer)).toEqual([]);
  });

  it('tells nothing to the points where no placement asks of the connection that answered', async () => {
    const { authority, drawn } = await rig();
    expect(drawn()).toEqual([]);
    let told = 0;
    authority.subscribePoint('host/status-bar', () => {
      told++;
    });
    setServed(authority, C2, catalog(['acme:widgets/Widget']));
    expect(told).toBe(0);
    setServed(authority, C1, catalog(['acme:widgets/Widget']));
    expect(told).toBe(1);
  });

  it('takes its answers with the connection, and never answers one connection for another', async () => {
    const { authority, drawn, at } = await rig();
    setServed(authority, C1, catalog(['acme:widgets/Widget']));
    at({ plugin: 'owner', connection: 'c2' });
    expect(drawn()).toEqual([]);
    expect(servedNeeds(authority)).toEqual(C2);
    at({ plugin: 'owner', connection: 'c1' });
    expect(drawn()).toEqual(['tested/pulse']);

    setServed(authority, C1, undefined);
    expect(drawn()).toEqual([]);
    setServed(authority, C1, catalog([], ['acme:widgets/*']));
    expect(drawn()).toEqual([]);
  });

  it('has a page on screen ask for the menu points of its own owner, and for no other point', async () => {
    const offer = {
      id: 'peek',
      label: 'Peek',
      kind: 'menu',
      protocol: 'owner/info@1',
      fields: {},
      requests: [],
      action: { kind: 'info' },
    } as const;
    const tab = {
      id: 'side',
      label: 'Side',
      kind: 'view',
      protocol: 'owner/view@1',
      fields: {},
      requests: [],
    } as const;
    const point = (id: string, placement: string, of: { kind: string; protocol: string }) => ({
      id,
      label: id,
      placement,
      kind: of.kind,
      protocol: of.protocol,
      fields: {},
      contract: { package: '@unit/points', version: '1.0.0', export: id },
    });
    const made = (id: string, parts: Record<string, unknown>): ExtensionSource => ({
      id,
      generation: 'one',
      ordinaryReady: true,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id,
        points: [],
        offers: [],
        bindings: [],
        ...parts,
      }),
    });
    for (const [bound, needs] of [
      ['owner/menu', JSON.stringify(['owner', 'c1'])],
      ['owner/panels', ''],
      ['other/menu', ''],
    ] as const) {
      const authority = new ExtensionAuthority();
      await authority.replaceSources([
        made('owner', {
          points: [point('menu', 'context-menu', offer), point('panels', 'detail-tab', tab)],
        }),
        made('other', {
          points: [point('menu', 'context-menu', { kind: 'menu', protocol: 'other/info@1' })],
        }),
        made('peer', {
          offers: [
            { ...offer, protocol: bound === 'other/menu' ? 'other/info@1' : offer.protocol },
            tab,
          ],
          bindings: [
            { offer: bound === 'owner/panels' ? 'side' : 'peek', target: bound, when: [widgets] },
          ],
        }),
      ]);
      authority.showPage('owner', 'c1');
      expect(servedNeeds(authority)).toBe(needs);
    }
  });

  it('tells nothing for a catalog that is the one it had', async () => {
    const { authority, drawn } = await rig();
    drawn();
    let told = 0;
    authority.subscribePoint('host/status-bar', () => {
      told++;
    });
    const same = catalog(['acme:widgets/Widget']);
    setServed(authority, C1, same);
    setServed(authority, C1, same);
    expect(told).toBe(1);
  });

  it('says that nothing asks when a later manifest tests nothing of its outlet', async () => {
    const authority = new ExtensionAuthority();
    const later = source('later', []);
    await authority.replaceSources([
      {
        ...later,
        manifest: JSON.stringify({
          ...(JSON.parse(later.manifest) as Record<string, unknown>),
          bindings: [{ offer: 'pulse', target: 'host/status-bar' }],
          fromLater: true,
        }),
      },
    ]);
    expect(authority.asks()).toBe(false);
    expect((await rig([{ label: 'tier' }])).authority.asks()).toBe(true);
  });

  it('needs no catalog for a placement whose offers ask nothing of one', async () => {
    const { authority } = await rig([{ type: [{ provider: 'acme', type: '*' }] }]);
    expect(servedNeeds(authority)).toEqual('');
  });

  it('answers the type of the resource the outlet is at, and nothing where the page has none', async () => {
    const { drawn, at } = await rig([{ type: [{ provider: 'acme', type: 'acme:widgets/*' }] }]);
    expect(drawn()).toEqual([]);
    at({ plugin: 'owner', connection: 'c1', resourceType: 'type:acme/acme:widgets/Widget' });
    expect(drawn()).toEqual(['tested/pulse']);
    at({ plugin: 'owner', connection: 'c1', resourceType: 'type:other/acme:widgets/Widget' });
    expect(drawn()).toEqual([]);
  });
});
