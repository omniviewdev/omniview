import { Call } from '@wailsio/runtime';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler, type ReactNode } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { ExtensionAuthority } from '../plugins/host/extensions/extensionAuthority';
import { ChromeItemsProvider } from '../plugins/host/placements/hostItems';
import { StartedBars, stubFrames } from '../plugins/host/placements/testing';
import { installPopover, teardown } from '../shell/notices/testing';
import { attachWkPerf, wkperfBarItem } from './wkperf';
import {
  createWkPerfStore,
  PANEL_CLOSE,
  PANEL_OPEN,
  WATCH_INTERVAL_MS,
  type WkPerfHost,
} from './store';
import { bootStatus, statusPayload } from './testing';
import { WkPerfIndicator } from './WkPerfIndicator';

type Page = Window & { __omniviewWKPerf?: unknown };

function fakeHost() {
  let listener: ((data: unknown) => void) | undefined;
  const host = {
    onStatus: vi.fn<WkPerfHost['onStatus']>((next) => {
      listener = next;
      return () => {
        listener = undefined;
      };
    }),
    status: vi.fn<WkPerfHost['status']>(async () => undefined),
    watch: vi.fn<WkPerfHost['watch']>(async () => undefined),
    unwatch: vi.fn<WkPerfHost['unwatch']>(async () => undefined),
    revealTrace: vi.fn<WkPerfHost['revealTrace']>(async () => undefined),
    copy: vi.fn<WkPerfHost['copy']>(async () => true),
  };
  const emit = (data: unknown) => {
    act(() => {
      listener?.(data);
    });
  };

  return { host, emit };
}

const acme = {
  key: 'plugin:acme',
  role: 'plugin',
  name: 'acme',
  pid: 7,
  cpu: [2, 4, 3],
  rss: [200.2, 200.4, 200.5],
};
const hostProcess = {
  key: 'host',
  role: 'host',
  name: '',
  pid: 1,
  cpu: [10, 12],
  rss: [300, 305.4],
};
const client = { kind: 'wkperf', agent: 'wkperf-wails', conns: 2, sinceMs: 56_000 };
const cpuCapture = { kind: 'cpu', startMs: 50_000, durationMs: 30_000 };

// The item is drawn by the window's status bar, as it is in the application: it says itself to the window's host items, and the bar draws what they say. The window's bars are started with it, so that the first render draws it.
let authority: ExtensionAuthority;

/** The window with the indicator, or whatever item says it, beside the bars it is drawn in. */
const windowOf = (item: ReactNode) => (
  <ChromeItemsProvider>
    {item}
    <StartedBars authority={authority} />
  </ChromeItemsProvider>
);

function setup(boot = bootStatus) {
  const feed = fakeHost();
  const mark = vi.fn<(stage: string) => void>();
  const store = createWkPerfStore(boot, feed.host, mark);
  const view = render(windowOf(<WkPerfIndicator store={store} />));
  return { ...feed, store, mark, view };
}

const trigger = (name: string | RegExp = 'Profiling') => screen.getByRole('button', { name });

/** What a screen reader says of the trigger after its name: the text its `aria-describedby` points to. */
const described = (button: HTMLElement) =>
  document.getElementById(button.getAttribute('aria-describedby') ?? '')?.textContent;

// jsdom has the Popover API's methods and not its `:popover-open` state, so a panel it "shows" stays `display: none` and out of the accessibility tree: the window's bars (the shell's card host needs the API) have the rule that shows it.
beforeAll(installPopover);
afterAll(teardown);

beforeEach(({ signal }) => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'setTimeout', 'clearTimeout'] });
  authority = new ExtensionAuthority();
  stubFrames(signal);
});

afterEach(() => {
  cleanup();
  authority.dispose();
  vi.restoreAllMocks();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  delete (window as Page).__omniviewWKPerf;
});

describe('the item in the bar', () => {
  it('is the profiler\'s glyph in a button named "Profiling" that says its state to assistive technology, and draws no word', () => {
    setup();

    const button = trigger();
    expect(button.querySelector('svg[data-ov-glyph="activity"]')).not.toBeNull();
    expect(button.textContent).toBe('');
    expect(button.getAttribute('aria-haspopup')).toBe('dialog');
    expect(described(button)).toBe('idle');
    // The tip is the name and the state, for the eye.
    expect(button.getAttribute('data-ov-tip')).toBe('Profiling, idle');
  });

  it('shows the glyph of what is captured and counts the programs attached, and nothing in it moves while the capture runs', () => {
    const { emit } = setup();

    emit(
      statusPayload({
        clients: [client, { kind: 'inspector', agent: '', conns: 1, sinceMs: 57_000 }],
        captures: [cpuCapture],
      }),
    );

    const button = trigger();
    // The count is the item's text, and the state it counts is the tip.
    expect(described(button)).toBe('2, capturing CPU, 2 clients');
    expect(button.getAttribute('data-ov-tip')).toBe('Profiling, 2, capturing CPU, 2 clients');
    expect(
      [...button.querySelectorAll('svg')].map((glyph) => glyph.getAttribute('data-ov-glyph')),
    ).toEqual(['cpu']);
    // A glyph that turns is drawn again by the compositor for as long as the capture runs, in the window that is being profiled: the face is still.
    expect(button.querySelector('svg[data-ov-glyph="loader-circle"]')).toBeNull();
    expect(button.hasAttribute('data-ov-busy')).toBe(false);
    expect(button.hasAttribute('aria-busy')).toBe(false);
    expect(button.textContent).toBe('2');
  });

  it('shows one glyph, the one of the first capture, and the tip says every capture', () => {
    const { emit } = setup();

    emit(
      statusPayload({
        captures: [
          cpuCapture,
          { kind: 'webkit', startMs: 51_000, durationMs: 0 },
          { kind: 'webkit', startMs: 52_000, durationMs: 0 },
        ],
      }),
    );

    expect(
      [...trigger().querySelectorAll('svg')].map((glyph) => glyph.getAttribute('data-ov-glyph')),
    ).toEqual(['cpu']);
    expect(described(trigger())).toBe('capturing CPU and WebKit and WebKit');
  });

  it('marks what the recorder lost by the tone, and says which: attention for events it was sent and could not keep or batches it refused, an error for a trace it could not write', () => {
    const { emit } = setup();
    expect(trigger().hasAttribute('data-tone')).toBe(false);

    emit(statusPayload({ seq: 2, trace: { dropped: 3 } }));
    expect(described(trigger())).toBe('idle, events dropped');
    expect(trigger().getAttribute('data-tone')).toBe('attention');

    emit(statusPayload({ seq: 3, trace: { rejected: 1 } }));
    expect(described(trigger())).toBe('idle, batches rejected');
    expect(trigger().getAttribute('data-tone')).toBe('attention');

    emit(statusPayload({ seq: 4, trace: { failed: true } }));
    expect(described(trigger())).toBe('idle, trace write failed');
    expect(trigger().getAttribute('data-tone')).toBe('error');

    emit(statusPayload({ seq: 5 }));
    expect(trigger().hasAttribute('data-tone')).toBe(false);
  });

  it('is the power-off glyph, an image that can take the focus and not a button, when the host launched with no recorder', () => {
    const feed = fakeHost();
    render(windowOf(<WkPerfIndicator store={createWkPerfStore(undefined, feed.host)} />));

    const mark = screen.getByRole('img', { name: 'Profiling, off' });
    expect(mark.querySelector('svg[data-ov-glyph="power-off"]')).not.toBeNull();
    expect(mark.getAttribute('data-ov-tip')).toBe('Profiling, off');
    expect(mark.getAttribute('tabindex')).toBe('0');
    expect(screen.queryByRole('button', { name: 'Profiling' })).toBeNull();
    expect(feed.host.onStatus).not.toHaveBeenCalled();
  });

  it('opens its detail in the wide panel the detail was made for', () => {
    // jsdom has no layout: the window is as wide as a window is.
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(1440);
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(900);
    setup();

    fireEvent.click(trigger());

    expect(
      screen.getByRole('dialog', { name: 'Profiling' }).style.getPropertyValue('--_width'),
    ).toBe('480px');
  });
});

describe('the detail it opens', () => {
  it('lays out the trace, the clients, the captures and the processes under short names, and says no sentence', () => {
    const { emit } = setup();
    emit(
      statusPayload({
        clients: [client],
        captures: [cpuCapture],
        processes: [hostProcess, acme],
        trace: {
          bytes: 2048,
          events: 4512,
          marks: 812,
          dropped: 0,
          rejected: 0,
          failed: false,
          rate: [30, 38],
        },
      }),
    );

    fireEvent.click(trigger());

    // The panel's name is the name of the indicator, which does not change as the state does.
    const panel = screen.getByRole('dialog', { name: 'Profiling' });
    expect(
      within(panel)
        .getAllByRole('heading', { level: 3 })
        .map((heading) => heading.textContent),
    ).toEqual(['Trace', 'Clients', 'Captures', 'Processes']);
    const trace = within(panel)
      .getByRole('heading', { level: 3, name: 'Trace' })
      .closest<HTMLElement>('[data-ov-part="section-card"]')!;
    expect(trace.textContent).toContain('1:01');
    expect(trace.textContent).toContain('2.0 KiB');
    expect(trace.textContent).toContain('127.0.0.1:50321');
    // The total is its own row, and the sparkline sits by the rate, which is what it draws.
    const rows = [...trace.querySelectorAll('[data-ov-part="key-value"] [data-ov-part="row"]')].map(
      (row) => row.textContent,
    );
    expect(rows.find((row) => row?.startsWith('Events'))).toBe('Events4,512');
    expect(rows.find((row) => row?.startsWith('Rate'))).toBe('Rate38 /s');
    expect(rows.find((row) => row?.startsWith('Marks'))).toBe('Marks812');
    expect(within(trace).getByRole('img', { name: 'Events per second, last minute' })).toBeTruthy();
    expect(within(panel).getByRole('list', { name: 'Clients' }).textContent).toBe(
      'wkperf-wails0:05',
    );
    expect(within(panel).getByRole('list', { name: 'Captures' }).textContent).toContain(
      '0:11 / 0:30',
    );
    expect(
      within(panel).getByRole('progressbar', { name: 'CPU capture' }).getAttribute('aria-valuenow'),
    ).toBe(String((11_000 / 30_000) * 100));
    // The lines are named for the trend and their numbers are printed beside them, each once.
    for (const name of [
      'Host CPU, last minute',
      'Host memory, last minute',
      'acme CPU, last minute',
      'acme memory, last minute',
    ]) {
      expect(within(panel).getByRole('img', { name })).toBeTruthy();
    }

    const processes = within(panel)
      .getByRole('heading', { level: 3, name: 'Processes' })
      .closest<HTMLElement>('[data-ov-part="section-card"]')!;
    const hostRow = [
      ...processes.querySelectorAll('[data-ov-part="key-value"] [data-ov-part="row"]'),
    ].find((row) => row.textContent?.startsWith('Host'));
    expect(hostRow?.textContent).toBe('Host12%305 MiB');
    for (const buttonName of ['Copy trace path', 'Reveal trace']) {
      expect(within(panel).getByRole('button', { name: buttonName })).toBeTruthy();
    }

    // No sentence anywhere: every piece of text is a name, a number or an address.
    for (const piece of panel.textContent.match(/[A-Za-z][A-Za-z-]*( [A-Za-z][A-Za-z-]*)+/g) ??
      []) {
      expect(piece, piece).toMatch(/^(WebContent|[a-z]+-[a-z]+ \d)$/);
    }
  });

  it('writes a quiet process as a decimal and sets a process on several cores against the next hundred', () => {
    const { emit } = setup();
    emit(
      statusPayload({
        processes: [
          { ...hostProcess, cpu: [0.04, 0.4] },
          { ...acme, key: 'plugin:busy', name: 'busy', cpu: [50, 250] },
        ],
      }),
    );

    fireEvent.click(trigger());

    const panel = screen.getByRole('dialog', { name: 'Profiling' });
    expect(within(panel).getByText('0.4%')).toBeTruthy();
    expect(within(panel).getByText('250%')).toBeTruthy();
    // 250% of one core on a top of 300: the newest sample is a dot at a quarter... of the way up, not clipped at the top of a track of 100.
    const busy = within(panel)
      .getByRole('img', { name: 'busy CPU, last minute' })
      .querySelector('[data-ov-part="point"]');
    expect(Number(busy?.getAttribute('cy'))).toBeGreaterThan(2);
  });

  it('shows a section with nothing in it as its heading and a zero, and the processes only when the host reads them', () => {
    const { emit } = setup();
    emit(statusPayload());

    fireEvent.click(trigger());

    const panel = screen.getByRole('dialog');
    const headings = within(panel).getAllByRole('heading', { level: 3 });
    const partOf = (part: string) =>
      headings.map(
        (heading) =>
          heading
            .closest('[data-ov-part="section-card"]')
            ?.querySelector(`[data-ov-part="${part}"]`)?.textContent,
      );
    expect(partOf('meta')).toEqual(['1:01', undefined, undefined]);
    expect(partOf('count-box')).toEqual([undefined, '0', '0']);
    expect(within(panel).queryByRole('list')).toBeNull();
    expect(within(panel).queryByText('Processes')).toBeNull();
  });

  it('gives a client the glyph of its kind', () => {
    const { emit } = setup();
    emit(
      statusPayload({
        clients: [
          client,
          { kind: 'pprof', agent: 'pprof', conns: 1, sinceMs: 57_000 },
          { kind: 'inspector', agent: '', conns: 1, sinceMs: 58_000 },
          { kind: 'other', agent: 'curl', conns: 1, sinceMs: 59_000 },
        ],
      }),
    );

    fireEvent.click(trigger());

    const list = within(screen.getByRole('dialog')).getByRole('list', { name: 'Clients' });
    const glyphs = [...list.querySelectorAll('svg')].map((glyph) =>
      glyph.getAttribute('data-ov-glyph'),
    );
    expect(glyphs).toEqual(['square-terminal', 'gauge', 'eye', 'plug']);
  });

  it('asks the host to keep the detail coming while it is open, by a lease of its own, and ends the lease when it is closed', async () => {
    const { host, mark } = setup();
    expect(host.status).toHaveBeenCalledTimes(1);
    expect(host.watch).not.toHaveBeenCalled();

    fireEvent.click(trigger());
    expect(host.watch).toHaveBeenCalledTimes(1);
    const [lease] = host.watch.mock.calls[0] ?? [];
    expect(lease).toMatch(/^w[a-z0-9]+\.1$/);
    expect(mark).toHaveBeenLastCalledWith(PANEL_OPEN);

    act(() => {
      vi.advanceTimersByTime(WATCH_INTERVAL_MS);
    });
    expect(host.watch).toHaveBeenCalledTimes(2);
    expect(host.watch).toHaveBeenLastCalledWith(lease);
    expect(host.unwatch).not.toHaveBeenCalled();

    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
    // The host is told when the last ask has answered, and not left to let the lease run out; the trace has a mark at each end of the stretch the detail was on screen.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(host.unwatch).toHaveBeenCalledExactlyOnceWith(lease);
    expect(mark.mock.calls.map(([stage]) => stage)).toEqual([PANEL_OPEN, PANEL_CLOSE]);
    act(() => {
      vi.advanceTimersByTime(10 * WATCH_INTERVAL_MS);
    });
    expect(host.watch).toHaveBeenCalledTimes(2);
  });

  it('follows the host while it is open', () => {
    const { emit } = setup();
    fireEvent.click(trigger());
    expect(screen.queryByText('12%')).toBeNull();

    emit(statusPayload({ seq: 2, processes: [hostProcess] }));
    expect(screen.getByText('12%')).toBeTruthy();

    emit(statusPayload({ seq: 3, processes: [{ ...hostProcess, cpu: [10, 12, 55] }] }));
    expect(screen.getByText('55%')).toBeTruthy();
  });

  it('copies the path of the trace, shows the check for a moment, and asks the host to reveal it', async () => {
    const { host } = setup();
    fireEvent.click(trigger());

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copy trace path' }));
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(host.copy).toHaveBeenCalledExactlyOnceWith(bootStatus.trace);
    expect(
      screen
        .getByRole('button', { name: 'Copy trace path' })
        .querySelector('svg[data-ov-glyph="check"]'),
    ).not.toBeNull();
    act(() => {
      vi.advanceTimersByTime(1600);
    });
    expect(
      screen
        .getByRole('button', { name: 'Copy trace path' })
        .querySelector('svg[data-ov-glyph="copy"]'),
    ).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Reveal trace' }));
    expect(host.revealTrace).toHaveBeenCalledTimes(1);
  });
});

describe('what the bar costs while the host measures', () => {
  /** The commits of the tree and the time React spent in them: what a Profiler reports. */
  function profiled(open: boolean) {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);
    const commits: number[] = [];
    render(
      <Profiler id="bar" onRender={(_id, _phase, actual) => commits.push(actual)}>
        {windowOf(<WkPerfIndicator store={store} />)}
      </Profiler>,
    );
    if (open) {
      fireEvent.click(trigger());
    }

    const mounted = commits.length;
    return { feed, commits, mounted };
  }

  it('commits nothing for a minute of statuses that change only numbers while it is closed', () => {
    const { feed, commits, mounted } = profiled(false);

    for (let seq = 1; seq <= 60; seq += 1) {
      feed.emit(
        statusPayload({
          seq,
          processes: [hostProcess],
          trace: {
            bytes: seq * 1000,
            events: seq * 40,
            marks: seq,
            dropped: 0,
            rejected: 0,
            failed: false,
            rate: [seq],
          },
        }),
      );
    }

    expect(commits.length - mounted).toBe(0);
    // One change of what the bar draws is two commits: the item says it, and the bar draws it.
    feed.emit(statusPayload({ seq: 61, captures: [cpuCapture] }));
    expect(commits.length - mounted).toBe(2);
  });

  it("commits once for each status while the detail is open, and each commit is the detail's alone", () => {
    const { feed, commits, mounted } = profiled(true);
    const opened = commits.length;
    expect(opened).toBeGreaterThanOrEqual(mounted);
    const status = (seq: number) =>
      statusPayload({
        seq,
        processes: [hostProcess, acme],
        clients: [client],
        trace: {
          bytes: seq * 1000,
          events: seq * 40,
          marks: seq,
          dropped: 0,
          rejected: 0,
          failed: false,
          rate: [seq],
        },
      });

    // The first status brings the face a client: the item says it and the bar draws it, and the detail is drawn in the first of the two.
    feed.emit(status(1));
    expect(commits.length - opened).toBe(2);

    for (let seq = 2; seq <= 60; seq += 1) {
      feed.emit(status(seq));
    }

    // After it, one commit for each of the other 59.
    expect(commits.length - opened).toBe(2 + 59);
  });
});

describe('where it is drawn', () => {
  const noHost: WkPerfHost = {
    onStatus: () => () => undefined,
    status: async () => undefined,
    watch: async () => undefined,
    unwatch: async () => undefined,
    revealTrace: async () => undefined,
    copy: async () => false,
  };

  it('is in no build but the profiling build, whatever the page holds', () => {
    (window as Page).__omniviewWKPerf = { attach: vi.fn(), mark: vi.fn(), status: bootStatus };

    expect(wkperfBarItem(noHost)).toBeUndefined();
  });

  it('is in the profiling build, and reads what the host told the page', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);
    (window as Page).__omniviewWKPerf = { attach: vi.fn(), mark: vi.fn(), status: bootStatus };

    render(windowOf(wkperfBarItem(noHost)));

    expect(trigger()).toBeTruthy();
    expect(described(trigger())).toBe('idle');
  });

  it('writes its marks through the probe of the page, so that the trace says when the detail was on screen', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);
    const probe = { attach: vi.fn(), mark: vi.fn(), status: bootStatus };
    (window as Page).__omniviewWKPerf = probe;
    render(windowOf(wkperfBarItem(noHost)));

    fireEvent.click(trigger());
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });

    expect(probe.mark.mock.calls.map(([stage]) => stage)).toEqual([PANEL_OPEN, PANEL_CLOSE]);
  });

  it('is in the profiling build with no probe in the page too, as the stopped mark: a profiling build launched with no controls', () => {
    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);

    render(windowOf(wkperfBarItem(noHost)));

    expect(screen.getByRole('img', { name: 'Profiling, off' })).toBeTruthy();
  });
});

describe('the probe', () => {
  it("is handed the window's own Wails runtime in the profiling build, and never in another", () => {
    const page = { attach: vi.fn(), mark: vi.fn(), status: bootStatus };
    (window as Page).__omniviewWKPerf = page;

    expect(attachWkPerf()).toBeUndefined();
    expect(page.attach).not.toHaveBeenCalled();

    vi.stubGlobal('OMNIVIEW_WKPERF_BUILD', true);

    expect(attachWkPerf()).toBe(page);
    expect(page.attach).toHaveBeenCalledExactlyOnceWith(Call.ByName);
  });
});
