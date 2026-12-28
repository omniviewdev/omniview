import {
  LinkProvider,
  PENDING_DELAY_MS,
  SLOW_PENDING_MS,
  type ResourceLinkHandler,
} from '@omniviewdev/kit';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import { QueryClient, QueryClientContext, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useContext, useEffect, useState } from 'react';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { PlacementReportContext } from '../../../page';
import { PanelProvider, useMaybePanel } from '../../../shell/panel/context';
import { useMaybeRenaming } from '../../../shell/panel/renaming';
import { staticPanel } from '../../../shell/panel/testing';
import type * as SharedModule from '../../loader/shared';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { ContributorLinksContext, ExtensionAuthorityContext } from './extensionAuthorityContext';
import { askId } from './extensionLinked';
import { evaluateExtensionFeature } from './extensionFeature';
import { ExtensionMenuNavigationContext } from './extensionMenuNavigation';
import { ExtensionView, REST_MS } from './ExtensionView';
import { loadExtensionBody, EXTENSION_DEADLINE_MS } from './extensionRoleLoader';

// Only the transport is replaced. Admission, projection, linking, React hooks and kit all use production code.
const native = vi.hoisted(() => ({ read: vi.fn(), linkReact: vi.fn() }));
vi.mock('@omniviewdev/runtime/api', async (load) => {
  const api = await load<typeof RuntimeApi>();
  return { ...api, PluginManager: { ...api.PluginManager, ReadExtensionAsset: native.read } };
});
vi.mock('../../loader/shared', async (importOriginal) => {
  const real = await importOriginal<typeof SharedModule>();
  return {
    ...real,
    SHARED_V1: {
      ...real.SHARED_V1,
      react: async () => {
        native.linkReact();
        return real.SHARED_V1.react();
      },
    },
  };
});

const code = `System.register(['react','react/jsx-runtime','react/compiler-runtime','@omniviewdev/kit'], (function (publish) {
  'use strict'; var useState, jsx, Link;
  return { setters: [function(m){useState=m.useState;},function(m){jsx=m.jsx;},function(){},function(m){Link=m.Link;}],
    execute: function() {
      publish({ panel: Panel, sibling: Sibling });
      function Panel(props) {
        const [count, setCount] = useState(0);
        return jsx('article', {children: [
          jsx('button', {onClick: () => setCount(count + 1), children: 'Count ' + count}, 'count'),
          jsx('p', {children: [Object.keys(props).join(','), JSON.stringify(props.input), Object.getPrototypeOf(props.input) === null, Object.isFrozen(props.input)].join('|')}, 'props'),
          jsx(Link, {to: {page: 'another-page'}, children: 'View link'}, 'link')
        ]});
      }
      function Sibling() { return jsx('p', {children: 'Sibling Body'}); }
    }
  };
}));`;

const names = ['panel', 'sibling'];
const point = 'workspace/sidebar';
const protocol = { kind: 'view', protocol: 'workspace/panel@1', fields: {} } as const;
function pointSource(placement: 'sidebar' | 'detail-tab'): ExtensionSource {
  return {
    id: 'workspace',
    generation: 'owner-1',
    ordinaryReady: true,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'workspace',
      points: [
        {
          ...protocol,
          id: 'sidebar',
          label: 'Tools',
          placement,
          contract: { package: '@test/points', version: '1.0.0', export: 'sidebar' },
        },
      ],
      offers: [],
      bindings: [],
    }),
  };
}

const peer: ExtensionSource = {
  id: 'peer',
  generation: 'peer-1',
  ordinaryReady: false,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'peer',
    points: [],
    offers: names.map((id) => ({ ...protocol, id, label: 'Panel', requests: [] })),
    bindings: names.map((offer) => ({ offer, target: point })),
  }),
};

function cancellable<T>(
  promise: Promise<T>,
): PromiseLike<T> & { readonly cancel: () => Promise<void> } {
  return Object.assign(promise, {
    cancel: vi.fn(async () => {
      /* A native reply can race or ignore cancellation. */
    }),
  });
}

async function host(kind: 'sidebar' | 'detail-tab' = 'sidebar') {
  const owner = pointSource(kind);
  const authority = new ExtensionAuthority();
  await authority.replaceSources([owner, peer]);
  const placement = authority.setPlacement(
    {},
    {
      owner: owner.id,
      point,
      placement: kind,
      ready: true,
      visible: true,
      ...(kind === 'detail-tab' ? { scopeKey: 'object-incarnation' } : {}),
      subject: 'private-subject',
      connection: 'private-connection',
      visit: {},
      context: { private: 'private-owner-field' },
    },
  )!;
  const binding = (id: string) => authority.point(point).find((row) => row.declaration.id === id);
  const back = vi.fn();
  const ownerLinks = {
    hrefOf: vi.fn(() => '#/workspace/private?connection=private-connection'),
    onOpen: vi.fn(),
  };
  const frame = (id = 'panel', visit = 1) => (
    <ExtensionAuthorityContext.Provider value={authority}>
      <LinkProvider handler={ownerLinks}>
        <ExtensionView
          key={visit}
          surface="sidebar"
          placement={placement}
          binding={binding(id)}
          onBack={back}
        />
      </LinkProvider>
    </ExtensionAuthorityContext.Provider>
  );
  return { authority, owner, placement, binding, frame, back, ownerLinks };
}

const recordOf = (authority: ExtensionAuthority, offer: string) =>
  authority.diagnostics.getSnapshot().records.get(`${point}|peer/${offer}`);

afterAll(() => vi.unstubAllGlobals());
beforeEach(() => {
  native.read.mockReset().mockImplementation(() => cancellable(Promise.resolve(code)));
  native.linkReact.mockClear();
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe('selected owner sidebar Body', () => {
  it('starts only with a live binding, reads only the views role of the loaded generation, and mounts just the named component with frozen empty input', async () => {
    const h = await host();
    const page = render(h.frame('absent'));
    expect(native.read).not.toHaveBeenCalled();
    expect(native.linkReact).not.toHaveBeenCalled();
    page.rerender(h.frame()); // The cold foreground visit now has its first admitted binding.
    const button = await screen.findByRole('button', { name: 'Count 0' });
    expect(native.read.mock.calls).toEqual([['peer', peer.generation, 'views']]);
    expect(screen.getByText('input|{}|true|true')).toBeVisible();
    expect(screen.queryByText('Sibling Body')).toBeNull();
    fireEvent.click(button);
    expect(button).toHaveTextContent('Count 1');
    const link = screen.getByRole('link', { name: 'View link' });
    expect(link.getAttribute('href')).toBe('#');
    fireEvent.click(link);
    fireEvent(link, new MouseEvent('auxclick', { bubbles: true, button: 1 }));
    expect(h.ownerLinks.hrefOf).not.toHaveBeenCalled();
    expect(h.ownerLinks.onOpen).not.toHaveBeenCalled();
    page.rerender(h.frame('sibling', 2));
    expect(await screen.findByText('Sibling Body')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Count 1' })).toBeNull();
    expect(native.read).toHaveBeenCalledTimes(1);
    expect(native.linkReact).toHaveBeenCalledTimes(1);
  });

  it('does not inherit the owner’s panel, rename controls, authority or menu navigation, and reads the window’s query client', async () => {
    const h = await host();
    function ScopeProbe() {
      const capabilities = [
        useContext(QueryClientContext),
        useMaybePanel(),
        useMaybeRenaming(),
        useContext(ExtensionAuthorityContext),
        useContext(ExtensionMenuNavigationContext),
      ];
      return <p>{capabilities.map((value) => (value ? 'present' : 'absent')).join(',')}</p>;
    }

    // A trusted test export calls a probe with references to private host contexts the real role cannot import.
    vi.stubGlobal('__scopeProbe', ScopeProbe);
    native.read.mockReturnValueOnce(
      cancellable(
        Promise.resolve(
          'System.register([],function(ex){return {execute:function(){ex({panel:__scopeProbe,sibling:__scopeProbe});}};});',
        ),
      ),
    );
    const menu = {
      canOpenSidebar: () => false,
      openSidebar: () => false,
      canOpenOwnView: () => false,
      openOwnView: () => false,
      canOpenDetail: () => false,
      openDetail: () => false,
      onDetailReady: () => undefined,
      openPage: () => false,
      openOwnPage: () => undefined,
      viewsAt: () => () => undefined,
    };
    render(
      <QueryClientProvider client={new QueryClient()}>
        <PanelProvider panel={staticPanel()}>
          <ExtensionAuthorityContext.Provider value={h.authority}>
            <ExtensionMenuNavigationContext.Provider value={menu}>
              <ScopeProbe />
              {h.frame()}
            </ExtensionMenuNavigationContext.Provider>
          </ExtensionAuthorityContext.Provider>
        </PanelProvider>
      </QueryClientProvider>,
    );
    expect(screen.getByText('present,present,present,present,present')).toBeVisible();
    expect(await screen.findByText('present,absent,absent,absent,absent')).toBeVisible();
  });

  it('passes a detail Body only its projected input and, only when requested, an unavailable read for an unproven root', async () => {
    const a = new ExtensionAuthority();
    const proto = {
      kind: 'view',
      protocol: 'workspace/object@1',
      fields: { name: 'string', denied: 'number' },
    };
    const target = 'workspace/object';
    const owner = {
      ...pointSource('detail-tab'),
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: 'workspace',
        offers: [],
        bindings: [],
        points: [
          {
            ...proto,
            id: 'object',
            label: 'Object',
            placement: 'detail-tab',
            contract: { package: '@test/points', version: '1.0.0', export: 'object' },
          },
        ],
      }),
    };
    const ids = ['plain', 'requesting'];
    const source = {
      ...peer,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: peer.id,
        points: [],
        offers: ids.map((id) => ({
          ...proto,
          id,
          label: 'Object information',
          requests: ['name'],
          ...(id === 'requesting' ? { linked: { kinds: ['widgets'] } } : {}),
        })),
        bindings: ids.map((offer) => ({ offer, target })),
      }),
    };
    await a.replaceSources([owner, source]);
    const holder = {};
    const outlet = {
      owner: owner.id,
      point: target,
      placement: 'detail-tab' as const,
      visit: {},
      visible: true,
      ready: true,
      scopeKey: 'not-a-root',
      subject: 'private-subject',
      connection: 'private-connection',
      context: {
        name: 'Allowed',
        get denied() {
          throw Error('denied');
        },
      },
    };
    const placement = a.setPlacement(holder, outlet)!;
    const panel = (index: number) => (
      <ExtensionAuthorityContext.Provider value={a}>
        <ExtensionView key={index} placement={placement} binding={a.eligible(placement)[index]} />
      </ExtensionAuthorityContext.Provider>
    );
    native.read.mockReturnValueOnce(
      cancellable(
        Promise.resolve(`System.register(['react/jsx-runtime'],function(ex){var jsx;return{
      setters:[function(m){jsx=m.jsx;}],execute:function(){ex({plain:Panel,requesting:Panel});function Panel(props){return jsx('p',{children:JSON.stringify(props)});}}
    };});`),
      ),
    );
    const page = render(panel(0));
    expect(await screen.findByText('{"input":{"name":"Allowed"}}')).toBeVisible();
    page.rerender(panel(1));
    expect(
      await screen.findByText('{"input":{"name":"Allowed"},"linked":{"state":"loading"}}'),
    ).toBeVisible();
    act(() => {
      a.setPlacement(holder, { ...outlet, context: { name: 'Changed' } });
    });
    expect(screen.queryByText(/Allowed/)).toBeNull();
    expect(
      await screen.findByText('{"input":{"name":"Changed"},"linked":{"state":"loading"}}'),
    ).toBeVisible();
    expect(native.read).toHaveBeenCalledOnce();
    act(() => {
      a.dispose();
    });
    expect(screen.queryByText(/Changed/)).toBeNull();
  });

  it('opens a row of its linked resources by the handle it was given, through the window, and nothing it was not given', async () => {
    const a = new ExtensionAuthority();
    const proto = { kind: 'view', protocol: 'workspace/object@1', fields: {} };
    const target = 'workspace/object';
    const owner = {
      ...pointSource('detail-tab'),
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: 'workspace',
        offers: [],
        bindings: [],
        points: [
          {
            ...proto,
            id: 'object',
            label: 'Object',
            placement: 'detail-tab',
            contract: { package: '@test/points', version: '1.0.0', export: 'object' },
          },
        ],
      }),
    };
    const source = {
      ...peer,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: peer.id,
        points: [],
        offers: [
          { ...proto, id: 'rows', label: 'Rows', requests: [], linked: { kinds: ['widgets'] } },
          {
            ...proto,
            id: 'other',
            label: 'Other rows',
            requests: [],
            linked: { kinds: ['gadgets'] },
          },
        ],
        bindings: [
          { offer: 'rows', target },
          { offer: 'other', target },
        ],
      }),
    };
    await a.replaceSources([owner, source]);
    const visit = {};
    const placement = a.setPlacement(
      {},
      {
        owner: owner.id,
        point: target,
        placement: 'detail-tab' as const,
        visit,
        visible: true,
        ready: true,
        scopeKey: 'object-incarnation',
        subject: 'private-subject',
        connection: 'private-connection',
        context: {},
      },
    )!;
    // The row is memoised, as a contributor's own list may be: nothing but the host's links draws it again.
    native.read.mockReturnValueOnce(
      cancellable(
        Promise.resolve(`System.register(['react','react/jsx-runtime','@omniviewdev/kit'],function(ex){var memo,jsx,Link;return{
      setters:[function(m){memo=m.memo;},function(m){jsx=m.jsx;},function(m){Link=m.Link;}],execute:function(){
        var Row=memo(function Row(p){return jsx('li',{children:jsx(Link,{to:{linked:p.handle},children:p.name})});});
        ex({rows:Rows,other:Rows});function Rows(props){
          const rows=props.linked.state==='ready'?props.linked.rows:[{handle:'h1',displayName:'second'}];
          return jsx('ul',{children:rows.concat([{handle:'made-up',displayName:'invented'},{handle:'g1',displayName:'gadget'}]).map(function(row){return jsx(Row,{handle:row.handle,name:row.displayName},row.handle);})});
      }}};});`),
      ),
    );
    const second = {
      plugin: 'peer',
      connection: 'north',
      reference: { address: { provider: 'peer', type: 'widgets', scope: [], id: 'second' } },
    };
    // A row of a type that the page's plugin lends: its address is the owner's.
    const lent = {
      plugin: 'workspace',
      connection: 'west',
      reference: { address: { provider: 'acme', type: 'items', scope: [], id: 'lent' } },
    };
    const unshown = {
      plugin: 'other',
      connection: 'north',
      reference: { address: { provider: 'other', type: 'widgets', scope: [], id: 'w1' } },
    };
    // No test makes a trusted event: what takes a press for a person's is the test's here, and the kit's own check where the host gives none.
    const person = vi.fn(() => true);
    const links = {
      hrefOf: vi.fn<ResourceLinkHandler['hrefOf']>(({ plugin, connection }) =>
        plugin === 'other' ? undefined : `#/${plugin}/item?connection=${connection}`,
      ),
      onOpen: vi.fn<ResourceLinkHandler['onOpen']>(),
      trusts: person,
    };
    render(
      <ContributorLinksContext value={links}>
        <ExtensionAuthorityContext.Provider value={a}>
          <ExtensionView
            placement={placement}
            binding={a.eligible(placement).find((one) => one.declaration.id === 'rows')}
          />
        </ExtensionAuthorityContext.Provider>
      </ContributorLinksContext>,
    );
    expect(await screen.findByText('invented')).toBeVisible();
    const row = (handle: string, displayName: string) => ({
      relationship: 'uses',
      sense: 'outgoing' as const,
      plugin: 'peer',
      type: 'widgets',
      connectionLabel: 'West',
      name: displayName,
      displayName,
      handle,
    });
    const asked = (
      kind: string,
      rows: Array<ReturnType<typeof row>>,
      targets: Map<string, typeof second>,
    ) =>
      [
        askId([kind], undefined, false),
        {
          linked: 'yes' as const,
          rows,
          targets,
          truncated: false,
          coverage: {
            partial: false,
            unobserved: [],
            unobservedTotal: 0,
            historyStart: '',
            beforeHistoryStart: false,
            skipped: [],
          },
          refused: undefined,
        },
      ] as const;
    // The contributor was told both, by one read; each of its offers opens the rows of its own.
    const answer = {
      state: 'ready' as const,
      asks: new Map([
        asked(
          'widgets',
          [row('h1', 'second'), row('h2', 'w1'), row('h3', 'lent one')],
          new Map([
            ['h1', second],
            ['h2', unshown],
            ['h3', lent],
          ]),
        ),
        asked('gadgets', [row('g1', 'gadget')], new Map([['g1', second]])),
      ]),
    };
    act(() => {
      a.setLinked(visit, 'peer', 'peer-1', answer);
    });

    // The rows can be on screen before their view listens for the answer: it is then read as the view begins to listen.
    const link = await screen.findByRole('link', { name: 'second' });
    expect(link).toHaveAttribute('href', '#/peer/item?connection=north');
    // The page of another plugin's resource is opened by the press, and the view's document holds no address of it.
    const foreign = screen.getByRole('link', { name: 'lent one' });
    expect(foreign).toHaveAttribute('href', '#');
    fireEvent.click(foreign);
    expect(links.onOpen).toHaveBeenLastCalledWith(
      lent,
      expect.objectContaining({ type: 'click', button: 0 }),
    );
    links.onOpen.mockClear();
    fireEvent.click(link);
    expect(links.onOpen).toHaveBeenCalledWith(
      second,
      expect.objectContaining({ type: 'click', button: 0 }),
    );
    expect(screen.getAllByRole('link')).toHaveLength(2);
    expect(screen.getAllByRole('img')).toHaveLength(1);
    expect(screen.getByRole('img', { name: 'Link: No page shows it.' })).toBeVisible();
    expect(screen.getByText('invented')).toBeVisible();
    expect(screen.getByText('gadget')).toBeVisible();

    // A press that is no person's opens nothing.
    person.mockReturnValueOnce(false);
    fireEvent.click(link);
    expect(links.onOpen).toHaveBeenCalledOnce();

    // A press opens what the handle names when it is pressed, not when the link was drawn.
    const read = vi.spyOn(a, 'linkedOf').mockReturnValue(undefined);
    fireEvent.click(link);
    expect(links.onOpen).toHaveBeenCalledOnce();
    read.mockRestore();

    // Rows that are taken back are links no more, memoised or not.
    act(() => {
      a.clearLinked(visit);
    });
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('keeps a committed detail Body, its local state and focus when another surface selects information', async () => {
    const h = await host('detail-tab');
    const menu = { kind: 'menu', protocol: 'terminal-owner/actions@1', fields: {} };
    const target = 'terminal-owner/menu';
    const owner: ExtensionSource = {
      ...h.owner,
      id: 'terminal-owner',
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: 'terminal-owner',
        points: [
          {
            ...menu,
            id: 'menu',
            label: 'Actions',
            placement: 'context-menu',
            contract: { package: '@test/menu', version: '1.0.0', export: 'menu' },
          },
        ],
        offers: [],
        bindings: [],
      }),
    };
    const actor: ExtensionSource = {
      ...peer,
      id: 'actor',
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: 'actor',
        points: [],
        offers: [
          { ...menu, id: 'info', label: 'Information', requests: [], action: { kind: 'info' } },
        ],
        bindings: [{ offer: 'info', target }],
      }),
    };
    await h.authority.replaceSources([h.owner, peer, owner, actor]);
    render(
      <ExtensionAuthorityContext.Provider value={h.authority}>
        <ExtensionView placement={h.placement} binding={h.binding('panel')} />
      </ExtensionAuthorityContext.Provider>,
    );
    const button = await screen.findByRole('button', { name: 'Count 0' });
    fireEvent.click(button);
    button.focus();
    const opening = h.authority.setPlacement(
      {},
      {
        owner: owner.id,
        point: target,
        placement: 'context-menu',
        context: {},
        subject: 'session',
        scopeKey: 'other-instance',
        visit: {},
        ready: true,
        visible: true,
      },
    )!;
    const choice = h.authority.beginDemand(opening, h.authority.eligible(opening)[0])!;
    native.read.mockReturnValueOnce(
      cancellable(
        Promise.resolve(
          "System.register([],function(ex){return {execute:function(){ex('info',()=>({text:'Information'}));}};});",
        ),
      ),
    );
    await expect(evaluateExtensionFeature(h.authority, choice)).resolves.toEqual({
      text: 'Information',
    });
    h.authority.endPlacement(opening);
    expect(screen.getByRole('button', { name: 'Count 1' })).toBe(button);
    expect(button).toHaveFocus();
    act(() => {
      h.authority.endPlacement(h.placement);
    });
    expect(screen.queryByRole('button', { name: 'Count 1' })).toBeNull();
  });

  it('withdraws even before new frame props, restores focus locally, and cannot replay after reload without Retry or a fresh visit', async () => {
    const h = await host();
    const page = render(h.frame());
    const button = await screen.findByRole('button', { name: 'Count 0' });
    fireEvent.click(button);
    button.focus();
    act(() => {
      h.authority.retireSource('peer');
    });
    expect(screen.queryByRole('button', { name: 'Count 1' })).toBeNull();
    expect(screen.getByRole('region', { name: 'Extension view' })).toHaveFocus();
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    await act(async () => {
      await h.authority.replaceSources([h.owner, peer]);
    });
    page.rerender(h.frame());
    expect(screen.queryByText('input|{}|true|true')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(h.back).toHaveBeenCalledOnce();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('button', { name: 'Count 0' })).toBeVisible();
    // Remove and readmit the same generation. Its old code cannot be reused across a source lifetime gap.
    act(() => {
      h.authority.retireSource('peer');
    });
    await act(async () => h.authority.replaceSources([h.owner, peer]));
    page.rerender(h.frame());
    expect(screen.queryByRole('button', { name: 'Count 0' })).toBeNull();
    page.rerender(h.frame('panel', 2));
    expect(await screen.findByRole('button', { name: 'Count 0' })).toBeVisible();
    // Initial visit, Retry after the first reload, and the fresh visit after the second reload each read and link anew.
    expect(native.read).toHaveBeenCalledTimes(3);
    expect(native.linkReact).toHaveBeenCalledTimes(3);
  });

  it('never runs the code of a replaced load for the new binding', async () => {
    const h = await host();
    native.read.mockImplementation((_id: string, generation: string) =>
      cancellable(
        Promise.resolve(generation === 'peer-2' ? code.replace("'Count '", "'Replaced '") : code),
      ),
    );
    const page = render(h.frame());
    await screen.findByRole('button', { name: 'Count 0' });
    expect(native.read.mock.calls).toEqual([['peer', 'peer-1', 'views']]);
    await act(async () => {
      await h.authority.replaceSources([h.owner, { ...peer, generation: 'peer-2' }]);
    });
    expect(screen.queryByRole('button', { name: 'Count 0' })).toBeNull();
    page.rerender(h.frame('panel', 2));
    expect(await screen.findByRole('button', { name: 'Replaced 0' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Count 0' })).toBeNull();
    expect(native.read.mock.calls).toEqual([
      ['peer', 'peer-1', 'views'],
      ['peer', 'peer-2', 'views'],
    ]);
    expect(native.linkReact).toHaveBeenCalledTimes(2);
  });

  it('retires a mounted view whose source was rebuilt while its code was being read', async () => {
    const started = Promise.withResolvers<void>();
    const late = Promise.withResolvers<string>();
    const request = cancellable(late.promise);
    const executed = vi.fn();
    vi.stubGlobal('__executed', executed);
    native.read.mockImplementationOnce(() => {
      started.resolve();
      return request;
    });
    const h = await host();
    const begin = vi.spyOn(h.authority, 'beginDemand');
    render(h.frame());
    await started.promise;
    const demand = begin.mock.results[0].value;
    expect(demand.signal.aborted).toBe(false);
    await act(async () => {
      await h.authority.replaceSources([h.owner, { ...peer, generation: 'peer-2' }]);
    });
    expect(demand.signal.aborted).toBe(true);
    await act(async () => {
      late.resolve(
        '__executed("top");System.register([],function(ex){__executed("declare");return {execute:function(){__executed("execute");ex({panel:function(){return null;},sibling:function(){return null;}});}};});',
      );
    });
    expect(executed).not.toHaveBeenCalled();
    expect(native.linkReact).not.toHaveBeenCalled();
    expect(request.cancel).toHaveBeenCalledOnce();
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(screen.queryByRole('group', { name: 'View content' })).toBeNull();
  });

  it.each(['success', 'failure'])(
    'fences a late native %s across withdrawal, reload and fresh Retry',
    async (outcome) => {
      const started = Promise.withResolvers<void>();
      const late = Promise.withResolvers<string>();
      const request = cancellable(late.promise);
      native.read.mockImplementationOnce(() => {
        started.resolve();
        return request;
      });
      const h = await host();
      const page = render(h.frame());
      await started.promise;
      act(() => {
        h.authority.retireSource('peer');
      });
      await act(async () => {
        await h.authority.replaceSources([h.owner, peer]);
      });
      page.rerender(h.frame());
      expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible();
      expect(native.linkReact).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      const button = await screen.findByRole('button', { name: 'Count 0' });
      fireEvent.click(button);
      await act(async () => {
        if (outcome === 'success') {
          late.resolve(code);
        } else {
          late.reject({
            get message() {
              throw new Error('must not inspect');
            },
          });
        }
      });
      expect(request.cancel).toHaveBeenCalledOnce();
      expect(native.linkReact).toHaveBeenCalledOnce();
      expect(button).toHaveTextContent('Count 1');
      expect(screen.queryByText('View unavailable', { selector: 'strong' })).toBeNull();
      expect(native.read).toHaveBeenCalledTimes(2);
    },
  );

  it('announces only a slow foreground demand and replaces its busy region with Retry at the deadline', async () => {
    const h = await host();
    const started = Promise.withResolvers<void>();
    const bytes = Promise.withResolvers<string>();
    native.read.mockImplementationOnce(() => {
      started.resolve();
      return cancellable(bytes.promise);
    });
    vi.useFakeTimers();
    render(h.frame());
    await started.promise;
    const status = screen.getByRole('status');
    expect(status).toBeEmptyDOMElement();
    expect(screen.getByRole('group', { name: 'View content' })).toHaveAttribute(
      'aria-busy',
      'true',
    );
    // The words wait for the kit's pending delay (250 ms) and its slow mark (1 s), the same two as every other indicator.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(PENDING_DELAY_MS - 1);
    });
    expect(status).toBeEmptyDOMElement();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    expect(status).toHaveTextContent('Loading view…');
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SLOW_PENDING_MS - PENDING_DELAY_MS - 1);
    });
    expect(status).toHaveTextContent('Loading view…');
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    expect(status).toHaveTextContent('Still loading view…');
    await act(async () => {
      await vi.advanceTimersByTimeAsync(EXTENSION_DEADLINE_MS - 1000);
    });
    // The wait is over: the one thing said now is that the view is not there.
    expect(screen.getByRole('status')).toHaveTextContent('View unavailable');
    expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible();
    bytes.resolve(code);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(native.linkReact).not.toHaveBeenCalled();
  });

  it('shares the initial deadline between the native read and a suspended first Body commit', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const h = await host();
    const started = Promise.withResolvers<void>();
    const bytes = Promise.withResolvers<string>();
    const suspended = Promise.withResolvers<void>();
    const suspension: unknown = suspended.promise;
    const Body = vi.fn(() => {
      throw suspension;
    });
    vi.stubGlobal('__suspendedBody', Body);
    native.read.mockImplementationOnce(() => {
      started.resolve();
      return cancellable(bytes.promise);
    });
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
    render(h.frame());
    await started.promise;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(EXTENSION_DEADLINE_MS - 1000);
      bytes.resolve(
        'System.register([],function(ex){return {execute:function(){ex({panel:__suspendedBody,sibling:__suspendedBody});}};});',
      );
    });
    expect(Body).toHaveBeenCalled();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible();
    expect(recordOf(h.authority, 'panel')?.failure?.sentence).toBe(
      'peer › Panel failed in workspace: It did not finish rendering within 5 s.',
    );
    await act(async () => {
      suspended.resolve();
    });
    expect(screen.queryByRole('group', { name: 'View content' })).toBeNull();
  });

  it('times a first render from the arrival of the Body’s code to its first commit, and says one over 50 ms is slow', async () => {
    const h = await host();
    const Body = vi.fn(() => {
      vi.advanceTimersByTime(80); // The Body's own work, on the fake clock.
      return null;
    });
    vi.stubGlobal('__slowBody', Body);
    native.read.mockImplementationOnce(() =>
      cancellable(
        Promise.resolve(
          'System.register([],function(ex){return {execute:function(){ex({panel:__slowBody,sibling:__slowBody});}};});',
        ),
      ),
    );
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
    render(h.frame());
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(Body).toHaveBeenCalled();
    expect(recordOf(h.authority, 'panel')).toMatchObject({
      timings: { render: 80 },
      slow: {
        stage: 'render',
        ms: 80,
        sentence: 'peer › Panel took 80 ms to render in workspace.',
      },
    });
  });

  it('does not count the wait of a Body for its data as render time: the render ends at the first commit, which is the commit of the wait', async () => {
    const h = await host();
    const suspended = Promise.withResolvers<void>();
    let settled = false;
    const Body = vi.fn(() => {
      if (!settled) {
        throw suspended.promise as unknown;
      }

      return null;
    });
    vi.stubGlobal('__waitingBody', Body);
    native.read.mockImplementationOnce(() =>
      cancellable(
        Promise.resolve(
          'System.register([],function(ex){return {execute:function(){ex({panel:__waitingBody,sibling:__waitingBody});}};});',
        ),
      ),
    );
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
    render(h.frame());
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(Body).toHaveBeenCalled();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(400);
      settled = true;
      suspended.resolve();
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(recordOf(h.authority, 'panel')).toMatchObject({ timings: { render: 0 } });
    expect(recordOf(h.authority, 'panel')?.slow).toBeUndefined();
  });

  it('contains a peer render fault even when a listener of the records throws: the owner’s page is never replaced', async () => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    native.read.mockReturnValueOnce(
      cancellable(
        Promise.resolve(
          code.replace(
            'const [count, setCount]',
            "throw new Error('private diagnostics'); const [count, setCount]",
          ),
        ),
      ),
    );
    const h = await host();
    h.authority.diagnostics.subscribe(() => {
      throw new Error('listener bug');
    });
    render(h.frame(), { onCaughtError: vi.fn() }); // An error that escaped the boundary would be rethrown by the render of the test.
    expect(await screen.findByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(report).toHaveBeenCalledWith(
      '[extensions] a listener of the extensions threw',
      expect.objectContaining({ message: 'listener bug' }),
    );
  });

  it('records a hidden location without reading code; keeps hidden Body state and never wakes an already withdrawn visit', async () => {
    let hidden = true;
    vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden);
    const h = await host();
    const page = render(h.frame());
    expect(native.read).not.toHaveBeenCalled();
    const visibility = (next: boolean) => {
      hidden = next;
      document.dispatchEvent(new Event('visibilitychange'));
    };

    act(() => {
      visibility(false);
    });
    const button = await screen.findByRole('button', { name: 'Count 0' });
    fireEvent.click(button);
    act(() => {
      visibility(true);
    });
    expect(button).not.toBeVisible();
    act(() => {
      visibility(false);
    });
    await vi.waitFor(() => expect(button).toBeVisible());
    expect(button).toHaveTextContent('Count 1');
    act(() => {
      h.authority.retireSource('peer');
    });
    act(() => {
      visibility(true);
    });
    await act(async () => {
      await h.authority.replaceSources([h.owner, peer]);
    });
    page.rerender(h.frame());
    act(() => {
      visibility(false);
    });
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(screen.queryByText(/^Count/)).toBeNull();
  });

  describe('while nobody sees it', () => {
    let hidden = false;
    const see = (next: boolean) => {
      hidden = !next;
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
    };

    const running = { ticks: 0, effects: 0 };

    /** A page with a choice, typed text, a scroller and a timer of its own, as a contributor's has. */
    function Page({ input }: { readonly input: { readonly name?: string } }) {
      const [tab, setTab] = useState('Overview');
      const [text, setText] = useState('');
      useEffect(() => {
        running.effects++;
        const timer = setInterval(() => running.ticks++, 1);
        return () => {
          running.effects--;
          clearInterval(timer);
        };
      }, []);
      return (
        <article>
          <button
            type="button"
            onClick={() => {
              setTab('Claims');
            }}
          >
            Claims
          </button>
          <p>
            Shown {tab} {input.name}
          </p>
          <input
            aria-label="Search"
            value={text}
            onChange={(event) => {
              setText(event.target.value);
            }}
          />
          <div data-testid="scroller" />
        </article>
      );
    }

    beforeEach(() => {
      hidden = false;
      running.ticks = 0;
      running.effects = 0;
      vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden);
      vi.stubGlobal('__page', Page);
      native.read.mockImplementation(() =>
        cancellable(
          Promise.resolve(
            'System.register([],function(ex){return {execute:function(){ex({panel:__page,sibling:__page});}};});',
          ),
        ),
      );
    });

    const later = async () => new Promise((resolve) => setTimeout(resolve, 20));

    it('keeps what it drew, chose, typed and scrolled, with its timers at rest and no demand, and comes back as it was', async () => {
      const h = await host();
      const ended = vi.spyOn(h.authority, 'endDemand');
      render(h.frame());
      const claims = await screen.findByRole('button', { name: 'Claims' });
      fireEvent.click(claims);
      const search = screen.getByRole<HTMLInputElement>('textbox', { name: 'Search' });
      fireEvent.change(search, { target: { value: 'ml' } });
      act(() => {
        search.focus();
      });
      const scroller = screen.getByTestId('scroller');
      // jsdom lays nothing out: the offset is a plain value, which the loss of the layout takes away.
      Object.defineProperty(scroller, 'scrollTop', {
        configurable: true,
        writable: true,
        value: 120,
      });
      fireEvent.scroll(scroller);

      see(false);
      scroller.scrollTop = 0;
      search.blur();
      expect(ended).toHaveBeenCalledOnce();
      expect(search).not.toBeVisible();
      expect(search.isConnected).toBe(true);
      expect(running.effects).toBe(0);
      const ticks = running.ticks;
      await act(later);
      expect(running.ticks).toBe(ticks);

      see(true);
      await vi.waitFor(() => expect(search).toBeVisible());
      expect(screen.getByRole('textbox', { name: 'Search' })).toBe(search);
      expect(search.value).toBe('ml');
      expect(screen.getByText(/Shown Claims/)).toBeVisible();
      expect(scroller.scrollTop).toBe(120);
      expect(document.activeElement).toBe(search);
      expect(running.effects).toBe(1);
      expect(native.read).toHaveBeenCalledOnce();
    });

    it('keeps, past the while, a view that only what is around it has scrolled', async () => {
      const h = await host();
      render(<div data-testid="around">{h.frame()}</div>);
      const claims = await screen.findByRole('button', { name: 'Claims' });
      Object.defineProperty(screen.getByTestId('around'), 'scrollTop', {
        configurable: true,
        writable: true,
        value: 511,
      });
      vi.useFakeTimers();
      see(false);
      act(() => {
        vi.advanceTimersByTime(REST_MS * 2);
      });
      expect(claims.isConnected).toBe(true);
    });

    it('does not come in again: what enters is at its end when the view is seen again, and what has no end goes on', async () => {
      const h = await host();
      render(h.frame());
      await screen.findByRole('button', { name: 'Claims' });
      const animation = (endTime: number) => ({
        effect: { getComputedTiming: () => ({ endTime }) },
        finish: vi.fn(),
      });
      const [enters, spins] = [animation(200), animation(Number.POSITIVE_INFINITY)];
      see(false);
      vi.spyOn(Element.prototype, 'getAnimations').mockReturnValue([
        enters,
        spins,
      ] as unknown as Animation[]);
      see(true);
      await vi.waitFor(() => {
        expect(enters.finish).toHaveBeenCalled();
      });
      expect(spins.finish).not.toHaveBeenCalled();
    });

    it('is on screen in the turn that shows the window, with no frame of nothing before it', async () => {
      const h = await host();
      render(h.frame());
      const claims = await screen.findByRole('button', { name: 'Claims' });
      see(false);
      hidden = false;
      // Outside `act`: what a frame drawn right after the event would show.
      document.dispatchEvent(new Event('visibilitychange'));
      expect(claims).toBeVisible();
    });

    it('draws anew where its connection was lost meanwhile', async () => {
      const h = await host();
      let lost = 0;
      render(
        <ExtensionAuthorityContext.Provider value={h.authority}>
          <ExtensionView
            surface="sidebar"
            placement={h.placement}
            binding={h.binding('panel')}
            lost={() => lost}
          />
        </ExtensionAuthorityContext.Provider>,
      );
      const claims = await screen.findByRole('button', { name: 'Claims' });
      fireEvent.click(claims);
      see(false);
      lost++;
      see(true);
      expect(await screen.findByText(/Shown Overview/)).toBeVisible();
      expect(claims.isConnected).toBe(false);
    });

    it('drops, after a while, a view that nobody touched, and keeps one that was touched', async () => {
      const h = await host();
      render(h.frame());
      const untouched = await screen.findByRole('button', { name: 'Claims' });
      // A page that scrolls itself is not one that somebody touched.
      fireEvent.scroll(screen.getByTestId('scroller'));
      vi.useFakeTimers();
      see(false);
      act(() => {
        vi.advanceTimersByTime(REST_MS - 1);
      });
      expect(untouched.isConnected).toBe(true);
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(untouched.isConnected).toBe(false);
      vi.useRealTimers();
      see(true);
      const fresh = await screen.findByRole('button', { name: 'Claims' });
      fireEvent.pointerDown(fresh);
      vi.useFakeTimers();
      see(false);
      act(() => {
        vi.advanceTimersByTime(REST_MS * 3);
      });
      expect(fresh.isConnected).toBe(true);
    });

    it('lets go of what it drew for a source that went meanwhile', async () => {
      const h = await host();
      const page = render(h.frame());
      const claims = await screen.findByRole('button', { name: 'Claims' });
      fireEvent.click(claims);
      see(false);
      act(() => {
        h.authority.retireSource('peer');
      });
      page.rerender(h.frame());
      expect(claims.isConnected).toBe(false);
      await act(async () => h.authority.replaceSources([h.owner, peer]));
      page.rerender(h.frame());
      see(true);
      expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
      expect(screen.queryByRole('button', { name: 'Claims' })).toBeNull();
    });

    it('runs the build that replaced it while it was on its way and out of sight, from the beginning', async () => {
      const h = await host();
      const frame = (pending?: string) => (
        <ExtensionAuthorityContext.Provider value={h.authority}>
          <ExtensionView
            surface="sidebar"
            placement={h.placement}
            binding={pending === undefined ? h.binding('panel') : undefined}
            pending={pending === undefined ? undefined : <p>{pending}</p>}
          />
        </ExtensionAuthorityContext.Provider>
      );
      const page = render(frame());
      const claims = await screen.findByRole('button', { name: 'Claims' });
      fireEvent.click(claims);
      see(false);
      await act(async () =>
        h.authority.replaceSources([h.owner, { ...peer, generation: 'peer-2' }]),
      );
      page.rerender(frame('On its way'));
      expect(screen.getByText('On its way')).toBeInTheDocument();
      see(true);
      // Nothing is judged while it is on its way: what rested is still there, out of sight.
      expect(claims.isConnected).toBe(true);
      expect(claims).not.toBeVisible();
      page.rerender(frame());
      expect(await screen.findByText(/Shown Overview/)).toBeVisible();
      expect(claims.isConnected).toBe(false);
    });

    it('draws anew where what it is told changed meanwhile', async () => {
      const a = new ExtensionAuthority();
      const proto = { kind: 'view', protocol: 'workspace/object@1', fields: { name: 'string' } };
      const target = 'workspace/object';
      const owner = {
        ...pointSource('detail-tab'),
        manifest: JSON.stringify({
          schemaVersion: 2,
          id: 'workspace',
          offers: [],
          bindings: [],
          points: [
            {
              ...proto,
              id: 'object',
              label: 'Object',
              placement: 'detail-tab',
              contract: { package: '@test/points', version: '1.0.0', export: 'object' },
            },
          ],
        }),
      };
      const source = {
        ...peer,
        manifest: JSON.stringify({
          schemaVersion: 2,
          id: peer.id,
          points: [],
          offers: [{ ...proto, id: 'panel', label: 'Panel', requests: ['name'] }],
          bindings: [{ offer: 'panel', target }],
        }),
      };
      await a.replaceSources([owner, source]);
      native.read.mockImplementation(() =>
        cancellable(
          Promise.resolve(
            'System.register([],function(ex){return {execute:function(){ex({panel:__page});}};});',
          ),
        ),
      );
      const holder = {};
      const outlet = {
        owner: owner.id,
        point: target,
        placement: 'detail-tab' as const,
        visit: {},
        visible: true,
        ready: true,
        scopeKey: 'object',
        subject: 'private-subject',
        connection: 'private-connection',
        context: { name: 'First' },
      };
      const placement = a.setPlacement(holder, outlet)!;
      render(
        <ExtensionAuthorityContext.Provider value={a}>
          <ExtensionView placement={placement} binding={a.eligible(placement)[0]} />
        </ExtensionAuthorityContext.Provider>,
      );
      fireEvent.click(await screen.findByRole('button', { name: 'Claims' }));
      see(false);
      act(() => {
        a.setPlacement(holder, { ...outlet, context: { name: 'Second' } });
      });
      see(true);
      expect(await screen.findByText('Shown Overview Second')).toBeVisible();
      expect(screen.queryByText(/First/)).toBeNull();
    });
  });

  it('contains a peer render fault, names the contributor where the view was and in the records, and retries only on selection', async () => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    native.read.mockReturnValueOnce(
      cancellable(
        Promise.resolve(
          code.replace(
            'const [count, setCount]',
            "throw new Error('private diagnostics'); const [count, setCount]",
          ),
        ),
      ),
    );
    const h = await host();
    const caught = vi.fn();
    const counted = vi.fn();
    render(
      <PlacementReportContext.Provider value={counted}>
        {h.frame()}
      </PlacementReportContext.Provider>,
      { onCaughtError: caught },
    );
    const sentence = 'peer › Panel failed in workspace: private diagnostics';
    expect(await screen.findByText(sentence)).toBeVisible();
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(caught).toHaveBeenCalledOnce();
    // The window's telemetry record names the plugin whose view threw.
    expect(counted).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ message: 'private diagnostics' }),
      expect.anything(),
      'peer',
    );
    expect(recordOf(h.authority, 'panel')?.failure).toMatchObject({ stage: 'render', sentence });
    expect(report).toHaveBeenCalledWith(
      '[extensions] peer/panel at workspace/sidebar',
      expect.objectContaining({ message: 'private diagnostics' }),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText(sentence)).toBeVisible();
    expect(caught).toHaveBeenCalledTimes(2);
    expect(native.read).toHaveBeenCalledOnce();
  });

  it('draws the general advice, not a failure, for a view that is withdrawn and not failed', async () => {
    const h = await host();
    render(h.frame());
    await screen.findByRole('button', { name: 'Count 0' });
    act(() => {
      h.authority.retireSource('peer');
    });
    expect(await screen.findByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(
      screen.getByText(
        'Choose another item in the sidebar or try again when this view is available.',
      ),
    ).toBeVisible();
    expect(h.authority.diagnostics.getSnapshot().records.size).toBe(0);
  });
});

describe('verified view role linker', () => {
  it('shares an in-flight role across a foreground handoff; retiring the first demand cannot cancel the second', async () => {
    const started = Promise.withResolvers<void>();
    const bytes = Promise.withResolvers<string>();
    const request = cancellable(bytes.promise);
    native.read.mockImplementationOnce(() => {
      started.resolve();
      return request;
    });
    const h = await host();
    const first = h.authority.beginDemand(h.placement, h.binding('panel')!)!;
    const denied = expect(loadExtensionBody(h.authority, first, 'sidebar')).rejects.toThrow(
      'Extension unavailable',
    );
    await started.promise;
    const second = h.authority.beginDemand(h.placement, h.binding('sibling')!)!;
    const loaded = loadExtensionBody(h.authority, second, 'sidebar');
    bytes.resolve(code);
    await denied;
    expect((await loaded).name).toBe('Sibling');
    expect(request.cancel).not.toHaveBeenCalled();
    expect(native.read).toHaveBeenCalledOnce();
    expect(native.linkReact).toHaveBeenCalledOnce();
    expect(h.authority.current(first)).toBe(false);
  });

  it('refuses even a current view demand from the wrong physical outlet; the detail surface can mount that same demand', async () => {
    const h = await host('detail-tab');
    const demand = h.authority.beginDemand(h.placement, h.binding('panel')!)!;
    expect(h.authority.current(demand)).toBe(true);
    await expect(loadExtensionBody(h.authority, demand, 'sidebar')).rejects.toThrow(
      'Extension unavailable',
    );
    expect(native.read).not.toHaveBeenCalled();
    expect((await loadExtensionBody(h.authority, demand, 'detail-tab')).name).toBe('Panel');
  });

  it.each([
    'react-dom',
    'react/jsx-dev-runtime',
    '@omniviewdev/runtime/api',
    './chunk.js',
    'https://invalid.example/chunk',
  ])('refuses %s before linking even React', async (name) => {
    native.read.mockReturnValueOnce(
      cancellable(Promise.resolve(code.replace('react/compiler-runtime', name))),
    );
    const h = await host();
    const demand = h.authority.beginDemand(h.placement, h.binding('panel')!)!;
    await expect(loadExtensionBody(h.authority, demand, 'sidebar')).rejects.toThrow(
      'Extension unavailable',
    );
    expect(native.linkReact).not.toHaveBeenCalled();
  });

  it.each([
    ['named register', code.replace('System.register([', "System.register('name', [")],
    ['duplicate dependency', code.replace('react/compiler-runtime', 'react')],
    ['surplus register', code + code],
    ['no register', 'void 0'],
    ['surplus export', code.replace('sibling: Sibling', 'sibling: Sibling, extra: Sibling')],
    ['missing sibling', code.replace(', sibling: Sibling', '')],
    ['nonfunction', code.replace('panel: Panel', 'panel: 1')],
  ])('refuses %s locally without choosing a different export', async (_variant, bytes) => {
    native.read.mockReturnValueOnce(cancellable(Promise.resolve(bytes)));
    const h = await host();
    const demand = h.authority.beginDemand(h.placement, h.binding('panel')!)!;
    await expect(loadExtensionBody(h.authority, demand, 'sidebar')).rejects.toThrow(
      'Extension unavailable',
    );
  });

  it('quarantines an expired native read until it settles; neither its old caller nor a Retry can publish its late bytes', async () => {
    const h = await host();
    const started = Promise.withResolvers<void>();
    const bytes = Promise.withResolvers<string>();
    const request = cancellable(bytes.promise);
    native.read.mockImplementationOnce(() => {
      started.resolve();
      return request;
    });
    vi.useFakeTimers();
    const select = async () =>
      loadExtensionBody(
        h.authority,
        h.authority.beginDemand(h.placement, h.binding('panel')!)!,
        'sidebar',
      );
    const expired = expect(select()).rejects.toThrow('Extension unavailable');
    await started.promise;
    await vi.advanceTimersByTimeAsync(EXTENSION_DEADLINE_MS);
    await expired;
    expect(recordOf(h.authority, 'panel')?.failure).toMatchObject({
      stage: 'load',
      sentence: 'peer › Panel failed in workspace: Its views module did not load within 5 s.',
    });
    await expect(select()).rejects.toThrow('Extension unavailable');
    expect(native.read).toHaveBeenCalledOnce();
    expect(request.cancel).toHaveBeenCalledOnce();
    bytes.resolve(code);
    await vi.advanceTimersByTimeAsync(0);
    expect(native.linkReact).not.toHaveBeenCalled();
    expect((await select()).name).toBe('Panel');
    expect(native.read).toHaveBeenCalledTimes(2);
  });

  it.each([
    [
      'a native read that fails',
      () => cancellable(Promise.reject(new Error('transport'))),
      'Its views module could not be read.',
    ],
    [
      'a module whose top level throws',
      () => cancellable(Promise.resolve("throw new Error('top level boom');")),
      'Its views module threw while loading: top level boom',
    ],
    [
      'a module that is no registration',
      () => cancellable(Promise.resolve('void 0')),
      'Its views module is not valid.',
    ],
    [
      'a module that does not export every offer',
      () => cancellable(Promise.resolve(code.replace(', sibling: Sibling', ''))),
      'Its module does not export sibling.',
    ],
  ])(
    'says that %s is the contributor’s failure to load, and attributes it to its offer',
    async (_what, read, said) => {
      vi.spyOn(console, 'error').mockImplementation(() => undefined);
      native.read.mockImplementationOnce(read);
      const h = await host();
      const demand = h.authority.beginDemand(h.placement, h.binding('panel')!)!;
      await expect(loadExtensionBody(h.authority, demand, 'sidebar')).rejects.toThrow(
        'Extension unavailable',
      );
      expect(recordOf(h.authority, 'panel')?.failure).toMatchObject({
        stage: 'load',
        sentence: `peer › Panel failed in workspace: ${said}`,
      });
    },
  );

  it('says nothing of a load that was withdrawn while it waited, however its read ends', async () => {
    const started = Promise.withResolvers<void>();
    const bytes = Promise.withResolvers<string>();
    native.read.mockImplementationOnce(() => {
      started.resolve();
      return cancellable(bytes.promise);
    });
    const h = await host();
    vi.useFakeTimers();
    const demand = h.authority.beginDemand(h.placement, h.binding('panel')!)!;
    const waiting = expect(loadExtensionBody(h.authority, demand, 'sidebar')).rejects.toThrow(
      'Extension unavailable',
    );
    await started.promise;
    h.authority.endDemand(demand);
    await waiting;
    bytes.reject(new Error('cancelled'));
    await vi.advanceTimersByTimeAsync(0);
    expect(h.authority.diagnostics.getSnapshot().records.size).toBe(0);
  });

  it('times a load that read code, and says a load over a second is slow', async () => {
    native.read.mockImplementationOnce(() => {
      const { promise, resolve } = Promise.withResolvers<string>();
      setTimeout(() => {
        resolve(code);
      }, 1500);
      return cancellable(promise);
    });
    const h = await host();
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'performance'] });
    const loaded = loadExtensionBody(
      h.authority,
      h.authority.beginDemand(h.placement, h.binding('panel')!)!,
      'sidebar',
    );
    await vi.advanceTimersByTimeAsync(1500);
    await loaded;
    expect(recordOf(h.authority, 'panel')).toMatchObject({
      timings: { load: 1500 },
      slow: {
        stage: 'load',
        ms: 1500,
        sentence: 'peer › Panel took 1,500 ms to load in workspace.',
      },
    });
  });

  it('ends the load failure of a binding when its role later loads for a sibling and the binding is served from the code that read left', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    native.read.mockImplementationOnce(() => cancellable(Promise.reject(new Error('transport'))));
    const h = await host();
    const demand = (id: string) => h.authority.beginDemand(h.placement, h.binding(id)!)!;
    await expect(loadExtensionBody(h.authority, demand('panel'), 'sidebar')).rejects.toThrow(
      'Extension unavailable',
    );
    expect(recordOf(h.authority, 'panel')?.failure).toMatchObject({ stage: 'load' });
    expect((await loadExtensionBody(h.authority, demand('sibling'), 'sidebar')).name).toBe(
      'Sibling',
    );
    expect(native.read).toHaveBeenCalledTimes(2);
    expect((await loadExtensionBody(h.authority, demand('panel'), 'sidebar')).name).toBe('Panel');
    expect(native.read).toHaveBeenCalledTimes(2);
    expect(recordOf(h.authority, 'panel')?.failure).toBeUndefined();
  });
});
