import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createElement, type ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { LinkProvider, MenuHost } from '@omniviewdev/kit';
import type * as Api from '@omniviewdev/runtime/api';
import { createTabsStore, SettleContext, type TabsStore } from '../shell';
import type { RecordedStore } from '../shell/settings/model/recordedConnections';
import type { HostConnections } from '../shell/connections/contracts';
import { createContributions } from '../plugins/host/context/contributions';
import { type PluginSource } from '../plugins/loader/pluginSource';
import { hostPageOf, registerHostPage, type HostPageProps } from '../plugins/host/hostPages';
import { HOST_PLUGIN } from '../shell/hostPage';
import { createLinkHandler } from '../plugins/host/pages/links';
import { Published } from '../plugins/host/context/published';
import { createGraphDouble } from '../testing/graphDouble';
import { graphPageOf, lazyBody, type BodyModule, type LazyBody } from './page';
import { GRAPH_PAGE, paramsOf } from './route';
import {
  address,
  fakeConnections,
  fakeKinds,
  fakeRecorded,
  fakeTimers,
  info,
  neighbourhood,
  node,
  PLUGIN,
  REQUEST,
  settle,
} from './testing';
import { createGraphBody } from './view/GraphPage';

// The Graph page as the window draws it before its body is loaded: the kit's loading state under the page's name, then the body, or the host's failed state with a Retry that asks for the body again, and once that has failed too, a way to reload the window.
// The page says it has drawn when its body or its failure has, never while it waits. A tab that is restored is drawn by the same page with the route it has when the body arrives.

const graph = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => graph.use?.(binding),
}));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

type Release = PromiseWithResolvers<BodyModule>;

/** A loader of the body that the test answers, one call at a time. */
function loader(): { readonly load: () => Promise<BodyModule>; readonly calls: Release[] } {
  const calls: Release[] = [];
  return {
    calls,
    load: async () => {
      const call = Promise.withResolvers<BodyModule>();
      calls.push(call);
      return call.promise;
    },
  };
}

const BODY: BodyModule = {
  default: ({ tabId }: HostPageProps) => (
    <button type="button" data-page-entry="">
      The body of {tabId}
    </button>
  ),
};
const FAILURE = new Error('Failed to fetch dynamically imported module');
const SENTENCE = 'This page failed to display.';
/** What Vite's preload helper rejects with when a stylesheet of a chunk does not load. */
const CSS_FAILURE = 'Unable to preload CSS for /assets/body-Dp6TQLMY.css';

type Window = {
  readonly tabs: TabsStore;
  readonly plugins: PluginSource;
  readonly connections: HostConnections;
  readonly settled: ReturnType<typeof vi.fn>;
  /** What the shell puts around the pages of its tabs. */
  readonly frame: (...pages: ReactNode[]) => ReactNode;
};

function windowOf(): Window {
  const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
  const tabs: TabsStore = createTabsStore({
    contributions: createContributions({ plugins, frames: new Published() }),
  });
  const handler = createLinkHandler({
    tabs,
    platform: 'other',
    plugin: HOST_PLUGIN,
    connection: undefined,
  });
  const settled = vi.fn();
  return {
    tabs,
    plugins,
    connections: { store: fakeConnections().source } as unknown as HostConnections,
    settled,
    frame: (...pages) => (
      <SettleContext value={settled}>
        <MenuHost>
          <LinkProvider handler={handler}>
            <input aria-label="Elsewhere" />
            {pages}
          </LinkProvider>
        </MenuHost>
      </SettleContext>
    ),
  };
}

/** A Graph tab in the window, and the page of `body` that draws it, in the layer that the shell gives a page. */
function pageOf(
  made: Window,
  body: LazyBody,
  params: Record<string, string> = {},
): { readonly tabId: string; readonly element: ReactNode } {
  registerHostPage(graphPageOf(body, () => undefined));
  made.tabs.open(
    { route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params } },
    { how: 'new' },
  );
  const tabId = made.tabs.getSnapshot().order.at(-1) ?? '';
  const props: HostPageProps = {
    tabs: made.tabs,
    tabId,
    plugins: made.plugins,
    onRetry: vi.fn(),
    openPlugin: vi.fn(),
    connections: made.connections,
    openSettings: vi.fn(),
  };
  return {
    tabId,
    element: (
      <div data-page-layer="shown" key={tabId}>
        {createElement(body.Page, props)}
      </div>
    ),
  };
}

function mount(
  load: () => Promise<BodyModule>,
  params: Record<string, string> = {},
  reload: () => void = vi.fn(),
) {
  const made = windowOf();
  const { tabId, element } = pageOf(made, lazyBody(load, reload), params);
  const view = render(made.frame(element));
  return { ...made, tabId, view };
}

const loading = (): HTMLElement => screen.getByRole('status', { name: 'Loading Graph' });

describe('the Graph page before its body is loaded', () => {
  it("draws the kit's loading state under the page's name, and then the body", async () => {
    const body = loader();
    const { tabId } = mount(body.load);

    expect(loading()).toHaveAttribute('aria-busy', 'true');
    expect(screen.queryByText(/^The body of/u)).toBeNull();
    expect(body.calls).toHaveLength(1);

    await act(async () => {
      body.calls[0]?.resolve(BODY);
      await settle();
    });

    expect(await screen.findByText(`The body of ${tabId}`)).toBeInTheDocument();
    expect(screen.queryByRole('status', { name: 'Loading Graph' })).toBeNull();
  });

  it('says it has drawn when the body has, and not while it waits', async () => {
    const body = loader();
    const { settled } = mount(body.load);

    expect(settled).not.toHaveBeenCalled();
    await act(async () => {
      body.calls[0]?.resolve(BODY);
      await settle();
    });

    expect(settled).toHaveBeenCalledTimes(1);
  });

  it('draws the failed state when the body cannot be loaded, says it has drawn, and asks for the body again on Retry', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const body = loader();
    const { tabId, settled } = mount(body.load);
    await act(async () => {
      body.calls[0]?.reject(FAILURE);
      await settle();
    });

    expect(await screen.findByText(SENTENCE)).toBeInTheDocument();
    expect(settled).toHaveBeenCalledTimes(1);
    expect(
      screen.queryByRole('button', { name: 'Reload window' }),
      'the first failure offers Retry alone',
    ).toBeNull();
    expect(console.error).toHaveBeenCalledWith(
      '[placements] host page graph body failed to render',
      expect.objectContaining({ message: FAILURE.message }),
      expect.any(String),
    );

    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }));
    });

    expect(
      body.calls,
      'Retry fetches the body again, and does not draw the failure it kept',
    ).toHaveLength(2);
    expect(loading()).toBeInTheDocument();
    await act(async () => {
      body.calls[1]?.resolve(BODY);
      await settle();
    });

    expect(await screen.findByText(`The body of ${tabId}`)).toBeInTheDocument();
    expect(screen.queryByText(SENTENCE)).toBeNull();
  });

  it('says that the page could not be loaded after a Retry has failed too, and offers to reload the window beside Retry, which can still be tried', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const reload = vi.fn();
    const body = loader();
    const { settled } = mount(body.load, {}, reload);
    await act(async () => {
      body.calls[0]?.reject(FAILURE);
      await settle();
    });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }));
    });
    await act(async () => {
      body.calls[1]?.reject(FAILURE);
      await settle();
    });

    expect(await screen.findByText('The Graph page could not be loaded.')).toBeInTheDocument();
    expect(screen.queryByText(SENTENCE)).toBeNull();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expect(settled, 'the failure is a state the page has drawn').toHaveBeenCalled();

    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Reload window' }));
    });

    expect(reload).toHaveBeenCalledTimes(1);

    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }));
    });

    expect(body.calls).toHaveLength(3);
  });

  // Vite marks a stylesheet as preloaded before it has loaded, so a Retry would skip it and mount the page with no styles: only a new document can load it.
  it('offers only Reload window when the stylesheet of the body failed to load, at the first failure', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const reload = vi.fn();
    const body = loader();
    const { settled } = mount(body.load, {}, reload);
    await act(async () => {
      body.calls[0]?.reject(new Error(CSS_FAILURE));
      await settle();
    });

    expect(await screen.findByText('The Graph page could not be loaded.')).toBeInTheDocument();
    expect(screen.queryByText(SENTENCE)).toBeNull();
    expect(
      screen.queryByRole('button', { name: 'Retry' }),
      'a Retry cannot load the stylesheet again',
    ).toBeNull();
    expect(settled).toHaveBeenCalled();

    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Reload window' }));
    });

    expect(reload).toHaveBeenCalledTimes(1);
    expect(body.calls).toHaveLength(1);
  });

  it('offers only Reload window when a Retry fails for the stylesheet, and for every tab of the window after it', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const body = loader();
    const made = windowOf();
    const page = lazyBody(body.load);
    const first = pageOf(made, page);
    render(made.frame(first.element));
    await act(async () => {
      body.calls[0]?.reject(FAILURE);
      await settle();
    });
    await act(async () => {
      await userEvent.setup().click(await screen.findByRole('button', { name: 'Retry' }));
    });
    await act(async () => {
      body.calls[1]?.reject(new Error(CSS_FAILURE));
      await settle();
    });

    expect(await screen.findByText('The Graph page could not be loaded.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Reload window' })).toBeInTheDocument();
  });

  it('knows the page by its registration without its body, and fetches nothing until a tab draws it', () => {
    const body = loader();
    registerHostPage(
      graphPageOf(
        lazyBody(body.load),
        () => 'Resource history is not in this version of Omniview.',
      ),
    );
    const registered = hostPageOf({ plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: {} });

    expect(registered?.title).toBe('Graph');
    expect(registered?.settlesItself).toBe(true);
    expect(
      registered?.titleOf?.({ plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: {} }),
    ).toBe('Graph');
    expect(registered?.unavailable?.()).toBe(
      'Resource history is not in this version of Omniview.',
    );
    expect(body.calls, 'nothing is fetched until a tab draws the page').toHaveLength(0);
  });
});

describe('the tabs of a window', () => {
  it('share one fetch of the body, and a tab opened after it arrived draws it at once', async () => {
    const body = loader();
    const made = windowOf();
    const page = lazyBody(body.load);
    const first = pageOf(made, page);
    const second = pageOf(made, page);
    const view = render(made.frame(first.element, second.element));

    expect(body.calls, 'two tabs ask for the body once').toHaveLength(1);
    await act(async () => {
      body.calls[0]?.resolve(BODY);
      await settle();
    });

    expect(await screen.findByText(`The body of ${first.tabId}`)).toBeInTheDocument();
    expect(screen.getByText(`The body of ${second.tabId}`)).toBeInTheDocument();

    const third = pageOf(made, page);
    view.rerender(made.frame(first.element, second.element, third.element));

    expect(
      screen.getByText(`The body of ${third.tabId}`),
      'it is drawn in the commit that opens the tab',
    ).toBeInTheDocument();
    expect(screen.queryByRole('status', { name: 'Loading Graph' })).toBeNull();
    expect(body.calls).toHaveLength(1);
  });

  it('ask for the body again once for all of them when it failed, whichever tab presses Retry first', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const body = loader();
    const made = windowOf();
    const page = lazyBody(body.load);
    const first = pageOf(made, page);
    const second = pageOf(made, page);
    render(made.frame(first.element, second.element));
    await act(async () => {
      body.calls[0]?.reject(FAILURE);
      await settle();
    });
    const retries = await screen.findAllByRole('button', { name: 'Retry' });

    expect(retries).toHaveLength(2);
    await act(async () => {
      await userEvent.setup().click(retries[0]);
    });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }));
    });

    expect(body.calls, 'the second tab joins the fetch that the first one made').toHaveLength(2);
    await act(async () => {
      body.calls[1]?.resolve(BODY);
      await settle();
    });

    expect(await screen.findByText(`The body of ${first.tabId}`)).toBeInTheDocument();
    expect(screen.getByText(`The body of ${second.tabId}`)).toBeInTheDocument();
  });
});

describe('the keyboard when Retry is pressed', () => {
  const press = async (): Promise<void> => {
    const user = userEvent.setup();
    screen.getByRole('button', { name: 'Retry' }).focus();
    await act(async () => {
      await user.keyboard('{Enter}');
    });
  };

  /** Fails the first fetch, and presses Retry from the keyboard. */
  async function retrying() {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const body = loader();
    const made = mount(body.load);
    await act(async () => {
      body.calls[0]?.reject(FAILURE);
      await settle();
    });
    await screen.findByText(SENTENCE);
    await press();
    return { body, ...made };
  }

  it("goes to the page's entry target when the body arrives, as it did when the page was entered", async () => {
    const { body } = await retrying();

    expect(document.activeElement, 'the button that had it is gone').toBe(document.body);
    await act(async () => {
      body.calls[1]?.resolve(BODY);
      await settle();
    });

    expect(screen.getByRole('button', { name: /^The body of/u })).toHaveFocus();
  });

  it('goes to Retry when the next failure is shown', async () => {
    const { body } = await retrying();
    await act(async () => {
      body.calls[1]?.reject(FAILURE);
      await settle();
    });

    expect(await screen.findByText('The Graph page could not be loaded.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Retry' })).toHaveFocus();
  });

  it('stays where the person moved it while the body was coming', async () => {
    const { body } = await retrying();
    screen.getByLabelText('Elsewhere').focus();
    await act(async () => {
      body.calls[1]?.resolve(BODY);
      await settle();
    });

    expect(await screen.findByRole('button', { name: /^The body of/u })).toBeInTheDocument();
    expect(screen.getByLabelText('Elsewhere')).toHaveFocus();
  });
});

describe('a Graph tab that is restored', () => {
  const FIRST = address('widgets', 'w1', [['region', 'checkout']]);
  const LATER = address('widgets', 'w2', [['region', 'checkout']]);

  it('opens the loaded page on the route the tab has when the body arrives, and reads that resource and not the one it was saved with', async () => {
    const history = createGraphDouble();
    graph.use = history.bindings.use as (binding: unknown) => unknown;
    const kinds = fakeKinds();
    const recorded = fakeRecorded();
    const body = loader();
    const { tabs, tabId } = mount(body.load, paramsOf({ ...REQUEST, resource: FIRST }));
    expect(loading()).toBeInTheDocument();

    // While the body is on its way the tab moves on: a link, Back or the person's own choice has changed its route.
    act(() => {
      tabs.navigate(tabId, {
        route: {
          plugin: HOST_PLUGIN,
          contribution: GRAPH_PAGE,
          params: paramsOf({ ...REQUEST, resource: LATER }),
        },
      });
    });
    await act(async () => {
      body.calls[0]?.resolve({
        default: createGraphBody({
          history: history.reads,
          kinds: kinds.port,
          recorded: () => recorded.source as unknown as RecordedStore,
          clock: { now: () => 1_700_000_000_000, tick: () => 0 },
          timers: fakeTimers().timers,
        }),
      });
      await settle();
    });
    await act(async () => {
      history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      history.calls.neighbourhood[0]?.resolve(
        neighbourhood([node('widgets', 'w2', 0, 'live', [['region', 'checkout']])]),
      );
      await settle();
    });

    expect(history.calls.neighbourhood, 'one read, of the latest route').toHaveLength(1);
    expect(history.calls.neighbourhood[0]?.request).toMatchObject({
      target: { pluginID: PLUGIN, reference: { address: { id: 'w2' } } },
    });
    expect(history.calls.info.length).toBeGreaterThan(0);
  });
});
