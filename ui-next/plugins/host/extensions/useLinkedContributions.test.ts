import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { PluginGraphClient } from '@omniviewdev/runtime/api';
import type {
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { neighbourhood, node } from '../../../graph/testing';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import {
  createBindingDouble,
  createPortDouble,
  link,
  REQUEST,
  stateOf,
} from '../relationships/testing';
import { askId } from './extensionLinked';
import { useLinkedContributions, type LinkedSource } from './useLinkedContributions';

// Who reads what a page's subject is linked to: one read of the host for each contributor, over the page's one watch of its neighbourhood.

const hub = vi.hoisted(() => ({ use: undefined as unknown as (binding: unknown) => unknown }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => hub.use(binding),
}));

/** The revision of the catalog of the page's connection, and whether it is being read; `asked` holds what was last asked for. */
const catalog = vi.hoisted(() => ({
  revision: 'r1' as string | undefined,
  fetching: false,
  asked: undefined as unknown,
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog', () => ({
  useResourceCatalog: ({
    pluginID,
    route,
    enabled,
  }: {
    pluginID: string;
    route: unknown;
    enabled: boolean;
  }) => {
    catalog.asked = { pluginID, route, enabled };
    return {
      data: enabled ? catalog.revision : undefined,
      isFetching: enabled && catalog.fetching,
    };
  },
}));

afterEach(() => {
  cleanup();
  catalog.revision = 'r1';
  catalog.fetching = false;
});

const point = 'owner/tabs';
const tabs = {
  id: 'tabs',
  kind: 'view',
  protocol: 'owner/item@1',
  fields: { kind: 'string' },
  placement: 'detail-tab',
  label: 'Detail',
  contract: { package: '@unit/points', version: '1.0.0', export: 'tabs' },
} as const satisfies ExtensionPoint;
const offer = (id: string, linked: Record<string, unknown>) =>
  ({
    id,
    label: id,
    kind: 'view',
    protocol: 'owner/item@1',
    fields: { kind: 'string' },
    requests: ['kind'],
    linked,
  }) as unknown as ExtensionOffer;

function source(
  id: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
): ExtensionSource {
  const manifest: ExtensionManifest = {
    schemaVersion: 2,
    id,
    points,
    offers,
    bindings: offers.map((one) => ({ offer: one.id, target: point })),
  };
  return {
    id,
    generation: 'one',
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
  };
}

const answer: PluginGraphClient.ContributionAnswer = { asks: [] };
const asks = (...selections: ReadonlyArray<readonly [string, boolean?]>) =>
  selections.map(([kind, weak]) => ({
    id: askId([kind], undefined, weak === true),
    kinds: [kind],
    ...(weak ? { weak } : {}),
  }));
const coded = (code: string) =>
  new Error(
    JSON.stringify({
      type: 'omniview:resource/forbidden',
      title: 'Forbidden',
      status: 403,
      detail: 'Not this window.',
      code,
    }),
  );

async function page(
  // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
  read: LinkedSource['read'] = () =>
    Object.assign(Promise.resolve(answer), { cancel: () => undefined }),
) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([
    source('owner', [tabs], []),
    source(
      'peer',
      [],
      [
        offer('groups', { kinds: ['groups'] }),
        offer('certificates', { kinds: ['certificates'], includeWeak: true }),
      ],
    ),
    source('other', [], [offer('volumes', { kinds: ['volumes'] })]),
  ]);
  const visit = {};
  const placement = authority.setPlacement(
    {},
    {
      point,
      owner: 'owner',
      placement: 'detail-tab',
      ready: true,
      visible: true,
      subject: 'owner',
      connection: 'north',
      visit,
      scopeKey: 'first',
      context: { kind: 'item' },
    },
  )!;
  placements.set(authority, authority.eligible(placement));
  const binding = createBindingDouble(neighbourhood([node('widgets', 'alpha', 0)]));
  const watched: unknown[] = [];
  hub.use = (made: unknown) => {
    watched.push(made);
    return (binding.use as (one: unknown) => unknown)(made);
  };

  const asked: Array<readonly [string, unknown, unknown]> = [];
  const port = createPortDouble();
  const listeners = new Set<(plugin: string, connection: string) => void>();
  /** The host says that a connection started, stopped or changed, or that what a linked read of it rests on did. */
  const connectionChanged = (plugin = 'acme', connection = 'north') => {
    for (const listener of listeners) {
      listener(plugin, connection);
    }
  };

  const linked: LinkedSource = {
    port: async () => port.port,
    weakLinks: port.port.weakLinks,
    read: (contributor, subject, request) => {
      asked.push([contributor, subject, request]);
      return read(contributor, subject, request);
    },
    labelOf: (_plugin, connection) => connection,
    changes: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  const view = renderHook(
    (subject: typeof REQUEST | undefined) => {
      useLinkedContributions(authority, visit, subject, linked);
    },
    { initialProps: REQUEST },
  );
  await act(async () => undefined);
  await act(async () => undefined);
  return {
    authority,
    visit,
    binding,
    port,
    asked,
    view,
    placement,
    watched,
    connectionChanged,
    listeners,
  };
}

const placements = new WeakMap<ExtensionAuthority, ReturnType<ExtensionAuthority['eligible']>>();
const bindingOf = (authority: ExtensionAuthority, offer: string) =>
  placements.get(authority)!.find((one) => one.offer === offer)!;

describe('the reads of what a subject is linked to', () => {
  it('asks each contributor once, for all its offers, of the subject the page binds', async () => {
    const { asked, port } = await page();
    const subject = {
      pluginID: 'acme',
      route: { connection: 'north' },
      reference: REQUEST.reference,
    };
    expect(asked).toEqual([
      ['other', subject, { asks: asks(['volumes']), links: 'strong' }],
      ['peer', subject, { asks: asks(['certificates', true], ['groups']), links: 'strong' }],
    ]);
    expect(port.bound).toHaveLength(1);
  });

  it('asks no contributor for a window that is hidden, and reads what came to be owed when it is seen', async () => {
    const { asked, connectionChanged } = await page();
    asked.length = 0;
    const see = async (hidden: boolean) => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
      await act(async () => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
    };

    try {
      await see(true);
      await act(async () => {
        connectionChanged();
      });
      expect(asked).toEqual([]);
      await see(false);
      expect(asked.map(([contributor]) => contributor)).toEqual(['other', 'peer']);
    } finally {
      Reflect.deleteProperty(document, 'hidden');
    }
  });

  it('asks for weak links when an offer asks for them and the person turned them on', async () => {
    const { asked, port } = await page();
    asked.length = 0;
    await act(async () => {
      port.turnWeak(true);
    });
    await act(async () => undefined);
    expect(
      asked.map(([contributor, , request]) => [contributor, (request as { links: string }).links]),
    ).toEqual([['peer', 'all']]);
  });

  it("keeps a row's handle over a re-read that names the same object", async () => {
    let sealed = 0;
    // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
    const read: LinkedSource['read'] = (_contributor, _subject, request) =>
      Object.assign(
        Promise.resolve({
          asks: request.asks.map(({ id }) => ({
            id,
            linked: 'yes',
            truncated: false,
            coverage: {
              partial: false,
              unobserved: [],
              unobservedTotal: 0,
              historyStart: '',
              beforeHistoryStart: false,
              skipped: [],
            },
            nodes: [
              {
                resource: {
                  pluginID: 'peer',
                  route: { connection: 'north' },
                  reference: {
                    address: {
                      provider: 'peer',
                      authority: 'a',
                      type: 'groups',
                      scope: [],
                      id: 'web',
                    },
                  },
                  handle: `h${String(++sealed)}`,
                },
                depth: 1,
                state: 'live',
                unresolved: false,
              },
            ],
            edges: [{ source: 0, target: 1, type: 'uses', label: '', from: '', to: '' }],
          })),
        } as unknown as PluginGraphClient.ContributionAnswer),
        { cancel: () => undefined },
      );
    const { authority, binding, visit } = await page(read);
    const handles = () => {
      const answer = authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups'));

      return answer?.state === 'ready'
        ? [...answer.asks.values()].flatMap((ask) => ask.rows.map((row) => row.handle))
        : [];
    };

    const before = handles();

    expect(before).not.toHaveLength(0);

    await act(async () => {
      binding.say(
        neighbourhood([node('widgets', 'alpha', 0), node('gadgets', 'g', 1)], [link(0, 1, 'uses')]),
      );
    });
    await act(async () => undefined);

    expect(handles()).toEqual(before);
  });

  it('names the connection of a row to the plugin whose resource it is, and to no other', async () => {
    // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
    const read: LinkedSource['read'] = (_contributor, _subject, request) =>
      Object.assign(
        Promise.resolve({
          asks: request.asks.map(({ id }) => ({
            id,
            linked: 'yes',
            truncated: false,
            coverage: {
              partial: false,
              unobserved: [],
              unobservedTotal: 0,
              historyStart: '',
              beforeHistoryStart: false,
              skipped: [],
            },
            nodes: ['peer', 'acme'].map((plugin) => ({
              resource: {
                pluginID: plugin,
                route: { connection: 'north' },
                reference: {
                  address: {
                    provider: plugin,
                    authority: 'a',
                    type: 'groups',
                    scope: [],
                    id: plugin,
                  },
                },
                handle: `h-${plugin}`,
              },
              depth: 1,
              state: 'live',
              unresolved: false,
            })),
            edges: [
              { source: 0, target: 1, type: 'uses', label: '', from: '', to: '' },
              { source: 0, target: 2, type: 'uses', label: '', from: '', to: '' },
            ],
          })),
        } as unknown as PluginGraphClient.ContributionAnswer),
        { cancel: () => undefined },
      );
    const { authority, binding, visit } = await page(read);
    const answer = authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups'));
    const rows = answer?.state === 'ready' ? [...answer.asks.values()][0].rows : [];

    expect(binding).toBeDefined();
    expect(rows.map((row) => [row.plugin, row.connectionLabel])).toEqual([
      ['peer', 'north'],
      ['acme', ''],
    ]);
  });

  /** An answer of one row of `groups` in `north`, of none, or of none while that type is not listed there. */
  const answering = (
    ids: ReadonlyArray<{ readonly id: string }>,
    said: 'yes' | 'unknown' | 'no',
    handle: string,
  ): PluginGraphClient.ContributionAnswer =>
    ({
      asks: ids.map(({ id }) => ({
        id,
        linked: said,
        truncated: false,
        coverage: {
          partial: said === 'unknown',
          unobserved: [],
          unobservedTotal: 0,
          historyStart: '',
          beforeHistoryStart: false,
          skipped: [],
          indexing:
            said === 'unknown' ? [{ plugin: 'peer', connection: 'north', type: 'groups' }] : [],
        },
        nodes:
          said === 'yes'
            ? [
                {
                  resource: {
                    pluginID: 'peer',
                    route: { connection: 'north' },
                    reference: {
                      address: {
                        provider: 'peer',
                        authority: 'a',
                        type: 'groups',
                        scope: [],
                        id: 'web',
                      },
                    },
                    handle,
                  },
                  depth: 1,
                  state: 'live',
                  unresolved: false,
                },
              ]
            : [],
        edges:
          said === 'yes'
            ? [{ source: 0, target: 1, type: 'uses', label: '', from: '', to: '' }]
            : [],
      })),
    }) as unknown as PluginGraphClient.ContributionAnswer;
  const groupsOf = (
    authority: ExtensionAuthority,
    visit: Awaited<ReturnType<typeof page>>['visit'],
  ) => {
    const answer = authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups'));
    const [ask] = answer?.state === 'ready' ? [...answer.asks.values()] : [];
    return [ask?.linked, ask?.rows.map((row) => `${row.name} ${row.handle}`)];
  };

  const changes = (binding: Awaited<ReturnType<typeof page>>['binding']) => async (id: string) => {
    await act(async () => {
      binding.say(
        neighbourhood([node('widgets', 'alpha', 0), node('gadgets', id, 1)], [link(0, 1, 'uses')]),
      );
    });
    await act(async () => undefined);
  };

  it('brings back no row of before a read that failed', async () => {
    let said: 'yes' | 'unknown' | 'failed' = 'yes';
    // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
    const read: LinkedSource['read'] = (_contributor, _subject, request) =>
      Object.assign(
        said === 'failed'
          ? Promise.reject(coded('UNAVAILABLE'))
          : Promise.resolve(answering(request.asks, said, 'h1')),
        { cancel: () => undefined },
      );
    const { authority, binding, visit } = await page(read);
    const changed = changes(binding);
    expect(groupsOf(authority, visit)).toEqual(['yes', ['web h1']]);

    said = 'failed';
    await changed('one');
    said = 'unknown';
    await changed('two');

    expect(groupsOf(authority, visit)).toEqual(['unknown', []]);
  });

  it('carries no row over to a read of other links', async () => {
    let said: 'yes' | 'unknown' = 'yes';
    // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
    const read: LinkedSource['read'] = (_contributor, _subject, request) =>
      Object.assign(Promise.resolve(answering(request.asks, said, 'h1')), {
        cancel: () => undefined,
      });
    const { authority, port, visit } = await page(read);
    expect(groupsOf(authority, visit)).toEqual(['yes', ['web h1']]);

    said = 'unknown';
    await act(async () => {
      port.turnWeak(true);
    });
    await act(async () => undefined);

    expect(groupsOf(authority, visit)).toEqual(['unknown', []]);
  });

  it('keeps the rows it showed while the host cannot say what is linked, and takes them when it can', async () => {
    let linked: 'yes' | 'unknown' | 'no' = 'yes';
    let sealed = 0;
    // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
    const read: LinkedSource['read'] = (_contributor, _subject, request) =>
      Object.assign(
        Promise.resolve({
          asks: request.asks.map(({ id }) => ({
            id,
            linked,
            truncated: false,
            coverage: {
              partial: linked === 'unknown',
              unobserved: [],
              unobservedTotal: 0,
              historyStart: '',
              beforeHistoryStart: false,
              skipped: [],
              indexing:
                linked === 'unknown'
                  ? [{ plugin: 'peer', connection: 'north', type: 'groups' }]
                  : [],
            },
            nodes:
              linked === 'yes'
                ? [
                    {
                      resource: {
                        pluginID: 'peer',
                        route: { connection: 'north' },
                        reference: {
                          address: {
                            provider: 'peer',
                            authority: 'a',
                            type: 'groups',
                            scope: [],
                            id: 'web',
                          },
                        },
                        handle: `h${String(++sealed)}`,
                      },
                      depth: 1,
                      state: 'live',
                      unresolved: false,
                    },
                  ]
                : [],
            edges:
              linked === 'yes'
                ? [{ source: 0, target: 1, type: 'uses', label: '', from: '', to: '' }]
                : [],
          })),
        } as unknown as PluginGraphClient.ContributionAnswer),
        { cancel: () => undefined },
      );
    const { authority, binding, visit } = await page(read);
    const shown = () => {
      const answer = authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups'));
      const [ask] = answer?.state === 'ready' ? [...answer.asks.values()] : [];
      return [
        ask?.linked,
        ask?.coverage.partial,
        ask?.rows.map((row) => `${row.name} ${row.handle}`),
        [...(ask?.targets.keys() ?? [])],
      ];
    };

    const changed = async (next: typeof linked, id: string) => {
      linked = next;
      await act(async () => {
        binding.say(
          neighbourhood(
            [node('widgets', 'alpha', 0), node('gadgets', id, 1)],
            [link(0, 1, 'uses')],
          ),
        );
      });
      await act(async () => undefined);
    };

    const [, , first, handles] = shown();
    await changed('unknown', 'one');
    expect(shown()).toEqual(['unknown', true, first, handles]);
    // The row has the handle it had when it is said again.
    await changed('yes', 'two');
    expect(shown()).toEqual(['yes', false, first, handles]);
    await changed('no', 'three');
    expect(shown()).toEqual(['no', false, [], []]);
  });

  it('reads again when the page watch says the neighbourhood changed, and not otherwise', async () => {
    const { asked, binding } = await page();
    asked.length = 0;
    await act(async () => {
      binding.say(neighbourhood([node('widgets', 'alpha', 0)]));
    });
    expect(asked).toEqual([]);
    await act(async () => {
      binding.say(
        neighbourhood([node('widgets', 'alpha', 0), node('gadgets', 'g', 1)], [link(0, 1, 'uses')]),
      );
    });
    expect(asked.map(([contributor]) => contributor)).toEqual(['other', 'peer']);
  });

  it('tells the authority what each read came to', async () => {
    // oxlint-disable-next-line typescript/promise-function-async -- as above
    const { authority, visit } = await page((contributor) =>
      Object.assign(
        contributor === 'peer'
          ? Promise.resolve(answer)
          : Promise.reject<PluginGraphClient.ContributionAnswer>(coded('FORBIDDEN')),
        { cancel: () => undefined },
      ),
    );
    expect(authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups'))).toMatchObject({
      state: 'ready',
    });
    expect(authority.linkedAnswer(visit, bindingOf(authority, 'other/volumes'))).toEqual({
      state: 'unavailable',
    });
  });

  it('cancels the reads and withdraws what was read when the page loses its subject', async () => {
    let cancelled = 0;
    // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
    const { authority, visit, view } = await page(() =>
      Object.assign(Promise.resolve(answer), {
        cancel: () => {
          cancelled += 1;
        },
      }),
    );
    expect(authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups'))).toMatchObject({
      state: 'ready',
    });
    await act(async () => {
      view.rerender(undefined);
    });
    expect(cancelled).toBe(2);
    expect(authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups'))).toBeUndefined();
  });

  it('withdraws the answers and cancels the reads when the subject is deleted, replaced or refused', async () => {
    for (const phase of ['not-found', 'replaced', 'denied'] as const) {
      let cancelled = 0;
      // oxlint-disable-next-line typescript/promise-function-async -- as above
      const { authority, visit, binding, asked } = await page(() =>
        Object.assign(Promise.resolve(answer), {
          cancel: () => {
            cancelled += 1;
          },
        }),
      );
      asked.length = 0;
      await act(async () => {
        binding.sayState(stateOf({ phase }));
      });
      expect(
        authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups')),
        phase,
      ).toBeUndefined();
      expect(cancelled, phase).toBe(2);
      expect(asked, phase).toEqual([]);
      cleanup();
    }
  });

  it('takes a read that finds no subject as its withdrawal, and not as a failure that would hold a condition', async () => {
    // oxlint-disable-next-line typescript/promise-function-async -- as above
    const { authority, visit } = await page(() =>
      Object.assign(Promise.reject<PluginGraphClient.ContributionAnswer>(coded('NOT_FOUND')), {
        cancel: () => undefined,
      }),
    );
    expect(authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups'))).toBeUndefined();
    expect(authority.linkedAnswer(visit, bindingOf(authority, 'other/volumes'))).toBeUndefined();
  });

  it("asks again when the catalog of the page's connection has another revision, and takes what is lent no longer", async () => {
    let hidden = false;
    // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
    const read: LinkedSource['read'] = (_contributor, _subject, request) =>
      Object.assign(
        Promise.resolve(
          hidden
            ? ({
                asks: request.asks.map(({ id }) => ({
                  id,
                  linked: 'no',
                  truncated: false,
                  notLent: ['groups'],
                  nodes: [],
                  edges: [],
                  coverage: {
                    partial: false,
                    unobserved: [],
                    unobservedTotal: 0,
                    historyStart: '',
                    beforeHistoryStart: false,
                    skipped: [],
                  },
                })),
              } as unknown as PluginGraphClient.ContributionAnswer)
            : answering(request.asks, 'yes', 'h1'),
        ),
        { cancel: () => undefined },
      );
    const { authority, visit, asked, view } = await page(read);
    expect(catalog.asked).toEqual({
      pluginID: 'acme',
      route: { connection: 'north' },
      enabled: true,
    });
    asked.length = 0;

    // The neighbourhood is as it was.
    hidden = true;
    catalog.revision = 'r2';
    await act(async () => {
      view.rerender({ ...REQUEST });
    });
    await act(async () => undefined);

    expect(asked.map(([contributor]) => contributor)).toEqual(['other', 'peer']);
    expect(groupsOf(authority, visit)).toEqual(['no', []]);
  });

  it('asks an answer that was not known again once the catalog is read', async () => {
    catalog.revision = undefined;
    catalog.fetching = true;
    const { asked, view } = await page();
    // The catalog on its way is waited for, so that a page that opens asks once.
    expect(asked).toEqual([]);

    catalog.revision = 'r1';
    catalog.fetching = false;
    await act(async () => {
      view.rerender({ ...REQUEST });
    });

    expect(asked.map(([contributor]) => contributor)).toEqual(['other', 'peer']);
  });

  it('asks again when a connection changes, and takes the row of the one that closed', async () => {
    let closed = false;
    // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
    const read: LinkedSource['read'] = (_contributor, _subject, request) =>
      Object.assign(Promise.resolve(answering(request.asks, closed ? 'no' : 'yes', 'h1')), {
        cancel: () => undefined,
      });
    const { authority, visit, asked, connectionChanged } = await page(read);
    expect(groupsOf(authority, visit)).toEqual(['yes', ['web h1']]);
    asked.length = 0;

    closed = true;
    await act(async () => {
      connectionChanged();
    });
    await act(async () => undefined);

    expect(asked.map(([contributor]) => contributor)).toEqual(['other', 'peer']);
    expect(groupsOf(authority, visit)).toEqual(['no', []]);
  });

  it('reads for the contributors that a changed connection concerns, and for no other', async () => {
    const { asked, connectionChanged } = await page();
    const askedAfter = async (plugin: string, connection: string) => {
      asked.length = 0;
      await act(async () => {
        connectionChanged(plugin, connection);
      });
      await act(async () => undefined);
      return asked.map(([contributor]) => contributor);
    };

    // Neither the page's connection nor one of a contributor's plugin.
    expect(await askedAfter('elsewhere', 'north')).toEqual([]);
    expect(await askedAfter('acme', 'south')).toEqual([]);
    expect(await askedAfter('peer', 'south')).toEqual(['peer']);
    expect(await askedAfter('acme', 'north')).toEqual(['other', 'peer']);
  });

  it('reads for every contributor when a change names no connection, as a page of a browser is told it', async () => {
    const { asked, connectionChanged } = await page();
    asked.length = 0;
    await act(async () => {
      connectionChanged('', '');
    });
    await act(async () => undefined);
    expect(asked.map(([contributor]) => contributor)).toEqual(['other', 'peer']);
  });

  it('keeps the answer it holds when a read says the same, so that nothing is drawn again', async () => {
    // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
    const read: LinkedSource['read'] = (_contributor, _subject, request) =>
      Object.assign(Promise.resolve(answering(request.asks, 'yes', 'h1')), {
        cancel: () => undefined,
      });
    const { authority, visit, asked, connectionChanged } = await page(read);
    const before = authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups'));
    asked.length = 0;
    await act(async () => {
      connectionChanged();
    });
    await act(async () => undefined);
    expect(asked).toHaveLength(2);
    expect(authority.linkedAnswer(visit, bindingOf(authority, 'peer/groups'))).toBe(before);
  });

  it('keeps one read running and one owed while connections change', async () => {
    const running: Array<() => void> = [];
    let cancelled = 0;
    // oxlint-disable-next-line typescript/promise-function-async -- a read answers a promise that has a `cancel` of its own, which an async function would wrap away
    const read: LinkedSource['read'] = () => {
      const { promise, resolve } = Promise.withResolvers<PluginGraphClient.ContributionAnswer>();
      let done = false;
      running.push(() => {
        done = true;
        resolve(answer);
      });

      // A cancel of a read that has answered does nothing.
      return Object.assign(promise, {
        cancel: () => {
          cancelled += done ? 0 : 1;
        },
      });
    };

    const { asked, connectionChanged } = await page(read);
    asked.length = 0;

    for (let times = 0; times < 3; times++) {
      await act(async () => {
        connectionChanged();
      });
    }

    expect([asked.length, cancelled]).toEqual([0, 0]);
    await act(async () => {
      running.splice(0).forEach((end) => {
        end();
      });
    });
    await act(async () => undefined);
    expect([asked.map(([contributor]) => contributor), cancelled]).toEqual([['other', 'peer'], 0]);
    await act(async () => {
      running.splice(0).forEach((end) => {
        end();
      });
    });
    await act(async () => undefined);
    expect(asked).toHaveLength(2);
  });

  it('follows no connection and reads no catalog for a page that nothing reads links of', async () => {
    const { authority, listeners } = await page();
    expect(listeners.size).toBe(1);
    await act(async () => {
      await authority.replaceSources([source('owner', [tabs], [])]);
    });
    expect(listeners.size).toBe(0);
    expect(catalog.asked).toMatchObject({ enabled: false });
  });

  it('watches no neighbourhood once no offer of the page reads links', async () => {
    const { authority, watched } = await page();
    expect(watched.at(-1)).toBeDefined();
    await act(async () => {
      await authority.replaceSources([source('owner', [tabs], [])]);
    });
    expect(watched.at(-1)).toBeUndefined();
  });

  it('takes what was read of a contributor with it when its offers leave, and reads anew when they come back', async () => {
    const { authority, visit, asked } = await page();
    const before = bindingOf(authority, 'peer/groups');
    expect(authority.linkedAnswer(visit, before)).toMatchObject({ state: 'ready' });
    asked.length = 0;
    await act(async () => {
      await authority.replaceSources([
        source('owner', [tabs], []),
        source('other', [], [offer('volumes', { kinds: ['volumes'] })]),
      ]);
    });
    expect(authority.linkedAnswer(visit, before)).toBeUndefined();
  });
});
