import {
  MenuHost,
  PageLiveProvider,
  VisualSourceProvider,
  type TileVisual,
  type VisualSource,
  focusEntry,
} from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import type { ReactElement } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  DetailPageDefinition,
  DetailSource,
  DetailState,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import { DetailPage } from './DetailPage';
import { SignInContext } from './signIn';
import { FELT_MS, REFRESH_LIMIT_MS } from './useRefreshFeedback';

// The real `setTimeout`, taken at import, before any test installs a fake clock: a test that has to let REAL time go by (a slow machine) sleeps with it.
const realSetTimeout = globalThis.setTimeout;

// The page is plugin-agnostic, so the tests are too: an invented widget in an invented bay. What is under test is what the page does with a source that says a read failed while the
// object is on screen: it keeps the object, and says so where the page's other acknowledgements go, the header's operation slot.

const definition: DetailPageDefinition = {
  kind: 'Widget',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  tabs: [{ id: 'overview', label: 'Overview' }],
};

const params = { name: 'lathe-4' };

const view: DetailView = {
  state: { role: 'running', label: 'Running' },
  tabs: {
    overview: {
      kind: 'overview',
      sections: [
        {
          id: 'details',
          kind: 'kv',
          title: 'Details',
          rows: [{ label: 'Bay', cell: { kind: 'text', text: 'north' } }],
        },
      ],
    },
  },
};

const source = (
  state: DetailState,
  shown: DetailView | undefined = view,
  over: Partial<DetailSource> = {},
): DetailSource => ({
  state,
  view: shown,
  refreshing: false,
  refresh: async () => undefined,
  ...over,
});

const page = (given: DetailSource) => (
  <DetailPage definition={definition} params={params} source={given} />
);

const REPORT = "Couldn't refresh lathe-4: The read timed out.";

it('says the trace of a failure where the failure is the page, and draws none over an object that stays', () => {
  const traceId = '1234567890abcdef1234567890abcdef';
  const { rerender } = render(page(source({ kind: 'failed', traceId })));
  expect(screen.queryByText(traceId)).toBeNull();
  rerender(
    <DetailPage
      definition={definition}
      params={{ ...params }}
      source={{ ...source({ kind: 'failed', traceId }), view: undefined }}
    />,
  );
  expect(screen.getByText(traceId)).toBeVisible();
});

it('offers the sign-in beside an object that is kept, where the login of its connection is refused', () => {
  const signIn = vi.fn();
  render(
    <SignInContext value={{ label: 'Sign in', onSelect: signIn }}>
      {page(source({ kind: 'failed', message: 'The login was refused.', retry: () => undefined }))}
    </SignInContext>,
  );
  expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));
  expect(signIn).toHaveBeenCalledOnce();
});

it('has one sign for a login that is not done while nothing is read yet: no Loading beside it, and no empty search', () => {
  vi.useFakeTimers();
  try {
    const { container } = render(
      <SignInContext
        value={{ label: 'Start over', onSelect: () => undefined, title: 'Logging in' }}
      >
        {page({ ...source({ kind: 'loading' }), view: undefined })}
      </SignInContext>,
    );
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(screen.getByText('Logging in', { selector: 'b' })).toBeInTheDocument();
    expect(screen.queryByText('Loading')).toBeNull();
    expect(container.querySelectorAll('[data-ov-status-glyph]')).toHaveLength(1);
    expect(container.querySelector('[data-ov-glyph="search-x"]')).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

it('keeps the object while the login of its connection is not done, and says so once', () => {
  render(
    <SignInContext value={{ label: 'Start over', onSelect: () => undefined, title: 'Logging in' }}>
      {page(source({ kind: 'failed', message: 'The read timed out.' }))}
    </SignInContext>,
  );
  expect(screen.getByRole('heading', { name: 'lathe-4' })).toBeInTheDocument();
  expect(screen.getByText('Logging in')).toBeInTheDocument();
  expect(screen.queryByText(REPORT)).toBeNull();
});

const popoverRule = document.createElement('style');
beforeAll(() => {
  // jsdom does not apply the browser's :popover-open display rule.
  popoverRule.textContent = '[popover][data-test-popover-open] { display: block !important; }';
  document.head.append(popoverRule);
});
afterAll(() => {
  popoverRule.remove();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

it("uses the object's visual only while showing its authorized view", () => {
  const visuals: Readonly<Record<string, TileVisual>> = {
    'res:lathe-4': { icon: 'layers', tone: 'teal', identity: 'Assembly' },
  };
  const host: VisualSource = { get: (key) => visuals[key], subscribe: () => () => undefined };
  const shown: DetailView = { ...view, visual: 'res:lathe-4' };
  const drawn = (element: ReactElement) => (
    <VisualSourceProvider source={host}>{element}</VisualSourceProvider>
  );
  const { container, rerender } = render(drawn(page(source({ kind: 'loading' }, shown))));
  const tile = container.querySelector('[data-ov-header-tile]');
  const glyph = () => tile?.querySelector('svg')?.getAttribute('data-ov-glyph');
  expect(glyph()).toBe('box');
  // The identity line is there from the first frame, so the tile beside it is the same 32 px one before the object arrives and after.
  expect(tile).toHaveAttribute('data-ov-size', '32');
  expect(screen.queryByText('Assembly')).toBeNull();

  rerender(drawn(page(source({ kind: 'ready' }, shown))));
  expect(glyph()).toBe('layers');
  expect(tile).toHaveAttribute('data-ov-tone', 'teal');
  expect(tile).toHaveAttribute('data-ov-size', '32');
  expect(screen.getByRole('heading', { level: 1, name: 'lathe-4' })).toBeInTheDocument();
  expect(screen.getByText('Assembly')).toBeInTheDocument();
  expect(screen.getByText('Running')).toBeInTheDocument();

  rerender(drawn(page(source({ kind: 'failed' }, shown))));
  expect(glyph()).toBe('layers');

  rerender(drawn(page(source({ kind: 'denied' }, shown))));
  expect(glyph()).toBe('box');
  expect(tile).toHaveAttribute('data-ov-tone', 'neutral');
  expect(screen.queryByText('Assembly')).toBeNull();
  expect(screen.getByText('Access to lathe-4 is denied')).toBeInTheDocument();
});

it('retires the old resource menu without replacing the detail operation', () => {
  const old = vi.fn();
  const current = vi.fn();
  const shown: DetailView = {
    ...view,
    operation: { title: 'Copying item', state: 'running', text: 'Copy in progress' },
  };
  const drawn = (revision: string, onSelect: () => void) => (
    <MenuHost>
      <DetailPage
        definition={definition}
        params={params}
        source={source({ kind: 'ready' }, shown)}
        guardedCommands={{ menu: [{ id: 'inspect', label: 'Inspect item', onSelect }] }}
        menuRevision={revision}
        operationFallback={{
          title: 'Delete resource',
          state: 'running',
          text: 'Deletion requested',
        }}
      />
    </MenuHost>
  );
  const { rerender } = render(drawn('before', old));
  expect(screen.getByText('Copy in progress')).toBeInTheDocument();
  expect(screen.queryByText('Deletion requested')).toBeNull();
  const trigger = screen.getByRole('button', { name: 'More actions for lathe-4' });
  fireEvent.click(trigger);
  expect(screen.getByRole('menuitem', { name: 'Inspect item' })).toBeInTheDocument();

  rerender(drawn('after', current));
  expect(screen.queryByRole('menu')).toBeNull();
  expect(trigger).toHaveFocus();
  expect(screen.getByText('Copy in progress')).toBeInTheDocument();
  fireEvent.click(trigger);
  fireEvent.click(screen.getByRole('menuitem', { name: 'Inspect item' }));
  expect(current).toHaveBeenCalledOnce();
  expect(old).not.toHaveBeenCalled();
});

describe('the frame (one scroll region)', () => {
  it("keeps the header and the strip outside the region that holds the tab's panel", () => {
    render(page(source({ kind: 'ready' })));
    const body = screen.getByRole('tabpanel').parentElement;
    expect(body?.getAttribute('data-ov-part')).toBe('view-frame-body');
    expect(body?.contains(screen.getByRole('heading', { level: 1 }))).toBe(false);
    expect(body?.contains(screen.getByRole('tablist'))).toBe(false);
  });

  it("draws no strip for the one tab of a page that takes no other: the keyboard enters at the scroll area, and the panel is no tab's", () => {
    const { container } = render(
      <DetailPage
        lone
        definition={{ ...definition, tabs: [definition.tabs[0]] }}
        params={params}
        source={source({ kind: 'ready' })}
      />,
    );

    expect(screen.queryByRole('tablist')).toBeNull();
    expect(screen.queryByRole('tabpanel')).toBeNull();
    expect(container.querySelector('[data-ov-part="tab-panel"]')).not.toHaveAttribute(
      'aria-labelledby',
    );
    expect(focusEntry(container.firstElementChild!)).toBe(true);
    expect(document.activeElement).toBe(
      container.querySelector('[data-ov-part="view-frame-body"]'),
    );
    expect(container.querySelector('[data-ov-part="tab-panel"]')).not.toHaveAttribute('tabindex');
  });

  it('draws the same chrome while the object loads, so that nothing of it moves when the object arrives', () => {
    const { container, rerender } = render(page(source({ kind: 'loading' }, undefined)));
    const chrome = () => [
      ...container.querySelectorAll(
        '[data-ov-part="view-frame-header"], [data-ov-part="view-frame-tabs"]',
      ),
    ];
    const before = chrome();
    rerender(page(source({ kind: 'ready' })));
    expect(chrome()).toEqual(before);
  });
});

describe("the identity line's progress word", () => {
  // The word is drawn after the delay of the pending convention, and the object's own state takes its place at once, with no minimum: a load that is quick shows no chip at all.
  const chip = (container: HTMLElement) =>
    container.querySelector('[data-ov-part="view-frame-header"] [data-ov-role="progress"]');

  beforeEach(() => {
    vi.useFakeTimers();
  });

  it('is not drawn for a wait shorter than 250 ms, and is drawn when the wait goes on', () => {
    const { container } = render(page(source({ kind: 'loading' }, undefined)));
    act(() => {
      vi.advanceTimersByTime(249);
    });
    expect(chip(container)).toBeNull();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(chip(container)).not.toBeNull();
    expect(chip(container)).toHaveTextContent('Loading');
  });

  it('is never drawn by an object that arrives before the delay, and the header still says its kind', () => {
    const { container, rerender } = render(page(source({ kind: 'loading' }, undefined)));
    act(() => {
      vi.advanceTimersByTime(100);
    });
    rerender(page(source({ kind: 'ready' })));
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(chip(container)).toBeNull();
    expect(screen.getByText('Running')).toBeInTheDocument();
  });

  it("is replaced by the object's own state in the commit that has it, with no minimum", () => {
    const { container, rerender } = render(page(source({ kind: 'loading' }, undefined)));
    act(() => {
      vi.advanceTimersByTime(260);
    });
    expect(chip(container)).not.toBeNull();
    rerender(page(source({ kind: 'ready' })));
    expect(chip(container)).toBeNull();
    expect(screen.getByText('Running')).toBeInTheDocument();
  });

  it('shows the kind as the identity line while it waits, so the line is there from the first frame', () => {
    render(page(source({ kind: 'loading' }, undefined)));
    expect(screen.getAllByText('Widget').length).toBeGreaterThan(0);
  });
});

describe('a page that has shown nothing', () => {
  const failed = {
    kind: 'failed',
    message: 'The bay does not answer.',
    retry: () => undefined,
  } as const;
  const timed = (given: DetailSource) => (
    <PageLiveProvider choice={undefined} asOf="As of 05:56">
      {page(given)}
    </PageLiveProvider>
  );
  const nothing = (over: Partial<DetailSource> = {}): DetailSource => ({
    ...source(failed),
    view: undefined,
    ...over,
  });

  it('shows that its Retry is working while the source reads again, and keeps saying what failed', () => {
    const { rerender } = render(page(nothing()));
    expect(screen.getByRole('button', { name: 'Retry' })).not.toHaveAttribute('aria-busy', 'true');
    rerender(page(nothing({ refreshing: true })));
    expect(screen.getByRole('button', { name: 'Retry' })).toHaveAttribute('aria-busy', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent('The bay does not answer.');
  });

  it.each(['failed', 'denied', 'not-found'] as const)(
    'offers no live values where the body says the object is %s, and offers them while it loads',
    (kind) => {
      const choice = {
        label: 'Live metrics',
        value: 'normal',
        options: [{ id: 'normal', label: 'Normal', face: 'Live' }],
        onChange: () => undefined,
      };
      const chosen = (given: DetailSource) => (
        <MenuHost>
          <PageLiveProvider choice={choice}>{page(given)}</PageLiveProvider>
        </MenuHost>
      );
      const { rerender } = render(chosen(nothing({ state: { kind: 'loading' } })));
      expect(screen.getByRole('button', { name: 'Live' })).toBeInTheDocument();
      rerender(chosen(nothing({ state: { kind } })));
      expect(screen.queryByRole('button', { name: 'Live' })).toBeNull();
    },
  );

  it('gives no time of what it read, and gives it where it shows what was read', () => {
    const { rerender } = render(timed(nothing()));
    expect(screen.queryByText('As of 05:56')).toBeNull();
    // A page still loading has shown nothing either.
    rerender(timed(nothing({ state: { kind: 'loading' } })));
    expect(screen.queryByText('As of 05:56')).toBeNull();
    rerender(timed(source({ kind: 'ready' })));
    expect(screen.getByText('As of 05:56')).toBeInTheDocument();
  });
});

describe('a read that fails after the object was shown', () => {
  const OUT_OF_DATE = `${REPORT} Refresh to try again.`;

  it("keeps what was shown and draws nothing that takes room: the header's mark says it, and Refresh asks again", () => {
    render(page(source({ kind: 'failed', message: 'The read timed out.', retry: vi.fn() })));

    expect(screen.getByRole('heading', { level: 2, name: 'Details' })).toBeInTheDocument();
    expect(screen.queryByRole('article')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Refresh lathe-4' })).not.toHaveAttribute(
      'aria-disabled',
    );
    expect(screen.getByRole('status')).toHaveTextContent(REPORT);
    expect(screen.getByRole('button', { name: 'Refresh lathe-4' })).toBeInTheDocument();
  });

  it('keeps the object where the source has nothing of it left to give, and while it reads again', () => {
    const failed = { kind: 'failed', message: 'The read timed out.' } as const;
    const { rerender } = render(page(source({ kind: 'ready' })));
    for (const state of [failed, { kind: 'loading' } as const, failed]) {
      rerender(page({ ...source(state), view: undefined }));
      expect(screen.getByRole('heading', { level: 2, name: 'Details' })).toBeInTheDocument();
      expect(screen.queryByText(/Couldn't load/)).toBeNull();
    }

    rerender(page({ ...source({ kind: 'not-found' }), view: undefined }));
    expect(screen.queryByRole('heading', { level: 2, name: 'Details' })).toBeNull();
    rerender(page({ ...source(failed), view: undefined }));
    expect(screen.getByText(/Couldn't load lathe-4/)).toBeInTheDocument();
  });

  it('turns the commands off while what is shown may be out of date, as a refresh does, and on again after it', () => {
    const acting: DetailView = {
      ...view,
      commands: { danger: { id: 'delete', label: 'Delete', onSelect: vi.fn() } },
    };
    const { rerender } = render(
      page(source({ kind: 'failed', message: 'The read timed out.' }, acting)),
    );
    expect(screen.getByRole('button', { name: 'Delete' })).toHaveAttribute('aria-disabled', 'true');

    rerender(page(source({ kind: 'ready' }, acting)));
    expect(screen.getByRole('button', { name: 'Delete' })).not.toHaveAttribute('aria-disabled');
  });

  it('says nothing while the object is read', () => {
    render(page(source({ kind: 'ready' })));

    expect(screen.queryByText(/Couldn't refresh/)).toBeNull();
  });
});

describe("the user's own Refresh", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  it('is followed by the failure it ended in, and is not called an update', async () => {
    const read = Promise.withResolvers<void>();
    const refresh = async () => read.promise;
    const { rerender } = render(page(source({ kind: 'ready' }, view, { refresh })));
    fireEvent.click(screen.getByRole('button', { name: 'Refresh lathe-4' }));
    expect(screen.getByText('Refreshing…')).toBeInTheDocument();

    // The read fails while it runs: the plugin keeps the object and says the read failed.
    rerender(page(source({ kind: 'failed', message: 'The read timed out.' }, view, { refresh })));
    await act(async () => {
      read.resolve();
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });

    expect(screen.queryByText('Updated')).toBeNull();
    expect(screen.queryByText('Refreshing…')).toBeNull();
    expect(screen.getByRole('status')).toHaveTextContent(REPORT);
  });
});

describe("the user's own Refresh that does not finish (S3)", () => {
  // An overview's refresh is the aggregate of the plugin's reads, so one that hangs or fails is enough: the page says so in the header's slot, with a Retry, and Refresh is available again.
  beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('says "Refresh did not finish", with a Retry, when the read rejects, and the command is available again', async () => {
    const read = Promise.withResolvers<void>();
    const refresh = vi.fn(async () => read.promise);
    render(page(source({ kind: 'ready' }, view, { refresh })));
    fireEvent.click(screen.getByRole('button', { name: 'Refresh lathe-4' }));
    expect(
      screen.getByRole('button', { name: 'Refresh lathe-4', description: 'Refreshing' }),
    ).toHaveAttribute('aria-disabled', 'true');

    await act(async () => {
      read.reject(new Error('the read failed'));
      await vi.advanceTimersByTimeAsync(0);
    });

    const operation = screen.getByRole('article', { name: 'Error: Refresh lathe-4' });
    expect(operation).toHaveTextContent('Refresh did not finish');
    expect(screen.queryByText('Refreshing…')).toBeNull();
    expect(screen.getByRole('button', { name: 'Refresh lathe-4' })).not.toHaveAttribute(
      'aria-disabled',
    );
    // What was on screen stays.
    expect(screen.getByRole('heading', { level: 2, name: 'Details' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(refresh).toHaveBeenCalledTimes(2);
    expect(screen.getByText('Refreshing…')).toBeInTheDocument();
  });

  it('says it after thirty seconds when the read never settles, and Dismiss puts it away', async () => {
    const refresh = vi.fn(async () => new Promise<void>(() => undefined));
    render(page(source({ kind: 'ready' }, view, { refresh })));
    fireEvent.click(screen.getByRole('button', { name: 'Refresh lathe-4' }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS - 1);
    });
    expect(screen.getByText('Refreshing…')).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Refresh lathe-4', description: 'Refreshing' }),
    ).toHaveAttribute('aria-disabled', 'true');

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });

    expect(screen.getByRole('article', { name: 'Error: Refresh lathe-4' })).toHaveTextContent(
      'Refresh did not finish',
    );
    expect(screen.getByRole('button', { name: 'Refresh lathe-4' })).not.toHaveAttribute(
      'aria-disabled',
    );
    fireEvent.click(screen.getByRole('button', { name: /^Dismiss/ }));
    expect(screen.queryByText('Refresh did not finish')).toBeNull();
  });

  it("is not moved by real time passing: the thirty seconds are the fake clock's, so a starved machine says it at the same tick", async () => {
    // The twin of the list page's test (`ListPage.test.tsx`): this block's clock is a plain fake one, which real time does not move, and this holds it so.
    const refresh = vi.fn(async () => new Promise<void>(() => undefined));
    render(page(source({ kind: 'ready' }, view, { refresh })));
    fireEvent.click(screen.getByRole('button', { name: 'Refresh lathe-4' }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS - 1);
    });
    await new Promise<void>((resolve) => {
      realSetTimeout(resolve, 100);
    });

    expect(screen.getByText('Refreshing…')).toBeInTheDocument();
    expect(refresh).toHaveBeenCalledTimes(1);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });

    expect(screen.getByRole('article', { name: 'Error: Refresh lathe-4' })).toHaveTextContent(
      'Refresh did not finish',
    );
  });
});

describe('a not-found state (K2c-2): the title and the message say the one thing', () => {
  it("draws the plugin's title over its message, and keeps the object's name as the page's one heading", () => {
    render(
      page(
        source(
          {
            kind: 'not-found',
            title: 'lathe-4 was deleted',
            message: 'It no longer exists in north.',
          },
          undefined,
        ),
      ),
    );

    expect(screen.getByRole('heading', { level: 1, name: 'lathe-4' })).toBeInTheDocument();
    expect(screen.getByText('lathe-4 was deleted')).toBeInTheDocument();
    expect(screen.getByText('It no longer exists in north.')).toBeInTheDocument();
    expect(screen.queryByText('lathe-4 was not found')).toBeNull();
  });

  it("draws the page's own title for a plugin that gives none", () => {
    render(
      page(
        source(
          {
            kind: 'not-found',
            message: "Widget lathe-4 doesn't exist in north. It may have been deleted.",
          },
          undefined,
        ),
      ),
    );

    expect(screen.getByText('lathe-4 was not found')).toBeInTheDocument();
    expect(
      screen.getByText("Widget lathe-4 doesn't exist in north. It may have been deleted."),
    ).toBeInTheDocument();
  });
});

describe('a page that nothing keeps current', () => {
  const NOW = Date.parse('2026-12-20T12:00:00Z');
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(NOW);
  });

  it('says how long ago it was read, and nothing where the source gives no time', () => {
    const { rerender } = render(page(source({ kind: 'ready' })));
    expect(screen.queryByText(/^Read .* ago$/)).toBeNull();
    rerender(page(source({ kind: 'ready' }, view, { readAt: NOW - 5 * 60_000 })));
    expect(screen.getByText('Read 5m ago')).toBeVisible();
  });

  it('reads again when a person comes back to it and it is older than a minute', () => {
    const refresh = vi.fn(async () => undefined);
    const { rerender } = render(
      page(source({ kind: 'ready' }, view, { readAt: NOW - 30_000, refresh })),
    );
    act(() => {
      window.dispatchEvent(new Event('focus'));
    });
    expect(refresh).not.toHaveBeenCalled();
    vi.setSystemTime(NOW + 31_000);
    act(() => {
      window.dispatchEvent(new Event('focus'));
    });
    expect(refresh).toHaveBeenCalledTimes(1);
    // The same read, drawn again, is not asked for again by itself.
    rerender(page(source({ kind: 'ready' }, view, { readAt: NOW - 30_000, refresh })));
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it('asks once for one return, however many times the window says it', () => {
    const refresh = vi.fn(async () => new Promise<void>(() => undefined));
    render(page(source({ kind: 'ready' }, view, { readAt: NOW - 30_000, refresh })));
    vi.setSystemTime(NOW + 31_000);
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
      window.dispatchEvent(new Event('focus'));
    });
    expect(refresh).toHaveBeenCalledTimes(1);
  });
});
