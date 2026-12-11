import { MenuHost } from '@omniviewdev/kit';
import type * as runtime from '@omniviewdev/runtime/runtime';
import type { ResourceReference } from '@omniviewdev/runtime/ui/v1';
import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useSyncExternalStore } from 'react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { installPopover, teardown } from '../../shell/notices/testing';
import type { DetailPageV1 } from '../contract/v1';
import { acme } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { pluginSource, unusedVerbs } from './homeTesting';
import { PluginHost } from './PluginHost';
import type { HostRoute } from './route';
import { ResourceEvidenceContext, type EvidenceRequest, type EvidenceResult, type EvidenceRow, type EvidenceWindow } from './resourceEvidence';
import { resourceEvidenceService } from './resourceEvidenceService';

const eventListeners = vi.hoisted(() => new Map<string, Set<(event: { readonly data: unknown }) => void>>());
vi.mock('@omniviewdev/runtime/runtime', async original => {
  const actual = await original<typeof runtime>();
  return { ...actual, Events: { ...actual.Events, On: (name: string, notify: (event: { readonly data: unknown }) => void) => {
    const listeners = eventListeners.get(name) ?? new Set([notify]);
    listeners.add(notify);
    eventListeners.set(name, listeners);
    return () => {
      listeners.delete(notify); 
    };
  } } };
});

const route: HostRoute = { plugin: 'acme', page: 'widget', connection: 'north', params: { name: 'wheel' } };
const original: ResourceReference = {
  address: { provider: 'acme', authority: 'workshop', type: 'widget', scope: [{ dimension: 'bay', value: 'two' }], id: 'wheel' },
  incarnation: 'first',
};
const row: EvidenceRow = { key: 'event-1', time: '2026-12-10T10:00:00Z', action: 'Inspect wheel', stage: 'Attempt', outcome: 'unknown', match: 'address' };
const overview = { kind: 'overview', sections: [] } as const;
const refresh = async () => undefined;
const noShells: readonly never[] = [];

function mount(watch?: EvidenceWindow['watch']) {
  const requests: Array<{ readonly request: EvidenceRequest; readonly answer: (result: EvidenceResult) => void; readonly cancel: () => Promise<void> }> = [];
  const close = vi.fn<EvidenceWindow['close']>();
  const invalidations = new Set<() => void>();
  const reader: EvidenceWindow = {
    // eslint-disable-next-line @typescript-eslint/promise-function-async -- Keep the cancellation method on the returned promise, as Wails does.
    read(request) {
      const reply = Promise.withResolvers<EvidenceResult>();
      const cancel = vi.fn(async () => undefined);
      requests.push({ request, answer: reply.resolve, cancel });
      return Object.assign(reply.promise, { cancel });
    },
    close,
    watch: watch ?? ((_subject, _token, invalidate) => {
      invalidations.add(invalidate);
      return () => {
        invalidations.delete(invalidate); 
      };
    }),
  };
  const refs = new Set<() => void>();
  let reference = original;
  const subscribe = (notify: () => void) => {
    refs.add(notify);
    return () => {
      refs.delete(notify); 
    };
  };

  const page: DetailPageV1 = {
    kind: 'detail', definition: { kind: 'Widget', tile: { icon: 'box' }, identity: { name: 'name' }, tabs: [{ id: 'overview', label: 'Overview' }] },
    usePage() {
      return {
        resourceReference: useSyncExternalStore(subscribe, () => reference),
        source: { state: { kind: 'ready' }, refreshing: false, refresh, view: { tabs: { overview } } },
      };
    },
  };
  const connections: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [{ connection: { id: 'north', name: 'North workshop' }, readiness: 'CONNECTED' }] }),
    start: async () => ({ status: 'CONNECTED' }), onStatus: () => () => undefined, onSync: () => () => undefined,
    rename: async () => undefined,
  };
  const contribution = acme({ pages: { ...acme().pages, widget: page } });
  const plugins = pluginSource([{ phase: 'ready', id: 'acme', name: 'Acme', contribution, generation: 'workshop' }]);
  const user = userEvent.setup();
  render(<MenuHost><ResourceEvidenceContext.Provider value={reader}>
    <PluginHost plugins={plugins} inventory="ready" link={route} connections={connections} onRetry={vi.fn()} onRetryInventory={vi.fn()}
      terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }} />
  </ResourceEvidenceContext.Provider></MenuHost>);
  return {
    requests, close, user,
    invalidate: () => {
      act(() => {
        invalidations.forEach(fn => {
          fn(); 
        }); 
      }); 
    },
    replace: () => {
      act(() => {
        reference = { ...original, incarnation: 'replacement' };
        refs.forEach(fn => {
          fn(); 
        });
      }); 
    },
  };
}

const evidenceTab = async () => screen.findByRole('tab', { name: 'Evidence' });
const readButton = () => screen.getByRole('button', { name: 'Read evidence' });

beforeEach(() => {
  installPopover();
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(400);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(900);
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
});
afterEach(() => {
  eventListeners.clear();
  teardown();
  vi.restoreAllMocks();
});

it('waits for a deliberate, bounded resource read and separates unknown coverage, outcome and match', async () => {
  const { requests, user } = mount();
  await evidenceTab();
  expect(requests).toEqual([]);
  screen.getByRole('tab', { name: 'Overview' }).focus();
  await user.keyboard('{ArrowRight}');
  expect(await evidenceTab()).toHaveAttribute('aria-selected', 'true');
  expect(requests).toEqual([]);
  readButton().focus();
  await user.keyboard('{Enter}');
  expect(screen.getByRole('tabpanel', { name: 'Evidence' })).toHaveTextContent('Reading evidence…');

  const [{ request, answer }] = requests;
  expect(request).toMatchObject({ pluginID: 'acme', connectionID: 'north', reference: original, limit: 25 });
  expect(request.cursor).toBeUndefined();
  expect(Date.parse(request.to) - Date.parse(request.from)).toBe(3_600_000);
  await act(async () => {
    answer({ state: 'ok', rows: [row], coverage: 'unknown', continuity: 'unverified' }); 
  });
  expect(await screen.findByText('Coverage unknown')).toBeVisible();
  expect(screen.getByText('Continuity unverified')).toBeVisible();
  expect(screen.getByRole('cell', { name: 'Same address only' })).toBeVisible();
  expect(screen.getByRole('cell', { name: 'Outcome unknown' })).toBeVisible();
  const inspect = screen.getByRole('button', { name: 'Inspect audit record: Inspect wheel, 2026-12-10 10:00:00 UTC' });
  inspect.focus();
  await user.keyboard('{Enter}');
  expect(inspect).toHaveAttribute('aria-pressed', 'true');
  expect(screen.getByRole('heading', { name: 'Evidence receipt' })).toBeVisible();
  expect(screen.getByText('A logged request does not prove a change to the resource.')).toBeVisible();
});

it('drops results and continuation after a scope change and rejects late results after replacement', async () => {
  const { requests, close, user, invalidate, replace } = mount();
  await user.click(await evidenceTab());
  await user.click(readButton());
  await act(async () => {
    requests[0].answer({ state: 'ok', rows: [row], cursor: 'visible-page' }); 
  });
  expect(await screen.findByText(row.action)).toBeVisible();
  invalidate();
  expect(screen.queryByText(row.action)).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Read next page' })).not.toBeInTheDocument();
  expect(close).toHaveBeenCalledWith('acme', 'north', requests[0].request.clientToken);

  await user.click(readButton());
  const retired = requests[1];
  replace();
  expect(retired.cancel).toHaveBeenCalledOnce();
  await act(async () => {
    retired.answer({ state: 'ok', rows: [row], cursor: 'late-page' }); 
  });
  expect(screen.queryByText(row.action)).not.toBeInTheDocument();
  expect(close.mock.calls.filter(([, , token]) => token === retired.request.clientToken)).toHaveLength(2);
  await user.click(readButton());
  expect(requests.at(-1)?.request.reference.incarnation).toBe('replacement');
});

it('continues only on request, then forgets the page when leaving Evidence', async () => {
  const { requests, close, user } = mount();
  await user.click(await evidenceTab());
  await user.click(readButton());
  await act(async () => {
    requests[0].answer({ state: 'ok', rows: [row], cursor: 'continue-here' }); 
  });
  expect(requests).toHaveLength(1);
  await user.click(screen.getByRole('button', { name: 'Read next page' }));
  expect(requests[1].request).toEqual({ ...requests[0].request, cursor: 'continue-here' });
  expect(screen.queryByText(row.action)).not.toBeInTheDocument();
  const later = { ...row, key: 'event-2', action: 'Check wheel' };
  await act(async () => {
    requests[1].answer({ state: 'ok', rows: [later], cursor: 'after-next' }); 
  });
  expect(await screen.findByText(later.action)).toBeVisible();
  await user.click(screen.getByRole('tab', { name: 'Overview' }));
  expect(close).toHaveBeenCalledWith('acme', 'north', requests[0].request.clientToken);
  await user.click(await evidenceTab());
  expect(screen.queryByText(later.action)).not.toBeInTheDocument();
  expect(requests).toHaveLength(2);
});

it('never turns a denied or unobserved read into a certified zero', async () => {
  const { requests, user } = mount();
  await user.click(await evidenceTab());
  await user.click(readButton());
  await act(async () => {
    requests[0].answer({ state: 'denied' }); 
  });
  expect(await screen.findByText('Evidence access not granted')).toBeVisible();
  expect(screen.getByText('Coverage unknown')).toBeVisible();
  expect(screen.queryByText(/no evidence matched/i)).not.toBeInTheDocument();

  await user.click(readButton());
  await act(async () => {
    requests[1].answer({ state: 'ok', coverage: 'partial' }); 
  });
  expect(await screen.findByText('Coverage partial')).toBeVisible();
  expect(screen.getByText('No records returned. Activity may still have occurred.')).toBeVisible();
});

it('keeps visible records on unrelated settings edits and discards them when their own plugin settings change', async () => {
  const { requests, user } = mount(resourceEvidenceService.watch);
  await user.click(await evidenceTab());
  await user.click(readButton());
  await act(async () => {
    requests[0].answer({ state: 'ok', rows: [row] }); 
  });
  expect(await screen.findByText(row.action)).toBeVisible();
  const listeners = eventListeners.get('settings/changed');
  act(() => {
    for (const notify of listeners ?? []) {
      notify({ data: { kind: 'host' } });
      notify({ data: { kind: 'connection', pluginId: 'elsewhere' } });
    }
  });
  expect(screen.getByText(row.action)).toBeVisible();
  act(() => {
    for (const notify of listeners ?? []) {
      notify({ data: { kind: 'connection', pluginId: 'acme' } });
    } 
  });
  expect(screen.queryByText(row.action)).not.toBeInTheDocument();
});
