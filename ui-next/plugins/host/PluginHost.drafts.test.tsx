import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { heldDrafts } from '../../shell/core/drafts';
import { dropDrafts } from '../../shell/core/keptDrafts';
import { installDialog } from '../../shell/palette/testing';
import { clearBundle } from '../loader/importBundle';
import { PluginHost } from './PluginHost';
import { PluginStore, productionDeps } from '../loader/pluginStore';

// What a plugin keeps of a person's typing (`useDraft`), on a page of a bundle that the REAL loader links and the REAL plugin store holds: only the fetch of the bundle is replaced.

const DEV = 'http://127.0.0.1:5173';

const BUNDLE = `System.register(["react", "react/jsx-runtime", "@omniviewdev/runtime/ui/v2"], function (publish) {
  var React, runtime, rt;
  return { setters: [function (m) { React = m; }, function (m) { runtime = m; }, function (m) { rt = m; }], execute: function () {
    var jsx = runtime.jsx, jsxs = runtime.jsxs;
    function Page(props) {
      var chart = props.context.route.params.chart || 'a';
      var name = rt.useDraft('New widget', '');
      if (name[0] === 'oops') { throw new Error('the page cannot draw it'); }
      var shown = React.useState(true);
      return jsxs('div', { children: [
        shown[0] ? jsx('input', { 'aria-label': 'Name', value: name[0], onChange: function (event) { name[1](event.target.value); } }) : null,
        jsx('button', { type: 'button', onClick: function () { name[1]('x'.repeat(1048576)); }, children: 'Paste a book' }),
        jsx('button', { type: 'button', onClick: name[2], children: 'Clear' }),
        jsx('button', { type: 'button', onClick: function () { props.context.openPage({ page: 'form', params: { step: '2' } }); }, children: 'Open at step 2' }),
        jsx('button', { type: 'button', onClick: function () { props.context.setParams(Object.assign({}, props.context.route.params, { step: '2' })); }, children: 'Narrow' }),
        jsx('button', { type: 'button', onClick: function () { props.context.setParams(Object.assign({}, props.context.route.params, { step: '3' }), { history: 'push' }); }, children: 'Next step' }),
        jsx('h2', { children: 'step ' + (props.context.route.params.step || '1') }),
        jsx('button', { type: 'button', onClick: function () { props.context.openPage({ page: 'form', params: chart === 'a' ? { chart: 'b' } : {} }); }, children: 'Other chart' }),
        jsx('h1', { children: 'chart ' + chart }),
        jsx('button', { type: 'button', onClick: function () { props.context.openPage({ page: 'other' }); }, children: 'Leave' })
      ] });
    }
    function Other(props) {
      return jsx('button', { type: 'button', onClick: function () { props.context.openPage({ page: 'form' }); }, children: 'Return' });
    }
    publish('contributionV1', { plugin: { name: 'Acme', accent: 'blue' }, rail: true, sidebar: { label: 'Acme navigation', title: 'Acme', nodes: [] }, home: 'form',
      pages: { form: { kind: 'custom', scope: 'plugin', title: 'Form', icon: 'box', Body: Page }, other: { kind: 'custom', scope: 'plugin', title: 'Other', icon: 'box', Body: Other } } });
  } };
});`;

installDialog();

beforeEach(() => {
  // The bundle and nothing else: what the window asks of its host besides is not there.
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: unknown) =>
      String(url).endsWith('assets/entry.js')
        ? new Response(BUNDLE, {
            status: 200,
            headers: { 'content-type': 'application/javascript' },
          })
        : new Response('', { status: 404 }),
    ),
  );
});
afterEach(() => {
  cleanup();
  dropDrafts(() => true);
  clearBundle('acme');
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

async function mount({ dev = false } = {}) {
  const store = new PluginStore({
    ...productionDeps,
    // As the store's own: the loader is imported before it is asked, so that the clearing of the load before comes first.
    importBundle: async (id, linked, signal) => {
      const loader = await import('../loader/importBundle');
      return linked
        ? loader.importDevBundle(id, DEV, undefined, signal)
        : loader.importBundle(id, undefined, signal);
    },
    log: vi.fn(),
  });
  await store.load({ id: 'acme', name: 'Acme plugin', dev });
  const view = render(
    <PluginHost
      plugins={store}
      inventory="ready"
      link={{ plugin: 'acme', page: 'form', connection: undefined, params: {} }}
      onRetry={vi.fn()}
      onRetryInventory={vi.fn()}
    />,
  );
  const user = userEvent.setup();
  await screen.findByRole('textbox', { name: 'Name' });
  return { store, user, view };
}

const field = () => screen.getByRole<HTMLInputElement>('textbox', { name: 'Name' });
const press = async (user: ReturnType<typeof userEvent.setup>, name: string) =>
  user.click(screen.getByRole('button', { name }));
const question = () => screen.queryByRole('dialog', { name: 'Discard unsaved changes?' });
const marked = () => screen.queryByRole('tab', { name: /unsaved changes/ });

describe('a draft that the window keeps', () => {
  it('stays with its tab, which is marked: what is opened from it opens beside it, and nothing is asked', async () => {
    const { user } = await mount();
    await user.type(field(), 'north');
    await press(user, 'Leave');
    expect(question()).toBeNull();
    await screen.findByRole('button', { name: 'Return' });
    expect(marked()).not.toBeNull();
    expect(heldDrafts()).toMatchObject([
      { plugin: 'acme', title: expect.stringContaining('New widget'), kept: true },
    ]);

    expect(screen.getAllByRole('tab')).toHaveLength(2);
    await user.click(screen.getAllByRole('tab')[0]);
    expect(await screen.findByRole('textbox', { name: 'Name' })).toHaveValue('north');
  });

  it('is of the same place after the page changed its own parameters, and back again', async () => {
    const { user } = await mount();
    await user.type(field(), 'north');
    await press(user, 'Narrow');
    await screen.findByRole('heading', { name: 'step 2' });
    expect(field()).toHaveValue('north');
    await press(user, 'Next step');
    await screen.findByRole('heading', { name: 'step 3' });
    expect(field()).toHaveValue('north');
    await user.click(screen.getByRole('button', { name: 'Back' }));
    await screen.findByRole('heading', { name: 'step 2' });
    expect(field()).toHaveValue('north');
    expect(heldDrafts()).toHaveLength(1);
  });

  it('is of the visit: a later visit that moves itself to the same parameters takes nothing of an earlier one', async () => {
    const { user } = await mount();
    const at = async (step: string, chart: string) => {
      await screen.findByRole('heading', { name: `step ${step}` });
      await screen.findByRole('heading', { name: `chart ${chart}` });
    };

    await press(user, 'Open at step 2');
    await at('2', 'a');
    await user.type(field(), 'first');
    await press(user, 'Other chart');
    await at('1', 'b');
    await press(user, 'Other chart');
    await at('1', 'a');
    await user.type(field(), 'second');
    await press(user, 'Narrow');
    await at('2', 'a');
    expect(field()).toHaveValue('second');
    await user.click(screen.getAllByRole('tab')[0]);
    await at('2', 'a');
    expect(field()).toHaveValue('first');
  });

  it('offers to discard what was typed where the page that draws it fails, and only there', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { user } = await mount();
    await user.type(field(), 'north');
    await press(user, 'Other chart');
    await screen.findByRole('heading', { name: 'chart b' });
    await user.type(field(), 'oops');
    expect(await screen.findByText('This page failed to display.')).toBeInTheDocument();
    await press(user, 'Discard what was typed');
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('textbox', { name: 'Name' })).toHaveValue('');
    expect(heldDrafts()).toHaveLength(1);
  });

  it('is of its place: another object of the page has its own', async () => {
    const { user } = await mount();
    await user.type(field(), 'north');
    await press(user, 'Other chart');
    await screen.findByRole('heading', { name: 'chart b' });
    expect(field()).toHaveValue('');
    await user.click(screen.getAllByRole('tab')[0]);
    await screen.findByRole('heading', { name: 'chart a' });
    expect(field()).toHaveValue('north');
  });

  it('is let go when it is cleared or emptied, and the mark with it', async () => {
    const { user } = await mount();
    await user.type(field(), 'north');
    await press(user, 'Clear');
    expect(field()).toHaveValue('');
    expect(marked()).toBeNull();
    expect(heldDrafts()).toEqual([]);

    await user.type(field(), 'n');
    await user.clear(field());
    expect(marked()).toBeNull();
    expect(heldDrafts()).toEqual([]);
  });

  it('is asked about by its name when its tab is closed, and goes with the tab', async () => {
    const { user } = await mount();
    await user.type(field(), 'north');
    await press(user, 'Leave');
    await screen.findByRole('button', { name: 'Return' });
    const close = async () => user.pointer({ keys: '[MouseMiddle]', target: marked()! });
    await close();
    const asked = await screen.findByRole('dialog', { name: 'Discard unsaved changes?' });
    // Also where no window of the host's can ask: the page on screen is another by now.
    expect(asked).toHaveTextContent('Closing discards the changes in New widget · Form.');
    await user.click(within(asked).getByRole('button', { name: 'Cancel' }));
    expect(heldDrafts()).toHaveLength(1);

    await close();
    await user.click(
      within(await screen.findByRole('dialog', { name: 'Discard unsaved changes?' })).getByRole(
        'button',
        { name: 'Discard' },
      ),
    );
    expect(heldDrafts()).toEqual([]);
  });

  it.each([
    ['linked', true],
    ['installed', false],
  ] as const)(
    'outlasts a new load of a plugin that is %s for development, and nothing is said lost',
    async (_which, dev) => {
      const { store, user } = await mount({ dev });
      await user.type(field(), 'north');
      await act(async () => {
        store.unload('acme', 'reloaded');
      });
      await act(async () => {
        await store.revive('acme');
      });
      expect(await screen.findByRole('textbox', { name: 'Name' })).toHaveValue('north');
      expect(screen.queryByText('Typed text was lost')).toBeNull();
    },
  );

  it('holds a value too large for a later load: it stays while another tab is on screen, and goes with a new load', async () => {
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { store, user } = await mount();
    await press(user, 'Paste a book');
    expect(field().value).toHaveLength(1048576);
    expect(heldDrafts()).toMatchObject([{ plugin: 'acme', title: 'New widget · Form' }]);
    expect(heldDrafts()[0]).not.toHaveProperty('kept');
    expect(warned.mock.calls.filter(([said]) => String(said).startsWith('[drafts]'))).toHaveLength(
      1,
    );

    await press(user, 'Leave');
    expect(question()).toBeNull();
    await user.click(screen.getAllByRole('tab')[0]);
    expect(
      (await screen.findByRole<HTMLInputElement>('textbox', { name: 'Name' })).value,
    ).toHaveLength(1048576);

    await act(async () => {
      store.unload('acme', 'reloaded');
    });
    await act(async () => {
      await store.revive('acme');
    });
    expect(await screen.findByRole('textbox', { name: 'Name' })).toHaveValue('');
    expect(heldDrafts()).toEqual([]);
    expect(marked()).toBeNull();
  });
});
