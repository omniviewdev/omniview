import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { agreeDrafts, heldDrafts } from '../../shell/core/drafts';
import { installDialog } from '../../shell/palette/testing';
import { clearBundle } from '../loader/importBundle';
import { PluginHost } from './PluginHost';
import { PluginStore, productionDeps } from '../loader/pluginStore';

// A plugin's form that holds typed text (`useUnsaved`), on a page of a bundle that the REAL loader links and the REAL plugin store holds: only the fetch of the bundle is replaced. So what a load's end and the window's removal of its views come in is the
// order that the window has, and the tab model, the page host and the questions are the window's own.

const DEV = 'http://127.0.0.1:5173';

/** Two custom pages of the plugin: `form`, whose one field is the plugin's form, drawn anew for each `chart` as a plugin's Body keyed by its parameters is, and `other`. */
const BUNDLE = `System.register(["react", "react/jsx-runtime", "@omniviewdev/runtime/ui/v2"], function (publish) {
  var React, runtime, rt;
  return { setters: [function (m) { React = m; }, function (m) { runtime = m; }, function (m) { rt = m; }], execute: function () {
    var jsx = runtime.jsx, jsxs = runtime.jsxs;
    function Page(props) { return jsx(Form, { context: props.context }, props.context.route.params.chart || ''); }
    function Form(props) {
      var name = React.useState('');
      rt.useUnsaved('New widget', name[0] !== '');
      var context = props.context;
      var sent = React.useState(false);
      React.useEffect(function () { if (sent[0]) { context.openPage({ page: 'other' }); } }, [sent[0]]);
      return jsxs('div', { children: [
        jsx('input', { 'aria-label': 'Name', value: name[0], onChange: function (event) { name[1](event.target.value); } }),
        jsx('button', { type: 'button', onClick: function () { context.setParams(Object.assign({}, context.route.params, { step: '2' }), { history: 'push' }); }, children: 'Next step' }),
        jsx('button', { type: 'button', onClick: function () { context.openPage({ page: 'form', params: { chart: 'b' } }); }, children: 'Another chart' }),
        jsx('h1', { children: 'chart ' + (context.route.params.chart || 'a') }),
        jsx('button', { type: 'button', onClick: function () { name[1](''); sent[1](true); }, children: 'Send' }),
        jsx('button', { type: 'button', onClick: function () { context.openPage({ page: 'other' }); }, children: 'Leave' }),
        jsx('p', { children: 'step ' + (context.route.params.step || '1') })
      ] });
    }
    function Other() { return jsx('h1', { children: 'Elsewhere' }); }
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
const dirtyTab = () => screen.queryByRole('tab', { name: /Form.*unsaved changes/ });
const question = () => screen.queryByRole('dialog', { name: 'Discard unsaved changes?' });
const keep = async (user: ReturnType<typeof userEvent.setup>) =>
  user.click(
    within(await screen.findByRole('dialog', { name: 'Discard unsaved changes?' })).getByRole(
      'button',
      { name: 'Cancel' },
    ),
  );

describe('a tab whose page has a form that holds typed text', () => {
  it('is marked as unsaved, and is not once the text is emptied', async () => {
    const { user } = await mount();
    expect(dirtyTab()).toBeNull();
    await user.type(field(), 'n');
    expect(dirtyTab()).not.toBeNull();
    await user.clear(field());
    expect(dirtyTab()).toBeNull();
  });

  it('asks before it is closed, and before its page is left', async () => {
    const { user } = await mount();
    await user.type(field(), 'north');
    fireEvent(
      dirtyTab()!,
      new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true }),
    );
    await keep(user);
    expect(field()).toHaveValue('north');

    await user.click(screen.getByRole('button', { name: 'Leave' }));
    await keep(user);
    expect(field()).toHaveValue('north');

    await user.click(screen.getByRole('button', { name: 'Leave' }));
    await user.click(
      within(await screen.findByRole('dialog', { name: 'Discard unsaved changes?' })).getByRole(
        'button',
        { name: 'Discard' },
      ),
    );
    expect(await screen.findByRole('heading', { name: 'Elsewhere' })).toBeVisible();
    expect(heldDrafts()).toEqual([]);
    expect(screen.queryByRole('tab', { name: /unsaved changes/ })).toBeNull();
  });

  it('asks nothing for a step within its page, which keeps the text', async () => {
    const { user } = await mount();
    await user.type(field(), 'north');
    await user.click(screen.getByRole('button', { name: 'Next step' }));
    expect(question()).toBeNull();
    expect(screen.getByText('step 2')).toBeVisible();
    expect(field()).toHaveValue('north');

    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(question()).toBeNull();
    expect(screen.getByText('step 1')).toBeVisible();
    expect(field()).toHaveValue('north');
    expect(dirtyTab()).not.toBeNull();
  });

  it('asks before a link to the same page with other parameters, which may draw it anew', async () => {
    const { user } = await mount();
    await user.type(field(), 'north');
    await user.click(screen.getByRole('button', { name: 'Another chart' }));
    await keep(user);
    expect(screen.getByRole('heading', { name: 'chart a' })).toBeVisible();
    expect(field()).toHaveValue('north');
  });

  it('asks before Back and Forward cross such a link, and not between the entries of its own steps', async () => {
    const { user } = await mount();
    await user.click(screen.getByRole('button', { name: 'Another chart' }));
    await screen.findByRole('heading', { name: 'chart b' });
    await user.type(field(), 'north');
    await user.click(screen.getByRole('button', { name: 'Back' }));
    await keep(user);
    expect(screen.getByRole('heading', { name: 'chart b' })).toBeVisible();
    expect(field()).toHaveValue('north');

    await user.click(screen.getByRole('button', { name: 'Next step' }));
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(question()).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Forward' }));
    expect(question()).toBeNull();
    expect(screen.getByText('step 2')).toBeVisible();
    expect(field()).toHaveValue('north');
  });

  it('asks nothing where the form is sent and the page it leads to is opened in the same commit', async () => {
    const { user } = await mount();
    await user.type(field(), 'north');
    await user.click(screen.getByRole('button', { name: 'Send' }));
    expect(await screen.findByRole('heading', { name: 'Elsewhere' })).toBeVisible();
    expect(question()).toBeNull();
    expect(screen.queryByRole('tab', { name: /unsaved changes/ })).toBeNull();
  });

  it('is kept when more tabs are shown than the window keeps', async () => {
    const { user } = await mount();
    await user.type(field(), 'keep me');
    for (let index = 0; index < 6; index++) {
      await user.click(screen.getByRole('button', { name: 'New tab' }));
    }

    await user.click(dirtyTab()!);
    expect(field()).toHaveValue('keep me');
  });
});

describe('a plugin that loads again over typed text', () => {
  const again = async (store: PluginStore) => {
    await act(async () => {
      store.unload('acme', 'reloaded');
    });
    await act(async () => {
      await store.revive('acme');
    });
  };

  it.each([
    ['linked', true],
    ['installed', false],
  ] as const)(
    'says that it was lost where the plugin is %s for development',
    async (_which, dev) => {
      const { store, user } = await mount({ dev });
      await user.type(field(), 'north');

      await again(store);

      expect(await screen.findByRole('textbox', { name: 'Name' })).toHaveValue('');
      if (dev) {
        expect(await screen.findByText('Typed text was lost')).toBeInTheDocument();
      } else {
        expect(screen.queryByText('Typed text was lost')).toBeNull();
      }

      expect(screen.queryByRole('tab', { name: /unsaved changes/ })).toBeNull();
    },
  );

  it('says nothing where the person has just agreed to lose it', async () => {
    const { store, user } = await mount({ dev: true });
    await user.type(field(), 'north');
    act(() => {
      agreeDrafts(heldDrafts().map(({ id }) => id));
    });

    await again(store);

    expect(await screen.findByRole('textbox', { name: 'Name' })).toHaveValue('');
    expect(screen.queryByText('Typed text was lost')).toBeNull();
  });
});
