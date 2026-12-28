/**
 * @vitest-environment jsdom
 */
import { act, cleanup, render } from '@testing-library/react';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Link } from '@omniviewdev/kit';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { HostRecord } from '../resource/v2/host';
import type { GraphHostV1 } from '../ui/graphHost';
import type { LinkedRowV2, LinkedV2 } from '../ui/extensions/v2';
import { useOpenPage, useViewParams } from '../ui/v2';
import { useObject, useObjects, usePageObject } from './lentHooks';
import type { BindingResult } from './useBinding';
import { createViewDouble, type ViewAnswers } from './viewDouble';

afterEach(cleanup);

const claims = { owner: 'kubernetes', provider: 'kubernetes', type: 'k8s:karpenter.sh/nodeclaims' };
const theirs = { owner: 'other', provider: 'other', type: claims.type };
// The types of a project come from `requires.gen.ts`; the packager's tests check them.
const listing = useObjects as unknown as (
  type: unknown,
  options?: object,
) => BindingResult<readonly HostRecord[]>;

const claimRow = {
  plugin: 'kubernetes',
  type: claims.type,
  name: 'general-ready',
  displayName: 'general-ready',
  handle: 'row-1',
} as LinkedRowV2;
const node = {
  metadata: { name: 'node-a', labels: { 'karpenter.sh/nodepool': 'general' } },
  spec: { taints: [{ key: 'a' }] },
};
const claim = {
  metadata: { name: 'general-ready' },
  status: { nodeName: 'node-a', capacity: { cpu: '4' } },
};

const body = (record: HostRecord | undefined): unknown => record?.record.body;
const Said = ({ children }: { readonly children: unknown }) => (
  <output>{JSON.stringify(children)}</output>
);

// The props a panel has: what the double gives, a test does not.
type Props = {
  readonly input: object;
  readonly graph: GraphHostV1;
  readonly linked: LinkedV2;
  readonly refreshes: number;
};

function View({ linked, refreshes }: Props) {
  const own = usePageObject({ fields: ['/metadata/name'] });
  const listed = listing(claims, { fields: ['/status/nodeName'] });
  const opened = useObject(linked.state === 'ready' ? linked.rows[0] : undefined);
  const row = listed.data[0];
  return (
    <>
      <Said>{[own.state.phase, own.state.freshness, body(own.data)]}</Said>
      <Said>{[listed.state.phase, listed.data.map(body)]}</Said>
      <Said>{[opened.state.phase, body(opened.data), refreshes]}</Said>
      {row?.target && <Link to={row.target}>Open</Link>}
    </>
  );
}

const said = (html: string): unknown[] =>
  [...html.replaceAll('&quot;', '"').matchAll(/<output>(.*?)<\/output>/g)].map(
    ([, text]) => JSON.parse(text!) as unknown,
  );

/** What a view that reads what `hook` reads says of it. */
function read(answers: ViewAnswers, hook: () => BindingResult<unknown>): BindingResult<unknown> {
  let result: BindingResult<unknown> | undefined;
  function Probe() {
    result = hook();
    return null;
  }

  renderToStaticMarkup(createViewDouble(answers).draw(Probe, {}));
  return result!;
}

describe('a view in the double', () => {
  it('is drawn with the page’s object, listed objects and a row’s, each holding what was asked for, and a link to a row', () => {
    const view = createViewDouble({
      object: node,
      objects: [[claims, [claim]]],
      rows: [[claimRow, claim]],
      linked: [claimRow],
    });
    const html = renderToStaticMarkup(view.draw(View, { input: {} }));

    expect(said(html)).toEqual([
      ['ready', 'live', { metadata: { name: 'node-a' } }],
      ['ready', [{ status: { nodeName: 'node-a' } }]],
      ['ready', claim, 0],
    ]);
    expect(html).toContain('href="#k8s:karpenter.sh/nodeclaims//general-ready"');
    expect(view.reads).toEqual([
      'object',
      `objects ${claims.type}`,
      `row "general-ready" (${claims.type})`,
    ]);
  });

  it('draws again as the answers change: loading, then ready, then old data still shown', () => {
    const view = createViewDouble({
      object: 'loading',
      objects: [[claims, 'loading']],
      linked: 'loading',
    });
    const screen = render(view.draw(View, { input: {} }));
    expect(said(screen.container.innerHTML)).toEqual([
      ['loading', 'stale', null],
      ['loading', []],
      ['idle', null, 0],
    ]);

    act(() => {
      view.answer({
        object: { state: 'stale', data: node },
        objects: [[claims, 'denied']],
        rows: [[claimRow, claim]],
        linked: [claimRow],
        refreshes: 1,
      });
    });

    expect(said(screen.container.innerHTML)).toEqual([
      ['ready', 'stale', { metadata: { name: 'node-a' } }],
      ['denied', []],
      ['ready', claim, 1],
    ]);
  });

  it('opens a listed row to its whole object, and cuts a body as the host does', () => {
    const view = createViewDouble({ objects: [[claims, [claim]]], object: node });
    function Listed() {
      // No field named is no cut.
      const listed = listing(claims, { fields: [] });
      const whole = useObject(listed.data[0]);
      const cut = usePageObject({
        fields: ['/spec/taints/0/key', '/metadata/none', '/metadata/labels'],
      });
      const nothing = usePageObject({ fields: ['/spec/none'] });
      return (
        <>
          <Said>{body(whole.data)}</Said>
          <Said>{body(cut.data)}</Said>
          <Said>{body(nothing.data)}</Said>
        </>
      );
    }

    // The maps on the way to a field stay, so that a missing field is told from a missing map.
    expect(said(renderToStaticMarkup(view.draw(Listed, {})))).toEqual([
      claim,
      { metadata: { labels: node.metadata.labels }, spec: { taints: [{ key: 'a' }] } },
      { spec: {} },
    ]);
  });

  it.each([
    [['/spec/list/*/name'], { spec: { list: [{ name: 'a' }, {}, { name: 'c' }] } }],
    [['/spec/list/1/image'], { spec: { list: [null, { image: 'y' }] } }],
    [
      ['/spec/list/*/name', '/spec/list/0/image'],
      { spec: { list: [{ name: 'a', image: 'x' }, {}, { name: 'c' }] } },
    ],
    [
      ['/spec/list/9', '/spec/none/*/name', '/status/ready'],
      { spec: { list: [], none: [] }, status: {} },
    ],
    [['/spec/args/*/below'], { spec: { args: [] } }],
    [['/spec/*/password', '/spec/0/safe'], { spec: { 0: { safe: 's' } } }],
  ])('takes %j of a body as the host does, and says so on the record', (fields, kept) => {
    const object = {
      spec: {
        list: [{ name: 'a', image: 'x' }, { image: 'y' }, { name: 'c' }],
        none: [],
        args: ['v'],
        0: { safe: 's', password: 'p' },
      },
      status: {},
    };
    const { record } = read({ object }, () => usePageObject({ fields })).data as HostRecord;

    expect(record.body).toEqual(kept);
    expect(record.coverage).toMatchObject({ kind: 'partial', projectedFrom: 'complete', fields });
  });

  it('names what is covered inside each item that a field with `*` takes', () => {
    const object = {
      spec: {
        env: [
          { name: 'A', value: '1' },
          { name: 'B', value: 'secret' },
        ],
      },
    };
    const result = read(
      { object: { state: 'ready', data: object, covered: ['/spec/env/1/value'] } },
      () => usePageObject({ fields: ['/spec/env/*/value'] }),
    ).data as HostRecord;

    expect([result.record.body, result.covered]).toEqual([
      { spec: { env: [{ value: '1' }, { value: null }] } },
      ['/spec/env/1/value'],
    ]);
    expect(
      (
        read({ object: { state: 'ready', data: object, covered: ['/spec/env/1/value'] } }, () =>
          usePageObject({ fields: ['/spec/env/*/name'] }),
        ).data as HostRecord
      ).covered,
    ).toBeUndefined();
  });

  it('names nothing covered in a map for a field with `*`, which stands for the elements of a list only', () => {
    const object = { spec: { 0: { safe: 's', password: 'p' } } };
    const { record, covered } = read(
      { object: { state: 'ready', data: object, covered: ['/spec/0/password'] } },
      () => usePageObject({ fields: ['/spec/*/password', '/spec/0/safe'] }),
    ).data as HostRecord;

    expect([record.body, covered]).toEqual([{ spec: { 0: { safe: 's' } } }, undefined]);
  });

  it('tells a record what a lent record carries: no display name or facts, and null where a value is covered', () => {
    const record = {
      key: 'k',
      record: {
        body: { spec: { userData: 'secret', role: 'r' } },
        coverage: { kind: 'complete', paths: [] },
      },
      displayName: 'name',
      facts: { status: 'x' },
    } as unknown as HostRecord;
    const result = read(
      { object: { state: 'ready', data: record, covered: ['/spec/userData'] } },
      () => usePageObject({ displayName: true, facts: ['status'] }),
    ).data as HostRecord;

    expect([result.record.body, result.covered, result.displayName, result.facts]).toEqual([
      { spec: { userData: null, role: 'r' } },
      ['/spec/userData'],
      undefined,
      undefined,
    ]);
  });

  it('says why, since when and how much, and takes the data away where the host does', () => {
    expect(
      read({ object: { state: 'denied', reason: 'not_lent', data: node } }, () => usePageObject()),
    ).toMatchObject({ data: undefined, state: { phase: 'denied', error: { reason: 'not_lent' } } });
    expect(read({ object: 'denied' }, () => usePageObject()).state.error).toMatchObject({
      code: 'FORBIDDEN',
    });
    expect(
      read({ object: { state: 'stale', data: node, asOf: '2026-12-27T06:00:00Z' } }, () =>
        usePageObject(),
      ),
    ).toMatchObject({
      state: { phase: 'ready', freshness: 'stale', asOf: '2026-12-27T06:00:00Z' },
    });
    expect(
      read(
        {
          objects: [
            [claims, { state: 'ready', data: [claim], coverage: 'partial', truncated: 'limit' }],
          ],
        },
        () => listing(claims),
      ).state,
    ).toMatchObject({ phase: 'ready', coverage: 'partial', truncated: 'limit' });
    // A list of another plugin's type than the page's is never answered.
    expect(read({ objects: [[claims, [claim]]] }, () => listing(theirs))).toMatchObject({
      data: [],
      state: { phase: 'denied', error: { reason: 'not_lent' } },
    });
    expect(
      read({ page: 'other', objects: [[claims, [claim]]] }, () => listing(claims)).state,
    ).toMatchObject({ phase: 'denied' });
  });

  it('throws for a read that the test did not describe, naming the type or the row, and for what it cannot mean', () => {
    const draw = (answers: ViewAnswers) => () =>
      renderToStaticMarkup(createViewDouble(answers).draw(View, { input: {} }));

    expect(draw({})).toThrow('createViewDouble: no object was described for the page: add object');
    expect(draw({ object: node })).toThrow(
      `no objects were described for ${claims.type} of kubernetes: add it to objects`,
    );
    expect(draw({ object: node, objects: [[claims, []]], linked: [claimRow] })).toThrow(
      `no object was described for the row "general-ready" (${claims.type}): add it to rows`,
    );
    expect(
      draw({ object: node, objects: [[claims, []]], rows: [[claimRow]], linked: [claimRow] }),
    ).toThrow(`no object was described for the row "general-ready" (${claims.type})`);
    expect(draw({ object: { state: 'denied', because: 'x' } as never })).toThrow(
      `{ state: 'denied' } has no member "because"`,
    );
    expect(() =>
      read({ object: node }, () => usePageObject({ fields: ['metadata.name'] })),
    ).toThrow('"metadata.name" is no JSON pointer');
  });
});

describe('a view with parameters in the double', () => {
  const readItem = (kept: unknown) =>
    typeof kept === 'object' && kept !== null && 'item' in kept && typeof kept.item === 'string'
      ? kept.item
      : undefined;

  function Chart() {
    const [item, setParams] = useViewParams(readItem);
    const open = useOpenPage();
    return (
      <>
        <output>{item ?? 'none'}</output>
        <button
          type="button"
          onClick={() => {
            setParams({ item: 'south' });
          }}
        >
          Choose
        </button>
        <button
          type="button"
          onClick={() => {
            open({ page: 'map', params: { item: 'east' } }, { newTab: true });
          }}
        >
          Open apart
        </button>
        <button
          type="button"
          onClick={() => {
            setParams({ connection: 'c' });
            setParams({ item: 'x'.repeat(1025) });
          }}
        >
          Write what the app refuses
        </button>
        <Link to={{ page: 'map', params: { item: 'west' } }}>Show on the map</Link>
      </>
    );
  }

  it('reads what its address holds, writes it, and lists what it asks to open', () => {
    const view = createViewDouble({ params: { item: 'north' } });
    const drawn = render(view.draw(Chart, {}));
    const shown = () => drawn.container.querySelector('output')!.textContent;
    expect(shown()).toBe('north');

    act(() => {
      drawn.getByText('Choose').click();
    });
    expect(shown()).toBe('south');
    expect(view.params).toEqual({ item: 'south' });

    act(() => {
      drawn.getByText('Show on the map').click();
    });
    act(() => {
      drawn.getByText('Open apart').click();
    });
    expect(view.opened).toEqual([
      { page: 'map', params: { item: 'west' } },
      { page: 'map', params: { item: 'east' }, newTab: true },
    ]);

    const said = vi.spyOn(console, 'warn').mockImplementation(() => {});
    act(() => {
      drawn.getByText('Write what the app refuses').click();
    });
    expect(view.params).toEqual({ item: 'south' });
    expect(said.mock.calls.map(([line]) => line)).toEqual([
      expect.stringContaining('setParams was ignored: the parameters hold "connection"'),
      expect.stringContaining('setParams was ignored: the parameter "item" is longer than 1024'),
    ]);
    said.mockRestore();

    act(() => {
      view.answer({ params: { item: '' } });
    });
    expect(shown()).toBe('none');
    expect(view.params).toBeUndefined();
  });
});
