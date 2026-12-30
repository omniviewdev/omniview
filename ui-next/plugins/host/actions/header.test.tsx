import { MenuHost, PageHeader, type PageHeaderCommands } from '@omniviewdev/kit';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, expect, it, vi } from 'vitest';
import { installDialog } from '../../../shell/palette/testing';
import { ActionDialogs } from './ActionDialogs';
import { ActionHostContext } from './context';
import { ListActionHeader, useActionHeader } from './header';
import type { ActionHost } from './host';
import { createActionRunner } from './run';
import { createActionStore } from './store';
import type { ActionTargetV1 } from './types';

const native = vi.hoisted(() => ({
  callHostAction: vi.fn(),
  startResourceAction: vi.fn(),
  watchHostActionReadiness: vi.fn(),
  withHostActionConnectionReady: vi.fn(),
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  ...native,
}));

const popoverRule = document.createElement('style');
// The part that draws a dialog is loaded before the tests: what they time is the dialog, not the loading of the part.
beforeAll(async () => {
  await import('./ActionDialog');
});
beforeAll(() => {
  installDialog();
  // jsdom does not apply the browser's :popover-open display rule.
  popoverRule.textContent = '[popover][data-test-popover-open] { display: block !important; }';
  document.head.append(popoverRule);
});
afterAll(() => {
  popoverRule.remove();
});
afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

const target: ActionTargetV1 = {
  pluginID: 'fixture',
  route: { connection: 'work' },
  typeTarget: { provider: 'fixture', authority: 'realm', type: 'fixture/item', scope: [] },
};
const inspect: ActionDescriptor = {
  id: 'inspect',
  label: 'Inspect collection',
  description: '',
  icon: 'box',
  scope: 'type',
  streaming: false,
  effect: 'read',
};

function DetailHeaderView({
  target,
  capture,
}: Pick<Parameters<typeof ListActionHeader>[0], 'target' | 'capture'>) {
  return (
    <PageHeader title="Item" commands={useActionHeader(undefined, 'instance', target, capture)} />
  );
}

function setup(
  descriptor: ActionDescriptor,
  own?: PageHeaderCommands,
  initial = target,
  askAccess?: Parameters<typeof createActionStore>[3],
) {
  // What the window offers is of the page's target as it is now.
  let shown = initial;
  const store = createActionStore(async () => [descriptor], undefined, undefined, askAccess);
  const readItems = vi.spyOn(store, 'items');
  const runner = createActionRunner(store);
  const publications = new Set<() => void>();
  const host: ActionHost = {
    store,
    runner,
    snapshot: store.snapshot,
    current: store.current,
    active: () => store.items(shown),
    evidence: () => undefined,
    applyRecord: () => undefined,
    pin: () => () => true,
    stays: () => () => true,
    gone: () => false,
    markGone: () => undefined,
    subscribe(listener) {
      publications.add(listener);
      const unwatch = store.subscribe(listener);
      return () => {
        publications.delete(listener);
        unwatch();
      };
    },
  };
  const release = store.retain(initial);
  const capture = { live: true };
  const capturePage = () => () => capture.live;
  const draw = (target: ActionTargetV1) => (
    <MenuHost>
      <ActionHostContext.Provider value={host}>
        {target.reference === undefined ? (
          <ListActionHeader own={own} target={target} capture={capturePage}>
            {(commands) => <PageHeader title="Items" commands={commands} />}
          </ListActionHeader>
        ) : (
          <DetailHeaderView target={target} capture={capturePage} />
        )}
        <ActionDialogs runner={runner} />
      </ActionHostContext.Provider>
    </MenuHost>
  );
  const { rerender } = render(draw(initial));
  return {
    capture,
    release,
    readItems,
    publish() {
      for (const listener of publications) {
        listener();
      }
    },
    show(next: ActionTargetV1) {
      shown = next;
      rerender(draw(next));
    },
    dispose() {
      runner.dispose();
      store.dispose();
    },
  };
}

it('runs nothing of a released catalog from an open header, retaining the local session control', async () => {
  const openSession = vi.fn();
  const mounted = setup(inspect, {
    primary: { id: 'session', label: 'Open session', onSelect: openSession },
  });
  const session = screen.getByRole('button', { name: 'Open session' });
  const overflow = await screen.findByRole('button', { name: 'More actions for Items' });
  const reads = mounted.readItems.mock.calls.length;
  expect(reads).toBeGreaterThan(0);
  fireEvent.click(overflow);
  expect(screen.getByRole('menuitem', { name: 'Inspect collection' })).toBeVisible();
  expect(mounted.readItems).toHaveBeenCalledTimes(reads);

  act(mounted.release);
  // The open menu stays; what is chosen in it is no longer offered.
  fireEvent.click(screen.getByRole('menuitem', { name: 'Inspect collection' }));
  expect(native.callHostAction).not.toHaveBeenCalled();
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(screen.queryByRole('button', { name: 'More actions for Items' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Open session' })).toBe(session);
  fireEvent.click(session);
  expect(openSession).toHaveBeenCalledOnce();
  mounted.dispose();
});

it('refuses a form submission when the list evidence changes before the header redraws', async () => {
  const mounted = setup({
    ...inspect,
    presentation: { primary: true },
    paramsSchema: { type: 'object', properties: { mode: { type: 'string' } }, required: ['mode'] },
  });
  fireEvent.click(await screen.findByRole('button', { name: 'Inspect collection…' }));
  const form = within(await screen.findByRole('dialog', { name: 'Inspect collection' }));
  fireEvent.change(form.getByRole('textbox', { name: 'Mode' }), { target: { value: 'summary' } });

  mounted.capture.live = false;
  fireEvent.click(
    form.getByRole('button', { name: /^(Inspect collection|Tag item|Update item)$/ }),
  );
  // Nothing was sent, so nothing failed: the form stays with what was typed.
  expect(await form.findByRole('alert')).toHaveTextContent('This page changed.');
  expect(form.getByRole('textbox', { name: 'Mode' })).toHaveValue('summary');
  expect(screen.queryByRole('dialog', { name: / failed$/ })).toBeNull();
  expect(native.callHostAction).not.toHaveBeenCalled();

  mounted.capture.live = true;
  fireEvent.click(form.getByRole('button', { name: 'Open again' }));
  await waitFor(() => {
    expect(screen.queryByRole('button', { name: 'Open again' })).toBeNull();
    expect(screen.getByRole('dialog', { name: 'Inspect collection' })).toBeVisible();
  });
  const again = within(screen.getByRole('dialog', { name: 'Inspect collection' }));
  expect(again.getByRole('textbox', { name: 'Mode' })).toHaveValue('summary');
  fireEvent.click(
    again.getByRole('button', { name: /^(Inspect collection|Tag item|Update item)$/ }),
  );
  await waitFor(() => {
    expect(native.callHostAction).toHaveBeenCalledOnce();
  });
  act(mounted.dispose);
});

it('keeps the form of a detail page through many versions of its object, and says when the page no longer finds it', async () => {
  const reference = {
    address: {
      provider: 'fixture',
      authority: 'realm',
      type: 'fixture/item',
      scope: [],
      id: 'item',
    },
    incarnation: 'original',
  };
  const at = (sourceRevision: string): ActionTargetV1 => ({
    pluginID: target.pluginID,
    route: target.route,
    reference,
    record: {
      reference,
      body: null,
      representation: { id: 'main', revision: '1' },
      coverage: { kind: 'complete', paths: [] },
      sourceRevision,
    },
  });
  native.watchHostActionReadiness.mockReturnValue(() => undefined);
  native.withHostActionConnectionReady.mockImplementation(async (_plugin, _route, run) => run());
  native.callHostAction.mockResolvedValue({ kind: 'null' });
  const mounted = setup(
    {
      ...inspect,
      scope: 'instance',
      label: 'Tag item',
      presentation: { primary: true },
      paramsSchema: { type: 'object', properties: { tag: { type: 'string' } }, required: ['tag'] },
    },
    undefined,
    at('1'),
  );
  fireEvent.click(await screen.findByRole('button', { name: 'Tag item…' }));
  const form = within(await screen.findByRole('dialog', { name: /^Tag item/ }));
  fireEvent.change(form.getByRole('textbox', { name: 'Tag' }), { target: { value: 'kept' } });
  for (let version = 2; version < 6; version++) {
    mounted.show(at(String(version)));
  }

  expect(form.queryByRole('alert')).toBeNull();
  expect(form.getByRole('textbox', { name: 'Tag' })).toHaveValue('kept');
  await act(async () => {
    fireEvent.click(
      form.getByRole('button', { name: /^(Inspect collection|Tag item|Update item)$/ }),
    );
  });
  expect(native.callHostAction).toHaveBeenCalledOnce();
  expect(native.callHostAction.mock.calls[0]?.[0]).toMatchObject({
    request: { reference, input: { value: { tag: { value: 'kept' } } } },
  });
  act(mounted.dispose);
});

it('asks to open the action again when an object without an identity gets a new version, and sends nothing', async () => {
  const reference = {
    address: {
      provider: 'fixture',
      authority: 'realm',
      type: 'fixture/item',
      scope: [],
      id: 'item',
    },
  };
  const at = (sourceRevision: string): ActionTargetV1 => ({
    pluginID: target.pluginID,
    route: target.route,
    reference,
    record: {
      reference,
      body: null,
      representation: { id: 'main', revision: '1' },
      coverage: { kind: 'complete', paths: [] },
      sourceRevision,
    },
  });
  const mounted = setup(
    {
      ...inspect,
      scope: 'instance',
      label: 'Tag item',
      presentation: { primary: true },
      paramsSchema: { type: 'object', properties: { tag: { type: 'string' } } },
    },
    undefined,
    at('1'),
  );
  fireEvent.click(await screen.findByRole('button', { name: 'Tag item…' }));
  const form = within(await screen.findByRole('dialog', { name: /^Tag item/ }));
  mounted.show(at('2'));
  expect(form.getByRole('alert')).toHaveTextContent(
    'This resource changed and may have been replaced by another one with the same name. Close this form and open the action again.',
  );
  fireEvent.click(
    form.getByRole('button', { name: /^(Inspect collection|Tag item|Update item)$/ }),
  );
  expect(native.callHostAction).not.toHaveBeenCalled();
  act(mounted.dispose);
});

it.each(['publication', 'commit'] as const)(
  'cancels pending native consent when the page moves or shows a replacement, by %s',
  async (kind) => {
    const reference = {
      address: {
        provider: 'fixture',
        authority: 'realm',
        type: 'fixture/item',
        scope: [],
        id: 'item',
      },
      incarnation: 'original',
    };
    const record = {
      reference,
      body: null,
      representation: { id: 'main', revision: '1' },
      coverage: { kind: 'complete', paths: [] },
      sourceRevision: '1',
    } as const;
    const before: ActionTargetV1 = {
      pluginID: target.pluginID,
      route: target.route,
      reference,
      record,
    };
    const pending = Promise.withResolvers<never>();
    const cancel = vi.fn(() => {
      pending.reject(new Error('Native admission cancelled'));
    });
    native.watchHostActionReadiness.mockReturnValue(() => undefined);
    native.withHostActionConnectionReady.mockImplementation(async (_plugin, _route, run) => run());
    native.startResourceAction.mockReturnValue(Object.assign(pending.promise, { cancel }));

    const mounted = setup(
      {
        ...inspect,
        scope: 'instance',
        effect: 'write',
        presentation: { primary: true },
        label: 'Update item',
        confirmation: { title: 'Update item?', label: 'Update' },
      },
      undefined,
      before,
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Update item' }));
    // The wait shows on the pressed button, not in a dialog.
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByRole('button', { name: 'Update item' })).toHaveAttribute(
      'aria-busy',
      'true',
    );
    await waitFor(() => {
      expect(native.startResourceAction).toHaveBeenCalledOnce();
    });
    expect(cancel).not.toHaveBeenCalled();

    if (kind === 'publication') {
      mounted.capture.live = false;
      act(mounted.publish);
    } else {
      // A new version of the same object withdraws nothing.
      mounted.show({ ...before, record: { ...record, sourceRevision: '2' } });
      expect(cancel).not.toHaveBeenCalled();
      mounted.show({
        ...before,
        reference: { ...reference, incarnation: 'other' },
        record: { ...record, reference: { ...reference, incarnation: 'other' } },
      });
    }

    const failure = await screen.findByRole('dialog', { name: / failed$/ });
    expect(within(failure).getByRole('alert')).toHaveTextContent(
      kind === 'publication'
        ? 'The page, connection or selection changed, so the action was cancelled. Nothing was sent, unless you had just approved it: then check Activity.'
        : 'This resource was replaced by another one with the same name, so the action was cancelled. Nothing was sent, unless you had just approved it: then check Activity.',
    );
    expect(cancel).toHaveBeenCalledOnce();
    act(mounted.dispose);
  },
);

it('asks the provider of an action its header draws, and again for a new version, without which the action is never on', async () => {
  const object: ActionTargetV1 = {
    ...target,
    typeTarget: undefined,
    reference: {
      address: {
        provider: 'fixture',
        authority: 'realm',
        type: 'fixture/item',
        scope: [],
        id: 'one',
      },
      incarnation: 'birth',
    },
  };
  const asked = vi.fn(async () => [{ action: 'restart', state: 'allowed' as const }]);
  native.startResourceAction.mockReturnValue(
    Object.assign(new Promise<never>(() => undefined), { cancel: async () => undefined }),
  );
  native.withHostActionConnectionReady.mockImplementation(
    async (_plugin, _route, run: () => unknown) => run(),
  );
  native.watchHostActionReadiness.mockReturnValue(() => undefined);
  const page = setup(
    {
      ...inspect,
      id: 'restart',
      label: 'Restart',
      scope: 'instance',
      effect: 'write',
      availability: { reason: 'Not permitted.', provider: { operations: ['items:restart'] } },
    },
    undefined,
    object,
    asked,
  );
  const restart = async () => {
    fireEvent.click(await screen.findByRole('button', { name: 'More actions for Item' }));
    return screen.findByRole('menuitem', { name: 'Restart' });
  };

  const item = await restart();
  await waitFor(() => {
    expect(item.getAttribute('aria-disabled')).toBeNull();
  });
  expect(asked).toHaveBeenCalledOnce();
  fireEvent.keyDown(item, { key: 'Escape' });
  page.show({
    ...object,
    record: { reference: object.reference!, sourceRevision: '2' } satisfies Partial<
      NonNullable<ActionTargetV1['record']>
    > as never,
  });
  const newer = await restart();
  await waitFor(() => {
    expect(newer.getAttribute('aria-disabled')).toBeNull();
  });
  expect(asked).toHaveBeenCalledTimes(2);

  fireEvent.click(newer);

  await waitFor(() => {
    expect(native.startResourceAction).toHaveBeenCalledOnce();
  });
  page.dispose();
});
