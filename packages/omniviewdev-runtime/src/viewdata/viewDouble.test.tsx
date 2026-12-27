/**
 * @vitest-environment jsdom
 */
import { act, cleanup, render } from '@testing-library/react';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Link } from '@omniviewdev/kit';
import { afterEach, describe, expect, it } from 'vitest';
import type { HostRecord } from '../resource/v2/host';
import type { LinkedRowV2, LinkedV2 } from '../ui/extensions/v2';
import { useObject, useObjects, usePageObject } from './lentHooks';
import type { BindingResult } from './useBinding';
import { createViewDouble } from './viewDouble';

afterEach(cleanup);

const claims = { owner: 'kubernetes', provider: 'kubernetes', type: 'k8s:karpenter.sh/nodeclaims' };
// The types of a project come from `requires.gen.ts`; the packager's tests check them.
const listing = useObjects as unknown as (type: unknown, options?: object) => BindingResult<readonly HostRecord[]>;

const claimRow = { plugin: 'kubernetes', type: claims.type, name: 'general-ready', displayName: 'general-ready', handle: 'row-1' } as LinkedRowV2;
const node = { metadata: { name: 'node-a', labels: { 'karpenter.sh/nodepool': 'general' } }, spec: { taints: [{ key: 'a' }] } };
const claim = { metadata: { name: 'general-ready' }, status: { nodeName: 'node-a', capacity: { cpu: '4' } } };

const body = (record: HostRecord | undefined): unknown => record?.record.body;
const Said = ({ children }: { readonly children: unknown }) => <output>{JSON.stringify(children)}</output>;

function View({ linked }: { readonly linked: LinkedV2 }) {
  const own = usePageObject({ fields: ['/metadata/name'] });
  const listed = listing(claims, { fields: ['/status/nodeName'] });
  const opened = useObject(linked.state === 'ready' ? linked.rows[0] : undefined);
  const row = listed.data[0];
  return (
    <>
      <Said>{[own.state.phase, own.state.freshness, body(own.data)]}</Said>
      <Said>{[listed.state.phase, listed.data.map(body)]}</Said>
      <Said>{[opened.state.phase, body(opened.data)]}</Said>
      {row?.target && <Link to={row.target}>Open</Link>}
    </>
  );
}

const said = (html: string): unknown[] => [...html.replaceAll('&quot;', '"').matchAll(/<output>(.*?)<\/output>/g)].map(([, text]) => JSON.parse(text!) as unknown);

describe('a view in the double', () => {
  it('is drawn with the page’s object, listed objects and a row’s, each holding what was asked for, and a link to a row', () => {
    const view = createViewDouble({ object: node, objects: [[claims, [claim]]], rows: [[claimRow, claim]], linked: [claimRow] });
    const html = renderToStaticMarkup(view.draw(<View linked={view.linked} />));

    expect(said(html)).toEqual([
      ['ready', 'live', { metadata: { name: 'node-a' } }],
      ['ready', [{ status: { nodeName: 'node-a' } }]],
      ['ready', claim],
    ]);
    expect(html).toContain('href="#k8s:karpenter.sh/nodeclaims//general-ready"');
    expect(view.reads).toEqual(['object', `objects ${claims.type}`, `row "general-ready" (${claims.type})`]);
  });

  it('draws again as the answers change: loading, then ready, then old data still shown', () => {
    const view = createViewDouble({ object: 'loading', objects: [[claims, 'loading']], linked: 'loading' });
    const screen = render(view.draw(<View linked={view.linked} />));
    expect(said(screen.container.innerHTML)).toEqual([['loading', 'stale', null], ['loading', []], ['idle', null]]);

    act(() => { view.answer({ object: { state: 'stale', data: node }, objects: [[claims, 'denied']], rows: [[claimRow, claim]], linked: [claimRow] }); });

    expect(said(screen.container.innerHTML)).toEqual([['ready', 'stale', { metadata: { name: 'node-a' } }], ['denied', []], ['ready', claim]]);
  });

  it('opens a listed row to its whole object, and cuts a list in an array and a member that is not there', () => {
    const view = createViewDouble({ objects: [[claims, [claim]]], object: node });
    function Listed() {
      const listed = listing(claims, { fields: [] });
      const whole = useObject(listed.data[0]);
      const cut = usePageObject({ fields: ['/spec/taints/0/key', '/spec/none'] });
      return <><Said>{body(whole.data)}</Said><Said>{body(cut.data)}</Said></>;
    }

    expect(said(renderToStaticMarkup(view.draw(<Listed />)))).toEqual([claim, { spec: { taints: [{ key: 'a' }] } }]);
  });

  it('throws for a read that the test did not describe, naming the type or the row', () => {
    const draw = (answers: Parameters<typeof createViewDouble>[0]) => () => {
      const view = createViewDouble(answers);
      renderToStaticMarkup(view.draw(<View linked={view.linked} />));
    };

    expect(draw({})).toThrow('createViewDouble: no object was described for the page: add object');
    expect(draw({ object: node })).toThrow(`no objects were described for ${claims.type}: add it to objects`);
    expect(draw({ object: node, objects: [[claims, []]], linked: [claimRow] })).toThrow(`no object was described for the row "general-ready" (${claims.type}): add it to rows`);
    expect(draw({ object: node, objects: [[claims, []]], rows: [[claimRow]], linked: [claimRow] })).toThrow(`no object was described for the row "general-ready" (${claims.type})`);
  });
});
